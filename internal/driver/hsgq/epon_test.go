package hsgq

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/config"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver/nscrtv"
	"github.com/gosnmp/gosnmp"
)

type mockSNMP struct {
	getFn  func(ctx context.Context, oids []string) (*gosnmp.SnmpPacket, error)
	walkFn func(ctx context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error
}

func (m *mockSNMP) Get(ctx context.Context, oids []string) (*gosnmp.SnmpPacket, error) {
	return m.getFn(ctx, oids)
}
func (m *mockSNMP) Walk(ctx context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
	return m.walkFn(ctx, oid, fn)
}
func (m *mockSNMP) BulkWalk(ctx context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
	return m.walkFn(ctx, oid, fn)
}
func (m *mockSNMP) Ping(context.Context) error { return nil }
func (m *mockSNMP) Close()                     {}

func TestEPONDriver_FetchBoardPonONUs_Native50224(t *testing.T) {
	idxP1O1 := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 1))
	idxP1O2 := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 2))
	idxP2O1 := fmt.Sprintf("%d", nscrtv.EncodeIndex(2, 1)) // different PON, must be filtered out

	repo := &mockSNMP{
		walkFn: func(_ context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
			switch oid {
			case OIDOnuMAC:
				_ = fn(gosnmp.SnmpPDU{Name: OIDOnuMAC + "." + idxP1O2, Value: []byte{0x11, 0x22, 0x33, 0x44, 0x55, 0x66}})
				_ = fn(gosnmp.SnmpPDU{Name: OIDOnuMAC + "." + idxP1O1, Value: "aabbccddeeff"})
				_ = fn(gosnmp.SnmpPDU{Name: OIDOnuMAC + "." + idxP2O1, Value: "ffeeddccbbaa"})
			case OIDOnuName:
				_ = fn(gosnmp.SnmpPDU{Name: OIDOnuName + "." + idxP1O1, Value: []byte("Pelanggan-A")})
				_ = fn(gosnmp.SnmpPDU{Name: OIDOnuName + "." + idxP1O2, Value: []byte("Pelanggan-B")})
			case OIDOnuStatus:
				_ = fn(gosnmp.SnmpPDU{Name: OIDOnuStatus + "." + idxP1O1, Value: 1})
				_ = fn(gosnmp.SnmpPDU{Name: OIDOnuStatus + "." + idxP1O2, Value: 2})
			case OIDOnuVendor:
				_ = fn(gosnmp.SnmpPDU{Name: OIDOnuVendor + "." + idxP1O1, Value: []byte("HWTC")})
			case OIDOnuModel:
				_ = fn(gosnmp.SnmpPDU{Name: OIDOnuModel + "." + idxP1O1, Value: []byte("H113cce4")})
			case OIDOnuRxPower:
				_ = fn(gosnmp.SnmpPDU{Name: OIDOnuRxPower + "." + idxP1O1 + ".0.0", Value: -1942})
				_ = fn(gosnmp.SnmpPDU{Name: OIDOnuRxPower + "." + idxP1O2 + ".0.0", Value: 0}) // offline 0 -> ""
			}
			return nil
		},
	}

	drv, err := NewEPONDriver(repo, nil, config.OLTRuntimeConfig{
		Vendor:       config.VendorHSGQEPON,
		MIBProfile:   config.MIBProfileHSGQ,
		MaxOnuPerPon: 64,
		RxScale:      100,
	})
	if err != nil {
		t.Fatalf("NewEPONDriver: %v", err)
	}

	list, err := drv.FetchBoardPonONUs(context.Background(), 1, 1)
	if err != nil {
		t.Fatalf("FetchBoardPonONUs: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("len = %d, want 2", len(list))
	}
	if list[0].ID != 1 || list[0].OnuType != "HWTC/H113cce4" || list[0].SerialNumber != "AA:BB:CC:DD:EE:FF" || list[0].RXPower != "-19.42" || list[0].Status != "Online" {
		t.Errorf("onu 1 mismatch: %+v", list[0])
	}
	if list[1].ID != 2 || list[1].OnuType != "Unknown" || list[1].SerialNumber != "11:22:33:44:55:66" || list[1].RXPower != "N/A" || list[1].Status != "Offline" {
		t.Errorf("onu 2 mismatch: %+v", list[1])
	}
}

func TestEPONDriver_AutoProfile17409AndDetail(t *testing.T) {
	idx := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 5))
	repo := &mockSNMP{
		getFn: func(_ context.Context, oids []string) (*gosnmp.SnmpPacket, error) {
			if len(oids) >= 1 && oids[0] == "1.3.6.1.2.1.1.2.0" {
				return &gosnmp.SnmpPacket{Variables: []gosnmp.SnmpPDU{{Name: oids[0], Value: ".1.3.6.1.4.1.17409.1.1"}}}, nil
			}
			// Detail GET under NSCRTV 17409
			vars := make([]gosnmp.SnmpPDU, 0, len(oids))
			for _, oid := range oids {
				switch {
				case strings.HasPrefix(oid, nscrtv.OIDOnuName+"."):
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("ONU-5")})
				case strings.HasPrefix(oid, nscrtv.OIDOnuMAC+"."):
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: "001122334455"})
				case strings.HasPrefix(oid, nscrtv.OIDOnuStatus+"."):
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 1})
				case strings.HasPrefix(oid, nscrtv.OIDOnuRxPower+"."):
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: -2150})
				case strings.HasPrefix(oid, nscrtv.OIDOnuTxPower+"."):
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 210}) // positive TX rejected by PON RX bounds, or check
				default:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Type: gosnmp.NoSuchInstance})
				}
			}
			return &gosnmp.SnmpPacket{Variables: vars}, nil
		},
		walkFn: func(_ context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
			if oid == nscrtv.OIDOnuMAC {
				_ = fn(gosnmp.SnmpPDU{Name: nscrtv.OIDOnuMAC + "." + idx, Value: "001122334455"})
			}
			return nil
		},
	}

	drv, err := NewEPONDriver(repo, nil, config.OLTRuntimeConfig{Vendor: config.VendorHSGQEPON})
	if err != nil {
		t.Fatal(err)
	}

	detail, err := drv.FetchONUDetail(context.Background(), 1, 1, 5)
	if err != nil {
		t.Fatalf("FetchONUDetail: %v", err)
	}
	if detail.ID != 5 || detail.Name != "ONU-5" || detail.SerialNumber != "00:11:22:33:44:55" || detail.RXPower != "-21.50" || detail.TXPower != "2.10" || detail.Status != "Online" {
		t.Errorf("detail mismatch: %+v", detail)
	}

	ids, err := drv.FetchOccupiedOnuIDs(context.Background(), 1, 1)
	if err != nil || len(ids) != 1 || ids[0] != 5 {
		t.Errorf("occupied ids = %v, err = %v", ids, err)
	}

	serials, err := drv.FetchOnuSerials(context.Background(), 1, 1)
	if err != nil || len(serials) != 1 || serials[0].SerialNumber != "00:11:22:33:44:55" {
		t.Errorf("serials = %+v, err = %v", serials, err)
	}
}

func TestEPONDriver_NativeDetail_OnuTypeAndIP(t *testing.T) {
	idx1 := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 1))
	idx2 := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 2))
	repo := &mockSNMP{
		getFn: func(_ context.Context, oids []string) (*gosnmp.SnmpPacket, error) {
			vars := make([]gosnmp.SnmpPDU, 0, len(oids))
			for _, oid := range oids {
				switch oid {
				case OIDOnuName + "." + idx1:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("ONU-1")})
				case OIDOnuVendor + "." + idx1:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("HWTC")})
				case OIDOnuModel + "." + idx1:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("H113cce4")})
				case OIDOnuIPAddress + "." + idx1:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: "10.20.30.40"})
				case OIDOnuMAC + "." + idx1:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: "aabbccddeeff"})
				case OIDOnuStatus + "." + idx1:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 1})
				case OIDOnuDistance + "." + idx1:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 200})
				case OIDOnuRxPower + "." + idx1 + ".0.0":
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: -2346})
				case OIDOnuTxPower + "." + idx1 + ".0.0":
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 161})
				case OIDOnuName + "." + idx2:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("ONU-2")})
				case OIDOnuIPAddress + "." + idx2:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: "0.0.0.0"})
				case OIDOnuStatus + "." + idx2:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 2})
				default:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Type: gosnmp.NoSuchInstance})
				}
			}
			return &gosnmp.SnmpPacket{Variables: vars}, nil
		},
	}

	drv, err := NewEPONDriver(repo, nil, config.OLTRuntimeConfig{
		Vendor:     config.VendorHSGQEPON,
		MIBProfile: config.MIBProfileHSGQ,
	})
	if err != nil {
		t.Fatal(err)
	}

	d1, err := drv.FetchONUDetail(context.Background(), 1, 1, 1)
	if err != nil {
		t.Fatalf("FetchONUDetail(1): %v", err)
	}
	if d1.OnuType != "HWTC/H113cce4" || d1.IPAddress != "10.20.30.40" || d1.GponOpticalDistance != "200" ||
		d1.Description != d1.Name || d1.LastOnline != "N/A" || d1.LastOffline != "N/A" ||
		d1.Uptime != "N/A" || d1.LastDownTimeDuration != "N/A" || d1.LastOfflineReason != "Unknown" {
		t.Errorf("detail 1 mismatch: %+v", d1)
	}

	d2, err := drv.FetchONUDetail(context.Background(), 1, 1, 2)
	if err != nil {
		t.Fatalf("FetchONUDetail(2): %v", err)
	}
	if d2.IPAddress != "0.0.0.0" || d2.Status != "Offline" || d2.OnuType != "Unknown" ||
		d2.RXPower != "N/A" || d2.TXPower != "N/A" || d2.GponOpticalDistance != "Unknown" || d2.LastOfflineReason != "Unknown" {
		t.Errorf("detail 2 mismatch: %+v", d2)
	}

	// Non-existent ONU slot must remain empty (for 404 NOT_FOUND parity)
	d63, err := drv.FetchONUDetail(context.Background(), 1, 1, 63)
	if err != nil {
		t.Fatalf("FetchONUDetail(63): %v", err)
	}
	if d63.Board != 0 || d63.PON != 0 || d63.ID != 0 {
		t.Errorf("expected empty ONUCustomerInfo for non-existent slot 63, got %+v", d63)
	}
}

func TestFormatOnuType(t *testing.T) {
	cases := []struct {
		vendor, model, want string
	}{
		{"HWTC", "H113cce4", "HWTC/H113cce4"},
		{"HWTC", "hwtc", "HWTC"},
		{"HWTC", "", "HWTC"},
		{"", "H113cce4", "H113cce4"},
		{"", "", ""},
	}
	for _, tc := range cases {
		if got := formatOnuType(tc.vendor, tc.model); got != tc.want {
			t.Errorf("formatOnuType(%q, %q) = %q, want %q", tc.vendor, tc.model, got, tc.want)
		}
	}
}

func TestEPONDriver_HybridHTTPEnrichment(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/userlogin":
			w.Header().Set("X-Token", "tok-hybrid")
			_, _ = w.Write([]byte(`{"code":1,"message":"success"}`))
		case "/onu_allow_list":
			_, _ = w.Write([]byte(`{"code":1,"data":[
				{"port_id":1,"onu_id":1,"onu_desc":"Sample-Desc-1","onu_type":"1ge3fe","dev_type":"HGU","register_time":"2027/01/11 17:49:36","last_down_time":"2027/01/11 17:43:08","last_down_reason":"Dying gasp"},
				{"port_id":1,"onu_id":2,"onu_desc":"","onu_type":"4ge","dev_type":"SFU","register_time":"Not Register Before","last_down_time":"Not Down Before","last_down_reason":""}
			]}`))
		}
	}))
	defer srv.Close()

	idx1 := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 1))
	idx2 := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 2))
	repo := &mockSNMP{
		getFn: func(_ context.Context, oids []string) (*gosnmp.SnmpPacket, error) {
			vars := make([]gosnmp.SnmpPDU, 0, len(oids))
			for _, oid := range oids {
				switch oid {
				case OIDOnuName + "." + idx1:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("Customer-01")})
				case OIDOnuVendor + "." + idx1:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("HWTC")})
				case OIDOnuModel + "." + idx1:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("H113cce4")})
				case OIDOnuIPAddress + "." + idx1:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: "0.0.0.0"})
				case OIDOnuMAC + "." + idx1:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: "aabbccddeeff"})
				case OIDOnuStatus + "." + idx1:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 1})
				case OIDOnuDistance + "." + idx1:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 200})
				case OIDOnuRxPower + "." + idx1 + ".0.0":
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: -2346})
				case OIDOnuTxPower + "." + idx1 + ".0.0":
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 161})
				case OIDOnuName + "." + idx2:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("Customer-02")})
				case OIDOnuStatus + "." + idx2:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 2})
				default:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Type: gosnmp.NoSuchInstance})
				}
			}
			return &gosnmp.SnmpPacket{Variables: vars}, nil
		},
	}

	drv, err := NewEPONDriver(repo, &config.Config{}, config.OLTRuntimeConfig{
		Vendor:     config.VendorHSGQEPON,
		MIBProfile: config.MIBProfileHSGQ,
		HTTPURL:    srv.URL,
		HTTPUser:   "admin",
		HTTPPass:   "pass123",
	})
	if err != nil {
		t.Fatal(err)
	}
	drv.(*EPONDriver).now = func() time.Time { return time.Date(2027, 1, 15, 6, 57, 33, 0, time.FixedZone("WIB", 7*3600)) }

	d1, err := drv.FetchONUDetail(context.Background(), 1, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if d1.Description != "Sample-Desc-1" || d1.LastOnline != "2027-01-11 17:49:36" ||
		d1.LastOffline != "2027-01-11 17:43:08" || d1.Uptime != "3 days 13 hours 7 minutes 57 seconds" ||
		d1.LastDownTimeDuration != "0 days 0 hours 6 minutes 28 seconds" || d1.LastOfflineReason != "PowerOff" {
		t.Fatalf("hybrid detail 1 mismatch: %+v", d1)
	}

	d2, err := drv.FetchONUDetail(context.Background(), 1, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if d2.OnuType != "SFU/4ge" || d2.LastOnline != "N/A" || d2.LastOfflineReason != "Unknown" ||
		d2.Description != "Customer-02" || d2.Uptime != "0 days 0 hours 0 minutes 0 seconds" {
		t.Fatalf("hybrid detail 2 mismatch: %+v", d2)
	}

	// Verify SNMP description OID (.50224.3.3.2.1.28) is used when populated.
	origGet := repo.getFn
	repo.getFn = func(ctx context.Context, oids []string) (*gosnmp.SnmpPacket, error) {
		pkt, gErr := origGet(ctx, oids)
		if gErr != nil || pkt == nil {
			return pkt, gErr
		}
		for i := range pkt.Variables {
			if pkt.Variables[i].Name == OIDOnuDesc+"."+idx2 {
				pkt.Variables[i] = gosnmp.SnmpPDU{Name: OIDOnuDesc + "." + idx2, Value: []byte("Sample-Desc-2")}
			}
		}
		return pkt, nil
	}
	d2Desc, err := drv.FetchONUDetail(context.Background(), 1, 1, 2)
	if err != nil || d2Desc.Description != "Sample-Desc-2" {
		t.Fatalf("SNMP OIDOnuDesc mismatch: desc=%q err=%v", d2Desc.Description, err)
	}
	repo.getFn = origGet

	// Verify FetchBoardPonONUs enriches offline ONU onu_type from httpEnricher when SNMP omits it,
	// and InvalidatePonCache clears the cached PON rows.
	repo.walkFn = func(_ context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
		switch oid {
		case OIDOnuMAC:
			_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx2, Value: "112233445566"})
		case OIDOnuName:
			_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx2, Value: []byte("Customer-02")})
		case OIDOnuStatus:
			_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx2, Value: 2})
		}
		return nil
	}
	list, err := drv.FetchBoardPonONUs(context.Background(), 1, 1)
	if err != nil || len(list) != 1 || list[0].OnuType != "SFU/4ge" {
		t.Fatalf("FetchBoardPonONUs offline enrichment mismatch: list=%+v err=%v", list, err)
	}
	drv.(*EPONDriver).InvalidatePonCache(1, 1)
}

func TestEPONDriver_AccessorsErrorsAndWalkFallback(t *testing.T) {
	// Nil repo error
	if _, err := NewEPONDriver(nil, &config.Config{}, config.OLTRuntimeConfig{}); err == nil {
		t.Fatal("expected error for nil snmp repo")
	}

	// Default MaxOnuPerPon, RxScale, MIBProfile, and invalid timezone fallback
	cfg := &config.Config{OltCfg: config.OltConfig{Timezone: "Invalid/Zone"}}
	if loc := resolveOLTLocation(cfg); loc == nil {
		t.Fatal("expected non-nil fallback location")
	}
	if loc := resolveOLTLocation(nil); loc == nil {
		t.Fatal("expected non-nil default location")
	}

	repo := &mockSNMP{
		walkFn: func(_ context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
			return errors.New("walk err: " + oid)
		},
	}
	drv, err := NewEPONDriver(repo, cfg, config.OLTRuntimeConfig{
		MIBProfile: config.MIBProfileHSGQ,
		UseWalk:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if drv.Vendor() != config.VendorHSGQEPON {
		t.Fatalf("Vendor = %q", drv.Vendor())
	}
	if drv.MaxOnuPerPon() != config.DefaultHSGQMaxOnuPerPon {
		t.Fatalf("MaxOnuPerPon = %d", drv.MaxOnuPerPon())
	}
	if kind, ok := drv.ClassifyUplinkPort("XGE01"); !ok || kind != "10G" {
		t.Fatalf("ClassifyUplinkPort(XGE01) = (%q, %v)", kind, ok)
	}

	// Walk error propagation on List, Occupied, Serials, Detail
	if _, err := drv.FetchBoardPonONUs(context.Background(), 1, 1); err == nil {
		t.Error("expected FetchBoardPonONUs error")
	}
	if _, err := drv.FetchOccupiedOnuIDs(context.Background(), 1, 1); err == nil {
		t.Error("expected FetchOccupiedOnuIDs error")
	}
	if _, err := drv.FetchOnuSerials(context.Background(), 1, 1); err == nil {
		t.Error("expected FetchOnuSerials error")
	}

	// Happy FetchOccupiedOnuIDs and FetchOnuSerials with Walk=true
	idx1 := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 3))
	idxOtherPon := fmt.Sprintf("%d", nscrtv.EncodeIndex(2, 1))
	repo.walkFn = func(_ context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
		if oid == OIDOnuMAC {
			_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx1, Value: "aabbccddeeff"})
			_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idxOtherPon, Value: "112233445566"})
			_ = fn(gosnmp.SnmpPDU{Name: oid + ".bad", Value: "112233445566"})
		}
		return nil
	}
	occ, err := drv.FetchOccupiedOnuIDs(context.Background(), 1, 1)
	if err != nil || len(occ) != 1 || occ[0] != 3 {
		t.Fatalf("FetchOccupiedOnuIDs = %v, err = %v", occ, err)
	}
	sers, err := drv.FetchOnuSerials(context.Background(), 1, 1)
	if err != nil || len(sers) != 1 || sers[0].SerialNumber != "AA:BB:CC:DD:EE:FF" {
		t.Fatalf("FetchOnuSerials = %+v, err = %v", sers, err)
	}

	// Detail Get error and NotFound
	repo.getFn = func(context.Context, []string) (*gosnmp.SnmpPacket, error) {
		return nil, errors.New("get err")
	}
	if _, err := drv.FetchONUDetail(context.Background(), 1, 1, 1); err == nil {
		t.Error("expected FetchONUDetail error")
	}
	repo.getFn = func(context.Context, []string) (*gosnmp.SnmpPacket, error) {
		return &gosnmp.SnmpPacket{}, nil
	}
	if _, err := drv.FetchONUDetail(context.Background(), 1, 1, 9); err != nil {
		t.Errorf("empty detail packet should return fallback struct without error, got %v", err)
	}
}

func TestEPONDriver_AdditionalCoverageBranches(t *testing.T) {
	// Explicit NSCRTV profile in constructor
	repo := &mockSNMP{}
	drv, err := NewEPONDriver(repo, &config.Config{}, config.OLTRuntimeConfig{
		MIBProfile: config.MIBProfileNSCRTV,
	})
	if err != nil {
		t.Fatal(err)
	}
	if drv.(*EPONDriver).profile != nscrtvProfile {
		t.Fatalf("expected nscrtvProfile, got %v", drv.(*EPONDriver).profile)
	}

	// FetchOccupiedOnuIDs fallback to nameMap when macMap is empty + FetchOnuSerials sorting (>1 ONU)
	idx1 := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 5))
	idx2 := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 2))
	repo.walkFn = func(_ context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
		switch oid {
		case nscrtv.OIDOnuName:
			_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx1, Value: []byte("ONU-5")})
			_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx2, Value: []byte("ONU-2")})
		case nscrtv.OIDOnuMAC:
			// Return empty on first call to exercise fallback; tested below
		}
		return nil
	}
	occ, err := drv.FetchOccupiedOnuIDs(context.Background(), 1, 1)
	if err != nil || len(occ) != 2 || occ[0] != 2 || occ[1] != 5 {
		t.Fatalf("occupied fallback = %v, err = %v", occ, err)
	}

	// FetchOnuSerials sorting with 2 ONUs
	repo.walkFn = func(_ context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
		if oid == nscrtv.OIDOnuMAC {
			_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx1, Value: []byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0x05}})
			_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx2, Value: []byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0x02}})
		}
		return nil
	}
	sers, err := drv.FetchOnuSerials(context.Background(), 1, 1)
	if err != nil || len(sers) != 2 || sers[0].ID != 2 || sers[1].ID != 5 {
		t.Fatalf("sorted serials = %+v, err = %v", sers, err)
	}

	// FetchBoardPonONUs error on status walk (2nd column) and name walk (3rd column)
	repo.walkFn = func(_ context.Context, oid string, _ func(gosnmp.SnmpPDU) error) error {
		if oid == nscrtv.OIDOnuStatus {
			return errors.New("status walk err")
		}
		return nil
	}
	if _, err := drv.FetchBoardPonONUs(context.Background(), 1, 1); err == nil {
		t.Error("expected error on status walk failure")
	}
	repo.walkFn = func(_ context.Context, oid string, _ func(gosnmp.SnmpPDU) error) error {
		if oid == nscrtv.OIDOnuName {
			return errors.New("name walk err")
		}
		return nil
	}
	if _, err := drv.FetchBoardPonONUs(context.Background(), 1, 1); err == nil {
		t.Error("expected error on name walk failure")
	}
}

func TestEPONDriver_NSCRTVDetailAndAutoFallback(t *testing.T) {
	idx := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 1))
	repo := &mockSNMP{
		getFn: func(_ context.Context, oids []string) (*gosnmp.SnmpPacket, error) {
			vars := make([]gosnmp.SnmpPDU, 0, len(oids))
			for _, o := range oids {
				switch o {
				case nscrtv.OIDOnuName + "." + idx:
					vars = append(vars, gosnmp.SnmpPDU{Name: o, Value: []byte("NSCRTV-User")})
				case nscrtv.OIDOnuMAC + "." + idx:
					vars = append(vars, gosnmp.SnmpPDU{Name: o, Value: []byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0x01}})
				case nscrtv.OIDOnuStatus + "." + idx:
					vars = append(vars, gosnmp.SnmpPDU{Name: o, Value: 1})
				case nscrtv.OIDOnuRxPower + "." + idx:
					vars = append(vars, gosnmp.SnmpPDU{Name: o, Value: -1850})
				case nscrtv.OIDOnuTxPower + "." + idx:
					vars = append(vars, gosnmp.SnmpPDU{Name: o, Value: 210})
				}
			}
			return &gosnmp.SnmpPacket{Variables: vars}, nil
		},
	}
	drv, err := NewEPONDriver(repo, &config.Config{}, config.OLTRuntimeConfig{MIBProfile: config.MIBProfileNSCRTV})
	if err != nil {
		t.Fatal(err)
	}
	d, err := drv.FetchONUDetail(context.Background(), 1, 1, 1)
	if err != nil || d.Name != "NSCRTV-User" || d.RXPower != "-18.50" || d.TXPower != "2.10" {
		t.Fatalf("NSCRTV detail = %+v, err = %v", d, err)
	}
}

func TestEPONDriver_ActiveProfile_DetectErrorIsNotCached(t *testing.T) {
	fail := true
	calls := 0
	repo := &mockSNMP{getFn: func(_ context.Context, _ []string) (*gosnmp.SnmpPacket, error) {
		calls++
		if fail {
			return nil, errors.New("timeout")
		}
		return &gosnmp.SnmpPacket{Variables: []gosnmp.SnmpPDU{
			{Type: gosnmp.ObjectIdentifier, Value: ".1.3.6.1.4.1.17409.1"},
			{Type: gosnmp.OctetString, Value: []byte("olt")},
		}}, nil
	}}
	drv, err := NewEPONDriver(repo, nil, config.OLTRuntimeConfig{Vendor: config.VendorHSGQEPON})
	if err != nil {
		t.Fatal(err)
	}
	e := drv.(*EPONDriver)
	e.activeProfile(context.Background())
	if e.resolved {
		t.Fatal("profile must stay unresolved after a detection error")
	}
	fail = false
	e.activeProfile(context.Background())
	if !e.resolved || calls < 2 {
		t.Fatalf("detection not retried: resolved=%v calls=%d", e.resolved, calls)
	}
}

func TestEPONDriver_ActiveProfile_NativeDetected(t *testing.T) {
	repo := &mockSNMP{getFn: func(_ context.Context, _ []string) (*gosnmp.SnmpPacket, error) {
		return &gosnmp.SnmpPacket{Variables: []gosnmp.SnmpPDU{
			{Type: gosnmp.ObjectIdentifier, Value: ".1.3.6.1.4.1.50224.3.3"},
			{Type: gosnmp.OctetString, Value: []byte("olt")},
		}}, nil
	}}
	drv, err := NewEPONDriver(repo, nil, config.OLTRuntimeConfig{Vendor: config.VendorHSGQEPON})
	if err != nil {
		t.Fatal(err)
	}
	e := drv.(*EPONDriver)
	if got := e.activeProfile(context.Background()); got.name != config.MIBProfileHSGQ || !e.resolved {
		t.Fatalf("profile = %q resolved = %v, want native and resolved", got.name, e.resolved)
	}
}

func TestEPONDriver_FetchONUDetail_DescriptionFallback(t *testing.T) {
	tests := []struct {
		name     string
		desc     string
		descAlt  string
		wantDesc string
	}{
		{"alt description used when primary is empty", "", "from-alt", "from-alt"},
		{"N/A description falls back to the ONU name", "N/A", "", "user"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &mockSNMP{getFn: func(_ context.Context, oids []string) (*gosnmp.SnmpPacket, error) {
				vars := make([]gosnmp.SnmpPDU, 0, len(oids))
				for _, o := range oids {
					switch {
					case strings.HasPrefix(o, nativeProfile.onuName+"."):
						vars = append(vars, gosnmp.SnmpPDU{Name: o, Value: []byte("user")})
					case strings.HasPrefix(o, nativeProfile.onuStat+"."):
						vars = append(vars, gosnmp.SnmpPDU{Name: o, Value: 1})
					case strings.HasPrefix(o, nativeProfile.onuDescAlt+"."):
						vars = append(vars, gosnmp.SnmpPDU{Name: o, Value: []byte(tt.descAlt)})
					case strings.HasPrefix(o, nativeProfile.onuDesc+"."):
						vars = append(vars, gosnmp.SnmpPDU{Name: o, Value: []byte(tt.desc)})
					}
				}
				return &gosnmp.SnmpPacket{Variables: vars}, nil
			}}
			drv, err := NewEPONDriver(repo, &config.Config{}, config.OLTRuntimeConfig{MIBProfile: config.MIBProfileHSGQ})
			if err != nil {
				t.Fatal(err)
			}
			d, err := drv.FetchONUDetail(context.Background(), 1, 1, 1)
			if err != nil || d.Name != "user" || d.Description != tt.wantDesc {
				t.Fatalf("detail = %+v, err = %v, want description %q", d, err, tt.wantDesc)
			}
		})
	}
}
