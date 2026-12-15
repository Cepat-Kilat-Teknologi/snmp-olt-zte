package middleware

import (
	"crypto/subtle"
	"net/http"
	"os"

	apperrors "github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/errors"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/reqctx"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/utils"
	"github.com/go-chi/chi/v5"
)

// userKeyEntry holds a configured API_USERS key and its resolved Principal for
// constant-time scanning without map lookup or per-request byte conversions.
type userKeyEntry struct {
	key       string
	keyBytes  []byte
	principal reqctx.Principal
}

// apiKeyMatcher validates X-API-Key values in constant time against either
// the per-tenant API_USERS registry or the legacy single API_KEY.
type apiKeyMatcher struct {
	perUser   bool
	users     []userKeyEntry
	legacyKey string
	legacy    []byte
}

func newAPIKeyMatcher(users map[string]reqctx.Principal, legacyKey string) *apiKeyMatcher {
	m := &apiKeyMatcher{}
	if users != nil {
		m.perUser = true
		m.users = make([]userKeyEntry, 0, len(users))
		for k, p := range users {
			m.users = append(m.users, userKeyEntry{
				key:       k,
				keyBytes:  []byte(k),
				principal: p,
			})
		}
		return m
	}
	if legacyKey != "" {
		m.legacyKey = legacyKey
		m.legacy = []byte(legacyKey)
	}
	return m
}

// lookupUser compares provided against every configured API_USERS key using
// crypto/subtle without exiting early on match.
func (m *apiKeyMatcher) lookupUser(provided string) (string, reqctx.Principal, bool) {
	providedBytes := []byte(provided)
	var (
		matchedKey       string
		matchedPrincipal reqctx.Principal
		matched          int
	)
	for _, entry := range m.users {
		if subtle.ConstantTimeCompare(providedBytes, entry.keyBytes) == 1 {
			matchedKey = entry.key
			matchedPrincipal = entry.principal
			matched = 1
		}
	}
	if provided == "" || matched != 1 {
		return "", reqctx.Principal{}, false
	}
	return matchedKey, matchedPrincipal, true
}

// matchConfiguredKey reports whether provided matches a configured valid key
// (API_USERS when enabled, otherwise legacy API_KEY). Returns false when auth
// is disabled so unconfigured or rotating X-API-Key headers cannot mint rate
// limit identities.
func (m *apiKeyMatcher) matchConfiguredKey(provided string) (string, bool) {
	if m.perUser {
		key, _, ok := m.lookupUser(provided)
		return key, ok
	}
	if len(m.legacy) > 0 {
		if provided != "" && subtle.ConstantTimeCompare([]byte(provided), m.legacy) == 1 {
			return m.legacyKey, true
		}
		return "", false
	}
	return "", false
}

// APIKeyAuth validates the X-API-Key header against the API_KEY environment variable.
// If API_KEY is not set, authentication is disabled.
//
// Deprecated: prefer Authenticator, which supports the per-tenant API_USERS
// registry. Kept for backwards compatibility (single-key deployments and tests).
func APIKeyAuth(next http.Handler) http.Handler {
	apiKeyBytes := []byte(os.Getenv("API_KEY"))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(apiKeyBytes) == 0 {
			next.ServeHTTP(w, r)
			return
		}

		key := r.Header.Get("X-API-Key")
		if subtle.ConstantTimeCompare([]byte(key), apiKeyBytes) != 1 {
			writeUnauthorized(w, r)
			return
		}

		next.ServeHTTP(w, r)
	})
}

// Authenticator authenticates the X-API-Key header.
//
//   - When users is non-nil (API_USERS configured) per-tenant auth is active:
//     the key MUST resolve to a registered principal, otherwise 401. The
//     resolved Principal is stored in the request context for downstream
//     ownership checks (RequireOLTOwner).
//   - When users is nil it falls back to the legacy single key: a non-empty
//     legacyKey must match (else 401); an empty legacyKey disables auth.
//
// users maps api_key -> Principal{UserID, Admin}.
func Authenticator(users map[string]reqctx.Principal, legacyKey string) func(http.Handler) http.Handler {
	matcher := newAPIKeyMatcher(users, legacyKey)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := r.Header.Get("X-API-Key")

			if matcher.perUser {
				_, p, ok := matcher.lookupUser(key)
				if !ok {
					writeUnauthorized(w, r)
					return
				}
				next.ServeHTTP(w, r.WithContext(reqctx.WithPrincipal(r.Context(), p)))
				return
			}

			if len(matcher.legacy) > 0 && subtle.ConstantTimeCompare([]byte(key), matcher.legacy) != 1 {
				writeUnauthorized(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequireOLTOwner authorizes access to an OLT scoped to oltUserID. It allows the
// request when there is no Principal (per-user auth disabled), when the caller
// is an admin, or when the caller's user_id matches the OLT's owner. Otherwise
// it responds 404 — NOT 403 — so a tenant cannot probe for the existence of
// another tenant's OLTs (no enumeration via 403-vs-404).
func RequireOLTOwner(oltUserID int) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, ok := reqctx.PrincipalFromContext(r.Context())
			if !ok || p.Admin || p.UserID == oltUserID {
				next.ServeHTTP(w, r)
				return
			}
			// Echo only the id the caller asked for (empty on bare /board paths).
			utils.ErrorNotFound(w, r, apperrors.NewNotFoundError("olt", chi.URLParam(r, "olt_id")))
		})
	}
}

// writeUnauthorized emits the standard error envelope (code/status/error_code/
// data/request_id) for auth failures, consistent with every other error path.
func writeUnauthorized(w http.ResponseWriter, r *http.Request) {
	utils.ErrorUnauthorized(w, r, apperrors.NewUnauthorizedError("invalid or missing API key"))
}
