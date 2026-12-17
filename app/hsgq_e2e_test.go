package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/config"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver/cdata"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver/hioso"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver/hsgq"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver/nscrtv"
	ztedrv "github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver/zte"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/handler"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/repository"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/trap"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/usecase"
	"github.com/alicebob/miniredis/v2"
	"github.com/gosnmp/gosnmp"
	"github.com/redis/go-redis/v9"
)

type e2eHSGQSNMP struct{}

func (e *e2eHSGQSNMP) Get(_ context.Context, oids []string) (*gosnmp.SnmpPacket, error) {
	idx1 := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 1))
	idx2 := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 2))
	vars := make([]gosnmp.SnmpPDU, 0, len(oids))
	for _, oid := range oids {
		switch oid {
		case driver.OIDSysDescr:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("HSGQ-XE08ID")})
		case hsgq.OIDOnuName + "." + idx1:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("Pelanggan-01")})
		case hsgq.OIDOnuVendor + "." + idx1:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("HWTC")})
		case hsgq.OIDOnuModel + "." + idx1:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("H113cce4")})
		case hsgq.OIDOnuIPAddress + "." + idx1:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: "10.10.1.50"})
		case hsgq.OIDOnuMAC + "." + idx1:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: "aabbccddee01"})
		case hsgq.OIDOnuStatus + "." + idx1:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 1})
		case hsgq.OIDOnuDistance + "." + idx1:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 420})
		case hsgq.OIDOnuRxPower + "." + idx1 + ".0.0":
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: -1942})
		case hsgq.OIDOnuTxPower + "." + idx1 + ".0.0":
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 215})
		case hsgq.OIDOnuName + "." + idx2:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("Pelanggan-02")})
		case hsgq.OIDOnuIPAddress + "." + idx2:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: "0.0.0.0"})
		case hsgq.OIDOnuMAC + "." + idx2:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte{0xAA, 0xBB, 0xCC, 0xDD, 0xEE, 0x02}})
		case hsgq.OIDOnuStatus + "." + idx2:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 2})
		case hsgq.OIDOnuRxPower + "." + idx2 + ".0.0":
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 0})
		case hsgq.OIDOnuTxPower + "." + idx2 + ".0.0":
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 0})
		default:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Type: gosnmp.NoSuchInstance})
		}
	}
	return &gosnmp.SnmpPacket{Variables: vars}, nil
}

func (e *e2eHSGQSNMP) Walk(ctx context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
	return e.BulkWalk(ctx, oid, fn)
}

func (e *e2eHSGQSNMP) BulkWalk(_ context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
	idx1 := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 1))
	idx2 := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 2))
	idx3 := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 3))
	idxP2 := fmt.Sprintf("%d", nscrtv.EncodeIndex(2, 1))

	switch oid {
	case hsgq.OIDOnuMAC:
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx1, Value: "aabbccddee01"})
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx2, Value: []byte{0xAA, 0xBB, 0xCC, 0xDD, 0xEE, 0x02}})
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx3, Value: "aa-bb-cc-dd-ee-03"})
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idxP2, Value: "ffeeddccbb01"})
	case hsgq.OIDOnuName:
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx1, Value: []byte("Pelanggan-01")})
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx2, Value: []byte("Pelanggan-02")})
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx3, Value: []byte("Pelanggan-03")})
	case hsgq.OIDOnuStatus:
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx1, Value: 1})
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx2, Value: 2})
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx3, Value: 3})
	case hsgq.OIDOnuVendor:
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx1, Value: []byte("HWTC")})
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx2, Value: []byte("HWTC")})
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx3, Value: []byte("HWTC")})
	case hsgq.OIDOnuModel:
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx1, Value: []byte("H113cce4")})
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx2, Value: []byte("H113cce4")})
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx3, Value: []byte("H113cce4")})
	case hsgq.OIDOnuRxPower:
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx1 + ".0.0", Value: -1942})
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx2 + ".0.0", Value: 0})
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx3 + ".0.0", Value: -2875})
	case config.OidIfName:
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".1", Value: []byte("ge0/1")})
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".2", Value: []byte("xge0/1")})
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".3", Value: []byte("epon0/1")})
	case config.OidIfAdminStatus, config.OidIfOperStatus:
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".1", Value: 1})
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".2", Value: 1})
	case config.OidIfHighSpeed:
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".1", Value: 1000})
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".2", Value: 10000})
	}
	return nil
}

func (e *e2eHSGQSNMP) Ping(context.Context) error { return nil }
func (e *e2eHSGQSNMP) Close()                     {}

func prettyJSON(b []byte) string {
	var buf bytes.Buffer
	if err := json.Indent(&buf, b, "", "  "); err != nil {
		return string(b)
	}
	return buf.String()
}

func assertExactJSONKeys(t *testing.T, label string, obj map[string]any, want []string) {
	t.Helper()
	got := make([]string, 0, len(obj))
	for k := range obj {
		got = append(got, k)
	}
	wantCopy := append([]string(nil), want...)
	sort.Strings(got)
	sort.Strings(wantCopy)
	if len(got) != len(wantCopy) {
		t.Fatalf("%s key count mismatch: got %v, want %v", label, got, wantCopy)
	}
	for i := range got {
		if got[i] != wantCopy[i] {
			t.Fatalf("%s keys mismatch: got %v, want %v", label, got, wantCopy)
		}
	}
}

func assertNoEmptyStrings(t *testing.T, label string, v any) {
	t.Helper()
	switch val := v.(type) {
	case string:
		if val == "" {
			t.Fatalf("%s contains empty string value", label)
		}
	case map[string]any:
		for k, sub := range val {
			assertNoEmptyStrings(t, label+"."+k, sub)
		}
	case []any:
		for i, sub := range val {
			assertNoEmptyStrings(t, fmt.Sprintf("%s[%d]", label, i), sub)
		}
	}
}

func TestHSGQEPON_E2E_AllEndpoints(t *testing.T) {
	mr := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer func() { _ = rc.Close() }()
	redisRepo := repository.NewOnuRedisRepo(rc)

	zteBP, _ := config.InitializeBoardPonMapFromSpecs(map[int]int{1: 16})
	hsgqBP, _ := config.InitializeBoardPonMapFromSpecs(map[int]int{1: 8})

	hsgqRuntime := config.OLTRuntimeConfig{
		ID:           "hsgq-epon-8p",
		Vendor:       config.VendorHSGQEPON,
		MIBProfile:   config.MIBProfileHSGQ,
		MaxOnuPerPon: config.DefaultHSGQMaxOnuPerPon,
		RxScale:      config.DefaultHSGQRxScale,
		Boards:       []int{1},
		BoardPons:    map[int]int{1: 8},
		PonsPerBoard: 8,
		BoardPonMap:  hsgqBP,
	}
	hsgqCfg := &config.Config{
		BoardPonMap: hsgqBP,
		CacheCfg: config.CacheConfig{
			ONUInfoTTL:    600,
			ONUDetailTTL:  300,
			EmptyOnuIDTTL: 60,
		},
	}

	hsgqSNMP := &e2eHSGQSNMP{}
	hsgqDrv, err := hsgq.NewEPONDriver(hsgqSNMP, hsgqCfg, hsgqRuntime)
	if err != nil {
		t.Fatalf("NewEPONDriver: %v", err)
	}
	hsgqUC := usecase.NewDriverUsecaseForOLT(hsgqDrv, hsgqSNMP, redisRepo, hsgqCfg, "hsgq-epon-8p")

	reg := NewOLTRegistry(&config.Config{}, redisRepo, "zte-c320")
	reg.entries["zte-c320"] = &OLTEntry{
		OLT:          config.OLTRuntimeConfig{ID: "zte-c320", Vendor: config.VendorZTE, MaxOnuPerPon: 128, BoardPons: map[int]int{1: 16}},
		Vendor:       config.VendorZTE,
		MaxOnuPerPon: 128,
		UC:           &mockOnuUsecase{},
		Handler:      handler.NewOnuHandler(&mockOnuUsecase{}),
		BoardPons:    map[int]int{1: 16},
	}
	reg.entries["hsgq-epon-8p"] = &OLTEntry{
		OLT:          hsgqRuntime,
		Vendor:       config.VendorHSGQEPON,
		MaxOnuPerPon: hsgqDrv.MaxOnuPerPon(),
		Repo:         hsgqSNMP,
		UC:           hsgqUC,
		Handler:      handler.NewOnuHandler(hsgqUC),
		BoardPons:    map[int]int{1: 8},
	}
	_ = zteBP

	router := loadRoutesWithRegistry(reg, nil, nil, "admintoken")

	doReq := func(method, path string, wantCode int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("X-API-Key", "admintoken")
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, req)
		if rr.Code != wantCode {
			t.Fatalf("%s %s => status %d, want %d\nbody: %s", method, path, rr.Code, wantCode, rr.Body.String())
		}
		t.Logf("\n=== %s %s (HTTP %d) ===\n%s", method, path, rr.Code, prettyJSON(rr.Body.Bytes()))
		return rr.Body.Bytes()
	}

	// 1. Board/PON ONU list
	listBody := doReq(http.MethodGet, "/api/v1/olt/hsgq-epon-8p/board/1/pon/1/", http.StatusOK)
	var listRaw map[string]any
	if err := json.Unmarshal(listBody, &listRaw); err != nil {
		t.Fatalf("unmarshal list: %v", err)
	}
	assertExactJSONKeys(t, "list envelope", listRaw, []string{"code", "status", "data"})
	assertNoEmptyStrings(t, "list", listRaw)
	listItems := listRaw["data"].([]any)
	if len(listItems) != 3 {
		t.Fatalf("list len = %d, want 3", len(listItems))
	}
	onuListKeys := []string{"board", "pon", "onu_id", "name", "onu_type", "serial_number", "rx_power", "status"}
	for i, item := range listItems {
		assertExactJSONKeys(t, fmt.Sprintf("list[%d]", i), item.(map[string]any), onuListKeys)
	}
	var listResp struct {
		Code   int    `json:"code"`
		Status string `json:"status"`
		Data   []struct {
			ID           int    `json:"onu_id"`
			OnuType      string `json:"onu_type"`
			SerialNumber string `json:"serial_number"`
			RXPower      string `json:"rx_power"`
			Status       string `json:"status"`
		} `json:"data"`
	}
	if err := json.Unmarshal(listBody, &listResp); err != nil || len(listResp.Data) != 3 {
		t.Fatalf("unexpected list response: err=%v len=%d", err, len(listResp.Data))
	}
	if listResp.Data[0].SerialNumber != "AA:BB:CC:DD:EE:01" || listResp.Data[0].OnuType != "HWTC/H113cce4" || listResp.Data[0].RXPower != "-19.42" || listResp.Data[0].Status != "Online" {
		t.Fatalf("ONU 1 mismatch: %+v", listResp.Data[0])
	}
	if listResp.Data[1].RXPower != "N/A" || listResp.Data[1].Status != "Offline" {
		t.Fatalf("ONU 2 mismatch: %+v", listResp.Data[1])
	}

	// 2. Paginated ONU list
	pagBody := doReq(http.MethodGet, "/api/v1/olt/hsgq-epon-8p/paginate/board/1/pon/1/?page=1&limit=2", http.StatusOK)
	var pagRaw map[string]any
	_ = json.Unmarshal(pagBody, &pagRaw)
	assertExactJSONKeys(t, "paginate envelope", pagRaw, []string{"code", "status", "data", "meta"})
	assertNoEmptyStrings(t, "paginate", pagRaw)
	assertExactJSONKeys(t, "paginate meta", pagRaw["meta"].(map[string]any), []string{"page", "limit", "page_count", "total_rows"})
	for i, item := range pagRaw["data"].([]any) {
		assertExactJSONKeys(t, fmt.Sprintf("paginate[%d]", i), item.(map[string]any), onuListKeys)
	}

	// 3. ONU Detail (17 ZTE-compatible keys) - Online & Offline
	detailBody := doReq(http.MethodGet, "/api/v1/olt/hsgq-epon-8p/board/1/pon/1/onu/1/", http.StatusOK)
	var detailEnv struct {
		Code   int            `json:"code"`
		Status string         `json:"status"`
		Data   map[string]any `json:"data"`
	}
	_ = json.Unmarshal(detailBody, &detailEnv)
	expectedKeys := []string{
		"board", "pon", "onu_id", "name", "description", "onu_type",
		"serial_number", "rx_power", "tx_power", "status", "ip_address",
		"last_online", "last_offline", "uptime", "last_down_time_duration",
		"offline_reason", "gpon_optical_distance",
	}
	assertExactJSONKeys(t, "onu detail", detailEnv.Data, expectedKeys)
	assertNoEmptyStrings(t, "onu detail online", detailEnv.Data)
	if detailEnv.Data["onu_type"] != "HWTC/H113cce4" || detailEnv.Data["ip_address"] != "10.10.1.50" {
		t.Fatalf("onu detail enrichment mismatch: onu_type=%v ip_address=%v", detailEnv.Data["onu_type"], detailEnv.Data["ip_address"])
	}

	offDetailBody := doReq(http.MethodGet, "/api/v1/olt/hsgq-epon-8p/board/1/pon/1/onu/2/", http.StatusOK)
	var offDetailEnv struct {
		Data map[string]any `json:"data"`
	}
	_ = json.Unmarshal(offDetailBody, &offDetailEnv)
	assertExactJSONKeys(t, "onu detail offline", offDetailEnv.Data, expectedKeys)
	assertNoEmptyStrings(t, "onu detail offline", offDetailEnv.Data)

	// Non-existent ONU slot must return 404
	_ = doReq(http.MethodGet, "/api/v1/olt/hsgq-epon-8p/board/1/pon/1/onu/10/", http.StatusNotFound)

	// 4. Per-OLT MaxOnuPerPon validation (HSGQ 65 -> 400, ZTE 65 -> not 400)
	_ = doReq(http.MethodGet, "/api/v1/olt/hsgq-epon-8p/board/1/pon/1/onu/65/", http.StatusBadRequest)
	reqZTE := httptest.NewRequest(http.MethodGet, "/api/v1/olt/zte-c320/board/1/pon/1/onu/65/", nil)
	reqZTE.Header.Set("X-API-Key", "admintoken")
	rrZTE := httptest.NewRecorder()
	router.ServeHTTP(rrZTE, reqZTE)
	if rrZTE.Code == http.StatusBadRequest {
		t.Fatalf("ZTE onu_id=65 should pass validation (max 128), got 400")
	}

	// 5. Empty ONU IDs (1..64 minus 1,2,3 = 61)
	emptyBody := doReq(http.MethodGet, "/api/v1/olt/hsgq-epon-8p/board/1/pon/1/onu_id/empty", http.StatusOK)
	var emptyEnv struct {
		Data []map[string]any `json:"data"`
	}
	_ = json.Unmarshal(emptyBody, &emptyEnv)
	if len(emptyEnv.Data) != 61 {
		t.Fatalf("empty IDs len=%d, want 61", len(emptyEnv.Data))
	}
	assertExactJSONKeys(t, "empty[0]", emptyEnv.Data[0], []string{"board", "pon", "onu_id"})
	assertNoEmptyStrings(t, "empty", emptyEnv.Data[0])

	// 6. ONU ID + Serial (MAC)
	snBody := doReq(http.MethodGet, "/api/v1/olt/hsgq-epon-8p/board/1/pon/1/onu_id_sn", http.StatusOK)
	var snEnv struct {
		Data []map[string]any `json:"data"`
	}
	_ = json.Unmarshal(snBody, &snEnv)
	assertExactJSONKeys(t, "onu_id_sn[0]", snEnv.Data[0], []string{"board", "pon", "onu_id", "serial_number"})
	assertNoEmptyStrings(t, "onu_id_sn", snEnv.Data[0])

	// 7. Uplinks
	upBody := doReq(http.MethodGet, "/api/v1/olt/hsgq-epon-8p/uplinks", http.StatusOK)
	var upRaw map[string]any
	_ = json.Unmarshal(upBody, &upRaw)
	assertNoEmptyStrings(t, "uplinks", upRaw)
	upData := upRaw["data"].(map[string]any)
	assertExactJSONKeys(t, "uplinks data", upData, []string{"cards", "ports"})
	cards := upData["cards"].([]any)
	if len(cards) != 1 {
		t.Fatalf("uplinks cards len = %d, want 1", len(cards))
	}
	card0 := cards[0].(map[string]any)
	assertExactJSONKeys(t, "uplinks cards[0]", card0, []string{"ent_index", "slot", "type", "role"})
	if card0["type"] != "HSGQ-XE08ID" || card0["role"] != "epon" {
		t.Fatalf("uplinks cards[0] mismatch: %+v", card0)
	}
	ports := upData["ports"].([]any)
	for i, p := range ports {
		assertExactJSONKeys(t, fmt.Sprintf("uplinks ports[%d]", i), p.(map[string]any), []string{"name", "shelf", "slot", "port", "kind", "admin_status", "oper_status", "speed_mbps"})
	}

	// 8. Update empty ONU ID & Clear caches (per-ONU and per-PON)
	updBody := doReq(http.MethodPost, "/api/v1/olt/hsgq-epon-8p/board/1/pon/1/onu_id/update", http.StatusOK)
	var updRaw map[string]any
	_ = json.Unmarshal(updBody, &updRaw)
	assertNoEmptyStrings(t, "onu_id/update", updRaw)

	clrOnuBody := doReq(http.MethodDelete, "/api/v1/olt/hsgq-epon-8p/board/1/pon/1/onu/1/cache/clear", http.StatusOK)
	var clrOnuRaw map[string]any
	_ = json.Unmarshal(clrOnuBody, &clrOnuRaw)
	assertNoEmptyStrings(t, "onu cache clear", clrOnuRaw)

	clrBody := doReq(http.MethodDelete, "/api/v1/olt/hsgq-epon-8p/board/1/pon/1/cache/clear", http.StatusOK)
	var clrRaw map[string]any
	_ = json.Unmarshal(clrBody, &clrRaw)
	assertNoEmptyStrings(t, "pon cache clear", clrRaw)

	// 9. POST /api/v1/test with HSGQ probeDetails
	tester := &snmpTester{
		resolver: &stubResolver{},
		probeDetails: func(_ context.Context, _ string, _ uint16, _ string) (snmpProbeDetails, error) {
			return snmpProbeDetails{
				SysUpTime:       "1234567",
				SysObjectID:     ".1.3.6.1.4.1.50224.1.1",
				SysDescr:        "HSGQ-E08R EPON OLT",
				DetectedVendor:  config.VendorHSGQEPON,
				VendorSupported: true,
			}, nil
		},
	}
	testReq := httptest.NewRequest(http.MethodPost, "/api/v1/test", strings.NewReader(`{"host":"192.0.2.10","port":16101,"community":"ro"}`))
	testRR := httptest.NewRecorder()
	tester.ServeHTTP(testRR, testReq)
	if testRR.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/test status=%d body=%s", testRR.Code, testRR.Body.String())
	}
	var testRaw map[string]any
	_ = json.Unmarshal(testRR.Body.Bytes(), &testRaw)
	assertExactJSONKeys(t, "POST /api/v1/test data", testRaw["data"].(map[string]any), []string{"ok", "sysUpTime", "sysObjectID", "sysDescr", "detected_vendor", "vendor_supported"})
	assertNoEmptyStrings(t, "POST /api/v1/test", testRaw)
	t.Logf("\n=== POST /api/v1/test (HTTP %d) ===\n%s", testRR.Code, prettyJSON(testRR.Body.Bytes()))

	// 10. System endpoints (/, /health, /healthz, /readyz, /version, /metrics)
	_ = doReq(http.MethodGet, "/", http.StatusOK)
	for _, sysPath := range []string{"/health", "/healthz", "/readyz", "/version"} {
		sysBody := doReq(http.MethodGet, sysPath, http.StatusOK)
		var sysRaw map[string]any
		_ = json.Unmarshal(sysBody, &sysRaw)
		assertNoEmptyStrings(t, sysPath, sysRaw)
	}
	_ = doReq(http.MethodGet, "/metrics", http.StatusOK)

	// 11. Multi-OLT HSGQ side-by-side: hsgq-epon-8p (XE08ID 8-PON) + hsgq-epon-4p (XE04ID 4-PON)
	hsgq4pBP, _ := config.InitializeBoardPonMapFromSpecs(map[int]int{1: 4})
	hsgq4pRuntime := config.OLTRuntimeConfig{
		ID:           "hsgq-epon-4p",
		Vendor:       config.VendorHSGQEPON,
		MIBProfile:   config.MIBProfileHSGQ,
		MaxOnuPerPon: config.DefaultHSGQMaxOnuPerPon,
		RxScale:      config.DefaultHSGQRxScale,
		Host:         "192.0.2.11",
		Port:         16102,
		Boards:       []int{1},
		BoardPons:    map[int]int{1: 4},
		PonsPerBoard: 4,
		BoardPonMap:  hsgq4pBP,
	}
	hsgq4pCfg := &config.Config{
		BoardPonMap: hsgq4pBP,
		CacheCfg:    hsgqCfg.CacheCfg,
	}
	hsgq4pSNMP := &hsgq4PonStubSNMP{}
	hsgq4pDrv, err := hsgq.NewEPONDriver(hsgq4pSNMP, hsgq4pCfg, hsgq4pRuntime)
	if err != nil {
		t.Fatalf("NewEPONDriver hsgq-epon-4p: %v", err)
	}
	hsgq4pUC := usecase.NewDriverUsecaseForOLT(hsgq4pDrv, hsgq4pSNMP, redisRepo, hsgq4pCfg, "hsgq-epon-4p")
	reg.entries["hsgq-epon-4p"] = &OLTEntry{
		OLT:          hsgq4pRuntime,
		Vendor:       config.VendorHSGQEPON,
		MaxOnuPerPon: hsgq4pDrv.MaxOnuPerPon(),
		Repo:         hsgq4pSNMP,
		UC:           hsgq4pUC,
		Handler:      handler.NewOnuHandler(hsgq4pUC),
		BoardPons:    map[int]int{1: 4},
	}

	// Verify hsgq-epon-8p (8 PON) vs hsgq-epon-4p (4 PON) validation + Redis isolation
	_ = doReq(http.MethodGet, "/api/v1/olt/hsgq-epon-8p/board/1/pon/9/", http.StatusBadRequest)
	_ = doReq(http.MethodGet, "/api/v1/olt/hsgq-epon-4p/board/1/pon/5/", http.StatusBadRequest)
	_ = doReq(http.MethodGet, "/api/v1/olt/hsgq-epon-4p/board/1/pon/1/", http.StatusOK)

	// Verify PowerMonitorTargets includes all 3 OLTs (zte-c320, hsgq-epon-8p, hsgq-epon-4p)
	targets := reg.PowerMonitorTargets()
	if len(targets) != 3 {
		t.Fatalf("PowerMonitorTargets len = %d, want 3", len(targets))
	}
	pm := trap.NewPowerMonitor(trap.PowerMonitorConfig{
		HighThreshold: -8.0,
		LowThreshold:  -25.0,
		Targets:       reg.PowerMonitorTargets,
	}, nil, nil)
	defer func() { _ = pm.Close() }()
}

type hsgq4PonStubSNMP struct{}

func (s *hsgq4PonStubSNMP) Get(context.Context, []string) (*gosnmp.SnmpPacket, error) {
	return &gosnmp.SnmpPacket{}, nil
}
func (s *hsgq4PonStubSNMP) Walk(ctx context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
	return s.BulkWalk(ctx, oid, fn)
}
func (s *hsgq4PonStubSNMP) BulkWalk(_ context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
	idx := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 1))
	switch oid {
	case hsgq.OIDOnuMAC:
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx, Value: "112233445599"})
	case hsgq.OIDOnuName:
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx, Value: []byte("Customer-4P-01")})
	case hsgq.OIDOnuStatus:
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx, Value: 1})
	case hsgq.OIDOnuRxPower:
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx + ".0.0", Value: -2650})
	}
	return nil
}
func (s *hsgq4PonStubSNMP) Ping(context.Context) error { return nil }
func (s *hsgq4PonStubSNMP) Close()                     {}

type gponStubSNMP struct{}

func (g *gponStubSNMP) Get(_ context.Context, oids []string) (*gosnmp.SnmpPacket, error) {
	idx1 := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 1))
	vars := make([]gosnmp.SnmpPDU, 0, len(oids))
	for _, oid := range oids {
		switch oid {
		case driver.OIDSysDescr:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("HSGQ-G08L")})
		case hsgq.OIDGponOnuName + "." + idx1:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("GPON-Customer-1")})
		case hsgq.OIDGponOnuStatus + "." + idx1:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 1})
		case hsgq.OIDGponOnuVendor + "." + idx1:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("HWTC")})
		case hsgq.OIDGponOnuModel + "." + idx1:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("HG8145V5")})
		case hsgq.OIDGponOnuSerial + "." + idx1:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte{'H', 'W', 'T', 'C', 0x00, 0x00, 0x00, 0x01}})
		case hsgq.OIDGponOnuDistance + "." + idx1:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 1200})
		case hsgq.OIDGponOnuLastUp + "." + idx1:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("2026-12-01 10:00:00")})
		case hsgq.OIDGponOnuDownReason + "." + idx1:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("Power down")})
		case hsgq.OIDGponOnuOnlineTime + "." + idx1:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 8640000})
		case hsgq.OIDGponOnuRxPower + "." + idx1 + ".0.0":
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: -1950})
		case hsgq.OIDGponOnuTxPower + "." + idx1 + ".0.0":
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 215})
		default:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Type: gosnmp.NoSuchInstance})
		}
	}
	return &gosnmp.SnmpPacket{Variables: vars}, nil
}

func (g *gponStubSNMP) Walk(ctx context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
	return g.BulkWalk(ctx, oid, fn)
}

func (g *gponStubSNMP) BulkWalk(_ context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
	idx1 := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 1))
	switch oid {
	case hsgq.OIDGponOnuSerial:
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx1, Value: []byte{'H', 'W', 'T', 'C', 0x00, 0x00, 0x00, 0x01}})
	case hsgq.OIDGponOnuName:
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx1, Value: []byte("GPON-Customer-1")})
	case hsgq.OIDGponOnuStatus:
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx1, Value: 1})
	case hsgq.OIDGponOnuVendor:
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx1, Value: []byte("HWTC")})
	case hsgq.OIDGponOnuModel:
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx1, Value: []byte("HG8145V5")})
	case hsgq.OIDGponOnuRxPower:
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx1 + ".0.0", Value: -1950})
	case config.OidIfName:
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".1", Value: []byte("XGE01")})
	case config.OidIfAdminStatus, config.OidIfOperStatus:
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".1", Value: 1})
	case config.OidIfHighSpeed:
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".1", Value: 10000})
	}
	return nil
}

func (g *gponStubSNMP) Ping(context.Context) error { return nil }
func (g *gponStubSNMP) Close()                     {}

func TestHSGQGPON_E2E_AllEndpoints(t *testing.T) {
	mr := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer func() { _ = rc.Close() }()
	redisRepo := repository.NewOnuRedisRepo(rc)

	bp, _ := config.InitializeBoardPonMapFromSpecs(map[int]int{1: 8})
	rt := config.OLTRuntimeConfig{
		ID:           "olt-gpon",
		Vendor:       config.VendorHSGQGPON,
		MIBProfile:   config.MIBProfileHSGQ,
		MaxOnuPerPon: config.DefaultHSGQGPONMaxOnuPerPon,
		RxScale:      config.DefaultHSGQRxScale,
		Boards:       []int{1},
		BoardPons:    map[int]int{1: 8},
		PonsPerBoard: 8,
		BoardPonMap:  bp,
	}
	cfg := &config.Config{
		BoardPonMap: bp,
		CacheCfg:    config.CacheConfig{ONUInfoTTL: 600, ONUDetailTTL: 300, EmptyOnuIDTTL: 60},
	}

	snmpRepo := &gponStubSNMP{}
	drv, err := hsgq.NewGPONDriver(snmpRepo, cfg, rt)
	if err != nil {
		t.Fatalf("NewGPONDriver: %v", err)
	}
	uc := usecase.NewDriverUsecaseForOLT(drv, snmpRepo, redisRepo, cfg, "olt-gpon")

	reg := NewOLTRegistry(&config.Config{}, redisRepo, "olt-gpon")
	reg.entries["olt-gpon"] = &OLTEntry{
		OLT:          rt,
		Vendor:       config.VendorHSGQGPON,
		MaxOnuPerPon: drv.MaxOnuPerPon(),
		Repo:         snmpRepo,
		UC:           uc,
		Handler:      handler.NewOnuHandler(uc),
		BoardPons:    map[int]int{1: 8},
	}
	router := loadRoutesWithRegistry(reg, nil, nil, "admintoken")

	doReq := func(method, path string, want int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("X-API-Key", "admintoken")
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, req)
		if rr.Code != want {
			t.Fatalf("%s %s => %d, want %d: %s", method, path, rr.Code, want, rr.Body.String())
		}
		return rr.Body.Bytes()
	}

	// List
	listBody := doReq(http.MethodGet, "/api/v1/olt/olt-gpon/board/1/pon/1/", http.StatusOK)
	var listRaw map[string]any
	_ = json.Unmarshal(listBody, &listRaw)
	assertNoEmptyStrings(t, "gpon list", listRaw)

	// Detail (17 exact ZTE keys, 0 empty strings)
	detBody := doReq(http.MethodGet, "/api/v1/olt/olt-gpon/board/1/pon/1/onu/1/", http.StatusOK)
	var detEnv struct {
		Data map[string]any `json:"data"`
	}
	_ = json.Unmarshal(detBody, &detEnv)
	assertExactJSONKeys(t, "gpon detail", detEnv.Data, []string{
		"board", "pon", "onu_id", "name", "description", "onu_type",
		"serial_number", "rx_power", "tx_power", "status", "ip_address",
		"last_online", "last_offline", "uptime", "last_down_time_duration",
		"offline_reason", "gpon_optical_distance",
	})
	assertNoEmptyStrings(t, "gpon detail", detEnv.Data)
	if detEnv.Data["serial_number"] != "HWTC00000001" || detEnv.Data["uptime"] != "1 days 0 hours 0 minutes 0 seconds" {
		t.Fatalf("gpon detail mismatch: %+v", detEnv.Data)
	}

	// Empty IDs bounded by 128 (128 - 1 = 127)
	emptyBody := doReq(http.MethodGet, "/api/v1/olt/olt-gpon/board/1/pon/1/onu_id/empty", http.StatusOK)
	var emptyEnv struct {
		Data []map[string]any `json:"data"`
	}
	_ = json.Unmarshal(emptyBody, &emptyEnv)
	if len(emptyEnv.Data) != 127 {
		t.Fatalf("gpon empty IDs len=%d, want 127", len(emptyEnv.Data))
	}

	// Per-OLT GPON validation: onu 65 -> 404 (valid ID, empty slot), onu 129 -> 400
	_ = doReq(http.MethodGet, "/api/v1/olt/olt-gpon/board/1/pon/1/onu/65/", http.StatusNotFound)
	_ = doReq(http.MethodGet, "/api/v1/olt/olt-gpon/board/1/pon/1/onu/129/", http.StatusBadRequest)

	// Uplinks card fallback role must be "gpon"
	upBody := doReq(http.MethodGet, "/api/v1/olt/olt-gpon/uplinks", http.StatusOK)
	var upRaw map[string]any
	_ = json.Unmarshal(upBody, &upRaw)
	assertNoEmptyStrings(t, "gpon uplinks", upRaw)
	card0 := upRaw["data"].(map[string]any)["cards"].([]any)[0].(map[string]any)
	if card0["type"] != "HSGQ-G08L" || card0["role"] != "gpon" {
		t.Fatalf("gpon uplinks card mismatch: %+v", card0)
	}
}

type hiosoStubSNMP struct{}

func (h *hiosoStubSNMP) Get(_ context.Context, oids []string) (*gosnmp.SnmpPacket, error) {
	vars := make([]gosnmp.SnmpPDU, 0, len(oids))
	for _, oid := range oids {
		switch oid {
		case driver.OIDSysDescr:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("HA7304 EPON OLT")})
		case hioso.OIDOnuName + ".1.1":
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("HiOSO-Customer-1")})
		case hioso.OIDOnuMAC + ".1.1":
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("020000000001")})
		case hioso.OIDOnuStatus + ".1.1":
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 1})
		case hioso.OIDOnuRxPower + ".1.1":
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("-20.36")})
		case hioso.OIDOnuTxPower + ".1.1":
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("2.07")})
		case hioso.OIDOnuDistance + ".1.1":
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 1450})
		case hioso.OIDOnuName + ".1.2":
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("HiOSO-Online-RxNA")})
		case hioso.OIDOnuMAC + ".1.2":
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("AABBCCDDEE02")})
		case hioso.OIDOnuStatus + ".1.2":
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 1})
		case hioso.OIDOnuRxPower + ".1.2":
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("na")})
		case hioso.OIDOnuName + ".1.3":
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("HiOSO-Offline-3")})
		case hioso.OIDOnuMAC + ".1.3":
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("AABBCCDDEE03")})
		case hioso.OIDOnuStatus + ".1.3":
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 2})
		case hioso.OIDOnuRxPower + ".1.3":
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("na")})
		default:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Type: gosnmp.NoSuchInstance})
		}
	}
	return &gosnmp.SnmpPacket{Variables: vars}, nil
}

func (h *hiosoStubSNMP) Walk(ctx context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
	return h.BulkWalk(ctx, oid, fn)
}

func (h *hiosoStubSNMP) BulkWalk(_ context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
	switch oid {
	case hioso.OIDOnuMAC + ".1":
		_ = fn(gosnmp.SnmpPDU{Name: hioso.OIDOnuMAC + ".1.1", Value: []byte("020000000001")})
		_ = fn(gosnmp.SnmpPDU{Name: hioso.OIDOnuMAC + ".1.2", Value: []byte("AABBCCDDEE02")})
		_ = fn(gosnmp.SnmpPDU{Name: hioso.OIDOnuMAC + ".1.3", Value: []byte("AABBCCDDEE03")})
	case hioso.OIDOnuName + ".1":
		_ = fn(gosnmp.SnmpPDU{Name: hioso.OIDOnuName + ".1.1", Value: []byte("HiOSO-Customer-1")})
		_ = fn(gosnmp.SnmpPDU{Name: hioso.OIDOnuName + ".1.2", Value: []byte("HiOSO-Online-RxNA")})
		_ = fn(gosnmp.SnmpPDU{Name: hioso.OIDOnuName + ".1.3", Value: []byte("HiOSO-Offline-3")})
	case hioso.OIDOnuStatus + ".1":
		_ = fn(gosnmp.SnmpPDU{Name: hioso.OIDOnuStatus + ".1.1", Value: 1})
		_ = fn(gosnmp.SnmpPDU{Name: hioso.OIDOnuStatus + ".1.2", Value: 1})
		_ = fn(gosnmp.SnmpPDU{Name: hioso.OIDOnuStatus + ".1.3", Value: 2})
	case hioso.OIDOnuRxPower + ".1":
		_ = fn(gosnmp.SnmpPDU{Name: hioso.OIDOnuRxPower + ".1.1", Value: []byte("-20.36")})
		_ = fn(gosnmp.SnmpPDU{Name: hioso.OIDOnuRxPower + ".1.2", Value: []byte("na")})
		_ = fn(gosnmp.SnmpPDU{Name: hioso.OIDOnuRxPower + ".1.3", Value: []byte("na")})
	case config.OidIfName:
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".1", Value: []byte("G1")})
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".2", Value: []byte("G2")})
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".3", Value: []byte("Pon-Nni1")})
	case config.OidIfAdminStatus, config.OidIfOperStatus:
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".1", Value: 1})
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".2", Value: 1})
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".3", Value: 1})
	case config.OidIfHighSpeed:
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".1", Value: 1000})
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".2", Value: 1000})
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".3", Value: 1000})
	}
	return nil
}

func (h *hiosoStubSNMP) Ping(context.Context) error { return nil }
func (h *hiosoStubSNMP) Close()                     {}

func TestHiOSOEPON_E2E_AllEndpoints(t *testing.T) {
	mr := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer func() { _ = rc.Close() }()
	redisRepo := repository.NewOnuRedisRepo(rc)

	bp, _ := config.InitializeBoardPonMapFromSpecs(map[int]int{1: 4})
	rt := config.OLTRuntimeConfig{
		ID:           "olt-hioso",
		Vendor:       config.VendorHiOSO,
		MaxOnuPerPon: config.DefaultHiOSOMaxOnuPerPon,
		Boards:       []int{1},
		BoardPons:    map[int]int{1: 4},
		PonsPerBoard: 4,
		BoardPonMap:  bp,
	}
	cfg := &config.Config{
		BoardPonMap: bp,
		CacheCfg:    config.CacheConfig{ONUInfoTTL: 600, ONUDetailTTL: 300, EmptyOnuIDTTL: 60},
	}

	snmpRepo := &hiosoStubSNMP{}
	drv, err := hioso.NewEPONDriver(snmpRepo, cfg, rt)
	if err != nil {
		t.Fatalf("NewEPONDriver: %v", err)
	}
	uc := usecase.NewDriverUsecaseForOLT(drv, snmpRepo, redisRepo, cfg, "olt-hioso")

	reg := NewOLTRegistry(&config.Config{}, redisRepo, "olt-hioso")
	reg.entries["olt-hioso"] = &OLTEntry{
		OLT:          rt,
		Vendor:       config.VendorHiOSO,
		MaxOnuPerPon: drv.MaxOnuPerPon(),
		Repo:         snmpRepo,
		UC:           uc,
		Handler:      handler.NewOnuHandler(uc),
		BoardPons:    map[int]int{1: 4},
	}
	router := loadRoutesWithRegistry(reg, nil, nil, "admintoken")

	doReq := func(method, path string, want int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("X-API-Key", "admintoken")
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, req)
		if rr.Code != want {
			t.Fatalf("%s %s => %d, want %d: %s", method, path, rr.Code, want, rr.Body.String())
		}
		return rr.Body.Bytes()
	}

	// 1. List & Paginate
	listBody := doReq(http.MethodGet, "/api/v1/olt/olt-hioso/board/1/pon/1/", http.StatusOK)
	var listRaw map[string]any
	_ = json.Unmarshal(listBody, &listRaw)
	assertNoEmptyStrings(t, "hioso list", listRaw)
	if len(listRaw["data"].([]any)) != 3 {
		t.Fatalf("hioso list len = %d, want 3", len(listRaw["data"].([]any)))
	}

	pagBody := doReq(http.MethodGet, "/api/v1/olt/olt-hioso/paginate/board/1/pon/1/?page=1&limit=2", http.StatusOK)
	var pagRaw map[string]any
	_ = json.Unmarshal(pagBody, &pagRaw)
	assertNoEmptyStrings(t, "hioso paginate", pagRaw)

	// 2. Detail (17 exact ZTE keys, 0 empty strings) - Online, Online-RxNA, Offline
	expectedKeys := []string{
		"board", "pon", "onu_id", "name", "description", "onu_type",
		"serial_number", "rx_power", "tx_power", "status", "ip_address",
		"last_online", "last_offline", "uptime", "last_down_time_duration",
		"offline_reason", "gpon_optical_distance",
	}

	det1Body := doReq(http.MethodGet, "/api/v1/olt/olt-hioso/board/1/pon/1/onu/1/", http.StatusOK)
	var det1 struct {
		Data map[string]any `json:"data"`
	}
	_ = json.Unmarshal(det1Body, &det1)
	assertExactJSONKeys(t, "hioso detail online", det1.Data, expectedKeys)
	assertNoEmptyStrings(t, "hioso detail online", det1.Data)
	if det1.Data["serial_number"] != "02:00:00:00:00:01" || det1.Data["rx_power"] != "-20.36" || det1.Data["tx_power"] != "2.07" || det1.Data["status"] != "Online" {
		t.Fatalf("hioso det1 mismatch: %+v", det1.Data)
	}

	det2Body := doReq(http.MethodGet, "/api/v1/olt/olt-hioso/board/1/pon/1/onu/2/", http.StatusOK)
	var det2 struct {
		Data map[string]any `json:"data"`
	}
	_ = json.Unmarshal(det2Body, &det2)
	assertExactJSONKeys(t, "hioso detail rx-na", det2.Data, expectedKeys)
	assertNoEmptyStrings(t, "hioso detail rx-na", det2.Data)
	if det2.Data["status"] != "Online" || det2.Data["rx_power"] != "N/A" {
		t.Fatalf("hioso det2 (Rx 'na' while Online) mismatch: %+v", det2.Data)
	}

	det3Body := doReq(http.MethodGet, "/api/v1/olt/olt-hioso/board/1/pon/1/onu/3/", http.StatusOK)
	var det3 struct {
		Data map[string]any `json:"data"`
	}
	_ = json.Unmarshal(det3Body, &det3)
	assertExactJSONKeys(t, "hioso detail offline", det3.Data, expectedKeys)
	assertNoEmptyStrings(t, "hioso detail offline", det3.Data)
	if det3.Data["status"] != "Offline" || det3.Data["uptime"] != "0 days 0 hours 0 minutes 0 seconds" {
		t.Fatalf("hioso det3 (Offline) mismatch: %+v", det3.Data)
	}

	// 3. Validation & 404
	_ = doReq(http.MethodGet, "/api/v1/olt/olt-hioso/board/1/pon/1/onu/50/", http.StatusNotFound)
	_ = doReq(http.MethodGet, "/api/v1/olt/olt-hioso/board/1/pon/1/onu/65/", http.StatusBadRequest)
	_ = doReq(http.MethodGet, "/api/v1/olt/olt-hioso/board/1/pon/5/", http.StatusBadRequest)

	// 4. Empty ONU IDs (64 - 3 = 61) & Serials
	emptyBody := doReq(http.MethodGet, "/api/v1/olt/olt-hioso/board/1/pon/1/onu_id/empty", http.StatusOK)
	var emptyEnv struct {
		Data []map[string]any `json:"data"`
	}
	_ = json.Unmarshal(emptyBody, &emptyEnv)
	if len(emptyEnv.Data) != 61 {
		t.Fatalf("hioso empty IDs len=%d, want 61", len(emptyEnv.Data))
	}

	snBody := doReq(http.MethodGet, "/api/v1/olt/olt-hioso/board/1/pon/1/onu_id_sn", http.StatusOK)
	var snEnv struct {
		Data []map[string]any `json:"data"`
	}
	_ = json.Unmarshal(snBody, &snEnv)
	if len(snEnv.Data) != 3 {
		t.Fatalf("hioso serials len=%d, want 3", len(snEnv.Data))
	}

	// 5. Uplinks: G1 & G2 included with port 1 & 2, Pon-Nni1 excluded, card role == "epon"
	upBody := doReq(http.MethodGet, "/api/v1/olt/olt-hioso/uplinks", http.StatusOK)
	var upRaw map[string]any
	_ = json.Unmarshal(upBody, &upRaw)
	assertNoEmptyStrings(t, "hioso uplinks", upRaw)
	upData := upRaw["data"].(map[string]any)
	card0 := upData["cards"].([]any)[0].(map[string]any)
	if card0["type"] != "HA7304 EPON OLT" || card0["role"] != "epon" {
		t.Fatalf("hioso uplinks card mismatch: %+v", card0)
	}
	ports := upData["ports"].([]any)
	if len(ports) != 2 {
		t.Fatalf("hioso uplinks ports len = %d, want 2 (Pon-Nni1 must be excluded): %+v", len(ports), ports)
	}

	// 6. POST /api/v1/test detecting HiOSO
	tester := &snmpTester{
		resolver: &stubResolver{},
		probeDetails: func(_ context.Context, _ string, _ uint16, _ string) (snmpProbeDetails, error) {
			return snmpProbeDetails{
				SysUpTime:       "998877",
				SysObjectID:     ".1.3.6.1.4.1.25355.1",
				SysDescr:        "HA7304 EPON OLT",
				DetectedVendor:  config.VendorHiOSO,
				VendorSupported: true,
			}, nil
		},
	}
	testReq := httptest.NewRequest(http.MethodPost, "/api/v1/test", strings.NewReader(`{"host":"192.0.2.12","port":161,"community":"ro"}`))
	testRR := httptest.NewRecorder()
	tester.ServeHTTP(testRR, testReq)
	if testRR.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/test status=%d body=%s", testRR.Code, testRR.Body.String())
	}
	var testRaw map[string]any
	_ = json.Unmarshal(testRR.Body.Bytes(), &testRaw)
	if testRaw["data"].(map[string]any)["detected_vendor"] != config.VendorHiOSO {
		t.Fatalf("detected_vendor = %v, want %s", testRaw["data"].(map[string]any)["detected_vendor"], config.VendorHiOSO)
	}
}

type cdataGponStubSNMP struct{}

func (c *cdataGponStubSNMP) Get(_ context.Context, oids []string) (*gosnmp.SnmpPacket, error) {
	const idx1 = "4718593"
	vars := make([]gosnmp.SnmpPDU, 0, len(oids))
	for _, oid := range oids {
		switch oid {
		case driver.OIDSysDescr:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("C-Data System Software Device Model: FD1608S-B1-NDA0")})
		case cdata.OIDGponOnuSerial + "." + idx1:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte{'Z', 'T', 'E', 'G', 0x1A, 0x2B, 0x3C, 0x4D}})
		case cdata.OIDGponOnuVendor + "." + idx1:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("ZTEG")})
		case cdata.OIDGponOnuModel + "." + idx1:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("F609V5.3")})
		case cdata.OIDGponOnuStatus + "." + idx1:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 1})
		case cdata.OIDGponOnuDistance + "." + idx1:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 1520})
		case cdata.OIDGponOnuLastDown + "." + idx1:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("2026-12-01 09:00:00")})
		case cdata.OIDGponOnuDownCause + "." + idx1:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("LOS")})
		default:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Type: gosnmp.NoSuchInstance})
		}
	}
	return &gosnmp.SnmpPacket{Variables: vars}, nil
}

func (c *cdataGponStubSNMP) Walk(ctx context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
	return c.BulkWalk(ctx, oid, fn)
}

func (c *cdataGponStubSNMP) BulkWalk(_ context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
	const idx1 = "4718593"
	switch oid {
	case cdata.OIDGponOnuName:
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx1, Value: []byte("gpon 0/0/1 onu 1 CData-GPON-1")})
	case cdata.OIDGponOnuSerial:
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx1, Value: []byte{'Z', 'T', 'E', 'G', 0x1A, 0x2B, 0x3C, 0x4D}})
	case cdata.OIDGponOnuStatus:
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx1, Value: 1})
	case cdata.OIDGponOnuVendor:
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx1, Value: []byte("ZTEG")})
	case cdata.OIDGponOnuModel:
		_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx1, Value: []byte("F609V5.3")})
	case cdata.OIDGponOnuRxPower, cdata.OIDGponOnuRxPower + "." + idx1:
		_ = fn(gosnmp.SnmpPDU{Name: cdata.OIDGponOnuRxPower + "." + idx1 + ".0.0", Value: -2215})
	case cdata.OIDGponOnuTxPower + "." + idx1:
		_ = fn(gosnmp.SnmpPDU{Name: cdata.OIDGponOnuTxPower + "." + idx1 + ".0.0", Value: 215})
	case config.OidIfName:
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".1", Value: []byte("xge 0/0/1")})
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".2", Value: []byte("gpon 0/0/1")})
	case config.OidIfAdminStatus, config.OidIfOperStatus:
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".1", Value: 1})
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".2", Value: 1})
	case config.OidIfHighSpeed:
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".1", Value: 10000})
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".2", Value: 2500})
	}
	return nil
}

func (c *cdataGponStubSNMP) Ping(context.Context) error { return nil }
func (c *cdataGponStubSNMP) Close()                     {}

func TestCDataGPON_E2E_AllEndpoints(t *testing.T) {
	mr := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer func() { _ = rc.Close() }()
	redisRepo := repository.NewOnuRedisRepo(rc)

	bp, _ := config.InitializeBoardPonMapFromSpecs(map[int]int{1: 8})
	rt := config.OLTRuntimeConfig{
		ID:           "olt-cdata-gpon",
		Vendor:       config.VendorCDataGPON,
		MaxOnuPerPon: config.DefaultCDataGPONMaxOnuPerPon,
		RxScale:      config.DefaultCDataRxScale,
		Boards:       []int{1},
		BoardPons:    map[int]int{1: 8},
		PonsPerBoard: 8,
		BoardPonMap:  bp,
	}
	cfg := &config.Config{
		BoardPonMap: bp,
		CacheCfg:    config.CacheConfig{ONUInfoTTL: 600, ONUDetailTTL: 300, EmptyOnuIDTTL: 60},
	}

	snmpRepo := &cdataGponStubSNMP{}
	drv, err := cdata.NewGPONDriver(snmpRepo, cfg, rt)
	if err != nil {
		t.Fatalf("NewGPONDriver: %v", err)
	}
	uc := usecase.NewDriverUsecaseForOLT(drv, snmpRepo, redisRepo, cfg, "olt-cdata-gpon")

	reg := NewOLTRegistry(&config.Config{}, redisRepo, "olt-cdata-gpon")
	reg.entries["olt-cdata-gpon"] = &OLTEntry{
		OLT:          rt,
		Vendor:       config.VendorCDataGPON,
		MaxOnuPerPon: drv.MaxOnuPerPon(),
		Repo:         snmpRepo,
		UC:           uc,
		Handler:      handler.NewOnuHandler(uc),
		BoardPons:    map[int]int{1: 8},
	}
	router := loadRoutesWithRegistry(reg, nil, nil, "admintoken")

	doReq := func(method, path string, want int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("X-API-Key", "admintoken")
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, req)
		if rr.Code != want {
			t.Fatalf("%s %s => %d, want %d: %s", method, path, rr.Code, want, rr.Body.String())
		}
		return rr.Body.Bytes()
	}

	listBody := doReq(http.MethodGet, "/api/v1/olt/olt-cdata-gpon/board/1/pon/1/", http.StatusOK)
	var listRaw map[string]any
	_ = json.Unmarshal(listBody, &listRaw)
	assertNoEmptyStrings(t, "cdata gpon list", listRaw)

	detBody := doReq(http.MethodGet, "/api/v1/olt/olt-cdata-gpon/board/1/pon/1/onu/1/", http.StatusOK)
	var detEnv struct {
		Data map[string]any `json:"data"`
	}
	_ = json.Unmarshal(detBody, &detEnv)
	assertExactJSONKeys(t, "cdata gpon detail", detEnv.Data, []string{
		"board", "pon", "onu_id", "name", "description", "onu_type",
		"serial_number", "rx_power", "tx_power", "status", "ip_address",
		"last_online", "last_offline", "uptime", "last_down_time_duration",
		"offline_reason", "gpon_optical_distance",
	})
	assertNoEmptyStrings(t, "cdata gpon detail", detEnv.Data)
	if detEnv.Data["serial_number"] != "ZTEG1A2B3C4D" || detEnv.Data["rx_power"] != "-22.15" || detEnv.Data["tx_power"] != "2.15" || detEnv.Data["offline_reason"] != "LOS" {
		t.Fatalf("cdata gpon detail mismatch: %+v", detEnv.Data)
	}

	_ = doReq(http.MethodGet, "/api/v1/olt/olt-cdata-gpon/board/1/pon/1/onu/129/", http.StatusBadRequest)
	_ = doReq(http.MethodGet, "/api/v1/olt/olt-cdata-gpon/board/1/pon/9/", http.StatusBadRequest)

	upBody := doReq(http.MethodGet, "/api/v1/olt/olt-cdata-gpon/uplinks", http.StatusOK)
	var upRaw map[string]any
	_ = json.Unmarshal(upBody, &upRaw)
	assertNoEmptyStrings(t, "cdata gpon uplinks", upRaw)
	upData := upRaw["data"].(map[string]any)
	card0 := upData["cards"].([]any)[0].(map[string]any)
	if card0["role"] != "gpon" {
		t.Fatalf("cdata gpon uplinks card role = %v, want gpon", card0["role"])
	}
	if len(upData["ports"].([]any)) != 1 {
		t.Fatalf("cdata gpon uplinks ports len = %d, want 1 (gpon 0/0/1 excluded)", len(upData["ports"].([]any)))
	}
}

type zteC600StubSNMP struct{}

func (z *zteC600StubSNMP) Get(_ context.Context, oids []string) (*gosnmp.SnmpPacket, error) {
	ifIdx := ztedrv.EncodeC600IfIndex(3, 1)
	scoped := func(base string) string { return fmt.Sprintf("%s.%d.1", base, ifIdx) }
	vars := make([]gosnmp.SnmpPDU, 0, len(oids))
	for _, oid := range oids {
		switch oid {
		case driver.OIDSysDescr:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("ZXA10 C600, ZTE ZXA10 Software Version: V1.2.2")})
		case scoped(ztedrv.OIDC600OnuType):
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("F620IBV9.3.11")})
		case scoped(ztedrv.OIDC600OnuSN):
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte{'Z', 'T', 'E', 'G', 0x00, 0x00, 0x00, 0x01}})
		case scoped(ztedrv.OIDC600OnuName):
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("C600-Pelanggan-1")})
		case scoped(ztedrv.OIDC600OnuDesc):
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("zone_utara")})
		case scoped(ztedrv.OIDC600OnuPhase):
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 4})
		case scoped(ztedrv.OIDC600OnuDistance):
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 980})
		default:
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Type: gosnmp.NoSuchInstance})
		}
	}
	return &gosnmp.SnmpPacket{Variables: vars}, nil
}

func (z *zteC600StubSNMP) Walk(ctx context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
	return z.BulkWalk(ctx, oid, fn)
}

func (z *zteC600StubSNMP) BulkWalk(_ context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
	ifIdx := ztedrv.EncodeC600IfIndex(3, 1)
	scoped := func(base string) string { return fmt.Sprintf("%s.%d", base, ifIdx) }
	switch oid {
	case scoped(ztedrv.OIDC600OnuType):
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".1", Value: []byte("F620IBV9.3.11")})
	case scoped(ztedrv.OIDC600OnuSN):
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".1", Value: []byte{'Z', 'T', 'E', 'G', 0x00, 0x00, 0x00, 0x01}})
	case scoped(ztedrv.OIDC600OnuName):
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".1", Value: []byte("C600-Pelanggan-1")})
	case scoped(ztedrv.OIDC600OnuPhase):
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".1", Value: 4})
	case scoped(ztedrv.OIDC600OnuRxPower), scoped(ztedrv.OIDC600OnuRxPower) + ".1":
		_ = fn(gosnmp.SnmpPDU{Name: scoped(ztedrv.OIDC600OnuRxPower) + ".1.1", Value: 6227})
	case config.OidIfName:
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".1", Value: []byte("xgei-1/10/1")})
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".2", Value: []byte("gpon_olt-1/3/1")})
	case config.OidIfAdminStatus, config.OidIfOperStatus:
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".1", Value: 1})
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".2", Value: 1})
	case config.OidIfHighSpeed:
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".1", Value: 10000})
		_ = fn(gosnmp.SnmpPDU{Name: oid + ".2", Value: 2500})
	}
	return nil
}

func (z *zteC600StubSNMP) Ping(context.Context) error { return nil }
func (z *zteC600StubSNMP) Close()                     {}

func TestZTEC600_E2E_AllEndpoints(t *testing.T) {
	mr := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer func() { _ = rc.Close() }()
	redisRepo := repository.NewOnuRedisRepo(rc)

	bp, _ := config.InitializeBoardPonMapFromSpecs(map[int]int{3: 16})
	rt := config.OLTRuntimeConfig{
		ID:           "olt-c600",
		Vendor:       config.VendorZTEC600,
		MaxOnuPerPon: config.DefaultZTEC600MaxOnuPerPon,
		Boards:       []int{3},
		BoardPons:    map[int]int{3: 16},
		PonsPerBoard: 16,
		BoardPonMap:  bp,
	}
	cfg := &config.Config{
		BoardPonMap: bp,
		CacheCfg:    config.CacheConfig{ONUInfoTTL: 600, ONUDetailTTL: 300, EmptyOnuIDTTL: 60},
	}

	snmpRepo := &zteC600StubSNMP{}
	drv, err := ztedrv.NewC600Driver(snmpRepo, cfg, rt)
	if err != nil {
		t.Fatalf("NewC600Driver: %v", err)
	}
	uc := usecase.NewDriverUsecaseForOLT(drv, snmpRepo, redisRepo, cfg, "olt-c600")

	reg := NewOLTRegistry(&config.Config{}, redisRepo, "olt-c600")
	reg.entries["olt-c600"] = &OLTEntry{
		OLT:          rt,
		Vendor:       config.VendorZTEC600,
		MaxOnuPerPon: drv.MaxOnuPerPon(),
		Repo:         snmpRepo,
		UC:           uc,
		Handler:      handler.NewOnuHandler(uc),
		BoardPons:    map[int]int{3: 16},
	}
	router := loadRoutesWithRegistry(reg, nil, nil, "admintoken")

	doReq := func(method, path string, want int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("X-API-Key", "admintoken")
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, req)
		if rr.Code != want {
			t.Fatalf("%s %s => %d, want %d: %s", method, path, rr.Code, want, rr.Body.String())
		}
		return rr.Body.Bytes()
	}

	listBody := doReq(http.MethodGet, "/api/v1/olt/olt-c600/board/3/pon/1/", http.StatusOK)
	var listRaw map[string]any
	_ = json.Unmarshal(listBody, &listRaw)
	assertNoEmptyStrings(t, "c600 list", listRaw)

	detBody := doReq(http.MethodGet, "/api/v1/olt/olt-c600/board/3/pon/1/onu/1/", http.StatusOK)
	var detEnv struct {
		Data map[string]any `json:"data"`
	}
	_ = json.Unmarshal(detBody, &detEnv)
	assertExactJSONKeys(t, "c600 detail", detEnv.Data, []string{
		"board", "pon", "onu_id", "name", "description", "onu_type",
		"serial_number", "rx_power", "tx_power", "status", "ip_address",
		"last_online", "last_offline", "uptime", "last_down_time_duration",
		"offline_reason", "gpon_optical_distance",
	})
	assertNoEmptyStrings(t, "c600 detail", detEnv.Data)
	if detEnv.Data["serial_number"] != "ZTEG00000001" || detEnv.Data["rx_power"] != "-17.55" || detEnv.Data["status"] != "Online" {
		t.Fatalf("c600 detail mismatch: %+v", detEnv.Data)
	}

	_ = doReq(http.MethodGet, "/api/v1/olt/olt-c600/board/3/pon/1/onu/129/", http.StatusBadRequest)
	_ = doReq(http.MethodGet, "/api/v1/olt/olt-c600/board/3/pon/17/", http.StatusBadRequest)

	upBody := doReq(http.MethodGet, "/api/v1/olt/olt-c600/uplinks", http.StatusOK)
	var upRaw map[string]any
	_ = json.Unmarshal(upBody, &upRaw)
	assertNoEmptyStrings(t, "c600 uplinks", upRaw)
	upData := upRaw["data"].(map[string]any)
	card0 := upData["cards"].([]any)[0].(map[string]any)
	if card0["role"] != "gpon" {
		t.Fatalf("c600 uplinks card role = %v, want gpon", card0["role"])
	}
	ports := upData["ports"].([]any)
	if len(ports) != 1 || ports[0].(map[string]any)["name"] != "xgei-1/10/1" {
		t.Fatalf("c600 uplinks ports mismatch: %+v", ports)
	}
}

func TestRegistry_GetByHost_ForSource_And_AllVendorDrivers(t *testing.T) {
	mr := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer func() { _ = rc.Close() }()

	bp1, _ := config.InitializeBoardPonMapFromSpecs(map[int]int{1: 4})
	cfg := &config.Config{
		CacheCfg: config.CacheConfig{ONUInfoTTL: 300, ONUDetailTTL: 60, EmptyOnuIDTTL: 60},
		OltCfg:   config.OltConfig{Timezone: "Asia/Jakarta"},
	}
	reg := NewOLTRegistry(cfg, repository.NewOnuRedisRepo(rc), "olt-zte")
	defer reg.Close()

	// Reconcile all supported vendors via localhost UDP (instant setup, no network I/O)
	allVendors := []config.OLTRuntimeConfig{
		{ID: "olt-zte", Vendor: config.VendorZTE, Host: "127.0.0.1", Port: 16190, Community: "public", BoardPons: map[int]int{1: 4}, BoardPonMap: bp1, MaxConcurrent: 2},
		{ID: "olt-hsgq-epon", Vendor: config.VendorHSGQEPON, Host: "127.0.0.2", Port: 16191, Community: "public", BoardPons: map[int]int{1: 4}, BoardPonMap: bp1, MaxConcurrent: 2},
		{ID: "olt-hsgq-gpon", Vendor: config.VendorHSGQGPON, Host: "127.0.0.3", Port: 16192, Community: "public", BoardPons: map[int]int{1: 4}, BoardPonMap: bp1, MaxConcurrent: 2},
		{ID: "olt-hioso", Vendor: config.VendorHiOSO, Host: "127.0.0.4", Port: 16193, Community: "public", BoardPons: map[int]int{1: 4}, BoardPonMap: bp1, MaxConcurrent: 2},
		{ID: "olt-cdata-epon", Vendor: config.VendorCDataEPON, Host: "127.0.0.5", Port: 16194, Community: "public", BoardPons: map[int]int{1: 4}, BoardPonMap: bp1, MaxConcurrent: 2},
		{ID: "olt-cdata-gpon", Vendor: config.VendorCDataGPON, Host: "127.0.0.6", Port: 16195, Community: "public", BoardPons: map[int]int{1: 4}, BoardPonMap: bp1, MaxConcurrent: 2},
		{ID: "olt-zte-c600", Vendor: config.VendorZTEC600, Host: "127.0.0.7", Port: 16196, Community: "public", BoardPons: map[int]int{1: 4}, BoardPonMap: bp1, MaxConcurrent: 2},
		{ID: "olt-zte-epon", Vendor: config.VendorZTEEPON, Host: "127.0.0.8", Port: 16197, Community: "public", BoardPons: map[int]int{1: 4}, BoardPonMap: bp1, MaxConcurrent: 2},
		// Shared NAT host pair for ambiguous GetByHost test
		{ID: "olt-nat-a", Vendor: config.VendorHiOSO, Host: "127.0.0.9", Port: 16198, Community: "public", BoardPons: map[int]int{1: 2}, BoardPonMap: bp1, MaxConcurrent: 2},
		{ID: "olt-nat-b", Vendor: config.VendorHiOSO, Host: "127.0.0.9", Port: 16199, Community: "public", BoardPons: map[int]int{1: 2}, BoardPonMap: bp1, MaxConcurrent: 2},
		// Unknown vendor should fail addOLTLocked cleanly without crashing Reconcile
		{ID: "olt-unknown", Vendor: "unknown_vendor", Host: "127.0.0.10", Port: 16200, Community: "public", BoardPons: map[int]int{1: 2}, BoardPonMap: bp1, MaxConcurrent: 2},
	}
	reg.Reconcile(allVendors)

	if len(reg.List()) != 10 {
		t.Fatalf("registered OLTs = %d, want 10: %v", len(reg.List()), reg.List())
	}

	// GetByHost: empty, unique match, ambiguous match, unknown host
	if _, ok := reg.GetByHost(""); ok {
		t.Error("empty host should not match")
	}
	if e, ok := reg.GetByHost("127.0.0.4"); !ok || e.OLT.ID != "olt-hioso" {
		t.Fatalf("GetByHost(127.0.0.4) = (%v, %v)", e, ok)
	}
	if _, ok := reg.GetByHost("127.0.0.9"); ok {
		t.Error("ambiguous shared host should return false")
	}
	if _, ok := reg.GetByHost("127.0.0.99"); ok {
		t.Error("unknown host should return false")
	}

	// defaultOLTFetcher.ForSource
	f := defaultOLTFetcher{reg: reg}
	if got := f.ForSource("127.0.0.4"); got == f {
		t.Error("ForSource should return matching OLT usecase")
	}
	if got := f.ForSource("127.0.0.99"); got != (unknownSourceFetcher{}) {
		t.Error("ForSource must not fall back to the default OLT when several OLTs are registered")
	}

	// EnabledVendors restriction rejects disallowed vendor
	cfgRestricted := &config.Config{
		EnabledVendors: map[string]bool{config.VendorZTE: true},
		CacheCfg:       cfg.CacheCfg,
	}
	regR := NewOLTRegistry(cfgRestricted, repository.NewOnuRedisRepo(rc), "olt-zte")
	defer regR.Close()
	regR.Reconcile([]config.OLTRuntimeConfig{
		{ID: "blocked-hioso", Vendor: config.VendorHiOSO, Host: "127.0.0.4", Port: 16193, Community: "public", BoardPons: map[int]int{1: 4}, BoardPonMap: bp1, MaxConcurrent: 2},
	})
	if len(regR.List()) != 0 {
		t.Fatalf("expected disabled vendor to be rejected, got %v", regR.List())
	}
}

func TestRegistry_AutoVendorDetectAndErrorPath(t *testing.T) {
	mr := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer func() { _ = rc.Close() }()

	bp1, _ := config.InitializeBoardPonMapFromSpecs(map[int]int{1: 4})
	cfg := &config.Config{
		CacheCfg: config.CacheConfig{ONUInfoTTL: 300, ONUDetailTTL: 60, EmptyOnuIDTTL: 60},
		OltCfg:   config.OltConfig{Timezone: "Asia/Jakarta"},
	}
	reg := NewOLTRegistry(cfg, repository.NewOnuRedisRepo(rc), "")
	defer reg.Close()

	// Against minimal SNMP stub (responds to sysObjectID/sysDescr or fails detect cleanly)
	stubAddr := newSNMPStub(t)
	reg.Reconcile([]config.OLTRuntimeConfig{
		{ID: "auto-olt", Vendor: config.VendorAuto, Host: "127.0.0.1", Port: uint16(stubAddr.Port), Community: "public", BoardPons: map[int]int{1: 4}, BoardPonMap: bp1, MaxConcurrent: 2},
	})
}

func TestRegistry_PowerMonitorTargetsSkipsNilUC(t *testing.T) {
	mr := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer func() { _ = rc.Close() }()

	reg := NewOLTRegistry(&config.Config{}, repository.NewOnuRedisRepo(rc), "")
	reg.entries["nil-uc"] = &OLTEntry{
		OLT: config.OLTRuntimeConfig{ID: "nil-uc", Host: "127.0.0.1"},
		UC:  nil,
	}
	if targets := reg.PowerMonitorTargets(); len(targets) != 0 {
		t.Fatalf("expected nil-UC entry skipped, got %+v", targets)
	}
}
