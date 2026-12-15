package trap

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/config"
)

func mustParseSources(t *testing.T, raw string) []netip.Prefix {
	t.Helper()
	p, err := config.ParseAllowedSources(raw)
	if err != nil {
		t.Fatalf("ParseAllowedSources(%q): %v", raw, err)
	}
	return p
}

func TestSourceAllowlist_StaticPrefixesAndIPv4Mapped(t *testing.T) {
	al := NewSourceAllowlist(
		mustParseSources(t, "192.0.2.0/24,198.51.100.10,2001:db8::/32,::ffff:203.0.113.0/120"),
		nil,
	)

	tests := []struct {
		name string
		ip   net.IP
		want bool
	}{
		{"ipv4 in cidr", net.ParseIP("192.0.2.42"), true},
		{"ipv4 4-byte slice in cidr", net.IPv4(192, 0, 2, 42).To4(), true},
		{"ipv4-mapped ipv6 in ipv4 cidr", net.ParseIP("::ffff:192.0.2.42"), true},
		{"ipv4 exact match", net.ParseIP("198.51.100.10"), true},
		{"ipv4-mapped ipv6 exact match", net.ParseIP("::ffff:198.51.100.10"), true},
		{"ipv4 matches normalized ipv4-mapped cidr", net.ParseIP("203.0.113.7"), true},
		{"ipv4-mapped matches normalized ipv4-mapped cidr", net.ParseIP("::ffff:203.0.113.7"), true},
		{"ipv6 in cidr", net.ParseIP("2001:db8::99"), true},
		{"unlisted ipv4 rejected", net.ParseIP("198.51.100.11"), false},
		{"unlisted ipv6 rejected", net.ParseIP("2001:db9::1"), false},
		{"nil ip rejected", nil, false},
		{"empty ip rejected", net.IP{}, false},
		{"malformed ip slice rejected", net.IP{1, 2, 3}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := al.Allows(tt.ip); got != tt.want {
				t.Errorf("Allows(%v) = %v, want %v", tt.ip, got, tt.want)
			}
		})
	}

	if al.AllowsAddr(netip.Addr{}) {
		t.Error("invalid netip.Addr must be rejected")
	}
	var nilAllowlist *SourceAllowlist
	if nilAllowlist.Allows(net.ParseIP("192.0.2.1")) {
		t.Error("nil allowlist must reject")
	}
	if nilAllowlist.AllowsAddr(netip.MustParseAddr("192.0.2.1")) {
		t.Error("nil allowlist AllowsAddr must reject")
	}
}

func TestSourceAllowlist_DynamicHostsReconcile(t *testing.T) {
	var mu sync.Mutex
	hosts := []string{"192.0.2.10", "", "::ffff:198.51.100.20"}

	al := NewSourceAllowlist(nil, func() []string {
		mu.Lock()
		defer mu.Unlock()
		cp := make([]string, len(hosts))
		copy(cp, hosts)
		return cp
	})

	if !al.Allows(net.ParseIP("192.0.2.10")) {
		t.Fatal("expected initial OLT IP to be allowed")
	}
	if !al.Allows(net.ParseIP("198.51.100.20")) {
		t.Fatal("expected IPv4-mapped host to match IPv4 source")
	}
	if !al.Allows(net.ParseIP("::ffff:192.0.2.10")) {
		t.Fatal("expected IPv4 host to match IPv4-mapped source")
	}
	if al.Allows(net.ParseIP("203.0.113.5")) {
		t.Fatal("unexpectedly allowed unregistered IP")
	}

	// Simulate registry Reconcile replacing the OLT host list.
	mu.Lock()
	hosts = []string{"203.0.113.5"}
	mu.Unlock()

	if al.Allows(net.ParseIP("192.0.2.10")) {
		t.Error("removed OLT IP must no longer be allowed")
	}
	if !al.Allows(net.ParseIP("203.0.113.5")) {
		t.Error("newly added OLT IP must be allowed")
	}

	// Empty dynamic host list rejects everything.
	mu.Lock()
	hosts = nil
	mu.Unlock()

	if al.Allows(net.ParseIP("203.0.113.5")) {
		t.Error("empty host list must reject")
	}
}

func TestSourceAllowlist_HostnameDNSCachingAndExpiry(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var lookups atomic.Int32
	resolvedIP := netip.MustParseAddr("::ffff:192.0.2.50")

	hosts := []string{"192.0.2.1", "OLT1.example.com"}
	al := NewSourceAllowlist(nil, func() []string { return hosts })
	al.nowFn = func() time.Time { return now }
	al.ttl = 30 * time.Second
	al.negativeTTL = 10 * time.Second
	al.lookupFn = func(_ context.Context, host string) ([]netip.Addr, error) {
		lookups.Add(1)
		if host == "olt1.example.com" {
			return []netip.Addr{resolvedIP, {}}, nil
		}
		return nil, errors.New("no such host")
	}

	// Direct IP literal match should short-circuit without any DNS lookup.
	if !al.Allows(net.ParseIP("192.0.2.1")) {
		t.Fatal("expected IP literal match")
	}
	if got := lookups.Load(); got != 0 {
		t.Fatalf("expected 0 DNS lookups for IP literal match, got %d", got)
	}

	// First hostname check resolves and caches.
	if !al.Allows(net.ParseIP("192.0.2.50")) {
		t.Fatal("expected resolved hostname IP to be allowed")
	}
	if got := lookups.Load(); got != 1 {
		t.Fatalf("expected 1 DNS lookup, got %d", got)
	}

	// Subsequent checks within TTL must reuse cache (both hits and misses).
	if !al.Allows(net.ParseIP("::ffff:192.0.2.50")) {
		t.Fatal("expected IPv4-mapped source to match cached resolved IP")
	}
	if al.Allows(net.ParseIP("203.0.113.99")) {
		t.Fatal("expected unrelated IP to be rejected")
	}
	if got := lookups.Load(); got != 1 {
		t.Fatalf("expected cache hit (still 1 DNS lookup), got %d", got)
	}

	// Advance past TTL and change resolved IP; allowlist should re-resolve.
	now = now.Add(31 * time.Second)
	resolvedIP = netip.MustParseAddr("198.51.100.77")
	if al.Allows(net.ParseIP("192.0.2.50")) {
		t.Fatal("old resolved IP should be rejected after TTL expiry")
	}
	if !al.Allows(net.ParseIP("198.51.100.77")) {
		t.Fatal("new resolved IP should be allowed after TTL expiry")
	}
	if got := lookups.Load(); got != 2 {
		t.Fatalf("expected 2 DNS lookups after TTL expiry, got %d", got)
	}
}

func TestSourceAllowlist_DNSFailureNegativeCacheAndPruning(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var lookups atomic.Int32
	hosts := []string{"stale.example.com"}

	al := NewSourceAllowlist(nil, func() []string { return hosts })
	al.nowFn = func() time.Time { return now }
	al.ttl = 30 * time.Second
	al.negativeTTL = 10 * time.Second
	al.lookupFn = func(_ context.Context, host string) ([]netip.Addr, error) {
		lookups.Add(1)
		if host == "good.example.com" {
			return []netip.Addr{netip.MustParseAddr("192.0.2.88")}, nil
		}
		return nil, errors.New("dns timeout")
	}

	// Failed resolution returns false and caches negative entry.
	if al.Allows(net.ParseIP("192.0.2.88")) {
		t.Fatal("expected false on DNS failure")
	}
	if al.Allows(net.ParseIP("192.0.2.88")) {
		t.Fatal("expected false on negative cache hit")
	}
	if got := lookups.Load(); got != 1 {
		t.Fatalf("expected 1 lookup during negative cache window, got %d", got)
	}

	// Advance past negative TTL and swap host list; expired entry gets pruned.
	now = now.Add(11 * time.Second)
	hosts = []string{"good.example.com"}
	if !al.Allows(net.ParseIP("192.0.2.88")) {
		t.Fatal("expected good.example.com to resolve and allow")
	}
	al.mu.RLock()
	_, staleStillCached := al.cache["stale.example.com"]
	al.mu.RUnlock()
	if staleStillCached {
		t.Error("expected expired stale.example.com entry to be pruned")
	}
}

func TestSourceAllowlist_DefaultResolverLoopback(t *testing.T) {
	al := NewSourceAllowlist(nil, func() []string { return []string{"localhost"} })
	if !al.Allows(net.ParseIP("127.0.0.1")) && !al.Allows(net.ParseIP("::1")) {
		t.Fatal("expected localhost to resolve to loopback")
	}
}

func TestSourceAllowlist_ConcurrentAccess(t *testing.T) {
	al := NewSourceAllowlist(
		mustParseSources(t, "192.0.2.0/24"),
		func() []string { return []string{"olt.example.com"} },
	)
	al.lookupFn = func(_ context.Context, _ string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("198.51.100.5")}, nil
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				if !al.Allows(net.ParseIP("192.0.2.9")) {
					t.Errorf("expected static IP to be allowed")
				}
				if !al.Allows(net.ParseIP("198.51.100.5")) {
					t.Errorf("expected resolved IP to be allowed")
				}
				if al.Allows(net.ParseIP("203.0.113.1")) {
					t.Errorf("expected unlisted IP to be rejected")
				}
			}
		}()
	}
	wg.Wait()
}
