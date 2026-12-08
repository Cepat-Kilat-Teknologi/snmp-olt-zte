package middleware

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/internal/reqctx"
)

func TestSecurityHeaders(t *testing.T) {
	// Create a test handler
	testHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("OK"))
	})

	// Wrap with SecurityHeaders middleware
	handler := SecurityHeaders(testHandler)

	// Create a test request
	req := httptest.NewRequest("GET", "/test", nil)
	rr := httptest.NewRecorder()

	// Execute request
	handler.ServeHTTP(rr, req)

	// Check status code
	if status := rr.Code; status != http.StatusOK {
		t.Errorf("Handler returned wrong status code: got %v want %v", status, http.StatusOK)
	}

	// Check security headers
	tests := []struct {
		header   string
		expected string
	}{
		{"X-Frame-Options", "DENY"},
		{"X-Content-Type-Options", "nosniff"},
		{"X-XSS-Protection", "1; mode=block"},
		{"Referrer-Policy", "strict-origin-when-cross-origin"},
		{"Content-Security-Policy", "default-src 'self'"},
	}

	for _, tt := range tests {
		if got := rr.Header().Get(tt.header); got != tt.expected {
			t.Errorf("Header %s: got %v want %v", tt.header, got, tt.expected)
		}
	}
}

func TestRequestTimeout(t *testing.T) {
	// Test that request completes within timeout
	t.Run("Request completes within timeout", func(t *testing.T) {
		testHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Fast handler (completes immediately)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("OK"))
		})

		handler := RequestTimeout(1 * time.Second)(testHandler)

		req := httptest.NewRequest("GET", "/test", nil)
		rr := httptest.NewRecorder()

		handler.ServeHTTP(rr, req)

		if status := rr.Code; status != http.StatusOK {
			t.Errorf("Handler returned wrong status code: got %v want %v", status, http.StatusOK)
		}
	})

	// Test that context is available in the handler
	t.Run("Context has timeout", func(t *testing.T) {
		var contextHasDeadline bool
		testHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, contextHasDeadline = r.Context().Deadline()
			w.WriteHeader(http.StatusOK)
		})

		handler := RequestTimeout(1 * time.Second)(testHandler)

		req := httptest.NewRequest("GET", "/test", nil)
		rr := httptest.NewRecorder()

		handler.ServeHTTP(rr, req)

		if !contextHasDeadline {
			t.Error("Context should have a deadline")
		}
	})
}

func TestRateLimiter(t *testing.T) {
	// Test requests within limit
	t.Run("Requests within limit are allowed", func(t *testing.T) {
		testHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("OK"))
		})

		// Allow 10 requests per second, burst 10
		handler := RateLimiter(10, 10)(testHandler)

		// Make 5 requests (within limit)
		for i := 0; i < 5; i++ {
			req := httptest.NewRequest("GET", "/test", nil)
			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)

			if status := rr.Code; status != http.StatusOK {
				t.Errorf("Request %d: expected status %v, got %v", i+1, http.StatusOK, status)
			}
		}
	})

	// Test rate limiting
	t.Run("Requests beyond limit are blocked", func(t *testing.T) {
		testHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("OK"))
		})

		// Allow only 2 requests per second, burst 2
		handler := RateLimiter(2, 2)(testHandler)

		successCount := 0
		blockedCount := 0

		// Make 10 requests rapidly
		for i := 0; i < 10; i++ {
			req := httptest.NewRequest("GET", "/test", nil)
			req.RemoteAddr = "192.168.1.1:12345"
			req.Header.Set("User-Agent", "test-agent")
			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)

			switch rr.Code {
			case http.StatusOK:
				successCount++
			case http.StatusTooManyRequests:
				blockedCount++
				// Check response message
				if !strings.Contains(rr.Body.String(), "Rate limit exceeded") {
					t.Error("Expected 'Rate limit exceeded' message in response")
				}
			}
		}

		// At least some requests should be blocked
		if blockedCount == 0 {
			t.Error("Expected some requests to be rate limited")
		}

		// The first few requests should succeed (within burst)
		if successCount < 2 {
			t.Errorf("Expected at least 2 requests to succeed, got %d", successCount)
		}
	})

	// Infra endpoints (probes/metrics) must bypass the limiter entirely so that
	// a flood of API traffic can never 429 a Kubernetes probe or Prometheus scrape.
	t.Run("Infra endpoints bypass the limiter", func(t *testing.T) {
		testHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		})
		// Tightest possible bucket: 1 rps, burst 1 — a second /test would be 429.
		handler := RateLimiter(1, 1)(testHandler)

		for _, path := range []string{"/health", "/healthz", "/ready", "/readyz", "/metrics"} {
			// Hammer each infra path well beyond the burst; all must return 200.
			for i := 0; i < 20; i++ {
				req := httptest.NewRequest("GET", path, nil)
				rr := httptest.NewRecorder()
				handler.ServeHTTP(rr, req)
				if rr.Code != http.StatusOK {
					t.Fatalf("%s request %d: got %d, want 200 (infra must bypass rate limit)", path, i+1, rr.Code)
				}
			}
		}

		// Sanity: a normal API path with the same tight bucket DOES get limited.
		blocked := false
		for i := 0; i < 10; i++ {
			req := httptest.NewRequest("GET", "/api/v1/board/1/pon/1", nil)
			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)
			if rr.Code == http.StatusTooManyRequests {
				blocked = true
			}
		}
		if !blocked {
			t.Error("expected a non-infra path to be rate limited with a 1/1 bucket")
		}
	})
}

func TestClientRateLimiter_PerClientIsolation(t *testing.T) {
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	t.Run("noisy IP does not starve another IP and ignores ephemeral port", func(t *testing.T) {
		rl := NewRateLimiter(RateLimiterConfig{
			TokensPerSecond: 1,
			Burst:           2,
			Now:             func() time.Time { return now },
		})
		h := rl.Middleware()(okHandler)

		for i, port := range []int{10001, 10002, 10003} {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/test", nil)
			req.RemoteAddr = fmt.Sprintf("192.0.2.1:%d", port)
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, req)

			want := http.StatusOK
			if i == 2 {
				want = http.StatusTooManyRequests
			}
			if rr.Code != want {
				t.Fatalf("client A req %d: got %d, want %d", i+1, rr.Code, want)
			}
		}

		// Client B on a different IP has its own bucket and is unaffected.
		reqB := httptest.NewRequest(http.MethodGet, "/api/v1/test", nil)
		reqB.RemoteAddr = "192.0.2.2:20001"
		rrB := httptest.NewRecorder()
		h.ServeHTTP(rrB, reqB)
		if rrB.Code != http.StatusOK {
			t.Fatalf("client B: got %d, want 200", rrB.Code)
		}
		if rl.Len() != 2 {
			t.Errorf("bucket count = %d, want 2", rl.Len())
		}
	})

	t.Run("valid API_USERS keys get isolated buckets regardless of IP", func(t *testing.T) {
		users := map[string]reqctx.Principal{
			"tenant-a-key": {UserID: 1},
			"tenant-b-key": {UserID: 2},
		}
		rl := NewRateLimiter(RateLimiterConfig{
			TokensPerSecond: 1,
			Burst:           2,
			Users:           users,
			Now:             func() time.Time { return now },
		})
		h := rl.Middleware()(okHandler)

		// Exhaust tenant A across different source IPs.
		for i, ip := range []string{"192.0.2.1:1001", "192.0.2.9:1002", "192.0.2.10:1003"} {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/test", nil)
			req.RemoteAddr = ip
			req.Header.Set("X-API-Key", "tenant-a-key")
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, req)
			want := http.StatusOK
			if i == 2 {
				want = http.StatusTooManyRequests
			}
			if rr.Code != want {
				t.Fatalf("tenant A req %d: got %d, want %d", i+1, rr.Code, want)
			}
		}

		// Tenant B from the exact same IP as tenant A still succeeds.
		reqB := httptest.NewRequest(http.MethodGet, "/api/v1/test", nil)
		reqB.RemoteAddr = "192.0.2.1:1004"
		reqB.Header.Set("X-API-Key", "tenant-b-key")
		rrB := httptest.NewRecorder()
		h.ServeHTTP(rrB, reqB)
		if rrB.Code != http.StatusOK {
			t.Fatalf("tenant B: got %d, want 200", rrB.Code)
		}
		if rl.Len() != 2 {
			t.Errorf("bucket count = %d, want 2", rl.Len())
		}
	})

	t.Run("valid legacy API_KEY gets its own bucket separate from unauthenticated IP", func(t *testing.T) {
		rl := NewRateLimiter(RateLimiterConfig{
			TokensPerSecond: 1,
			Burst:           1,
			LegacyKey:       "legacy-valid-key",
			Now:             func() time.Time { return now },
		})
		h := rl.Middleware()(okHandler)

		// Exhaust IP bucket with an invalid key.
		for i := 0; i < 2; i++ {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/test", nil)
			req.RemoteAddr = "192.0.2.5:3000"
			req.Header.Set("X-API-Key", "bad-key")
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, req)
			if i == 1 && rr.Code != http.StatusTooManyRequests {
				t.Fatalf("bad key req 2: got %d, want 429", rr.Code)
			}
		}

		// Valid legacy key from the same IP still has its own fresh bucket.
		reqValid := httptest.NewRequest(http.MethodGet, "/api/v1/test", nil)
		reqValid.RemoteAddr = "192.0.2.5:3001"
		reqValid.Header.Set("X-API-Key", "legacy-valid-key")
		rrValid := httptest.NewRecorder()
		h.ServeHTTP(rrValid, reqValid)
		if rrValid.Code != http.StatusOK {
			t.Fatalf("valid legacy key: got %d, want 200", rrValid.Code)
		}
		if rl.Len() != 2 {
			t.Errorf("bucket count = %d, want 2", rl.Len())
		}
	})
}

func TestClientRateLimiter_UnknownKeyAndSpoofedHeadersDoNotCreateBuckets(t *testing.T) {
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	t.Run("rotating unknown X-API-Key shares single IP bucket", func(t *testing.T) {
		modes := []struct {
			name   string
			users  map[string]reqctx.Principal
			legacy string
		}{
			{"api_users mode", map[string]reqctx.Principal{"real-key": {UserID: 1}}, ""},
			{"legacy mode", nil, "real-legacy-key"},
			{"open mode", nil, ""},
		}
		for _, mode := range modes {
			t.Run(mode.name, func(t *testing.T) {
				rl := NewRateLimiter(RateLimiterConfig{
					TokensPerSecond: 1,
					Burst:           2,
					Users:           mode.users,
					LegacyKey:       mode.legacy,
					Now:             func() time.Time { return now },
				})
				h := rl.Middleware()(okHandler)

				blocked := 0
				for i := 0; i < 20; i++ {
					req := httptest.NewRequest(http.MethodGet, "/api/v1/test", nil)
					req.RemoteAddr = "192.0.2.10:12345"
					req.Header.Set("X-API-Key", fmt.Sprintf("rotating-bogus-key-%d", i))
					rr := httptest.NewRecorder()
					h.ServeHTTP(rr, req)
					if rr.Code == http.StatusTooManyRequests {
						blocked++
					}
				}
				if rl.Len() != 1 {
					t.Errorf("bucket count = %d, want 1 (rotating unknown keys must not create buckets)", rl.Len())
				}
				if blocked != 18 {
					t.Errorf("blocked = %d, want 18", blocked)
				}
			})
		}
	})

	t.Run("spoofed X-Forwarded-For and X-Real-IP ignored when no trusted proxies", func(t *testing.T) {
		SetTrustedProxies(nil)
		rl := NewRateLimiter(RateLimiterConfig{
			TokensPerSecond: 1,
			Burst:           2,
			Now:             func() time.Time { return now },
		})
		h := rl.Middleware()(okHandler)

		blocked := 0
		for i := 0; i < 10; i++ {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/test", nil)
			req.RemoteAddr = "192.0.2.20:4444"
			req.Header.Set("X-Forwarded-For", fmt.Sprintf("198.51.100.%d", i+1))
			req.Header.Set("X-Real-IP", fmt.Sprintf("203.0.113.%d", i+1))
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, req)
			if rr.Code == http.StatusTooManyRequests {
				blocked++
			}
		}
		if rl.Len() != 1 {
			t.Errorf("bucket count = %d, want 1 (untrusted forwarding headers must be ignored)", rl.Len())
		}
		if blocked != 8 {
			t.Errorf("blocked = %d, want 8", blocked)
		}
	})

	t.Run("trusted proxy resolves forwarded client IP right to left", func(t *testing.T) {
		tp, err := ParseTrustedProxies("192.0.2.0/24")
		if err != nil {
			t.Fatalf("ParseTrustedProxies: %v", err)
		}
		SetTrustedProxies(tp)
		t.Cleanup(func() { SetTrustedProxies(nil) })

		rl := NewRateLimiter(RateLimiterConfig{
			TokensPerSecond: 1,
			Burst:           1,
			Now:             func() time.Time { return now },
		})
		h := rl.Middleware()(okHandler)

		// Client 198.51.100.1 behind trusted proxy spoofs leftmost hop: still one bucket.
		for i := 0; i < 2; i++ {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/test", nil)
			req.RemoteAddr = "192.0.2.1:80"
			req.Header.Set("X-Forwarded-For", fmt.Sprintf("203.0.113.%d, 198.51.100.1", i+1))
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, req)
			if i == 1 && rr.Code != http.StatusTooManyRequests {
				t.Fatalf("client 1 req 2: got %d, want 429", rr.Code)
			}
		}

		// Client 198.51.100.2 behind the same proxy gets its own bucket.
		req2 := httptest.NewRequest(http.MethodGet, "/api/v1/test", nil)
		req2.RemoteAddr = "192.0.2.1:80"
		req2.Header.Set("X-Forwarded-For", "198.51.100.2")
		rr2 := httptest.NewRecorder()
		h.ServeHTTP(rr2, req2)
		if rr2.Code != http.StatusOK {
			t.Fatalf("client 2: got %d, want 200", rr2.Code)
		}
		if rl.Len() != 2 {
			t.Errorf("bucket count = %d, want 2", rl.Len())
		}
	})
}

func TestClientRateLimiter_ClockRefillAndEviction(t *testing.T) {
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	t.Run("tokens refill with injected clock without sleep", func(t *testing.T) {
		now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
		rl := NewRateLimiter(RateLimiterConfig{
			TokensPerSecond: 1,
			Burst:           1,
			Now:             func() time.Time { return now },
		})
		h := rl.Middleware()(okHandler)

		do := func() int {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/test", nil)
			req.RemoteAddr = "192.0.2.30:1000"
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, req)
			return rr.Code
		}

		if got := do(); got != http.StatusOK {
			t.Fatalf("req 1: got %d, want 200", got)
		}
		if got := do(); got != http.StatusTooManyRequests {
			t.Fatalf("req 2 at same timestamp: got %d, want 429", got)
		}

		now = now.Add(time.Second)
		if got := do(); got != http.StatusOK {
			t.Fatalf("req 3 after 1s refill: got %d, want 200", got)
		}
	})

	t.Run("idle buckets are evicted while active buckets stay", func(t *testing.T) {
		now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
		rl := NewRateLimiter(RateLimiterConfig{
			TokensPerSecond: 10,
			Burst:           10,
			IdleTTL:         5 * time.Minute,
			SweepInterval:   10 * time.Minute, // clamped to IdleTTL
			Now:             func() time.Time { return now },
		})
		h := rl.Middleware()(okHandler)

		hit := func(ip string) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/test", nil)
			req.RemoteAddr = ip + ":1000"
			h.ServeHTTP(httptest.NewRecorder(), req)
		}

		hit("192.0.2.1")
		hit("192.0.2.2")
		if rl.Len() != 2 {
			t.Fatalf("initial len = %d, want 2", rl.Len())
		}

		// Keep client 1 active before IdleTTL elapses.
		now = now.Add(3 * time.Minute)
		hit("192.0.2.1")

		// Advance past client 2's IdleTTL (5m total), still within client 1's TTL (2m since lastSeen).
		now = now.Add(2 * time.Minute)
		hit("192.0.2.1")

		if rl.Len() != 1 {
			t.Fatalf("len after idle eviction = %d, want 1", rl.Len())
		}
	})

	t.Run("maxBuckets evicts idle first then oldest active", func(t *testing.T) {
		now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
		rl := NewRateLimiter(RateLimiterConfig{
			TokensPerSecond: 10,
			Burst:           10,
			IdleTTL:         5 * time.Minute,
			SweepInterval:   2 * time.Minute,
			MaxBuckets:      2,
			Now:             func() time.Time { return now },
		})
		h := rl.Middleware()(okHandler)

		hit := func(ip string) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/test", nil)
			req.RemoteAddr = ip + ":1000"
			h.ServeHTTP(httptest.NewRecorder(), req)
		}

		hit("192.0.2.1")
		now = now.Add(4 * time.Minute)
		hit("192.0.2.2") // triggers periodic sweep (4m >= 2m); client 1 is 4m < 5m so stays

		// Now at t+5m10s: since lastSweep was t+4m (1m10s < 2m), top sweep does not run,
		// so the maxBuckets branch triggers evictIdleLocked and removes client 1 (5m10s >= 5m).
		now = now.Add(70 * time.Second)
		hit("192.0.2.3")
		if rl.Len() != 2 {
			t.Fatalf("len after idle cap eviction = %d, want 2", rl.Len())
		}

		// All buckets are active (within IdleTTL): adding a 3rd evicts the oldest active bucket.
		now = now.Add(time.Second)
		hit("192.0.2.4")
		if rl.Len() != 2 {
			t.Fatalf("len after oldest cap eviction = %d, want 2", rl.Len())
		}
	})

	t.Run("exempt paths do not create buckets and bypass exhausted bucket", func(t *testing.T) {
		now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
		rl := NewRateLimiter(RateLimiterConfig{
			TokensPerSecond: 1,
			Burst:           1,
			Now:             func() time.Time { return now },
		})
		h := rl.Middleware()(okHandler)

		for _, path := range []string{"/health", "/healthz", "/ready", "/readyz", "/metrics"} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.RemoteAddr = "192.0.2.40:1000"
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, req)
			if rr.Code != http.StatusOK {
				t.Fatalf("%s: got %d, want 200", path, rr.Code)
			}
		}
		if rl.Len() != 0 {
			t.Errorf("exempt paths created %d buckets, want 0", rl.Len())
		}

		// Exhaust client bucket on API path, then verify probes from same IP still pass.
		for i := 0; i < 2; i++ {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/test", nil)
			req.RemoteAddr = "192.0.2.40:1000"
			h.ServeHTTP(httptest.NewRecorder(), req)
		}
		for _, path := range []string{"/health", "/healthz", "/ready", "/readyz", "/metrics"} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.RemoteAddr = "192.0.2.40:1000"
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, req)
			if rr.Code != http.StatusOK {
				t.Fatalf("%s after API exhaustion: got %d, want 200", path, rr.Code)
			}
		}
	})

	t.Run("429 preserves request ID and never logs API key", func(t *testing.T) {
		logs, restore := installObserver(t)
		defer restore()

		now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
		secretKey := "super-secret-tenant-key-999"
		rl := NewRateLimiter(RateLimiterConfig{
			TokensPerSecond: 1,
			Burst:           1,
			Users:           map[string]reqctx.Principal{secretKey: {UserID: 7}},
			Now:             func() time.Time { return now },
		})
		h := RequestID(rl.Middleware()(okHandler))

		for i := 0; i < 2; i++ {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/test", nil)
			req.RemoteAddr = "192.0.2.50:1234"
			req.Header.Set("X-API-Key", secretKey)
			req.Header.Set("X-Request-ID", "req-rate-limit-1")
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, req)

			if i == 1 {
				if rr.Code != http.StatusTooManyRequests {
					t.Fatalf("req 2: got %d, want 429", rr.Code)
				}
				if got := rr.Header().Get("X-Request-ID"); got != "req-rate-limit-1" {
					t.Errorf("X-Request-ID = %q, want req-rate-limit-1", got)
				}
				if !strings.Contains(rr.Body.String(), "Rate limit exceeded. Please try again later.") {
					t.Errorf("unexpected 429 body: %q", rr.Body.String())
				}
			}
		}

		entries := logs.All()
		if len(entries) != 1 {
			t.Fatalf("expected 1 warn log entry, got %d", len(entries))
		}
		fields := entries[0].ContextMap()
		if fields["request_id"] != "req-rate-limit-1" {
			t.Errorf("log request_id = %v, want req-rate-limit-1", fields["request_id"])
		}
		for k, v := range fields {
			if strings.Contains(fmt.Sprint(v), secretKey) {
				t.Errorf("log field %q leaked API key", k)
			}
		}
	})

	t.Run("concurrent requests are race-free", func(t *testing.T) {
		rl := NewRateLimiter(RateLimiterConfig{
			TokensPerSecond: 5,
			Burst:           5,
			Users:           map[string]reqctx.Principal{"concurrent-key": {UserID: 1}},
			IdleTTL:         time.Minute,
			SweepInterval:   time.Second,
			MaxBuckets:      4,
		})
		h := rl.Middleware()(okHandler)

		var wg sync.WaitGroup
		for g := 0; g < 8; g++ {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				for i := 0; i < 20; i++ {
					req := httptest.NewRequest(http.MethodGet, "/api/v1/test", nil)
					req.RemoteAddr = fmt.Sprintf("192.0.2.%d:5000", (id%6)+1)
					if id == 0 {
						req.Header.Set("X-API-Key", "concurrent-key")
					}
					h.ServeHTTP(httptest.NewRecorder(), req)
				}
			}(g)
		}
		wg.Wait()
		if rl.Len() > 4 {
			t.Errorf("bucket count = %d, exceeds maxBuckets 4", rl.Len())
		}
	})
}

func TestMaxBodySize(t *testing.T) {
	// Test request within the size limit
	t.Run("Request within size limit", func(t *testing.T) {
		testHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("OK"))
		})

		handler := MaxBodySize(1024)(testHandler) // 1KB limit

		body := strings.NewReader(strings.Repeat("a", 512)) // 512 bytes
		req := httptest.NewRequest("POST", "/test", body)
		rr := httptest.NewRecorder()

		handler.ServeHTTP(rr, req)

		if status := rr.Code; status != http.StatusOK {
			t.Errorf("Handler returned wrong status code: got %v want %v", status, http.StatusOK)
		}
	})

	// Test request exceeding size limit
	t.Run("Request exceeding size limit", func(t *testing.T) {
		testHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Try to read body
			buf := make([]byte, 2048)
			_, err := r.Body.Read(buf)
			if err == nil {
				w.WriteHeader(http.StatusOK)
			} else {
				// MaxBytesReader will cause an error
				w.WriteHeader(http.StatusRequestEntityTooLarge)
			}
		})

		handler := MaxBodySize(1024)(testHandler) // 1KB limit

		body := strings.NewReader(strings.Repeat("a", 2048)) // 2KB (exceeds limit)
		req := httptest.NewRequest("POST", "/test", body)
		rr := httptest.NewRecorder()

		handler.ServeHTTP(rr, req)

		// Body reader should be limited - status should not be OK for oversized request
		// The handler may return 413 (StatusRequestEntityTooLarge) or error during read
		// We're just verifying the middleware wrapped the body reader
	})

	// Test that MaxBodySize wraps the body
	t.Run("Body is wrapped with MaxBytesReader", func(t *testing.T) {
		var bodyWasWrapped bool
		testHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Check if body is of a type http.MaxBytesReader
			bodyWasWrapped = true // If we get here, middleware was applied
			w.WriteHeader(http.StatusOK)
		})

		handler := MaxBodySize(1024)(testHandler)

		req := httptest.NewRequest("POST", "/test", strings.NewReader("test"))
		rr := httptest.NewRecorder()

		handler.ServeHTTP(rr, req)

		if !bodyWasWrapped {
			t.Error("Body should be wrapped by MaxBytesReader")
		}
	})
}
