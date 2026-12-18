package hsgq

import (
	"bytes"
	"context"
	"crypto/md5" // #nosec G501 -- matches HSGQ login protocol
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/config"
)

func TestHTTPEnricher_LoginCacheAndRetry(t *testing.T) {
	var loginCalls, listCalls atomic.Int32
	var forceExpired atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/userlogin":
			loginCalls.Add(1)
			var req struct {
				Method string `json:"method"`
				Param  struct {
					Name  string `json:"name"`
					Key   string `json:"key"`
					Value string `json:"value"`
				} `json:"param"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode login body: %v", err)
			}
			wantSum := md5.Sum([]byte("admin:pass123")) // #nosec G401
			if req.Method != "set" || req.Param.Name != "admin" || req.Param.Key != hex.EncodeToString(wantSum[:]) {
				t.Fatalf("unexpected login param: %+v", req.Param)
			}
			decPass, _ := base64.StdEncoding.DecodeString(req.Param.Value)
			if string(decPass) != "pass123" {
				t.Fatalf("password mismatch: %q", string(decPass))
			}
			w.Header().Set("X-Token", "tok-1")
			_, _ = w.Write([]byte(`{"code":1,"message":"success"}`))
		case "/onu_allow_list":
			listCalls.Add(1)
			if forceExpired.Swap(false) {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if r.Header.Get("X-Token") != "tok-1" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"code":1,"data":[{"port_id":1,"onu_id":1,"onu_desc":"Jl. Merdeka","onu_type":"1ge3fe","dev_type":"HGU","register_time":"2026/12/02 19:09:22","last_down_time":"2026/12/02 18:29:50","last_down_reason":"Dying gasp"},{"port_id":2,"onu_id":1,"onu_desc":"wrong port"},{"onu_id":1,"onu_desc":"unscoped"},{"port_id":2,"onu_id":99}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	e := newHTTPEnricher(config.OLTRuntimeConfig{
		HTTPURL:        srv.URL,
		HTTPUser:       "admin",
		HTTPPass:       "pass123",
		HTTPTimeoutSec: 5,
	})
	if e == nil {
		t.Fatal("expected non-nil httpEnricher")
	}

	row, ok := e.FetchONU(context.Background(), 1, 1)
	if !ok || row == nil || row.OnuDesc != "Jl. Merdeka" || row.LastDownReason != "Dying gasp" {
		t.Fatalf("first FetchONU failed: ok=%v row=%+v", ok, row)
	}

	// Second call on same PON hits 15s ponCache -> no extra HTTP call.
	_, ok = e.FetchONU(context.Background(), 1, 99)
	if ok {
		t.Fatal("expected missing onu_id 99 to return ok=false")
	}
	if got := listCalls.Load(); got != 1 {
		t.Fatalf("expected 1 list call due to ponCache, got %d", got)
	}

	// Expire ponCache & simulate 401 -> must re-login and retry once.
	e.mu.Lock()
	delete(e.ponCache, 1)
	e.mu.Unlock()
	forceExpired.Store(true)

	row, ok = e.FetchONU(context.Background(), 1, 1)
	if !ok || row == nil {
		t.Fatal("expected retry after 401 to succeed")
	}
	if loginCalls.Load() != 2 {
		t.Fatalf("expected 2 login calls after 401 retry, got %d", loginCalls.Load())
	}
}

func TestHSGQTimestampAndDurations(t *testing.T) {
	wib := time.FixedZone("WIB", 7*3600)
	now := time.Date(2027, 1, 15, 6, 57, 33, 0, wib)

	onStr, onT, ok := parseHSGQTimestamp("2027/01/11 17:49:36", now.Location())
	if !ok || onStr != "2027-01-11 17:49:36" {
		t.Fatalf("parseHSGQTimestamp online = (%q, %v)", onStr, ok)
	}
	offStr, offT, ok := parseHSGQTimestamp("2027/01/11 17:43:08", now.Location())
	if !ok || offStr != "2027-01-11 17:43:08" {
		t.Fatalf("parseHSGQTimestamp offline = (%q, %v)", offStr, ok)
	}

	if _, _, ok := parseHSGQTimestamp("Not Register Before", wib); ok {
		t.Fatal("expected sentinel Not Register Before to return false")
	}
	if _, _, ok := parseHSGQTimestamp("Not Down Before", wib); ok {
		t.Fatal("expected sentinel Not Down Before to return false")
	}

	up, down := computeDurations("Online", true, onT, true, offT, now)
	if up != "3 days 13 hours 7 minutes 57 seconds" {
		t.Errorf("uptime = %q, want 3 days 13 hours 7 minutes 57 seconds", up)
	}
	if down != "0 days 0 hours 6 minutes 28 seconds" {
		t.Errorf("downtime = %q, want 0 days 0 hours 6 minutes 28 seconds", down)
	}

	upOff, downOff := computeDurations("Offline", true, onT, true, offT, now)
	if upOff != "0 days 0 hours 0 minutes 0 seconds" || downOff != "0 days 0 hours 6 minutes 28 seconds" {
		t.Errorf("offline durations = (%q, %q)", upOff, downOff)
	}

	if reason := normalizeHSGQOfflineReason("Dying gasp"); reason != "PowerOff" {
		t.Errorf("reason = %q, want PowerOff", reason)
	}
	if reason := normalizeHSGQOfflineReason(""); reason != "Unknown" {
		t.Errorf("empty reason = %q, want Unknown", reason)
	}
}

func TestHTTPEnricher_InvalidatePonAndTransientRetry(t *testing.T) {
	var listCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/userlogin":
			w.Header().Set("X-Token", "tok-retry")
			_, _ = w.Write([]byte(`{"code":1,"message":"success"}`))
		case "/onu_allow_list":
			n := listCalls.Add(1)
			if n == 1 {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte(`{"code":1,"data":[{"port_id":1,"onu_id":1,"onu_desc":"Updated","onu_type":"4ge","dev_type":"SFU","register_time":"2026/12/02 19:09:22","last_down_time":"2026/12/02 18:29:50","last_down_reason":"LOS"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	e := newHTTPEnricher(config.OLTRuntimeConfig{
		HTTPURL:        srv.URL,
		HTTPUser:       "admin",
		HTTPPass:       "pass123",
		HTTPTimeoutSec: 5,
	})

	// First FetchPon hits 500 once, retries after 300ms, and succeeds on call #2.
	rows, ok := e.FetchPon(context.Background(), 1)
	if !ok || rows[1].OnuDesc != "Updated" || listCalls.Load() != 2 {
		t.Fatalf("FetchPon retry failed: ok=%v rows=%+v calls=%d", ok, rows, listCalls.Load())
	}

	// Subsequent call hits cache (calls stays 2).
	if _, ok := e.FetchONU(context.Background(), 1, 1); !ok || listCalls.Load() != 2 {
		t.Fatalf("expected cache hit, calls=%d", listCalls.Load())
	}

	// InvalidatePon forces a fresh HTTP fetch (calls becomes 3).
	e.InvalidatePon(1)
	if _, ok := e.FetchONU(context.Background(), 1, 1); !ok || listCalls.Load() != 3 {
		t.Fatalf("expected cache miss after InvalidatePon, calls=%d", listCalls.Load())
	}

	// Nil receiver must be safe.
	var nilEnricher *httpEnricher
	nilEnricher.InvalidatePon(1)
}

func TestHTTPEnricher_FailureCooldown(t *testing.T) {
	var listCalls atomic.Int32
	var shouldFail atomic.Bool
	shouldFail.Store(true)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/userlogin":
			w.Header().Set("X-Token", "tok-cd")
			_, _ = w.Write([]byte(`{"code":1,"message":"success"}`))
		case "/onu_allow_list":
			listCalls.Add(1)
			if shouldFail.Load() {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte(`{"code":1,"data":[{"port_id":1,"onu_id":1,"onu_desc":"Recovered","onu_type":"4ge","dev_type":"SFU"}]}`))
		}
	}))
	defer srv.Close()

	e := newHTTPEnricher(config.OLTRuntimeConfig{
		HTTPURL:        srv.URL,
		HTTPUser:       "admin",
		HTTPPass:       "pass123",
		HTTPTimeoutSec: 5,
	})

	// First call fails (2 attempts due to 300ms retry) and enters 30s cooldown.
	if _, ok := e.FetchONU(context.Background(), 1, 1); ok {
		t.Fatal("expected initial failure")
	}
	callsAfterFail := listCalls.Load()
	if callsAfterFail != 2 {
		t.Fatalf("expected 2 list calls (1 + 1 retry), got %d", callsAfterFail)
	}

	// Second call within cooldown must NOT hit HTTP server.
	if _, ok := e.FetchONU(context.Background(), 1, 1); ok {
		t.Fatal("expected cooldown to skip HTTP call")
	}
	if listCalls.Load() != callsAfterFail {
		t.Fatalf("cooldown bypassed: calls=%d, want %d", listCalls.Load(), callsAfterFail)
	}

	// InvalidatePon clears cooldown so recovery succeeds immediately.
	shouldFail.Store(false)
	e.InvalidatePon(1)
	row, ok := e.FetchONU(context.Background(), 1, 1)
	if !ok || row == nil || row.OnuDesc != "Recovered" {
		t.Fatalf("expected recovery after InvalidatePon, ok=%v row=%+v", ok, row)
	}
}

func TestHTTPEnricher_DecodersParsersAndEdgeCases(t *testing.T) {
	// newHTTPEnricherWithMode nil when missing URL/creds + insecure TLS
	if got := newHTTPEnricher(config.OLTRuntimeConfig{}); got != nil {
		t.Fatal("expected nil enricher when URL/creds missing")
	}
	if got := newHTTPEnricher(config.OLTRuntimeConfig{
		HTTPURL:      "https://192.0.2.10",
		HTTPUser:     "admin",
		HTTPPass:     "pass",
		HTTPInsecure: true,
	}); got == nil {
		t.Fatal("expected non-nil enricher with insecure TLS")
	}

	// Nil receiver safety
	var nilE *httpEnricher
	if _, ok := nilE.FetchONU(context.Background(), 1, 1); ok {
		t.Error("nil FetchONU should return false")
	}
	if got, ok := nilE.FetchPon(context.Background(), 1); ok || got != nil {
		t.Error("nil FetchPon should return nil, false")
	}
	nilE.InvalidatePon(1)

	// decodeHTTPRows: empty, bare array, bad array, bad object, auth error code, rows key, empty object
	if _, err := decodeHTTPRows([]byte("   ")); err == nil {
		t.Error("expected error on empty body")
	}
	if rows, err := decodeHTTPRows([]byte(`[{"port_id":1,"onu_id":2}]`)); err != nil || len(rows) != 1 {
		t.Fatalf("bare array decode = %+v, err = %v", rows, err)
	}
	if _, err := decodeHTTPRows([]byte(`[bad`)); err == nil {
		t.Error("expected error on invalid array JSON")
	}
	if _, err := decodeHTTPRows([]byte(`{bad`)); err == nil {
		t.Error("expected error on invalid object JSON")
	}
	if _, err := decodeHTTPRows([]byte(`{"code":0,"message":"unauth"}`)); err == nil {
		t.Error("expected unauthorized error on code != 1")
	}
	if rows, err := decodeHTTPRows([]byte(`{"code":1,"rows":[{"port_id":1,"onu_id":3}]}`)); err != nil || len(rows) != 1 {
		t.Fatalf("rows envelope decode = %+v, err = %v", rows, err)
	}
	if rows, err := decodeHTTPRows([]byte(`{"code":1}`)); err != nil || len(rows) != 0 {
		t.Fatalf("empty envelope decode = %+v, err = %v", rows, err)
	}

	// decodeGPONHTTPRows edge cases
	if _, err := decodeGPONHTTPRows([]byte(""), 1); err == nil {
		t.Error("expected error on empty GPON body")
	}
	if _, err := decodeGPONHTTPRows([]byte("{bad"), 1); err == nil {
		t.Error("expected error on bad GPON JSON")
	}
	if _, err := decodeGPONHTTPRows([]byte(`{"code":0}`), 1); err == nil {
		t.Error("expected error on GPON code != 1")
	}
	if rows, err := decodeGPONHTTPRows([]byte(`{"code":1,"data":[{"port_id":1,"ont_id":2,"ont_description":"Test"}]}`), 1); err != nil || len(rows) != 1 {
		t.Fatalf("GPON decode = %+v, err = %v", rows, err)
	}

	// parseHSGQTimestamp edge cases
	if _, _, ok := parseHSGQTimestamp("", nil); ok {
		t.Error("empty timestamp should fail")
	}
	if _, _, ok := parseHSGQTimestamp("not register", nil); ok {
		t.Error("placeholder timestamp should fail")
	}
	if _, _, ok := parseHSGQTimestamp("invalid-date", nil); ok {
		t.Error("invalid timestamp should fail")
	}
	if formatted, _, ok := parseHSGQTimestamp("2026/05/01 12:00:00", nil); !ok || formatted != "2026-05-01 12:00:00" {
		t.Fatalf("slash timestamp with nil loc = %q, ok=%v", formatted, ok)
	}

	// normalizeHSGQOfflineReason all branches
	reasonCases := map[string]string{
		"":               "Unknown",
		"--":             "Unknown",
		"Dying Gasp":     "PowerOff",
		"Laser out":      "LOS",
		"Auth Failed":    "AuthFail",
		"Manual Reboot":  "Reboot",
		"Admin Shutdown": "Shutdown",
		"OtherReason":    "OtherReason",
	}
	for in, want := range reasonCases {
		if got := normalizeHSGQOfflineReason(in); got != want {
			t.Errorf("normalizeHSGQOfflineReason(%q) = %q, want %q", in, got, want)
		}
	}

	// Login failure HTTP status + bad JSON
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer failSrv.Close()
	eFail := newHTTPEnricher(config.OLTRuntimeConfig{
		HTTPURL:        failSrv.URL,
		HTTPUser:       "admin",
		HTTPPass:       "bad",
		HTTPTimeoutSec: 2,
	})
	if rows, ok := eFail.FetchPon(context.Background(), 1); ok || rows != nil {
		t.Fatalf("expected nil rows on login 403, got %+v", rows)
	}
}

func TestHTTPEnricher_LoginAndGPONArrayEdgeCases(t *testing.T) {
	// GPON bare array + port filtering (ponID != 1 skipped)
	rows, err := decodeGPONHTTPRows([]byte(`[{"port_id":1,"ont_id":2,"ont_description":"P1"},{"port_id":2,"ont_id":3,"ont_description":"P2"}]`), 1)
	if err != nil || len(rows) != 1 || rows[0].OnuDesc != "P1" {
		t.Fatalf("GPON bare array filter = %+v, err = %v", rows, err)
	}
	if _, err := decodeGPONHTTPRows([]byte(`[bad`), 1); err == nil {
		t.Error("expected error on bad GPON array JSON")
	}

	// Login returning bad JSON, non-1 code, and missing token
	cases := []struct {
		name string
		body string
		hdr  string
	}{
		{"bad-json", "{not-json", "tok"},
		{"non-1-code", `{"code":0,"message":"denied"}`, "tok"},
		{"empty-token", `{"code":1,"message":"ok"}`, ""},
	}
	for _, tc := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/userlogin" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if tc.hdr != "" {
				w.Header().Set("X-Token", tc.hdr)
			}
			_, _ = w.Write([]byte(tc.body))
		}))
		e := newHTTPEnricher(config.OLTRuntimeConfig{
			HTTPURL:        srv.URL,
			HTTPUser:       "admin",
			HTTPPass:       "pass",
			HTTPTimeoutSec: 2,
		})
		if r, ok := e.FetchPon(context.Background(), 1); ok || r != nil {
			t.Errorf("%s: expected nil/false, got %+v, %v", tc.name, r, ok)
		}
		srv.Close()
	}

	// Negative duration clamp in computeDurations
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	future := now.Add(2 * time.Hour)
	up, down := computeDurations("Online", true, future, true, future.Add(time.Hour), now)
	if up != "0 days 0 hours 0 minutes 0 seconds" || down != "N/A" {
		t.Fatalf("negative durations not clamped: up=%q down=%q", up, down)
	}
}

func TestHTTPEnricher_ReloginFailAndCustomKey(t *testing.T) {
	// Custom HTTPKey branch
	custom := newHTTPEnricher(config.OLTRuntimeConfig{
		HTTPURL:  "http://192.0.2.10",
		HTTPUser: "admin",
		HTTPPass: "pass",
		HTTPKey:  "deadbeef",
	})
	if custom == nil || custom.firmwareKey != "deadbeef" {
		t.Fatalf("expected custom HTTPKey, got %+v", custom)
	}

	// Initial login succeeds, list returns 401 (errUnauthorized), re-login returns 500
	var logins atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/userlogin":
			if logins.Add(1) == 1 {
				w.Header().Set("X-Token", "tok-1")
				_, _ = w.Write([]byte(`{"code":1,"message":"ok"}`))
				return
			}
			w.WriteHeader(http.StatusInternalServerError)
		case "/onu_allow_list":
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer srv.Close()

	e := newHTTPEnricher(config.OLTRuntimeConfig{
		HTTPURL:        srv.URL,
		HTTPUser:       "admin",
		HTTPPass:       "pass",
		HTTPTimeoutSec: 2,
	})
	if rows, ok := e.FetchPon(context.Background(), 1); ok || rows != nil {
		t.Fatalf("expected nil/false when re-login fails, got %+v, %v", rows, ok)
	}

	// GPON decoder skips mismatched port and ont_id <= 0
	rows, err := decodeGPONHTTPRows([]byte(`{"code":1,"data":[{"port_id":2,"ont_id":0},{"port_id":1,"ont_id":2},{"port_id":2,"ont_id":3,"ont_description":"Keep"}]}`), 2)
	if err != nil || len(rows) != 1 || rows[0].OnuDesc != "Keep" {
		t.Fatalf("GPON decode ponID=2 = %+v, err = %v", rows, err)
	}
}

func newSlowListEnricher(t *testing.T, release <-chan struct{}, started chan<- struct{}) (*httpEnricher, *atomic.Int32) {
	t.Helper()
	var listCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/userlogin":
			w.Header().Set("X-Token", "tok")
			_, _ = w.Write([]byte(`{"code":1}`))
		case "/onu_allow_list":
			listCalls.Add(1)
			select {
			case started <- struct{}{}:
			default:
			}
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			_, _ = w.Write([]byte(`{"code":1,"data":[{"port_id":1,"onu_id":1}]}`))
		}
	}))
	t.Cleanup(srv.Close)
	e := newHTTPEnricher(config.OLTRuntimeConfig{HTTPURL: srv.URL, HTTPUser: "admin", HTTPPass: "pw"})
	if e == nil {
		t.Fatal("enricher is nil")
	}
	return e, &listCalls
}

func TestHTTPEnricher_LockNotHeldDuringIO(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	e, listCalls := newSlowListEnricher(t, release, started)

	done := make(chan struct{})
	go func() {
		defer close(done)
		e.FetchPon(context.Background(), 1)
	}()
	<-started

	locked := make(chan struct{})
	go func() {
		e.mu.Lock()
		e.mu.Unlock() //nolint:staticcheck // probing that the lock is free
		close(locked)
	}()
	select {
	case <-locked:
	case <-time.After(2 * time.Second):
		t.Fatal("e.mu held while the HTTP fetch is in flight")
	}

	// A second caller for the same PON joins the in-flight fetch.
	second := make(chan bool, 1)
	go func() {
		_, ok := e.FetchPon(context.Background(), 1)
		second <- ok
	}()
	close(release)
	<-done
	if ok := <-second; !ok {
		t.Fatal("second caller expected ok")
	}
	if got := listCalls.Load(); got != 1 {
		t.Fatalf("expected 1 list call (singleflight/cache), got %d", got)
	}
}

func TestHTTPEnricher_DeadlineSetsCooldownCancelDoesNot(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	started := make(chan struct{}, 4)
	e, listCalls := newSlowListEnricher(t, release, started)

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-started
		cancel()
	}()
	if _, ok := e.FetchPon(ctx, 1); ok {
		t.Fatal("expected canceled fetch to fail")
	}
	e.mu.Lock()
	_, cooling := e.ponFailUntil[1]
	e.mu.Unlock()
	if cooling {
		t.Fatal("cancel must not set the failure cooldown")
	}

	dctx, dcancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer dcancel()
	if _, ok := e.FetchPon(dctx, 1); ok {
		t.Fatal("expected deadline fetch to fail")
	}
	e.mu.Lock()
	_, cooling = e.ponFailUntil[1]
	e.mu.Unlock()
	if !cooling {
		t.Fatal("deadline must set the failure cooldown")
	}

	before := listCalls.Load()
	if _, ok := e.FetchPon(context.Background(), 1); ok {
		t.Fatal("expected cooldown to short-circuit")
	}
	if listCalls.Load() != before {
		t.Fatal("cooldown should prevent a new upstream call")
	}
}

func TestHTTPEnricher_RedirectEmptyTokenAndOversizedBody(t *testing.T) {
	cases := []struct {
		name    string
		login   func(w http.ResponseWriter)
		list    func(w http.ResponseWriter)
		wantErr error
	}{
		{"login redirect", func(w http.ResponseWriter) { w.WriteHeader(http.StatusFound) }, nil, errUnauthorized},
		{"empty token", func(w http.ResponseWriter) { _, _ = w.Write([]byte(`{"code":1}`)) }, nil, errUnauthorized},
		{"list redirect", func(w http.ResponseWriter) {
			w.Header().Set("X-Token", "t")
			_, _ = w.Write([]byte(`{"code":1}`))
		}, func(w http.ResponseWriter) { w.WriteHeader(http.StatusFound) }, errUnauthorized},
		{"oversized body", func(w http.ResponseWriter) {
			w.Header().Set("X-Token", "t")
			_, _ = w.Write([]byte(`{"code":1}`))
		}, func(w http.ResponseWriter) { _, _ = w.Write(bytes.Repeat([]byte(" "), maxHTTPResponseBytes+10)) }, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/userlogin" {
					tc.login(w)
					return
				}
				if tc.list != nil {
					tc.list(w)
				}
			}))
			defer srv.Close()
			e := newHTTPEnricher(config.OLTRuntimeConfig{HTTPURL: srv.URL, HTTPUser: "a", HTTPPass: "b", HTTPTimeoutSec: 5})
			ctx := context.Background()
			if tc.list == nil {
				if _, err := e.login(ctx); !errors.Is(err, tc.wantErr) {
					t.Fatalf("login err = %v, want %v", err, tc.wantErr)
				}
				return
			}
			_, err := e.fetchPonRows(ctx, 1, "t")
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr == nil && (err == nil || !strings.Contains(err.Error(), "exceeds")) {
				t.Fatalf("expected size error, got %v", err)
			}
		})
	}
}

type waiterContext struct {
	context.Context
	joined chan struct{}
}

func (w waiterContext) Done() <-chan struct{} {
	select {
	case w.joined <- struct{}{}:
	default:
	}
	return w.Context.Done()
}

func TestHTTPEnricher_FirstCallerCancelDoesNotFailWaiters(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 4)
	e, calls := newSlowListEnricher(t, release, started)

	ctx, cancel := context.WithCancel(context.Background())
	first := make(chan bool, 1)
	go func() {
		_, ok := e.FetchPon(ctx, 1)
		first <- ok
	}()
	<-started

	joined := make(chan struct{}, 1)
	second := make(chan bool, 1)
	go func() {
		_, ok := e.FetchPon(waiterContext{context.Background(), joined}, 1)
		second <- ok
	}()
	// FetchPon selects on Done only after DoChan registered this waiter.
	select {
	case <-joined:
	case <-time.After(2 * time.Second):
		close(release)
		cancel()
		t.Fatal("waiter did not join")
	}
	cancel()
	if ok := <-first; ok {
		t.Fatal("canceled caller must return not-ok")
	}
	close(release)
	if ok := <-second; !ok || calls.Load() != 1 {
		t.Fatal("waiter must still get rows after the first caller canceled")
	}
}

func TestReadCappedBody(t *testing.T) {
	tests := []struct {
		name    string
		r       func() io.Reader
		wantErr bool
	}{
		{"within cap", func() io.Reader { return strings.NewReader("ok") }, false},
		{"over cap", func() io.Reader { return strings.NewReader(strings.Repeat("x", maxHTTPResponseBytes+1)) }, true},
		{"read error", func() io.Reader { return iotest.ErrReader(errors.New("boom")) }, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := readCappedBody(tt.r())
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestHTTPEnricher_LoginErrorPaths(t *testing.T) {
	okLogin := func(w http.ResponseWriter) {
		w.Header().Set("X-Token", "t")
		_, _ = w.Write([]byte(`{"code":1}`))
	}
	cases := []struct {
		name    string
		handler func(w http.ResponseWriter, r *http.Request)
		wantErr string
		isAuth  bool
	}{
		{"redirect with location", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/#/login", http.StatusFound)
		}, "", true},
		{"server error", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }, "login status 500", false},
		{"bad json", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`not json`)) }, "login rejected", false},
		{"code not one", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"code":0}`)) }, "login rejected", false},
		{"ok", func(w http.ResponseWriter, _ *http.Request) { okLogin(w) }, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(tc.handler))
			defer srv.Close()
			e := newHTTPEnricher(config.OLTRuntimeConfig{HTTPURL: srv.URL, HTTPUser: "a", HTTPPass: "b", HTTPTimeoutSec: 5})
			tok, err := e.login(context.Background())
			switch {
			case tc.isAuth:
				if !errors.Is(err, errUnauthorized) {
					t.Fatalf("err = %v, want errUnauthorized", err)
				}
			case tc.wantErr != "":
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
			default:
				if err != nil || tok != "t" {
					t.Fatalf("tok=%q err=%v", tok, err)
				}
			}
		})
	}

	t.Run("invalid base URL", func(t *testing.T) {
		e := newHTTPEnricher(config.OLTRuntimeConfig{HTTPURL: "http://example.invalid", HTTPUser: "a", HTTPPass: "b"})
		e.baseURL = "http://bad host\x7f"
		if _, err := e.login(context.Background()); err == nil {
			t.Fatal("expected request build error")
		}
		if _, err := e.fetchPonRows(context.Background(), 1, "t"); err == nil {
			t.Fatal("expected request build error from fetchPonRows")
		}
	})

	t.Run("connection refused", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		url := srv.URL
		srv.Close()
		e := newHTTPEnricher(config.OLTRuntimeConfig{HTTPURL: url, HTTPUser: "a", HTTPPass: "b", HTTPTimeoutSec: 2})
		if _, err := e.login(context.Background()); err == nil {
			t.Fatal("expected login transport error")
		}
		if _, err := e.fetchPonRows(context.Background(), 1, "t"); err == nil {
			t.Fatal("expected fetch transport error")
		}
	})
}

func TestHTTPEnricher_FetchRetryWaitHonoursContext(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	e := newHTTPEnricher(config.OLTRuntimeConfig{HTTPURL: srv.URL, HTTPUser: "a", HTTPPass: "b", HTTPTimeoutSec: 5})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := e.fetchPonRowsWithRetry(ctx, 1, "t"); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestHTTPEnricher_FetchFollowsNoRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/login", http.StatusFound)
	}))
	defer srv.Close()
	e := newHTTPEnricher(config.OLTRuntimeConfig{HTTPURL: srv.URL, HTTPUser: "a", HTTPPass: "b", HTTPTimeoutSec: 5})
	if _, err := e.fetchPonRows(context.Background(), 1, "t"); !errors.Is(err, errUnauthorized) {
		t.Fatalf("err = %v, want errUnauthorized", err)
	}
}

func TestDecodeGPONHTTPRows_RowsEnvelope(t *testing.T) {
	body := []byte(`{"code":1,"rows":[{"port_id":2,"ont_id":3,"ont_description":"x"},{"port_id":9,"ont_id":1}]}`)
	rows, err := decodeGPONHTTPRows(body, 2)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(rows) != 1 || rows[0].OnuID != 3 || rows[0].OnuDesc != "x" {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestInvalidateDuringFetch(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	e, calls := newSlowListEnricher(t, release, started)
	done := make(chan struct{})
	go func() { defer close(done); e.FetchPon(context.Background(), 1) }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("no request")
	}
	e.InvalidatePon(1)
	close(release)
	<-done
	if _, ok := e.FetchPon(context.Background(), 1); !ok || calls.Load() != 2 {
		t.Fatalf("expected new fetch, calls=%d", calls.Load())
	}
}
