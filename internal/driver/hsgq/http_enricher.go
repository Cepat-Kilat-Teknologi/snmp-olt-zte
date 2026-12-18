package hsgq

import (
	"bytes"
	"context"
	"crypto/md5" // #nosec G501 -- required by HSGQ OLT web login protocol
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/config"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/repository"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/utils"
)

const (
	defaultHTTPTimeout   = 8 * time.Second
	defaultTokenTTL      = 10 * time.Minute
	defaultPonCacheTTL   = 15 * time.Second
	defaultFailCooldown  = 30 * time.Second
	maxHTTPResponseBytes = 4 << 20 // 4 MiB safety cap for OLT JSON payloads
	zteDateTimeLayout    = "2006-01-02 15:04:05"
	hsgqSlashTimeLayout  = "2006/01/02 15:04:05"
)

type httpOnuRow struct {
	PortID         int    `json:"port_id"`
	OnuID          int    `json:"onu_id"`
	OnuDesc        string `json:"onu_desc"`
	OnuType        string `json:"onu_type"`
	DevType        string `json:"dev_type"`
	RegisterTime   string `json:"register_time"`
	LastDownTime   string `json:"last_down_time"`
	LastDownReason string `json:"last_down_reason"`
}

type gponHTTPOnuRow struct {
	PortID         int    `json:"port_id"`
	OntID          int    `json:"ont_id"`
	Identifier     string `json:"identifier"`
	OntDescription string `json:"ont_description"`
	LastUTime      string `json:"last_u_time"`
	LastDTime      string `json:"last_d_time"`
	LastDCause     string `json:"last_d_cause"`
}

type ponCacheEntry struct {
	revision  string
	rows      map[int]httpOnuRow
	fetchedAt time.Time
}

type httpEnricher struct {
	generation  map[int]uint64
	baseURL     string
	username    string
	password    string
	firmwareKey string
	isGPON      bool
	client      *http.Client

	loginGroup   singleflight.Group
	sf           singleflight.Group
	mu           sync.Mutex // guards the fields below; never held across I/O
	token        string
	tokenExp     time.Time
	ponCache     map[int]ponCacheEntry
	ponFailUntil map[int]time.Time
}

func newHTTPEnricher(olt config.OLTRuntimeConfig) *httpEnricher {
	return newHTTPEnricherWithMode(olt, false)
}

func newHTTPEnricherWithMode(olt config.OLTRuntimeConfig, isGPON bool) *httpEnricher {
	base := strings.TrimRight(strings.TrimSpace(olt.HTTPURL), "/")
	user := strings.TrimSpace(olt.HTTPUser)
	if base == "" || user == "" || olt.HTTPPass == "" {
		return nil
	}

	fwKey := strings.TrimSpace(olt.HTTPKey)
	if fwKey == "" {
		// #nosec G401 -- HSGQ OLT firmware expects md5(username:password)
		sum := md5.Sum([]byte(user + ":" + olt.HTTPPass))
		fwKey = hex.EncodeToString(sum[:])
	}

	timeout := defaultHTTPTimeout
	if olt.HTTPTimeoutSec > 0 {
		timeout = time.Duration(olt.HTTPTimeoutSec) * time.Second
	}

	jar, _ := cookiejar.New(nil)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if olt.HTTPInsecure {
		transport.TLSClientConfig = &tls.Config{
			InsecureSkipVerify: true, // #nosec G402 -- explicit opt-in via http_insecure for self-signed OLT UIs
		}
	}

	client := &http.Client{
		Timeout:   timeout,
		Jar:       jar,
		Transport: transport,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	return &httpEnricher{
		baseURL:      base,
		username:     user,
		password:     olt.HTTPPass,
		firmwareKey:  fwKey,
		isGPON:       isGPON,
		client:       client,
		ponCache:     make(map[int]ponCacheEntry),
		ponFailUntil: make(map[int]time.Time),
	}
}

var errUnauthorized = errors.New("hsgq http: unauthorized")

func (e *httpEnricher) InvalidatePon(ponID int) {
	if e == nil {
		return
	}
	e.mu.Lock()
	if e.generation == nil {
		e.generation = make(map[int]uint64)
	}
	e.generation[ponID]++
	delete(e.ponCache, ponID)
	delete(e.ponFailUntil, ponID)
	e.mu.Unlock()
}

func (e *httpEnricher) FetchONU(ctx context.Context, ponID, onuID int) (*httpOnuRow, bool) {
	if e == nil || ponID < 1 || onuID < 1 {
		return nil, false
	}
	byID, ok := e.FetchPon(ctx, ponID)
	if !ok {
		return nil, false
	}
	if row, found := byID[onuID]; found {
		copyRow := row
		return &copyRow, true
	}
	return nil, false
}

func (e *httpEnricher) FetchPon(ctx context.Context, ponID int) (map[int]httpOnuRow, bool) {
	if e == nil || ponID < 1 {
		return nil, false
	}

	e.mu.Lock()
	revision := repository.PonRevision(ctx)
	if entry, ok := e.ponCache[ponID]; ok && entry.revision == revision && time.Since(entry.fetchedAt) < defaultPonCacheTTL {
		rows := clonePonRows(entry.rows)
		e.mu.Unlock()
		return rows, true
	}
	if until, ok := e.ponFailUntil[ponID]; ok && time.Now().Before(until) {
		e.mu.Unlock()
		return nil, false
	}
	generation := e.generation[ponID]
	e.mu.Unlock()

	// One in-flight fetch per PON; e.mu is never held across network I/O.
	// The shared fetch must outlive the first caller: if that caller cancels,
	// every coalesced waiter would otherwise get context.Canceled. Each caller
	// still returns as soon as its own ctx ends.
	ch := e.sf.DoChan(fmt.Sprintf("%d:%d:%s", ponID, generation, revision), func() (any, error) {
		fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*e.client.Timeout)
		defer cancel()
		return e.refreshPon(fctx, ponID, generation)
	})
	var v any
	select {
	case res := <-ch:
		if res.Err != nil {
			return nil, false
		}
		v = res.Val
	case <-ctx.Done():
		// A deadline means the OLT is slow, so back off; a cancel says
		// nothing about the device.
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			e.mu.Lock()
			if generation == e.generation[ponID] {
				e.ponFailUntil[ponID] = time.Now().Add(defaultFailCooldown)
			}
			e.mu.Unlock()
		}
		return nil, false
	}
	return clonePonRows(v.(map[int]httpOnuRow)), true
}

func (e *httpEnricher) refreshPon(ctx context.Context, ponID int, generation uint64) (map[int]httpOnuRow, error) {
	rows, err := e.fetchWithLogin(ctx, ponID)
	if err != nil {
		// A deadline means the OLT is slow, so back off; a cancel is the
		// caller giving up and says nothing about the device.
		if !errors.Is(err, context.Canceled) {
			e.mu.Lock()
			if generation == e.generation[ponID] {
				e.ponFailUntil[ponID] = time.Now().Add(defaultFailCooldown)
			}
			e.mu.Unlock()
		}
		return nil, err
	}

	byID := make(map[int]httpOnuRow, len(rows))
	for _, r := range rows {
		if r.OnuID <= 0 || (r.PortID != 0 && r.PortID != ponID) {
			continue
		}
		// Port-scoped firmware can omit port_id. Prefer an explicit match.
		if r.PortID == 0 && byID[r.OnuID].PortID == ponID {
			continue
		}
		byID[r.OnuID] = r
	}
	e.mu.Lock()
	if generation != e.generation[ponID] {
		e.mu.Unlock()
		return byID, nil
	}
	delete(e.ponFailUntil, ponID)
	e.ponCache[ponID] = ponCacheEntry{revision: repository.PonRevision(ctx), rows: byID, fetchedAt: time.Now()}
	e.mu.Unlock()
	return byID, nil
}

func (e *httpEnricher) fetchWithLogin(ctx context.Context, ponID int) ([]httpOnuRow, error) {
	token, err := e.ensureToken(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := e.fetchPonRowsWithRetry(ctx, ponID, token)
	if errors.Is(err, errUnauthorized) {
		e.mu.Lock()
		if e.token == token {
			e.token = ""
			e.tokenExp = time.Time{}
		}
		e.mu.Unlock()
		token, err = e.ensureToken(ctx)
		if err != nil {
			return nil, err
		}
		rows, err = e.fetchPonRowsWithRetry(ctx, ponID, token)
	}
	return rows, err
}

func clonePonRows(src map[int]httpOnuRow) map[int]httpOnuRow {
	out := make(map[int]httpOnuRow, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func (e *httpEnricher) ensureToken(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	ch := e.loginGroup.DoChan("login", func() (any, error) {
		loginCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), e.client.Timeout)
		defer cancel()
		return e.cachedLogin(loginCtx)
	})
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			return "", res.Err
		}
		return res.Val.(string), nil
	}
}

func (e *httpEnricher) cachedLogin(ctx context.Context) (string, error) {
	e.mu.Lock()
	if time.Now().Before(e.tokenExp) {
		tok := e.token
		e.mu.Unlock()
		return tok, nil
	}
	e.mu.Unlock()
	return e.login(ctx)
}

func (e *httpEnricher) login(ctx context.Context) (string, error) {
	payload := struct {
		Method string `json:"method"`
		Param  struct {
			Name     string `json:"name"`
			Key      string `json:"key"`
			Value    string `json:"value"`
			CaptchaV string `json:"captcha_v"`
			CaptchaF string `json:"captcha_f"`
		} `json:"param"`
	}{
		Method: "set",
	}
	payload.Param.Name = e.username
	payload.Param.Key = e.firmwareKey
	payload.Param.Value = base64.StdEncoding.EncodeToString([]byte(e.password))

	rawBody, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.baseURL+"/userlogin?form=login", bytes.NewReader(rawBody))
	if err != nil {
		return "", err
	}
	req.Close = true
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Content-Type", "application/json;charset=UTF-8")
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	req.Header.Set("Origin", e.baseURL)
	req.Header.Set("Referer", e.baseURL+"/#/login")

	resp, err := e.client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return "", errUnauthorized
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("hsgq login status %d", resp.StatusCode)
	}

	body, err := readCappedBody(resp.Body)
	if err != nil {
		return "", err
	}
	var loginResp struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(body, &loginResp); err != nil || loginResp.Code != 1 {
		return "", fmt.Errorf("hsgq login rejected (code=%d)", loginResp.Code)
	}

	token := strings.TrimSpace(resp.Header.Get("X-Token"))
	if token == "" {
		return "", errUnauthorized
	}
	e.mu.Lock()
	e.token = token
	e.tokenExp = time.Now().Add(defaultTokenTTL)
	e.mu.Unlock()
	return token, nil
}

func (e *httpEnricher) fetchPonRowsWithRetry(ctx context.Context, ponID int, token string) ([]httpOnuRow, error) {
	rows, err := e.fetchPonRows(ctx, ponID, token)
	if err == nil || errors.Is(err, errUnauthorized) {
		return rows, err
	}
	// Embedded HSGQ web servers can drop or delay a connection immediately
	// following login; pause briefly and retry once.
	select {
	case <-time.After(300 * time.Millisecond):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return e.fetchPonRows(ctx, ponID, token)
}

func (e *httpEnricher) fetchPonRows(ctx context.Context, ponID int, token string) ([]httpOnuRow, error) {
	target := e.baseURL + "/onu_allow_list?port_id=" + strconv.Itoa(ponID)
	if e.isGPON {
		target = e.baseURL + "/ontinfo_table"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Close = true
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	req.Header.Set("Origin", e.baseURL)
	req.Header.Set("Referer", e.baseURL+"/")
	if token != "" {
		req.Header.Set("X-Token", token)
	}

	resp, err := e.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	// Redirects are not followed; a redirect to the login page means the session expired.
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden ||
		(resp.StatusCode >= 300 && resp.StatusCode < 400) {
		return nil, errUnauthorized
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("hsgq onu list status %d", resp.StatusCode)
	}

	body, err := readCappedBody(resp.Body)
	if err != nil {
		return nil, err
	}
	if e.isGPON {
		return decodeGPONHTTPRows(body, ponID)
	}
	return decodeHTTPRows(body)
}

// readCappedBody fails instead of silently truncating a payload over the cap.
func readCappedBody(r io.Reader) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r, maxHTTPResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxHTTPResponseBytes {
		return nil, fmt.Errorf("hsgq http: response exceeds %d bytes", maxHTTPResponseBytes)
	}
	return body, nil
}

func decodeGPONHTTPRows(body []byte, targetPonID int) ([]httpOnuRow, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("empty response")
	}
	var rawRows []gponHTTPOnuRow
	if trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &rawRows); err != nil {
			return nil, err
		}
	} else {
		var envelope struct {
			Code *int             `json:"code"`
			Data []gponHTTPOnuRow `json:"data"`
			Rows []gponHTTPOnuRow `json:"rows"`
		}
		if err := json.Unmarshal(trimmed, &envelope); err != nil {
			return nil, err
		}
		if envelope.Code != nil && *envelope.Code != 1 && len(envelope.Data) == 0 && len(envelope.Rows) == 0 {
			return nil, errUnauthorized
		}
		if envelope.Data != nil {
			rawRows = envelope.Data
		} else if envelope.Rows != nil {
			rawRows = envelope.Rows
		}
	}

	out := make([]httpOnuRow, 0, len(rawRows))
	for _, r := range rawRows {
		if r.PortID != targetPonID || r.OntID < 1 {
			continue
		}
		out = append(out, httpOnuRow{
			PortID:         r.PortID,
			OnuID:          r.OntID,
			OnuDesc:        r.OntDescription,
			OnuType:        r.Identifier,
			RegisterTime:   r.LastUTime,
			LastDownTime:   r.LastDTime,
			LastDownReason: r.LastDCause,
		})
	}
	return out, nil
}

func decodeHTTPRows(body []byte) ([]httpOnuRow, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("empty response")
	}
	if trimmed[0] == '[' {
		var rows []httpOnuRow
		if err := json.Unmarshal(trimmed, &rows); err != nil {
			return nil, err
		}
		return rows, nil
	}

	var envelope struct {
		Code *int         `json:"code"`
		Data []httpOnuRow `json:"data"`
		Rows []httpOnuRow `json:"rows"`
	}
	if err := json.Unmarshal(trimmed, &envelope); err != nil {
		return nil, err
	}
	if envelope.Code != nil && *envelope.Code != 1 && len(envelope.Data) == 0 && len(envelope.Rows) == 0 {
		return nil, errUnauthorized
	}
	if envelope.Data != nil {
		return envelope.Data, nil
	}
	if envelope.Rows != nil {
		return envelope.Rows, nil
	}
	return []httpOnuRow{}, nil
}

func parseHSGQTimestamp(raw string, loc *time.Location) (string, time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", time.Time{}, false
	}
	lower := strings.ToLower(s)
	if strings.Contains(lower, "not ") || lower == "--" || lower == "n/a" ||
		strings.HasPrefix(s, "0000") {
		return "", time.Time{}, false
	}
	if loc == nil {
		loc = time.UTC
	}
	for _, layout := range []string{hsgqSlashTimeLayout, zteDateTimeLayout} {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return t.Format(zteDateTimeLayout), t, true
		}
	}
	return "", time.Time{}, false
}

func normalizeHSGQOfflineReason(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || s == "--" {
		return "Unknown"
	}
	lower := strings.ToLower(s)
	switch {
	case strings.Contains(lower, "dying"), strings.Contains(lower, "power"):
		return "PowerOff"
	case strings.Contains(lower, "los"), strings.Contains(lower, "wire"), strings.Contains(lower, "laser"):
		return "LOS"
	case strings.Contains(lower, "auth"):
		return "AuthFail"
	case strings.Contains(lower, "reboot"):
		return "Reboot"
	case strings.Contains(lower, "shutdown"):
		return "Shutdown"
	default:
		return s
	}
}

func computeDurations(status string, hasOnline bool, onlineT time.Time, hasOffline bool, offlineT time.Time, now time.Time) (uptime, lastDownDur string) {
	uptime = "N/A"
	if status != "Online" {
		uptime = "0 days 0 hours 0 minutes 0 seconds"
	}
	lastDownDur = "N/A"

	if status == "Online" && hasOnline {
		dur := now.Sub(onlineT)
		if dur < 0 {
			dur = 0
		}
		uptime = utils.ConvertDurationToString(dur)
	}

	if hasOnline && hasOffline && !onlineT.Before(offlineT) {
		lastDownDur = utils.ConvertDurationToString(onlineT.Sub(offlineT))
	} else if status != "Online" && hasOffline && !now.Before(offlineT) {
		lastDownDur = utils.ConvertDurationToString(now.Sub(offlineT))
	}

	return uptime, lastDownDur
}
