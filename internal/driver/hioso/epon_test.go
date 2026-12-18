package hioso

import (
	"context"
	"errors"
	"strings"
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

func TestNewEPONDriver_DefaultsAndNilRepo(t *testing.T) {
	if _, err := NewEPONDriver(nil, nil, config.OLTRuntimeConfig{}); err == nil {
		t.Fatal("expected error for nil snmpRepo")
	}

	drv, err := NewEPONDriver(&mockSNMP{}, nil, config.OLTRuntimeConfig{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if drv.Vendor() != config.VendorHiOSO {
		t.Errorf("Vendor() = %q, want %q", drv.Vendor(), config.VendorHiOSO)
	}
	if drv.MaxOnuPerPon() != config.DefaultHiOSOMaxOnuPerPon {
		t.Errorf("MaxOnuPerPon() = %d, want %d", drv.MaxOnuPerPon(), config.DefaultHiOSOMaxOnuPerPon)
	}

	drv128, err := NewEPONDriver(&mockSNMP{}, nil, config.OLTRuntimeConfig{MaxOnuPerPon: 128})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if drv128.MaxOnuPerPon() != 128 {
		t.Errorf("MaxOnuPerPon() = %d, want 128", drv128.MaxOnuPerPon())
	}
}

func TestEPONDriver_ClassifyUplinkPort(t *testing.T) {
	drv, _ := NewEPONDriver(&mockSNMP{}, nil, config.OLTRuntimeConfig{})
	cases := []struct {
		name     string
		wantKind string
		wantOK   bool
	}{
		{"G1", "1G", true},
		{"G4", "1G", true},
		{"XG1", "10G", true},
		{"XG4", "10G", true},
		{"GE01", "1G", true},
		{"XGE01", "10G", true},
		{"Pon-Nni1", "", false},
		{"Pon-Nni4", "", false},
		{"PON1", "", false},
		{"vlan10", "", false},
		{"eth0.1", "", false},
		{"lo0", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		k, ok := drv.ClassifyUplinkPort(tc.name)
		if k != tc.wantKind || ok != tc.wantOK {
			t.Errorf("ClassifyUplinkPort(%q) = (%q,%v), want (%q,%v)", tc.name, k, ok, tc.wantKind, tc.wantOK)
		}
	}
}

func TestEPONDriver_HA7304_FetchListAndDetail(t *testing.T) {
	repo := &mockSNMP{
		walkData: map[string][]gosnmp.SnmpPDU{
			OIDOnuMAC + ".1": {
				{Name: OIDOnuMAC + ".1.1", Value: []byte("020000000001")},
				{Name: OIDOnuMAC + ".1.2", Value: []byte{0xAA, 0xBB, 0xCC, 0xDD, 0xEE, 0x02}},
				{Name: OIDOnuMAC + ".1.3", Value: []byte("11:22:33:44:55:03")},
				// Ghost slot (00:00:00:00:00:00) must be ignored
				{Name: OIDOnuMAC + ".1.4", Value: []byte("000000000000")},
				// Out-of-range ONU ID must be ignored
				{Name: OIDOnuMAC + ".1.65", Value: []byte("11:22:33:44:55:65")},
			},
			OIDOnuName + ".1": {
				{Name: OIDOnuName + ".1.1", Value: []byte("Pelanggan-01")},
				{Name: OIDOnuName + ".1.2", Value: []byte("Pelanggan-02-RxNA")},
				{Name: OIDOnuName + ".1.3", Value: []byte("Pelanggan-03-Off")},
			},
			OIDOnuStatus + ".1": {
				{Name: OIDOnuStatus + ".1.1", Value: 1}, // Online
				{Name: OIDOnuStatus + ".1.2", Value: 1}, // Online even though Rx is "na"
				{Name: OIDOnuStatus + ".1.3", Value: 2}, // Offline
			},
			OIDOnuRxPower + ".1": {
				{Name: OIDOnuRxPower + ".1.1", Value: []byte("-20.36")},
				{Name: OIDOnuRxPower + ".1.2", Value: []byte("na")},
				{Name: OIDOnuRxPower + ".1.3", Value: []byte("na")},
			},
			OIDOnuChipVendor + ".1": {
				{Name: OIDOnuChipVendor + ".1.1", Value: []byte("524c")},
			},
			OIDOnuChipModel + ".1": {
				{Name: OIDOnuChipModel + ".1.1", Value: []byte("9602")},
			},
		},
		getMap: map[string]gosnmp.SnmpPDU{
			// ONU 1: Online with valid Rx & Tx power, chip vendor/model & distance
			OIDOnuName + ".1.1":       {Name: OIDOnuName + ".1.1", Value: []byte("Pelanggan-01")},
			OIDOnuMAC + ".1.1":        {Name: OIDOnuMAC + ".1.1", Value: []byte("020000000001")},
			OIDOnuChipVendor + ".1.1": {Name: OIDOnuChipVendor + ".1.1", Value: []byte("524c")},
			OIDOnuChipModel + ".1.1":  {Name: OIDOnuChipModel + ".1.1", Value: []byte("9602")},
			OIDOnuStatus + ".1.1":     {Name: OIDOnuStatus + ".1.1", Value: 1},
			OIDOnuRxPower + ".1.1":    {Name: OIDOnuRxPower + ".1.1", Value: []byte("-20.36")},
			OIDOnuTxPower + ".1.1":    {Name: OIDOnuTxPower + ".1.1", Value: []byte("2.07")},
			OIDOnuDistance + ".1.1":   {Name: OIDOnuDistance + ".1.1", Value: 1450},

			// ONU 2: Online with Rx "na" -> status MUST remain Online, RXPower == "N/A"
			OIDOnuName + ".1.2":    {Name: OIDOnuName + ".1.2", Value: []byte("Pelanggan-02-RxNA")},
			OIDOnuMAC + ".1.2":     {Name: OIDOnuMAC + ".1.2", Value: []byte{0xAA, 0xBB, 0xCC, 0xDD, 0xEE, 0x02}},
			OIDOnuStatus + ".1.2":  {Name: OIDOnuStatus + ".1.2", Value: 1},
			OIDOnuRxPower + ".1.2": {Name: OIDOnuRxPower + ".1.2", Value: []byte("na")},

			// ONU 3: Offline -> uptime must be "0 days 0 hours 0 minutes 0 seconds"
			OIDOnuName + ".1.3":    {Name: OIDOnuName + ".1.3", Value: []byte("Pelanggan-03-Off")},
			OIDOnuMAC + ".1.3":     {Name: OIDOnuMAC + ".1.3", Value: []byte("11:22:33:44:55:03")},
			OIDOnuStatus + ".1.3":  {Name: OIDOnuStatus + ".1.3", Value: 2},
			OIDOnuRxPower + ".1.3": {Name: OIDOnuRxPower + ".1.3", Value: []byte("na")},

			// ONU 4: Ghost slot with zero MAC -> must return zero struct (404)
			OIDOnuName + ".1.4":   {Name: OIDOnuName + ".1.4", Value: []byte("Ghost")},
			OIDOnuMAC + ".1.4":    {Name: OIDOnuMAC + ".1.4", Value: []byte("000000000000")},
			OIDOnuStatus + ".1.4": {Name: OIDOnuStatus + ".1.4", Value: 2},
		},
	}

	drv, err := NewEPONDriver(repo, nil, config.OLTRuntimeConfig{})
	if err != nil {
		t.Fatalf("NewEPONDriver: %v", err)
	}
	ctx := context.Background()

	// 1. FetchBoardPonONUs
	list, err := drv.FetchBoardPonONUs(ctx, 1, 1)
	if err != nil {
		t.Fatalf("FetchBoardPonONUs: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("list len = %d, want 3", len(list))
	}
	if list[0].ID != 1 || list[0].SerialNumber != "02:00:00:00:00:01" || list[0].RXPower != "-20.36" || list[0].Status != "Online" {
		t.Errorf("ONU 1 mismatch: %+v", list[0])
	}
	// Critical HiOSO invariant: Rx "na" NEVER turns an Online ONU into Offline.
	if list[1].ID != 2 || list[1].Status != "Online" || list[1].RXPower != "N/A" {
		t.Errorf("ONU 2 (Rx 'na' while Online) mismatch: %+v", list[1])
	}
	if list[2].ID != 3 || list[2].Status != "Offline" || list[2].RXPower != "N/A" {
		t.Errorf("ONU 3 (Offline) mismatch: %+v", list[2])
	}

	// 2. FetchONUDetail (Online + valid Rx)
	det1, err := drv.FetchONUDetail(ctx, 1, 1, 1)
	if err != nil {
		t.Fatalf("FetchONUDetail(1): %v", err)
	}
	if det1.Name != "Pelanggan-01" || det1.Description != "Pelanggan-01" || det1.OnuType != "RL/9602" || det1.SerialNumber != "02:00:00:00:00:01" ||
		det1.RXPower != "-20.36" || det1.TXPower != "2.07" || det1.Status != "Online" || det1.GponOpticalDistance != "1450" || det1.IPAddress != "0.0.0.0" {
		t.Errorf("det1 mismatch: %+v", det1)
	}

	// 3. FetchONUDetail (Online + Rx "na")
	det2, err := drv.FetchONUDetail(ctx, 1, 1, 2)
	if err != nil {
		t.Fatalf("FetchONUDetail(2): %v", err)
	}
	if det2.Status != "Online" || det2.RXPower != "N/A" || det2.Uptime != "N/A" {
		t.Errorf("det2 mismatch: %+v", det2)
	}

	// 4. FetchONUDetail (Offline)
	det3, err := drv.FetchONUDetail(ctx, 1, 1, 3)
	if err != nil {
		t.Fatalf("FetchONUDetail(3): %v", err)
	}
	if det3.Status != "Offline" || det3.Uptime != "0 days 0 hours 0 minutes 0 seconds" || det3.RXPower != "N/A" {
		t.Errorf("det3 mismatch: %+v", det3)
	}

	// 5. Empty ONU slot and ghost zero-MAC slot return zero struct (triggers 404)
	emptyDet, err := drv.FetchONUDetail(ctx, 1, 1, 50)
	if err != nil {
		t.Fatalf("FetchONUDetail(50): %v", err)
	}
	if emptyDet.ID != 0 || emptyDet.Name != "" {
		t.Errorf("expected zero struct for empty slot, got %+v", emptyDet)
	}
	ghostDet, err := drv.FetchONUDetail(ctx, 1, 1, 4)
	if err != nil {
		t.Fatalf("FetchONUDetail(4): %v", err)
	}
	if ghostDet.ID != 0 || ghostDet.Name != "" {
		t.Errorf("expected zero struct for ghost 00:00:00:00:00:00 slot, got %+v", ghostDet)
	}

	// 6. FetchOccupiedOnuIDs & FetchOnuSerials
	occ, err := drv.FetchOccupiedOnuIDs(ctx, 1, 1)
	if err != nil {
		t.Fatalf("FetchOccupiedOnuIDs: %v", err)
	}
	if len(occ) != 3 || occ[0] != 1 || occ[1] != 2 || occ[2] != 3 {
		t.Errorf("occupied IDs = %v, want [1 2 3]", occ)
	}

	sns, err := drv.FetchOnuSerials(ctx, 1, 1)
	if err != nil {
		t.Fatalf("FetchOnuSerials: %v", err)
	}
	if len(sns) != 3 || sns[0].SerialNumber != "02:00:00:00:00:01" || sns[0].SerialError {
		t.Errorf("serials mismatch: %+v", sns)
	}
}

func TestEPONDriver_HA7302_FlatLLID128(t *testing.T) {
	repo := &mockSNMP{
		walkData: map[string][]gosnmp.SnmpPDU{
			OIDOnuMAC + ".1": {
				{Name: OIDOnuMAC + ".1.100", Value: []byte("020000000002")},
			},
			OIDOnuName + ".1": {
				{Name: OIDOnuName + ".1.100", Value: []byte("HA7302-LLID-100")},
			},
			OIDOnuStatus + ".1": {
				{Name: OIDOnuStatus + ".1.100", Value: 1},
			},
			OIDOnuRxPower + ".1": {
				{Name: OIDOnuRxPower + ".1.100", Value: []byte("-18.50")},
			},
		},
	}

	drv, err := NewEPONDriver(repo, nil, config.OLTRuntimeConfig{MaxOnuPerPon: 128})
	if err != nil {
		t.Fatalf("NewEPONDriver: %v", err)
	}
	list, err := drv.FetchBoardPonONUs(context.Background(), 1, 1)
	if err != nil {
		t.Fatalf("FetchBoardPonONUs: %v", err)
	}
	if len(list) != 1 || list[0].ID != 100 || list[0].Name != "HA7302-LLID-100" || list[0].RXPower != "-18.50" {
		t.Fatalf("HA7302 flat-LLID ONU 100 mismatch: %+v", list)
	}
}

func TestEPONDriver_ErrorPathsAndHelpers(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("snmp timeout")

	// MAC walk error
	d1, _ := NewEPONDriver(&mockSNMP{walkErr: map[string]error{OIDOnuMAC + ".1": boom}}, nil, config.OLTRuntimeConfig{})
	if _, err := d1.FetchBoardPonONUs(ctx, 1, 1); err == nil {
		t.Error("expected error on MAC walk failure")
	}
	if _, err := d1.FetchOccupiedOnuIDs(ctx, 1, 1); err == nil {
		t.Error("expected error on FetchOccupiedOnuIDs MAC walk failure")
	}
	if _, err := d1.FetchOnuSerials(ctx, 1, 1); err == nil {
		t.Error("expected error on FetchOnuSerials MAC walk failure")
	}

	// Name walk error
	d2, _ := NewEPONDriver(&mockSNMP{walkErr: map[string]error{OIDOnuName + ".1": boom}}, nil, config.OLTRuntimeConfig{})
	if _, err := d2.FetchBoardPonONUs(ctx, 1, 1); err == nil {
		t.Error("expected error on Name walk failure")
	}

	// Status walk error
	d3, _ := NewEPONDriver(&mockSNMP{walkErr: map[string]error{OIDOnuStatus + ".1": boom}}, nil, config.OLTRuntimeConfig{})
	if _, err := d3.FetchBoardPonONUs(ctx, 1, 1); err == nil {
		t.Error("expected error on Status walk failure")
	}

	// Get error
	d4, _ := NewEPONDriver(&mockSNMP{getErr: boom}, nil, config.OLTRuntimeConfig{})
	if _, err := d4.FetchONUDetail(ctx, 1, 1, 1); err == nil {
		t.Error("expected error on Get failure")
	}

	// Name-only ghost rows are not ONUs
	d5, _ := NewEPONDriver(&mockSNMP{
		walkData: map[string][]gosnmp.SnmpPDU{
			OIDOnuName + ".1": {{Name: OIDOnuName + ".1.7", Value: []byte("Only-Name")}},
		},
	}, nil, config.OLTRuntimeConfig{})
	ids, err := d5.FetchOccupiedOnuIDs(ctx, 1, 1)
	if err != nil || len(ids) != 0 {
		t.Errorf("name-only ghost: ids=%v err=%v", ids, err)
	}

	// decodePonOnuSuffix edge cases
	if _, _, ok := decodePonOnuSuffix(".1.3.6.1.4.1.99999.1.1", OIDOnuMAC); ok {
		t.Error("expected false for mismatched prefix")
	}
	if _, _, ok := decodePonOnuSuffix(OIDOnuMAC+".1", OIDOnuMAC); ok {
		t.Error("expected false for single suffix segment")
	}
	if _, _, ok := decodePonOnuSuffix(OIDOnuMAC+".0.1", OIDOnuMAC); ok {
		t.Error("expected false for pon=0")
	}
	if _, _, ok := decodePonOnuSuffix(OIDOnuMAC+".abc.1", OIDOnuMAC); ok {
		t.Error("expected false for non-numeric pon")
	}

	// parseHiOSORxPower & parseHiOSOTxPower edge cases
	for _, raw := range []any{"", "na", "NA", "n/a", "--", 0, "0"} {
		if got := parseHiOSORxPower(raw); got != "" {
			t.Errorf("parseHiOSORxPower(%v) = %q, want empty", raw, got)
		}
		if got := parseHiOSOTxPower(raw); got != "" {
			t.Errorf("parseHiOSOTxPower(%v) = %q, want empty", raw, got)
		}
	}
	if got := parseHiOSORxPower("-21.45"); !strings.EqualFold(got, "-21.45") {
		t.Errorf("parseHiOSORxPower(-21.45) = %q, want -21.45", got)
	}
	if got := parseHiOSOTxPower("2.07"); !strings.EqualFold(got, "2.07") {
		t.Errorf("parseHiOSOTxPower(2.07) = %q, want 2.07", got)
	}

	// formatHiOSOOnuType edge cases
	if got := formatHiOSOOnuType("524c", "9602"); got != "RL/9602" {
		t.Errorf("formatHiOSOOnuType(524c, 9602) = %q, want RL/9602", got)
	}
	if got := formatHiOSOOnuType("0479", "0000"); got != "" {
		t.Errorf("formatHiOSOOnuType(0479, 0000) = %q, want empty", got)
	}
	if got := formatHiOSOOnuType("", "9602"); got != "9602" {
		t.Errorf("formatHiOSOOnuType('', 9602) = %q, want 9602", got)
	}
}

func TestEPONDriver_DetailStatusOnlyIsNotFound(t *testing.T) {
	key := OIDOnuStatus + ".1.7"
	repo := &mockSNMP{getMap: map[string]gosnmp.SnmpPDU{key: {Name: key, Value: 1}}}
	drv, _ := NewEPONDriver(repo, nil, config.OLTRuntimeConfig{})
	det, err := drv.FetchONUDetail(context.Background(), 1, 1, 7)
	if err != nil || det.ID != 0 {
		t.Errorf("status-only slot must be not-found, got %+v err=%v", det, err)
	}
}

func TestMACLessRows(t *testing.T) {
	name := gosnmp.SnmpPDU{Name: OIDOnuName + ".1.7", Value: []byte("ghost")}
	mac := gosnmp.SnmpPDU{Name: OIDOnuMAC + ".1.7", Value: []byte("bad")}
	d, err := NewEPONDriver(&mockSNMP{
		walkData: map[string][]gosnmp.SnmpPDU{OIDOnuName + ".1": {name}, OIDOnuMAC + ".1": {mac}},
		getMap:   map[string]gosnmp.SnmpPDU{name.Name: name, mac.Name: mac},
	}, nil, config.OLTRuntimeConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if rows, err := d.FetchBoardPonONUs(t.Context(), 1, 1); err != nil || len(rows) != 0 {
		t.Errorf("list: %v %v", rows, err)
	}
	if row, err := d.FetchONUDetail(t.Context(), 1, 1, 7); err != nil || row.ID != 0 {
		t.Errorf("detail: %+v %v", row, err)
	}
	if rows, err := d.FetchOccupiedOnuIDs(t.Context(), 1, 1); err != nil || len(rows) != 0 {
		t.Errorf("occupied: %v %v", rows, err)
	}
	if rows, err := d.FetchOnuSerials(t.Context(), 1, 1); err != nil || len(rows) != 0 {
		t.Errorf("serials: %v %v", rows, err)
	}
}
