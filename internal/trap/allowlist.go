package trap

import (
	"context"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/pkg/logger"
	"go.uber.org/zap"
)

const (
	defaultDNSCacheTTL         = 60 * time.Second
	defaultDNSNegativeCacheTTL = 15 * time.Second
	defaultDNSLookupTimeout    = 2 * time.Second
)

type dnsCacheEntry struct {
	addrs     []netip.Addr
	expiresAt time.Time
}

// SourceAllowlist checks whether an incoming SNMP trap source IP is permitted.
// It matches static CIDRs/IPs (TRAP_ALLOWED_SOURCES) and the current OLT hosts
// returned by hostsFn (resolved with TTL caching when a host is a hostname).
type SourceAllowlist struct {
	static      []netip.Prefix
	hostsFn     func() []string
	lookupFn    func(ctx context.Context, host string) ([]netip.Addr, error)
	nowFn       func() time.Time
	ttl         time.Duration
	negativeTTL time.Duration

	mu    sync.RWMutex
	cache map[string]dnsCacheEntry
}

// NewSourceAllowlist constructs a SourceAllowlist from static prefixes and an
// optional dynamic host provider (such as OLTRegistry.Hosts).
func NewSourceAllowlist(static []netip.Prefix, hostsFn func() []string) *SourceAllowlist {
	copied := make([]netip.Prefix, len(static))
	copy(copied, static)
	return &SourceAllowlist{
		static:      copied,
		hostsFn:     hostsFn,
		lookupFn:    defaultLookupNetIP,
		nowFn:       time.Now,
		ttl:         defaultDNSCacheTTL,
		negativeTTL: defaultDNSNegativeCacheTTL,
		cache:       make(map[string]dnsCacheEntry),
	}
}

func defaultLookupNetIP(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// Allows reports whether ip is allowed to send SNMP traps.
func (s *SourceAllowlist) Allows(ip net.IP) bool {
	if s == nil || len(ip) == 0 {
		return false
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	return s.AllowsAddr(addr)
}

// AllowsAddr reports whether addr is allowed to send SNMP traps.
// IPv4-mapped IPv6 addresses are unmapped to IPv4 before matching.
func (s *SourceAllowlist) AllowsAddr(addr netip.Addr) bool {
	if s == nil || !addr.IsValid() {
		return false
	}
	addr = addr.Unmap().WithZone("")

	for _, p := range s.static {
		if p.Contains(addr) {
			return true
		}
	}

	if s.hostsFn == nil {
		return false
	}

	hosts := s.hostsFn()
	if len(hosts) == 0 {
		return false
	}

	// Check IP literals before hostnames so a direct IP match never triggers DNS.
	var hostnames []string
	for _, raw := range hosts {
		h := strings.TrimSpace(raw)
		if h == "" {
			continue
		}
		if a, err := netip.ParseAddr(h); err == nil {
			if a.Unmap().WithZone("") == addr {
				return true
			}
			continue
		}
		hostnames = append(hostnames, strings.ToLower(h))
	}

	for _, h := range hostnames {
		for _, resolved := range s.resolveHost(h) {
			if resolved == addr {
				return true
			}
		}
	}

	return false
}

// MatchesHost shares the listener's cached DNS resolution with trap routing.
func (s *SourceAllowlist) MatchesHost(host, source string) bool {
	addr, err := netip.ParseAddr(source)
	if err != nil {
		return false
	}
	addr = addr.Unmap().WithZone("")
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Unmap().WithZone("") == addr
	}
	for _, ip := range s.resolveHost(strings.ToLower(host)) {
		if ip == addr {
			return true
		}
	}
	return false
}

func (s *SourceAllowlist) resolveHost(host string) []netip.Addr {
	now := s.nowFn()

	s.mu.RLock()
	entry, ok := s.cache[host]
	s.mu.RUnlock()
	if ok && now.Before(entry.expiresAt) {
		return entry.addrs
	}

	ctx, cancel := context.WithTimeout(context.Background(), defaultDNSLookupTimeout)
	defer cancel()

	rawAddrs, err := s.lookupFn(ctx, host)
	now = s.nowFn()
	if err != nil {
		logger.Warn("trap_source_host_resolve_failed",
			zap.String("host", host),
			zap.Error(err))
		// Cache failures briefly so an unreachable DNS server or spoofed flood
		// does not trigger a lookup per packet.
		s.mu.Lock()
		s.pruneExpiredLocked(now, host)
		s.cache[host] = dnsCacheEntry{
			expiresAt: now.Add(s.negativeTTL),
		}
		s.mu.Unlock()
		return nil
	}

	addrs := make([]netip.Addr, 0, len(rawAddrs))
	for _, a := range rawAddrs {
		if a.IsValid() {
			addrs = append(addrs, a.Unmap().WithZone(""))
		}
	}

	s.mu.Lock()
	s.pruneExpiredLocked(now, host)
	s.cache[host] = dnsCacheEntry{
		addrs:     addrs,
		expiresAt: now.Add(s.ttl),
	}
	s.mu.Unlock()
	return addrs
}

func (s *SourceAllowlist) pruneExpiredLocked(now time.Time, keep string) {
	for k, v := range s.cache {
		if k != keep && !now.Before(v.expiresAt) {
			delete(s.cache, k)
		}
	}
}
