package driver

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/config"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/repository"
	"github.com/gosnmp/gosnmp"
)

func TestFormatMAC(t *testing.T) {
	tests := []struct {
		name string
		in   any
		want string
	}{
		{"6-byte slice", []byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}, "AA:BB:CC:DD:EE:FF"},
		{"hex no separator", "aabbccddeeff", "AA:BB:CC:DD:EE:FF"},
		{"colon lowercase", "aa:bb:cc:dd:ee:ff", "AA:BB:CC:DD:EE:FF"},
		{"dash delimited", "aa-bb-cc-dd-ee-ff", "AA:BB:CC:DD:EE:FF"},
		{"string bytes", []byte("00:11:22:33:44:55\x00"), "00:11:22:33:44:55"},
		{"too short", "aabbcc", ""},
		{"invalid char", "zz:bb:cc:dd:ee:ff", ""},
		{"nil", nil, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := FormatMAC(tc.in); got != tc.want {
				t.Errorf("FormatMAC(%v) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestFormatOpticalPower(t *testing.T) {
	tests := []struct {
		name  string
		raw   any
		scale float64
		want  string
	}{
		{"centi-dBm int", -1942, 100, "-19.42"},
		{"deci-dBm int", -195, 10, "-19.50"},
		{"string dBm", "-21.35 dBm", 100, "-21.35"},
		{"zero rejected", 0, 100, ""},
		{"positive rejected", 120, 100, ""},
		{"too low rejected", -6500, 100, ""},
		{"dash string rejected", "--", 100, ""},
		{"raw -1 sentinel rejected", -1, 100, ""},
		{"-40 dBm floor sentinel rejected", -4000, 100, ""},
		{"-40 dBm floor at deci scale rejected", -400, 10, ""},
		{"-40 dBm floor at milli scale rejected", -40000, 1000, ""},
		{"65535 sentinel rejected", 65535, 100, ""},
		{"na string rejected", "na", 100, ""},
		{"N/A string rejected", "N/A", 100, ""},
		{"-40.00 string rejected", "-40.00", 100, ""},
		{"just above floor accepted", -3999, 100, "-39.99"},
		{"raw offline sentinel at milli scale", -4000, 1000, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := FormatOpticalPower(tc.raw, tc.scale); got != tc.want {
				t.Errorf("FormatOpticalPower(%v, %v) = %q, want %q", tc.raw, tc.scale, got, tc.want)
			}
		})
	}
}

func TestNormalizeStatus(t *testing.T) {
	cases := []struct {
		in   any
		want string
	}{
		{1, "Online"},
		{2, "Offline"},
		{0, "Offline"},
		{3, "LOS"},
		{4, "Dying Gasp"},
		{5, "Auth Failed"},
		{99, "Unknown"},
		{"up", "Online"},
		{"online", "Online"},
		{"deregistered", "Offline"},
		{"DyingGasp", "Dying Gasp"},
		{"LOS", "LOS"},
		{"closed", "Unknown"},
		{nil, "Unknown"},
	}
	for _, tc := range cases {
		if got := NormalizeStatus(tc.in); got != tc.want {
			t.Errorf("NormalizeStatus(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestDetectVendorFromSysObjectID(t *testing.T) {
	tests := []struct {
		oid         string
		wantVendor  string
		wantProfile string
		wantSupp    bool
	}{
		{".1.3.6.1.4.1.3902.1082", config.VendorZTE, "", true},
		{".1.3.6.1.4.1.3902.1082.1001.600.1.1", config.VendorZTEC600, "", true},
		{".1.3.6.1.4.1.3902.1082.1001.620.1.1", config.VendorZTEC600, "", true},
		{"1.3.6.1.4.1.50224.1.1", config.VendorHSGQEPON, config.MIBProfileHSGQ, true},
		{".1.3.6.1.4.1.17409.2.3", config.VendorHSGQEPON, config.MIBProfileNSCRTV, true},
		{".1.3.6.1.4.1.34592.1", config.VendorCDataGPON, "", true},
		{".1.3.6.1.4.1.25355.1", config.VendorHiOSO, "", true},
		{".1.3.6.1.4.1.2011.2.1", "huawei", "", false},
		{".1.3.6.1.4.1.99999.1", "unknown", "", false},
	}
	for _, tc := range tests {
		v, p, s := DetectVendorFromSysObjectID(tc.oid)
		if v != tc.wantVendor || p != tc.wantProfile || s != tc.wantSupp {
			t.Errorf("DetectVendorFromSysObjectID(%q) = (%q,%q,%v), want (%q,%q,%v)",
				tc.oid, v, p, s, tc.wantVendor, tc.wantProfile, tc.wantSupp)
		}
	}
}

func TestDefaultClassifyUplinkPort(t *testing.T) {
	cases := []struct {
		name     string
		wantKind string
		wantOK   bool
	}{
		{"xgei_1/19/1", "10G", true},
		{"gei_1/3/1", "1G", true},
		{"XGigabitEthernet0/0/1", "10G", true},
		{"GigabitEthernet0/1", "1G", true},
		{"ge0/1", "1G", true},
		{"xge0/1", "10G", true},
		{"GE01", "1G", true},
		{"XGE01", "10G", true},
		{"PON01", "", false},
		{"GERRY", "", false},
		{"ETHAN", "", false},
		{"Customer-01", "", false},
		{"epon0/1", "", false},
		{"gpon-olt_1/1/1", "", false},
		{"vlan100", "", false},
	}
	for _, tc := range cases {
		k, ok := DefaultClassifyUplinkPort(tc.name)
		if k != tc.wantKind || ok != tc.wantOK {
			t.Errorf("DefaultClassifyUplinkPort(%q) = (%q,%v), want (%q,%v)", tc.name, k, ok, tc.wantKind, tc.wantOK)
		}
	}
}

func TestFormatIPAddress(t *testing.T) {
	cases := []struct {
		raw  any
		want string
	}{
		{nil, ""},
		{"", ""},
		{"0.0.0.0", ""},
		{"::", ""},
		{"10.10.1.50", "10.10.1.50"},
		{[]byte{10, 10, 1, 50}, "10.10.1.50"},
		{[]byte{0, 0, 0, 0}, ""},
		{[]byte("192.168.1.5"), "192.168.1.5"},
		{net.ParseIP("192.168.1.5"), "192.168.1.5"},
		{net.ParseIP("0.0.0.0"), ""},
		{"not-an-ip", ""},
		{12345, ""},
	}
	for _, tc := range cases {
		if got := FormatIPAddress(tc.raw); got != tc.want {
			t.Errorf("FormatIPAddress(%#v) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

type mockDetectSNMPRepo struct {
	pkt *gosnmp.SnmpPacket
	err error
}

func (m *mockDetectSNMPRepo) Get(context.Context, []string) (*gosnmp.SnmpPacket, error) {
	return m.pkt, m.err
}
func (m *mockDetectSNMPRepo) Walk(context.Context, string, func(gosnmp.SnmpPDU) error) error {
	return nil
}
func (m *mockDetectSNMPRepo) BulkWalk(context.Context, string, func(gosnmp.SnmpPDU) error) error {
	return nil
}
func (m *mockDetectSNMPRepo) Ping(context.Context) error { return nil }
func (m *mockDetectSNMPRepo) Close()                     {}

func TestDriverRegistry_RegisterBuildAndList(t *testing.T) {
	const dummyVendor = "test_dummy_vendor"
	t.Cleanup(func() {
		regMu.Lock()
		delete(factories, dummyVendor)
		regMu.Unlock()
	})

	// Empty vendor and nil factory must be no-ops.
	Register("", nil)
	Register("  ", func(_ repository.SnmpRepositoryInterface, _ *config.Config, _ config.OLTRuntimeConfig) (OLTDriver, error) {
		return nil, nil
	})
	if IsRegistered("") {
		t.Fatal("empty vendor must not be registered")
	}
	Register(dummyVendor, nil)
	if IsRegistered(dummyVendor) {
		t.Fatal("nil factory must not be registered")
	}

	if _, err := Build("nonexistent_vendor_xyz", nil, nil, config.OLTRuntimeConfig{}); err == nil {
		t.Fatal("expected error for unregistered vendor")
	}

	Register("  "+dummyVendor+"  ", func(_ repository.SnmpRepositoryInterface, _ *config.Config, _ config.OLTRuntimeConfig) (OLTDriver, error) {
		return nil, nil
	})
	if !IsRegistered(dummyVendor) {
		t.Fatal("expected dummyVendor to be registered")
	}
	if _, err := Build(dummyVendor, nil, nil, config.OLTRuntimeConfig{}); err != nil {
		t.Fatalf("Build(%s) unexpected error: %v", dummyVendor, err)
	}
	found := false
	for _, v := range RegisteredVendors() {
		if v == dummyVendor {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("RegisteredVendors() = %v, missing %s", RegisteredVendors(), dummyVendor)
	}
}

func TestPDUHelpers_And_FormatTxPower(t *testing.T) {
	intCases := []any{
		int(1), int8(2), int16(3), int32(4), int64(5),
		uint(6), uint8(7), uint16(8), uint32(9), uint64(10),
	}
	for i, v := range intCases {
		got, ok := PDUInt(v)
		if !ok || got != i+1 {
			t.Errorf("PDUInt(%T) = (%d, %v), want (%d, true)", v, got, ok, i+1)
		}
	}
	if _, ok := PDUInt("not-int"); ok {
		t.Fatal("expected PDUInt(string) to return false")
	}

	if got := PDUString("  hello\x00"); got != "hello" {
		t.Errorf("PDUString(string) = %q, want hello", got)
	}
	if got := PDUString([]byte("world\x00\x00")); got != "world" {
		t.Errorf("PDUString([]byte) = %q, want world", got)
	}
	if got := PDUString(123); got != "" {
		t.Errorf("PDUString(123) = %q, want empty", got)
	}

	txCases := []struct {
		raw   any
		scale float64
		want  string
	}{
		{215, 100, "2.15"},
		{"2.15 dBm", 0, "2.15"},
		{0, 100, ""},
		{2000, 100, ""},
		{-5000, 100, ""},
		{-1, 100, ""},
		{-4000, 100, ""},
	}
	for _, tc := range txCases {
		if got := FormatTxPower(tc.raw, tc.scale); got != tc.want {
			t.Errorf("FormatTxPower(%v, %v) = %q, want %q", tc.raw, tc.scale, got, tc.want)
		}
	}

	extraStatuses := []struct {
		in   any
		want string
	}{
		{"Auth Fail", "Auth Failed"},
		{"logging", "Logging"},
		{"Synchronizing", "Synchronization"},
		{"down", "Offline"},
		{"", "Unknown"},
		{"mystery", "Unknown"},
	}
	for _, tc := range extraStatuses {
		if got := NormalizeStatus(tc.in); got != tc.want {
			t.Errorf("NormalizeStatus(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestDetectVendorLive(t *testing.T) {
	ctx := context.Background()

	v, prof, oid, err := DetectVendorLive(ctx, &mockDetectSNMPRepo{
		pkt: &gosnmp.SnmpPacket{Variables: []gosnmp.SnmpPDU{{Value: []byte("1.3.6.1.4.1.50224.1.1")}}},
	})
	if err != nil || v != config.VendorHSGQEPON || prof != config.MIBProfileHSGQ || oid != "1.3.6.1.4.1.50224.1.1" {
		t.Fatalf("DetectVendorLive HSGQ = (%q,%q,%q,%v)", v, prof, oid, err)
	}

	if _, _, _, err := DetectVendorLive(ctx, &mockDetectSNMPRepo{err: errors.New("timeout")}); err == nil {
		t.Fatal("expected error on SNMP failure")
	}
	if _, _, _, err := DetectVendorLive(ctx, &mockDetectSNMPRepo{pkt: &gosnmp.SnmpPacket{}}); err == nil {
		t.Fatal("expected error on empty SNMP response")
	}
	if v, _, _ := DetectVendorFromSysObjectID(""); v != "unknown" {
		t.Fatalf("empty sysObjectID = %q, want unknown", v)
	}
}

func TestDetectVendorFromSysInfo_And_FormatGPONSerial(t *testing.T) {
	infoCases := []struct {
		oid, descr string
		wantVendor string
	}{
		{".1.3.6.1.4.1.50224.3.1.1", "HSGQ-G02ID", config.VendorHSGQGPON},
		{".1.3.6.1.4.1.50224.3.1.1", "HSGQ-G08L GPON OLT", config.VendorHSGQGPON},
		{".1.3.6.1.4.1.50224.3.1.1", "HSGQ-XE08ID", config.VendorHSGQEPON},
		{".1.3.6.1.4.1.50224.3.1.1", "HSGQ-E04R EPON OLT", config.VendorHSGQEPON},
		{".1.3.6.1.4.1.50224.3.1.1", "", config.VendorHSGQEPON},
		{".1.3.6.1.4.1.8072.3.2.10", `"HIOSO HA7302C"`, config.VendorHiOSO},
		{".1.3.6.1.4.1.8072.3.2.10", "HA7302C EPON", config.VendorHiOSO},
		{".1.3.6.1.4.1.8072.3.2.10", "HISFOCUS EPON OLT", config.VendorHiOSO},
		{".1.3.6.1.4.1.8072.3.2.10", "Joelink EPON OLT", config.VendorHiOSO},
		{".1.3.6.1.4.1.17409", "C-Data System Software Device Model: FD1608S-B1-NDA0", config.VendorCDataGPON},
		{".1.3.6.1.4.1.17409", "C-Data FD1108S EPON OLT", config.VendorCDataEPON},
		{".1.3.6.1.4.1.34592.1", "FD1204S EPON", config.VendorCDataEPON},
		{".1.3.6.1.4.1.3902.1082", "ZTE C320", config.VendorZTE},
		{".1.3.6.1.4.1.3902.1082", "ZXA10 C600, ZTE ZXA10 Software Version: V1.2.2", config.VendorZTEC600},
		{".1.3.6.1.4.1.3902.1082", "ZXA10 C620 GPON", config.VendorZTEC600},
		{".1.3.6.1.4.1.3902.1015", "ZXA10 C300 ETGO EPON", config.VendorZTEEPON},
	}
	for _, tc := range infoCases {
		v, _, supp := DetectVendorFromSysInfo(tc.oid, tc.descr)
		if v != tc.wantVendor || !supp {
			t.Errorf("DetectVendorFromSysInfo(%q,%q) = (%q,%v), want (%q,true)", tc.oid, tc.descr, v, supp, tc.wantVendor)
		}
	}

	// DetectVendorLive with sysDescr returning GPON model.
	v, prof, _, err := DetectVendorLive(context.Background(), &mockDetectSNMPRepo{
		pkt: &gosnmp.SnmpPacket{Variables: []gosnmp.SnmpPDU{
			{Value: []byte(".1.3.6.1.4.1.50224.3.1.1")},
			{Value: []byte("HSGQ-G04ID")},
		}},
	})
	if err != nil || v != config.VendorHSGQGPON || prof != config.MIBProfileHSGQ {
		t.Fatalf("DetectVendorLive GPON = (%q,%q,%v)", v, prof, err)
	}

	// DetectVendorLive fallback probe for HiOSO running Net-SNMP (.8072) with custom sysDescr.
	vH, _, _, errH := DetectVendorLive(context.Background(), &mockDetectHiOSOFallbackRepo{})
	if errH != nil || vH != config.VendorHiOSO {
		t.Fatalf("DetectVendorLive HiOSO fallback = (%q,%v), want (%q,nil)", vH, errH, config.VendorHiOSO)
	}

	// DetectVendorLive model probe for C-Data V3 GPON reporting .17409 with generic sysDescr "olt".
	vC, _, _, errC := DetectVendorLive(context.Background(), &mockDetectCDataModelRepo{})
	if errC != nil || vC != config.VendorCDataGPON {
		t.Fatalf("DetectVendorLive C-Data V3 = (%q,%v), want (%q,nil)", vC, errC, config.VendorCDataGPON)
	}

	snCases := []struct {
		raw  any
		want string
	}{
		{[]byte{'H', 'W', 'T', 'C', 0x00, 0x00, 0x00, 0x01}, "HWTC00000001"},
		{[]byte{0x00, 0x01, 0x02, 0x03, 0xAA, 0xBB, 0xCC, 0xDD}, "00010203AABBCCDD"},
		{"4857544300000001", "HWTC00000001"},
		{"hwtc-00000001", "HWTC00000001"},
		{[]byte("ZTEG12345678\x00"), "ZTEG12345678"},
		{"", ""},
		{nil, ""},
		{12345, ""},
	}
	for _, tc := range snCases {
		if got := FormatGPONSerial(tc.raw); got != tc.want {
			t.Errorf("FormatGPONSerial(%#v) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

type mockDetectHiOSOFallbackRepo struct{ mockDetectSNMPRepo }

func (m *mockDetectHiOSOFallbackRepo) Get(_ context.Context, oids []string) (*gosnmp.SnmpPacket, error) {
	if len(oids) == 1 && oids[0] == OIDHiOSOFirmwareSig {
		return &gosnmp.SnmpPacket{Variables: []gosnmp.SnmpPDU{{Value: []byte("v7.83/HA7302C/20210329038")}}}, nil
	}
	return &gosnmp.SnmpPacket{Variables: []gosnmp.SnmpPDU{
		{Value: []byte(".1.3.6.1.4.1.8072.3.2.10")},
		{Value: []byte("Custom Linux OLT")},
	}}, nil
}

type mockDetectCDataModelRepo struct{ mockDetectSNMPRepo }

func (m *mockDetectCDataModelRepo) Get(_ context.Context, oids []string) (*gosnmp.SnmpPacket, error) {
	if len(oids) == 1 && oids[0] == OIDCDataModel {
		return &gosnmp.SnmpPacket{Variables: []gosnmp.SnmpPDU{{Value: []byte("FD1601S-B1")}}}, nil
	}
	return &gosnmp.SnmpPacket{Variables: []gosnmp.SnmpPDU{
		{Value: []byte(".1.3.6.1.4.1.17409")},
		{Value: []byte("olt")},
	}}, nil
}

func TestDriverHelpers_AdditionalEdgeCases(t *testing.T) {
	if got := FormatMAC("short"); got != "" {
		t.Errorf("FormatMAC(short) = %q, want empty", got)
	}
	if got := FormatOpticalPower(-99999, 100); got != "" {
		t.Errorf("FormatOpticalPower(out of range) = %q, want empty", got)
	}
	if got := FormatGPONSerial("4857544301020304"); got != "HWTC01020304" {
		t.Errorf("FormatGPONSerial(16-hex) = %q, want HWTC01020304", got)
	}
	if v, _, sup := DetectVendorFromSysObjectID(".1.3.6.1.4.1.99999.1"); v != "unknown" || sup {
		t.Errorf("DetectVendorFromSysObjectID(unknown) = (%q, %v)", v, sup)
	}
}

func TestDriverHelpers_FullBranchCoverage(t *testing.T) {
	if v, _, sup := DetectVendorFromSysObjectID(".1.3.6.1.4.1.37950.1"); v != "vsol" || sup {
		t.Errorf("DetectVendorFromSysObjectID(vsol) = (%q, %v)", v, sup)
	}
	if got := FormatMAC("   "); got != "" {
		t.Errorf("FormatMAC(spaces) = %q, want empty", got)
	}
	if got := FormatMAC("AABBCCDDEEFF"); got != "AA:BB:CC:DD:EE:FF" {
		t.Errorf("FormatMAC(uppercase) = %q", got)
	}
	if got := FormatOpticalPower(-2050, 0); got != "-20.50" {
		t.Errorf("FormatOpticalPower(scale=0) = %q, want -20.50", got)
	}
	if got := FormatGPONSerial("   "); got != "" {
		t.Errorf("FormatGPONSerial(spaces) = %q, want empty", got)
	}
}

type modelProbeFailRepo struct {
	mockDetectSNMPRepo
	calls int
}

func (m *modelProbeFailRepo) Get(_ context.Context, oids []string) (*gosnmp.SnmpPacket, error) {
	m.calls++
	if len(oids) == 1 && oids[0] == OIDCDataModel {
		return nil, errors.New("timeout")
	}
	return &gosnmp.SnmpPacket{Variables: []gosnmp.SnmpPDU{
		{Value: []byte(".1.3.6.1.4.1.17409")}, {Value: []byte("olt")},
	}}, nil
}

func TestDetectVendorLive_CDataModelProbeErrorIsReturned(t *testing.T) {
	repo := &modelProbeFailRepo{}
	v, _, _, err := DetectVendorLive(context.Background(), repo)
	if err == nil {
		t.Fatalf("expected error, got vendor %q", v)
	}
	if repo.calls != 3 { // sys info + probe + one retry
		t.Fatalf("calls = %d, want 3", repo.calls)
	}
}

func TestRawMinusOne(t *testing.T) {
	for _, raw := range []any{-1, "-1", []byte("-1")} {
		if FormatOpticalPower(raw, 100) != "" || FormatTxPower(raw, 100) != "" {
			t.Errorf("sentinel %v", raw)
		}
	}
	if FormatOpticalPower("-1.00 dBm", 100) != "-1.00" {
		t.Fatal("valid reading discarded")
	}
}
