package middleware

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/internal/reqctx"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/pkg/logger"
	"go.uber.org/zap"
	"golang.org/x/time/rate"
)

// SecurityHeaders adds security headers to HTTP responses
// to protect against common web vulnerabilities.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Prevent clickjacking attacks by denying iframe embedding
		w.Header().Set("X-Frame-Options", "DENY")

		// Prevent MIME-sniffing attacks by forcing browser to respect declared content-type
		w.Header().Set("X-Content-Type-Options", "nosniff")

		// Enable XSS protection filter in browser
		w.Header().Set("X-XSS-Protection", "1; mode=block")

		// Referrer policy controls how much referrer information is sent with requests
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")

		// Content Security Policy allows you to restrict the resources (JavaScript, CSS, Images, etc.) that the browser is allowed to load
		w.Header().Set("Content-Security-Policy", "default-src 'self'")

		next.ServeHTTP(w, r) // Proceed to the next handler
	})
}

// RequestTimeout adds a timeout context to requests,
// ensuring they do not run indefinitely.
func RequestTimeout(timeout time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), timeout) // Create context with timeout
			defer cancel()                                           // Ensure the cancellation function is called to release resources

			next.ServeHTTP(w, r.WithContext(ctx)) // Serve with new context
		})
	}
}

// rateLimitExemptPaths are infrastructure endpoints that must never be rate
// limited: Kubernetes liveness/readiness probes and Prometheus scrapes.
var rateLimitExemptPaths = map[string]struct{}{
	"/health":  {},
	"/healthz": {},
	"/ready":   {},
	"/readyz":  {},
	"/metrics": {},
}

const (
	defaultRateLimitIdleTTL       = 5 * time.Minute
	defaultRateLimitSweepInterval = 1 * time.Minute
	defaultRateLimitMaxBuckets    = 10000
)

// RateLimiterConfig configures a per-client token-bucket rate limiter.
type RateLimiterConfig struct {
	TokensPerSecond int
	Burst           int
	Users           map[string]reqctx.Principal
	LegacyKey       string
	IdleTTL         time.Duration
	SweepInterval   time.Duration
	MaxBuckets      int
	Now             func() time.Time
}

type clientBucket struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// ClientRateLimiter maintains an isolated token bucket per client identity with
// inline idle eviction so memory stays bounded without a background goroutine.
// A request is keyed by its X-API-Key only when that key matches a configured
// API_USERS or legacy API_KEY entry; otherwise it is keyed by the client IP.
type ClientRateLimiter struct {
	tokensPerSecond int
	burst           int
	matcher         *apiKeyMatcher
	idleTTL         time.Duration
	sweepInterval   time.Duration
	maxBuckets      int
	now             func() time.Time

	mu        sync.Mutex
	buckets   map[string]*clientBucket
	lastSweep time.Time
}

// NewRateLimiter constructs a per-client token-bucket rate limiter.
func NewRateLimiter(cfg RateLimiterConfig) *ClientRateLimiter {
	idleTTL := cfg.IdleTTL
	if idleTTL <= 0 {
		idleTTL = defaultRateLimitIdleTTL
	}
	sweepInterval := cfg.SweepInterval
	if sweepInterval <= 0 {
		sweepInterval = defaultRateLimitSweepInterval
	}
	if sweepInterval > idleTTL {
		sweepInterval = idleTTL
	}
	maxBuckets := cfg.MaxBuckets
	if maxBuckets <= 0 {
		maxBuckets = defaultRateLimitMaxBuckets
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	return &ClientRateLimiter{
		tokensPerSecond: cfg.TokensPerSecond,
		burst:           cfg.Burst,
		matcher:         newAPIKeyMatcher(cfg.Users, cfg.LegacyKey),
		idleTTL:         idleTTL,
		sweepInterval:   sweepInterval,
		maxBuckets:      maxBuckets,
		now:             nowFn,
		buckets:         make(map[string]*clientBucket),
		lastSweep:       nowFn(),
	}
}

// Len returns the number of currently tracked client buckets.
func (rl *ClientRateLimiter) Len() int {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	return len(rl.buckets)
}

func (rl *ClientRateLimiter) clientKey(r *http.Request) string {
	if key, ok := rl.matcher.matchConfiguredKey(r.Header.Get("X-API-Key")); ok {
		return "key:" + key
	}
	return "ip:" + clientIP(r)
}

func (rl *ClientRateLimiter) allow(key string) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	now := rl.now()
	if now.Sub(rl.lastSweep) >= rl.sweepInterval {
		rl.evictIdleLocked(now)
	}

	b, ok := rl.buckets[key]
	if !ok {
		if len(rl.buckets) >= rl.maxBuckets {
			rl.evictIdleLocked(now)
			if len(rl.buckets) >= rl.maxBuckets {
				rl.evictOldestLocked()
			}
		}
		b = &clientBucket{
			limiter: rate.NewLimiter(rate.Limit(rl.tokensPerSecond), rl.burst),
		}
		rl.buckets[key] = b
	}
	b.lastSeen = now

	return b.limiter.AllowN(now, 1)
}

func (rl *ClientRateLimiter) evictIdleLocked(now time.Time) {
	for k, b := range rl.buckets {
		if now.Sub(b.lastSeen) >= rl.idleTTL {
			delete(rl.buckets, k)
		}
	}
	rl.lastSweep = now
}

func (rl *ClientRateLimiter) evictOldestLocked() {
	var (
		oldestKey  string
		oldestTime time.Time
		found      bool
	)
	for k, b := range rl.buckets {
		if !found || b.lastSeen.Before(oldestTime) {
			oldestKey = k
			oldestTime = b.lastSeen
			found = true
		}
	}
	if found {
		delete(rl.buckets, oldestKey)
	}
}

// Middleware returns an HTTP middleware enforcing the per-client rate limit.
// Infrastructure endpoints (health/readiness probes, metrics) bypass the limiter.
func (rl *ClientRateLimiter) Middleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, exempt := rateLimitExemptPaths[r.URL.Path]; exempt {
				next.ServeHTTP(w, r)
				return
			}
			if !rl.allow(rl.clientKey(r)) {
				logger.WithRequestID(r.Context()).Warn("rate_limit_exceeded",
					zap.String("remote_addr", r.RemoteAddr),
					zap.String("method", r.Method),
					zap.String("path", r.URL.Path),
					zap.String("user_agent", r.UserAgent()),
					zap.Int("limit_per_second", rl.tokensPerSecond),
					zap.Int("burst", rl.burst),
				)
				http.Error(w, "Rate limit exceeded. Please try again later.", http.StatusTooManyRequests)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// RateLimiter creates a per-client IP rate limiting middleware with the given
// rate and burst. For deployments with API_USERS or API_KEY authentication,
// use NewRateLimiter so valid API keys receive dedicated buckets.
func RateLimiter(tokensPerSecond int, burst int) func(http.Handler) http.Handler {
	return NewRateLimiter(RateLimiterConfig{
		TokensPerSecond: tokensPerSecond,
		Burst:           burst,
	}).Middleware()
}

// MaxBodySize limits the size of request bodies to prevent large payloads
// from exhausting server memory.
func MaxBodySize(maxBytes int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, maxBytes) // Wrap body reader with MaxBytesReader
			next.ServeHTTP(w, r)                              // Proceed to the next handler
		})
	}
}
