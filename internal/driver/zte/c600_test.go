package zte

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/config"
	"github.com/gosnmp/gosnmp"
)

type mockSNMP struct {
	walkData map[string][]gosnmp.SnmpPDU
	walkErr  map[string]error
	getMap   map[string]gosnmp.SnmpPDU
	getErr   error
}

func (m *mockSNMP) Get(_ context.Context, oids []string) (*gosnmp.SnmpPacket, error) {
	if m.getErr != nil {
		return nil, m.getErr
	}
	vars := make([]gosnmp.SnmpPDU, 0, len(oids))
	for _, oid := range oids {
		if pdu, ok := m.getMap[oid]; ok {
			vars = append(vars, pdu)
		} else {
			vars = append(vars, gosnmp.SnmpPDU{Name: oid, Type: gosnmp.NoSuchInstance})
		}
	}
	return &gosnmp.SnmpPacket{Variables: vars}, nil
}

func (m *mockSNMP) Walk(ctx context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
	return m.BulkWalk(ctx, oid, fn)
}

func (m *mockSNMP) BulkWalk(_ context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
	if err, ok := m.walkErr[oid]; ok {
		return err
	}
	for _, pdu := range m.walkData[oid] {
		if err := fn(pdu); err != nil {
			return err
		}
	}
	return nil
}

func (m *mockSNMP) Ping(context.Context) error { return nil }
func (m *mockSNMP) Close()                     {}

func TestEncodeC600IfIndex_And_NewDriver(t *testing.T) {
	// Live-verified proof from SMARTOLT_ZTE_C600_GUIDE.md §2: gpon_olt-1/3/1 => 285278977 (0x11010301)
	if got := EncodeC600IfIndex(3, 1); got != 285278977 {
		t.Fatalf("EncodeC600IfIndex(3, 1) = %d (0x%x), want 285278977 (0x11010301)", got, got)
	}
	if _, err := NewC600Driver(nil, nil, config.OLTRuntimeConfig{}); err == nil {
		t.Fatal("expected error for nil snmpRepo")
	}
	drv, err := NewC600Driver(&mockSNMP{}, nil, config.OLTRuntimeConfig{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if drv.Vendor() != config.VendorZTEC600 || drv.MaxOnuPerPon() != config.DefaultZTEC600MaxOnuPerPon {
		t.Fatalf("vendor=%q maxOnu=%d", drv.Vendor(), drv.MaxOnuPerPon())
	}
}

func TestC600Driver_ClassifyUplinkPort(t *testing.T) {
	drv, _ := NewC600Driver(&mockSNMP{}, nil, config.OLTRuntimeConfig{})
	cases := []struct {
		name     string
		wantKind string
		wantOK   bool
	}{
		{"xgei-1/10/1", "10G", true},
		{"gei-1/10/2", "1G", true},
		{"xgei_1/19/1", "10G", true},
		{"gpon_olt-1/3/1", "", false},
		{"gpon_onu-1/3/1:1", "", false},
		{"vport-1/3/1.1:1", "", false},
		{"vlan10", "", false},
		{"lo0", "", false},
	}
	for _, tc := range cases {
		k, ok := drv.ClassifyUplinkPort(tc.name)
		if k != tc.wantKind || ok != tc.wantOK {
			t.Errorf("ClassifyUplinkPort(%q) = (%q,%v), want (%q,%v)", tc.name, k, ok, tc.wantKind, tc.wantOK)
		}
	}
}

func TestC600Driver_FetchListDetailOccupiedAndSerials(t *testing.T) {
	ifIdx := EncodeC600IfIndex(3, 1) // 285278977
	scoped := func(base string) string { return fmt.Sprintf("%s.%d", base, ifIdx) }

	repo := &mockSNMP{
		walkData: map[string][]gosnmp.SnmpPDU{
			scoped(OIDC600OnuType): {
				{Name: scoped(OIDC600OnuType) + ".1", Value: []byte("F620IBV9.3.11")},
				{Name: scoped(OIDC600OnuType) + ".3", Value: []byte("F609V5.3")},
			},
			scoped(OIDC600OnuSN): {
				{Name: scoped(OIDC600OnuSN) + ".1", Value: []byte{'Z', 'T', 'E', 'G', 0x00, 0x00, 0x00, 0x01}},
				{Name: scoped(OIDC600OnuSN) + ".3", Value: []byte{'H', 'W', 'T', 'C', 0x11, 0x22, 0x33, 0x44}},
			},
			scoped(OIDC600OnuName): {
				{Name: scoped(OIDC600OnuName) + ".1", Value: []byte("Pelanggan-C600-1")},
				{Name: scoped(OIDC600OnuName) + ".3", Value: []byte("Pelanggan-C600-LOS")},
			},
			scoped(OIDC600OnuPhase): {
				{Name: scoped(OIDC600OnuPhase) + ".1", Value: 4}, // Working -> Online
				{Name: scoped(OIDC600OnuPhase) + ".3", Value: 2}, // LOS
			},
			scoped(OIDC600OnuRxPower): {
				{Name: scoped(OIDC600OnuRxPower) + ".1.1", Value: 6227},  // 6227*0.002-30 = -17.55
				{Name: scoped(OIDC600OnuRxPower) + ".3.1", Value: 65535}, // sentinel -> N/A
			},
			scoped(OIDC600OnuRxPower) + ".1": {
				{Name: scoped(OIDC600OnuRxPower) + ".1.1", Value: 6227},
			},
			scoped(OIDC600OnuRxPower) + ".3": {
				{Name: scoped(OIDC600OnuRxPower) + ".3.1", Value: 65535},
			},
		},
		getMap: map[string]gosnmp.SnmpPDU{
			scoped(OIDC600OnuType) + ".1":     {Name: scoped(OIDC600OnuType) + ".1", Value: []byte("F620IBV9.3.11")},
			scoped(OIDC600OnuSN) + ".1":       {Name: scoped(OIDC600OnuSN) + ".1", Value: []byte{'Z', 'T', 'E', 'G', 0x00, 0x00, 0x00, 0x01}},
			scoped(OIDC600OnuName) + ".1":     {Name: scoped(OIDC600OnuName) + ".1", Value: []byte("Pelanggan-C600-1")},
			scoped(OIDC600OnuDesc) + ".1":     {Name: scoped(OIDC600OnuDesc) + ".1", Value: []byte("zone_utara_pelanggan1")},
			scoped(OIDC600OnuPhase) + ".1":    {Name: scoped(OIDC600OnuPhase) + ".1", Value: 4},
			scoped(OIDC600OnuDistance) + ".1": {Name: scoped(OIDC600OnuDistance) + ".1", Value: 980},

			scoped(OIDC600OnuType) + ".3":  {Name: scoped(OIDC600OnuType) + ".3", Value: []byte("F609V5.3")},
			scoped(OIDC600OnuSN) + ".3":    {Name: scoped(OIDC600OnuSN) + ".3", Value: []byte{'H', 'W', 'T', 'C', 0x11, 0x22, 0x33, 0x44}},
			scoped(OIDC600OnuName) + ".3":  {Name: scoped(OIDC600OnuName) + ".3", Value: []byte("Pelanggan-C600-LOS")},
			scoped(OIDC600OnuPhase) + ".3": {Name: scoped(OIDC600OnuPhase) + ".3", Value: 2},
		},
	}

	drv, _ := NewC600Driver(repo, nil, config.OLTRuntimeConfig{})
	ctx := context.Background()

	list, err := drv.FetchBoardPonONUs(ctx, 3, 1)
	if err != nil || len(list) != 2 {
		t.Fatalf("FetchBoardPonONUs: len=%d err=%v", len(list), err)
	}
	if list[0].ID != 1 || list[0].SerialNumber != "ZTEG00000001" || list[0].RXPower != "-17.55" || list[0].Status != "Online" {
		t.Errorf("C600 ONU 1 mismatch: %+v", list[0])
	}
	if list[1].ID != 3 || list[1].RXPower != "N/A" || list[1].Status != "LOS" {
		t.Errorf("C600 ONU 3 mismatch: %+v", list[1])
	}

	det1, err := drv.FetchONUDetail(ctx, 3, 1, 1)
	if err != nil {
		t.Fatalf("FetchONUDetail(1): %v", err)
	}
	if det1.Name != "Pelanggan-C600-1" || det1.Description != "zone_utara_pelanggan1" || det1.SerialNumber != "ZTEG00000001" ||
		det1.RXPower != "-17.55" || det1.Status != "Online" || det1.GponOpticalDistance != "980" {
		t.Errorf("det1 mismatch: %+v", det1)
	}

	det3, err := drv.FetchONUDetail(ctx, 3, 1, 3)
	if err != nil {
		t.Fatalf("FetchONUDetail(3): %v", err)
	}
	if det3.Status != "LOS" || det3.LastOfflineReason != "LOS" || det3.Uptime != "0 days 0 hours 0 minutes 0 seconds" || det3.RXPower != "N/A" {
		t.Errorf("det3 mismatch: %+v", det3)
	}

	emptyDet, err := drv.FetchONUDetail(ctx, 3, 1, 50)
	if err != nil || emptyDet.ID != 0 {
		t.Errorf("expected zero struct for empty slot, got %+v err=%v", emptyDet, err)
	}

	occ, err := drv.FetchOccupiedOnuIDs(ctx, 3, 1)
	if err != nil || len(occ) != 2 || occ[0] != 1 || occ[1] != 3 {
		t.Errorf("occupied = %v err=%v", occ, err)
	}

	sns, err := drv.FetchOnuSerials(ctx, 3, 1)
	if err != nil || len(sns) != 2 || sns[0].SerialNumber != "ZTEG00000001" {
		t.Errorf("serials = %+v err=%v", sns, err)
	}
}

func TestC600Driver_PhaseRxAndErrorPaths(t *testing.T) {
	phaseCases := []struct {
		raw        any
		wantStatus string
		wantReason string
	}{
		{4, "Online", "Unknown"},
		{2, "LOS", "LOS"},
		{5, "Dying Gasp", "DyingGasp"},
		{7, "Offline", "OffLine"},
		{99, "Unknown", "Unknown"},
		{"bad", "Unknown", "Unknown"},
	}
	for _, tc := range phaseCases {
		st, rs := decodeC600Phase(tc.raw)
		if st != tc.wantStatus || rs != tc.wantReason {
			t.Errorf("decodeC600Phase(%v) = (%q,%q), want (%q,%q)", tc.raw, st, rs, tc.wantStatus, tc.wantReason)
		}
	}

	if got := formatC600RxPower(5340); got != "-19.32" {
		t.Errorf("formatC600RxPower(5340) = %q, want -19.32", got)
	}
	if got := formatC600RxPower(65535); got != "" {
		t.Errorf("formatC600RxPower(65535) = %q, want empty", got)
	}

	ctx := context.Background()
	boom := errors.New("timeout")
	ifIdx := EncodeC600IfIndex(3, 1)
	scopedType := fmt.Sprintf("%s.%d", OIDC600OnuType, ifIdx)
	dErr, _ := NewC600Driver(&mockSNMP{walkErr: map[string]error{scopedType: boom}, getErr: boom}, nil, config.OLTRuntimeConfig{})
	if _, err := dErr.FetchBoardPonONUs(ctx, 3, 1); err == nil {
		t.Error("expected walk error")
	}
	if _, err := dErr.FetchONUDetail(ctx, 3, 1, 1); err == nil {
		t.Error("expected get error")
	}
	if _, err := dErr.FetchOccupiedOnuIDs(ctx, 3, 1); err == nil {
		t.Error("expected occupied walk error")
	}
}

func TestC600Driver_EdgeCasesAndWalkErrors(t *testing.T) {
	if _, ok := extractFirstSuffixInt(".1.2.3", ".1.2.3"); ok {
		t.Error("empty suffix should return false")
	}
	if _, ok := extractFirstSuffixInt(".1.2.3.bad", ".1.2.3"); ok {
		t.Error("non-int suffix should return false")
	}
	if got := formatC600RxPower("not-int"); got != "" {
		t.Errorf("formatC600RxPower(non-int) = %q, want empty", got)
	}

	ifIdx := EncodeC600IfIndex(3, 1)
	scoped := func(base string) string { return fmt.Sprintf("%s.%d", base, ifIdx) }
	errRepo := &mockSNMP{
		walkErr: map[string]error{
			scoped(OIDC600OnuType):  errors.New("walk err"),
			scoped(OIDC600OnuSN):    errors.New("walk err"),
			scoped(OIDC600OnuName):  errors.New("walk err"),
			scoped(OIDC600OnuPhase): errors.New("walk err"),
		},
	}
	drv, err := NewC600Driver(errRepo, &config.Config{}, config.OLTRuntimeConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := drv.ClassifyUplinkPort("vport-1/3/1.1"); ok {
		t.Error("vport should not classify as uplink")
	}
	if _, err := drv.FetchBoardPonONUs(context.Background(), 3, 1); err == nil {
		t.Error("expected FetchBoardPonONUs error")
	}
	if _, err := drv.FetchOccupiedOnuIDs(context.Background(), 3, 1); err == nil {
		t.Error("expected FetchOccupiedOnuIDs error")
	}
	if _, err := drv.FetchOnuSerials(context.Background(), 3, 1); err == nil {
		t.Error("expected FetchOnuSerials error")
	}
}

func TestC600Driver_RemainingBranches(t *testing.T) {
	ifIdx := EncodeC600IfIndex(3, 1)
	scoped := func(base string) string { return fmt.Sprintf("%s.%d", base, ifIdx) }

	// Out-of-range raw Rx power
	if got := formatC600RxPower(99999); got != "" {
		t.Errorf("formatC600RxPower(99999) = %q, want empty", got)
	}

	// DefaultClassifyUplinkPort fallback + SN/Name walk errors + Get error + Occupied fallback
	drv, _ := NewC600Driver(&mockSNMP{
		walkErr: map[string]error{scoped(OIDC600OnuSN): errors.New("sn err")},
	}, &config.Config{}, config.OLTRuntimeConfig{})
	if _, ok := drv.ClassifyUplinkPort("sfp1"); !ok {
		t.Error("sfp1 should fallback to DefaultClassifyUplinkPort")
	}
	if _, err := drv.FetchBoardPonONUs(context.Background(), 3, 1); err == nil {
		t.Error("expected SN walk error")
	}

	phaseErrDrv, _ := NewC600Driver(&mockSNMP{
		walkErr: map[string]error{scoped(OIDC600OnuPhase): errors.New("phase err")},
	}, &config.Config{}, config.OLTRuntimeConfig{})
	if _, err := phaseErrDrv.FetchBoardPonONUs(context.Background(), 3, 1); err == nil {
		t.Error("expected Phase walk error")
	}

	getErrDrv, _ := NewC600Driver(&mockSNMP{getErr: errors.New("get err")}, &config.Config{}, config.OLTRuntimeConfig{})
	if _, err := getErrDrv.FetchONUDetail(context.Background(), 3, 1, 1); err == nil {
		t.Error("expected Get error on detail")
	}

	occFallbackDrv, _ := NewC600Driver(&mockSNMP{
		walkData: map[string][]gosnmp.SnmpPDU{
			scoped(OIDC600OnuSN): {
				{Name: scoped(OIDC600OnuSN) + ".4", Value: []byte("ZTEG\x01\x02\x03\x04")},
			},
		},
	}, &config.Config{}, config.OLTRuntimeConfig{})
	if occ, err := occFallbackDrv.FetchOccupiedOnuIDs(context.Background(), 3, 1); err != nil || len(occ) != 1 || occ[0] != 4 {
		t.Fatalf("occupied fallback = %v, err = %v", occ, err)
	}
}

func TestC600Driver_DetailPhaseOnlyMatchesList(t *testing.T) {
	key := fmt.Sprintf("%s.%d.5", OIDC600OnuPhase, EncodeC600IfIndex(3, 1))
	repo := &mockSNMP{getMap: map[string]gosnmp.SnmpPDU{key: {Name: key, Value: 4}}}
	drv, _ := NewC600Driver(repo, nil, config.OLTRuntimeConfig{})
	det, err := drv.FetchONUDetail(context.Background(), 3, 1, 5)
	if err != nil || det.ID != 5 || det.Status != "Online" {
		t.Errorf("phase-only slot must match list, got %+v err=%v", det, err)
	}
}

func TestC600OccupiedPartialInventory(t *testing.T) {
	suffix := fmt.Sprintf(".%d", EncodeC600IfIndex(3, 1))
	m := &mockSNMP{walkData: map[string][]gosnmp.SnmpPDU{}}
	for i, col := range []string{OIDC600OnuType, OIDC600OnuSN, OIDC600OnuPhase} {
		k := col + suffix
		m.walkData[k] = []gosnmp.SnmpPDU{{Name: fmt.Sprintf("%s.%d", k, i+1), Value: 1}}
	}
	d := &C600Driver{snmpRepo: m, maxOnuPerPon: 128}
	ids, err := d.FetchOccupiedOnuIDs(context.Background(), 3, 1)
	if err != nil || fmt.Sprint(ids) != "[1 2 3]" {
		t.Fatalf("ids=%v err=%v", ids, err)
	}
	m.walkData = nil
	m.walkErr = map[string]error{OIDC600OnuSN + suffix: context.DeadlineExceeded}
	if _, err := d.FetchOccupiedOnuIDs(context.Background(), 3, 1); err == nil {
		t.Fatal("timeout reported as free")
	}
}
