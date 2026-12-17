package cdata

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"testing"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/config"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver/nscrtv"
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
	if drv.Vendor() != config.VendorCDataEPON || drv.MaxOnuPerPon() != config.DefaultCDataEPONMaxOnuPerPon {
		t.Fatalf("vendor=%q maxOnu=%d", drv.Vendor(), drv.MaxOnuPerPon())
	}
}

func TestCData_ClassifyUplinkPort(t *testing.T) {
	drv, _ := NewEPONDriver(&mockSNMP{}, nil, config.OLTRuntimeConfig{})
	cases := []struct {
		name     string
		wantKind string
		wantOK   bool
	}{
		{"ge 0/0/1", "1G", true},
		{"xge 0/0/1", "10G", true},
		{"GE01", "1G", true},
		{"XGE02", "10G", true},
		{"epon 0/1/1", "", false},
		{"gpon 0/0/1", "", false},
		{"vlan100", "", false},
		{"eth0.1", "", false},
		{"lo", "", false},
	}
	for _, tc := range cases {
		k, ok := drv.ClassifyUplinkPort(tc.name)
		if k != tc.wantKind || ok != tc.wantOK {
			t.Errorf("ClassifyUplinkPort(%q) = (%q,%v), want (%q,%v)", tc.name, k, ok, tc.wantKind, tc.wantOK)
		}
	}
}

func TestEPONDriver_FetchListDetailOccupiedAndSerials(t *testing.T) {
	idx1 := strconv.FormatUint(uint64(nscrtv.EncodeIndex(1, 1)), 10)
	idx2 := strconv.FormatUint(uint64(nscrtv.EncodeIndex(1, 2)), 10)
	idxOtherPon := strconv.FormatUint(uint64(nscrtv.EncodeIndex(2, 1)), 10)

	repo := &mockSNMP{
		walkData: map[string][]gosnmp.SnmpPDU{
			OIDEponOnuName: {
				{Name: OIDEponOnuName + "." + idx1, Value: []byte("epon 0/1/1 onu 1 Pelanggan-A")},
				{Name: OIDEponOnuName + "." + idx2, Value: []byte("Pelanggan-B")}, // fallback bitwise decode
				{Name: OIDEponOnuName + "." + idxOtherPon, Value: []byte("epon 0/1/2 onu 1 Other-PON")},
			},
			OIDEponOnuMAC: {
				{Name: OIDEponOnuMAC + "." + idx1, Value: []byte{0xAA, 0xBB, 0xCC, 0xDD, 0xEE, 0x01}},
				{Name: OIDEponOnuMAC + "." + idx2, Value: []byte("aabbccddee02")},
			},
			OIDEponOnuStatus: {
				{Name: OIDEponOnuStatus + "." + idx1, Value: 1},
				{Name: OIDEponOnuStatus + "." + idx2, Value: 2},
			},
			OIDEponOnuVendor: {
				{Name: OIDEponOnuVendor + "." + idx1, Value: []byte("CDTC")},
			},
			OIDEponOnuModel: {
				{Name: OIDEponOnuModel + "." + idx1, Value: []byte("25AR")},
			},
			OIDEponOnuType: {
				{Name: OIDEponOnuType + "." + idx2, Value: []byte("SFU")},
			},
			OIDEponOnuRxPower: {
				{Name: OIDEponOnuRxPower + "." + idx1, Value: -1697},
				{Name: OIDEponOnuRxPower + "." + idx2, Value: 0},
			},
		},
		getMap: map[string]gosnmp.SnmpPDU{
			OIDEponOnuType + "." + idx1:     {Name: OIDEponOnuType + "." + idx1, Value: []byte("HGU")},
			OIDEponOnuIP + "." + idx1:       {Name: OIDEponOnuIP + "." + idx1, Value: []byte("10.10.2.5")},
			OIDEponOnuMAC + "." + idx1:      {Name: OIDEponOnuMAC + "." + idx1, Value: []byte{0xAA, 0xBB, 0xCC, 0xDD, 0xEE, 0x01}},
			OIDEponOnuStatus + "." + idx1:   {Name: OIDEponOnuStatus + "." + idx1, Value: 1},
			OIDEponOnuDistance + "." + idx1: {Name: OIDEponOnuDistance + "." + idx1, Value: 820},
			OIDEponOnuRegTime + "." + idx1:  {Name: OIDEponOnuRegTime + "." + idx1, Type: gosnmp.TimeTicks, Value: 9006100}, // 1d 1h 1m 1s
			OIDEponOnuVendor + "." + idx1:   {Name: OIDEponOnuVendor + "." + idx1, Value: []byte("CDTC")},
			OIDEponOnuModel + "." + idx1:    {Name: OIDEponOnuModel + "." + idx1, Value: []byte("25AR")},
			OIDEponOnuRxPower + "." + idx1:  {Name: OIDEponOnuRxPower + "." + idx1, Value: -1697},
			OIDEponOnuTxPower + "." + idx1:  {Name: OIDEponOnuTxPower + "." + idx1, Value: 215},

			OIDEponOnuMAC + "." + idx2:     {Name: OIDEponOnuMAC + "." + idx2, Value: []byte("aabbccddee02")},
			OIDEponOnuStatus + "." + idx2:  {Name: OIDEponOnuStatus + "." + idx2, Value: 2},
			OIDEponOnuRxPower + "." + idx2: {Name: OIDEponOnuRxPower + "." + idx2, Value: 0},
		},
	}

	drv, _ := NewEPONDriver(repo, nil, config.OLTRuntimeConfig{})
	ctx := context.Background()

	list, err := drv.FetchBoardPonONUs(ctx, 1, 1)
	if err != nil || len(list) != 2 {
		t.Fatalf("FetchBoardPonONUs: len=%d err=%v", len(list), err)
	}
	if list[0].Name != "Pelanggan-A" || list[0].OnuType != "CDTC/25AR" || list[0].SerialNumber != "AA:BB:CC:DD:EE:01" || list[0].RXPower != "-16.97" || list[0].Status != "Online" {
		t.Errorf("ONU 1 mismatch: %+v", list[0])
	}
	if list[1].Name != "Pelanggan-B" || list[1].OnuType != "SFU" || list[1].RXPower != "N/A" || list[1].Status != "Offline" {
		t.Errorf("ONU 2 mismatch: %+v", list[1])
	}

	det1, err := drv.FetchONUDetail(ctx, 1, 1, 1)
	if err != nil {
		t.Fatalf("FetchONUDetail(1): %v", err)
	}
	if det1.Name != "Pelanggan-A" || det1.OnuType != "CDTC/25AR" || det1.RXPower != "-16.97" || det1.TXPower != "2.15" ||
		det1.IPAddress != "10.10.2.5" || det1.Uptime != "1 days 1 hours 1 minutes 1 seconds" || det1.GponOpticalDistance != "820" {
		t.Errorf("det1 mismatch: %+v", det1)
	}

	det2, err := drv.FetchONUDetail(ctx, 1, 1, 2)
	if err != nil {
		t.Fatalf("FetchONUDetail(2): %v", err)
	}
	if det2.Status != "Offline" || det2.Uptime != "0 days 0 hours 0 minutes 0 seconds" || det2.RXPower != "N/A" {
		t.Errorf("det2 mismatch: %+v", det2)
	}

	emptyDet, err := drv.FetchONUDetail(ctx, 1, 1, 50)
	if err != nil || emptyDet.ID != 0 {
		t.Errorf("expected zero struct for empty slot, got %+v err=%v", emptyDet, err)
	}

	occ, err := drv.FetchOccupiedOnuIDs(ctx, 1, 1)
	if err != nil || len(occ) != 2 || occ[0] != 1 || occ[1] != 2 {
		t.Errorf("occupied = %v err=%v", occ, err)
	}

	sns, err := drv.FetchOnuSerials(ctx, 1, 1)
	if err != nil || len(sns) != 2 || sns[0].SerialNumber != "AA:BB:CC:DD:EE:01" {
		t.Errorf("serials = %+v err=%v", sns, err)
	}
}

func TestEPONDriver_ErrorPathsAndHelpers(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("timeout")

	d1, _ := NewEPONDriver(&mockSNMP{walkErr: map[string]error{OIDEponOnuName: boom}}, nil, config.OLTRuntimeConfig{})
	if _, err := d1.FetchBoardPonONUs(ctx, 1, 1); err == nil {
		t.Error("expected error on name walk")
	}
	if _, err := d1.FetchONUDetail(ctx, 1, 1, 1); err == nil {
		t.Error("expected error on detail name walk")
	}
	if _, err := d1.FetchOccupiedOnuIDs(ctx, 1, 1); err == nil {
		t.Error("expected error on occupied walk")
	}
	if _, err := d1.FetchOnuSerials(ctx, 1, 1); err == nil {
		t.Error("expected error on serials walk")
	}

	if got := formatVendorModel("", "25AR", ""); got != "25AR" {
		t.Errorf("formatVendorModel('', 25AR) = %q", got)
	}
	if got := formatVendorModel("CDTC", "", ""); got != "CDTC" {
		t.Errorf("formatVendorModel(CDTC, '') = %q", got)
	}
	if got := formatUptimeSeconds(-5); got != "0 days 0 hours 0 minutes 0 seconds" {
		t.Errorf("formatUptimeSeconds(-5) = %q", got)
	}
}

func TestEPONDriver_EdgeCasesAndErrors(t *testing.T) {
	if _, ok := classifyCDataUplinkPort("pon0/0/1"); ok {
		t.Error("pon port should not classify as uplink")
	}
	if _, ok := classifyCDataUplinkPort(""); ok {
		t.Error("empty port should not classify as uplink")
	}
	if _, ok := extractTrailingInt(".1.2.3", ".1.2.3"); ok {
		t.Error("empty suffix should return false")
	}
	if _, ok := extractTrailingInt(".1.2.3.bad", ".1.2.3"); ok {
		t.Error("non-int suffix should return false")
	}
	if _, _, _, ok := parseEponOnuName("not an epon name"); ok {
		t.Error("invalid epon name should return false")
	}

	errRepo := &mockSNMP{
		walkErr: map[string]error{
			nscrtv.OIDOnuName: errors.New("walk err"),
			nscrtv.OIDOnuMAC:  errors.New("walk err"),
		},
	}
	drv, err := NewEPONDriver(errRepo, &config.Config{}, config.OLTRuntimeConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := drv.FetchBoardPonONUs(context.Background(), 1, 1); err == nil {
		t.Error("expected FetchBoardPonONUs error")
	}
	if _, err := drv.FetchOnuSerials(context.Background(), 1, 1); err == nil {
		t.Error("expected FetchOnuSerials error")
	}
	if _, err := drv.FetchOccupiedOnuIDs(context.Background(), 1, 1); err == nil {
		t.Error("expected FetchOccupiedOnuIDs error")
	}
}

func TestEPONDriver_SortedSerialsAndPartialErrors(t *testing.T) {
	idx1 := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 5))
	idx2 := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 2))
	repo := &mockSNMP{
		walkData: map[string][]gosnmp.SnmpPDU{
			nscrtv.OIDOnuName: {
				{Name: nscrtv.OIDOnuName + "." + idx1, Value: []byte("epon 0/0/1 onu 5 Five")},
				{Name: nscrtv.OIDOnuName + "." + idx2, Value: []byte("epon 0/0/1 onu 2 Two")},
			},
			nscrtv.OIDOnuMAC: {
				{Name: nscrtv.OIDOnuMAC + "." + idx1, Value: []byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0x05}},
				{Name: nscrtv.OIDOnuMAC + "." + idx2, Value: []byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0x02}},
			},
		},
	}
	drv, err := NewEPONDriver(repo, &config.Config{}, config.OLTRuntimeConfig{})
	if err != nil {
		t.Fatal(err)
	}
	sers, err := drv.FetchOnuSerials(context.Background(), 1, 1)
	if err != nil || len(sers) != 2 || sers[0].ID != 2 || sers[1].ID != 5 {
		t.Fatalf("sorted serials = %+v, err = %v", sers, err)
	}
}

func TestEPONDriver_FullErrorAndEmptyBranches(t *testing.T) {
	if _, ok := classifyCDataUplinkPort("sfp1"); !ok {
		t.Error("sfp1 should fallback to DefaultClassifyUplinkPort")
	}
	if _, _, _, ok := parseEponOnuName("epon 0/0/0 onu 1 Zero"); ok {
		t.Error("pon 0 should be rejected")
	}

	// Empty PON entries
	emptyDrv, _ := NewEPONDriver(&mockSNMP{}, &config.Config{}, config.OLTRuntimeConfig{})
	if list, err := emptyDrv.FetchBoardPonONUs(context.Background(), 1, 1); err != nil || len(list) != 0 {
		t.Fatalf("empty FetchBoardPonONUs = (%v, %v)", list, err)
	}
	if sers, err := emptyDrv.FetchOnuSerials(context.Background(), 1, 1); err != nil || len(sers) != 0 {
		t.Fatalf("empty FetchOnuSerials = (%v, %v)", sers, err)
	}

	idx1 := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 1))
	baseNames := []gosnmp.SnmpPDU{{Name: nscrtv.OIDOnuName + "." + idx1, Value: []byte("epon 0/0/1 onu 1 One")}}

	// MAC walk error on FetchBoardPonONUs and FetchOnuSerials
	macErrDrv, _ := NewEPONDriver(&mockSNMP{
		walkData: map[string][]gosnmp.SnmpPDU{nscrtv.OIDOnuName: baseNames},
		walkErr:  map[string]error{nscrtv.OIDOnuMAC: errors.New("mac err")},
	}, &config.Config{}, config.OLTRuntimeConfig{})
	if _, err := macErrDrv.FetchBoardPonONUs(context.Background(), 1, 1); err == nil {
		t.Error("expected mac walk error on list")
	}
	if _, err := macErrDrv.FetchOnuSerials(context.Background(), 1, 1); err == nil {
		t.Error("expected mac walk error on serials")
	}

	// Status walk error on FetchBoardPonONUs
	statusErrDrv, _ := NewEPONDriver(&mockSNMP{
		walkData: map[string][]gosnmp.SnmpPDU{nscrtv.OIDOnuName: baseNames},
		walkErr:  map[string]error{nscrtv.OIDOnuStatus: errors.New("status err")},
	}, &config.Config{}, config.OLTRuntimeConfig{})
	if _, err := statusErrDrv.FetchBoardPonONUs(context.Background(), 1, 1); err == nil {
		t.Error("expected status walk error on list")
	}

	// FetchONUDetail Get error + offline uptime branch
	getErrDrv, _ := NewEPONDriver(&mockSNMP{
		walkData: map[string][]gosnmp.SnmpPDU{nscrtv.OIDOnuName: baseNames},
		getErr:   errors.New("get err"),
	}, &config.Config{}, config.OLTRuntimeConfig{})
	if _, err := getErrDrv.FetchONUDetail(context.Background(), 1, 1, 1); err == nil {
		t.Error("expected get error on detail")
	}

	offDrv, _ := NewEPONDriver(&mockSNMP{
		walkData: map[string][]gosnmp.SnmpPDU{nscrtv.OIDOnuName: baseNames},
		getMap: map[string]gosnmp.SnmpPDU{
			nscrtv.OIDOnuStatus + "." + idx1: {Name: nscrtv.OIDOnuStatus + "." + idx1, Value: 2},
		},
	}, &config.Config{}, config.OLTRuntimeConfig{})
	if d, err := offDrv.FetchONUDetail(context.Background(), 1, 1, 1); err != nil || d.Uptime != "0 days 0 hours 0 minutes 0 seconds" {
		t.Fatalf("offline detail = %+v, err = %v", d, err)
	}
}
