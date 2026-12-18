package cdata

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/config"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver/nscrtv"
	"github.com/gosnmp/gosnmp"
)

func TestNewGPONDriver_DefaultsAndNilRepo(t *testing.T) {
	if _, err := NewGPONDriver(nil, nil, config.OLTRuntimeConfig{}); err == nil {
		t.Fatal("expected error for nil snmpRepo")
	}
	drv, err := NewGPONDriver(&mockSNMP{}, nil, config.OLTRuntimeConfig{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if drv.Vendor() != config.VendorCDataGPON || drv.MaxOnuPerPon() != config.DefaultCDataGPONMaxOnuPerPon {
		t.Fatalf("vendor=%q maxOnu=%d", drv.Vendor(), drv.MaxOnuPerPon())
	}
	if k, ok := drv.ClassifyUplinkPort("xge 0/0/1"); !ok || k != "10G" {
		t.Errorf("ClassifyUplinkPort(xge 0/0/1) = (%q,%v)", k, ok)
	}
}

func TestGPONDriver_FD1608S_And_FD1601S(t *testing.T) {
	const (
		idx1 = "4718593" // 0x480001
		idx2 = "4718594" // 0x480002
		idx3 = "4718595" // PON 2
	)

	repo := &mockSNMP{
		walkData: map[string][]gosnmp.SnmpPDU{
			OIDGponOnuName: {
				// NUL-padded Hex-STRING name (real quirk from 17-cdata-gpon-snmp-walk.md)
				{Name: OIDGponOnuName + "." + idx1, Value: []byte("gpon 0/0/1 onu 1 Pelanggan-GPON-1\x00\x00")},
				{Name: OIDGponOnuName + "." + idx2, Value: []byte("gpon 0/0/1 onu 2 Pelanggan-GPON-Off")},
				{Name: OIDGponOnuName + "." + idx3, Value: []byte("gpon 0/0/2 onu 1 Other-PON")},
			},
			OIDGponOnuSerial: {
				{Name: OIDGponOnuSerial + "." + idx1, Value: []byte{'Z', 'T', 'E', 'G', 0x1A, 0x2B, 0x3C, 0x4D}},
				{Name: OIDGponOnuSerial + "." + idx2, Value: []byte{'H', 'W', 'T', 'C', 0x11, 0x22, 0x33, 0x44}},
			},
			OIDGponOnuStatus: {
				{Name: OIDGponOnuStatus + "." + idx1, Value: 1},
				{Name: OIDGponOnuStatus + "." + idx2, Value: 2},
			},
			OIDGponOnuVendor: {
				{Name: OIDGponOnuVendor + "." + idx1, Value: []byte("ZTEG")},
			},
			OIDGponOnuModel: {
				{Name: OIDGponOnuModel + "." + idx1, Value: []byte("F609V5.3")},
			},
			// FD1601S-style suffix .<onuIdx>.0.1310721 AND FD1608S-style .<onuIdx>.0.0
			OIDGponOnuRxPower: {
				{Name: OIDGponOnuRxPower + "." + idx1 + ".0.1310721", Value: -2495},
				{Name: OIDGponOnuRxPower + "." + idx2 + ".0.0", Value: -1}, // -1 means offline
			},
			OIDGponOnuRxPower + "." + idx1: {
				{Name: OIDGponOnuRxPower + "." + idx1 + ".0.1310721", Value: -2495},
			},
			OIDGponOnuTxPower + "." + idx1: {
				{Name: OIDGponOnuTxPower + "." + idx1 + ".0.1310721", Value: 210},
			},
			OIDGponOnuRxPower + "." + idx2: {
				{Name: OIDGponOnuRxPower + "." + idx2 + ".0.0", Value: -1},
			},
			OIDGponOnuTxPower + "." + idx2: {
				{Name: OIDGponOnuTxPower + "." + idx2 + ".0.0", Value: -4000},
			},
		},
		getMap: map[string]gosnmp.SnmpPDU{
			OIDGponOnuSerial + "." + idx1:    {Name: OIDGponOnuSerial + "." + idx1, Value: []byte{'Z', 'T', 'E', 'G', 0x1A, 0x2B, 0x3C, 0x4D}},
			OIDGponOnuVendor + "." + idx1:    {Name: OIDGponOnuVendor + "." + idx1, Value: []byte("ZTEG")},
			OIDGponOnuModel + "." + idx1:     {Name: OIDGponOnuModel + "." + idx1, Value: []byte("F609V5.3")},
			OIDGponOnuStatus + "." + idx1:    {Name: OIDGponOnuStatus + "." + idx1, Value: 1},
			OIDGponOnuDistance + "." + idx1:  {Name: OIDGponOnuDistance + "." + idx1, Value: 1520},
			OIDGponOnuRegTime + "." + idx1:   {Name: OIDGponOnuRegTime + "." + idx1, Value: 90061},
			OIDGponOnuOnlineDur + "." + idx1: {Name: OIDGponOnuOnlineDur + "." + idx1, Value: 90061},
			OIDGponOnuLastDown + "." + idx1:  {Name: OIDGponOnuLastDown + "." + idx1, Value: []byte("2026-12-01 09:00:00")},
			OIDGponOnuDownCause + "." + idx1: {Name: OIDGponOnuDownCause + "." + idx1, Value: []byte("dying-gasp")},

			OIDGponOnuSerial + "." + idx2:    {Name: OIDGponOnuSerial + "." + idx2, Value: []byte{'H', 'W', 'T', 'C', 0x11, 0x22, 0x33, 0x44}},
			OIDGponOnuStatus + "." + idx2:    {Name: OIDGponOnuStatus + "." + idx2, Value: 2},
			OIDGponOnuRegTime + "." + idx2:   {Name: OIDGponOnuRegTime + "." + idx2, Value: 1007047},
			OIDGponOnuOnlineDur + "." + idx2: {Name: OIDGponOnuOnlineDur + "." + idx2, Value: 4585},
			OIDGponOnuLastDown + "." + idx2:  {Name: OIDGponOnuLastDown + "." + idx2, Value: []byte("2022-07-05 23:07:20")},
			OIDGponOnuDownCause + "." + idx2: {Name: OIDGponOnuDownCause + "." + idx2, Value: []byte("LOS")},
		},
	}

	drv, _ := NewGPONDriver(repo, nil, config.OLTRuntimeConfig{})
	ctx := context.Background()

	list, err := drv.FetchBoardPonONUs(ctx, 1, 1)
	if err != nil || len(list) != 2 {
		t.Fatalf("FetchBoardPonONUs: len=%d err=%v", len(list), err)
	}
	if list[0].Name != "Pelanggan-GPON-1" || list[0].OnuType != "ZTEG/F609V5.3" || list[0].SerialNumber != "ZTEG1A2B3C4D" || list[0].RXPower != "-24.95" || list[0].Status != "Online" {
		t.Errorf("GPON ONU 1 mismatch: %+v", list[0])
	}
	if list[1].RXPower != "N/A" || list[1].Status != "Offline" {
		t.Errorf("GPON ONU 2 mismatch: %+v", list[1])
	}

	det1, err := drv.FetchONUDetail(ctx, 1, 1, 1)
	if err != nil {
		t.Fatalf("FetchONUDetail(1): %v", err)
	}
	if det1.SerialNumber != "ZTEG1A2B3C4D" || det1.OnuType != "ZTEG/F609V5.3" || det1.RXPower != "-24.95" || det1.TXPower != "2.10" ||
		det1.Uptime != "1 days 1 hours 1 minutes 1 seconds" || det1.LastOnline == "N/A" || det1.LastOffline != "2026-12-01 09:00:00" || det1.LastDownTimeDuration == "N/A" || det1.LastOfflineReason != "DyingGasp" || det1.GponOpticalDistance != "1520" {
		t.Errorf("GPON det1 mismatch: %+v", det1)
	}

	det2, err := drv.FetchONUDetail(ctx, 1, 1, 2)
	if err != nil {
		t.Fatalf("FetchONUDetail(2): %v", err)
	}
	if det2.Status != "Offline" || det2.Uptime != "0 days 0 hours 0 minutes 0 seconds" ||
		det2.LastOnline != "2022-07-05 21:50:55" || det2.LastDownTimeDuration != "11 days 14 hours 27 minutes 42 seconds" ||
		det2.LastOfflineReason != "LOS" || det2.RXPower != "N/A" {
		t.Errorf("GPON det2 mismatch: %+v", det2)
	}

	emptyDet, err := drv.FetchONUDetail(ctx, 1, 1, 99)
	if err != nil || emptyDet.ID != 0 {
		t.Errorf("expected zero struct for empty slot, got %+v err=%v", emptyDet, err)
	}

	occ, err := drv.FetchOccupiedOnuIDs(ctx, 1, 1)
	if err != nil || len(occ) != 2 || occ[0] != 1 || occ[1] != 2 {
		t.Errorf("occupied = %v err=%v", occ, err)
	}

	sns, err := drv.FetchOnuSerials(ctx, 1, 1)
	if err != nil || len(sns) != 2 || sns[0].SerialNumber != "ZTEG1A2B3C4D" {
		t.Errorf("serials = %+v err=%v", sns, err)
	}
}

func TestGPONDriver_ErrorPathsAndHelpers(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("timeout")

	d1, _ := NewGPONDriver(&mockSNMP{walkErr: map[string]error{OIDGponOnuName: boom}}, nil, config.OLTRuntimeConfig{})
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

	if got := normalizeCDataDownCause("--"); got != "" {
		t.Errorf("normalizeCDataDownCause('--') = %q, want empty", got)
	}
	if got := normalizeCDataDownCause("PowerOff"); got != "PowerOff" {
		t.Errorf("normalizeCDataDownCause('PowerOff') = %q, want PowerOff", got)
	}
}

func TestGPONDriver_EdgeCasesAndErrors(t *testing.T) {
	if _, _, _, ok := parseGponOnuName("not a gpon name"); ok {
		t.Error("invalid gpon name should return false")
	}
	if _, _, _, ok := parseGponOnuName(12345); ok {
		t.Error("non-string gpon name should return false")
	}

	errRepo := &mockSNMP{
		walkErr: map[string]error{
			OIDGponOnuName:   errors.New("walk err"),
			OIDGponOnuSerial: errors.New("walk err"),
		},
	}
	drv, err := NewGPONDriver(errRepo, &config.Config{}, config.OLTRuntimeConfig{})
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

func TestGPONDriver_SortedSerialsAndNTPSyncedDuration(t *testing.T) {
	idx1 := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 5))
	idx2 := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 2))
	recentOffline := time.Now().Add(-2 * time.Hour).Format("2006-01-02 15:04:05")
	repo := &mockSNMP{
		walkData: map[string][]gosnmp.SnmpPDU{
			OIDGponOnuName: {
				{Name: OIDGponOnuName + "." + idx1, Value: []byte("gpon 0/0/1 onu 5 Five")},
				{Name: OIDGponOnuName + "." + idx2, Value: []byte("gpon 0/0/1 onu 2 Two")},
			},
			OIDGponOnuSerial: {
				{Name: OIDGponOnuSerial + "." + idx1, Value: []byte("CDTC\x01\x02\x03\x05")},
				{Name: OIDGponOnuSerial + "." + idx2, Value: []byte("CDTC\x01\x02\x03\x02")},
			},
		},
		getMap: map[string]gosnmp.SnmpPDU{
			OIDGponOnuName + "." + idx1:      {Name: OIDGponOnuName + "." + idx1, Value: []byte("gpon 0/0/1 onu 5 Five")},
			OIDGponOnuSerial + "." + idx1:    {Name: OIDGponOnuSerial + "." + idx1, Value: []byte("CDTC\x01\x02\x03\x05")},
			OIDGponOnuStatus + "." + idx1:    {Name: OIDGponOnuStatus + "." + idx1, Value: 1},
			OIDGponOnuRegTime + "." + idx1:   {Name: OIDGponOnuRegTime + "." + idx1, Value: 3600},
			OIDGponOnuOnlineDur + "." + idx1: {Name: OIDGponOnuOnlineDur + "." + idx1, Value: 3600},
			OIDGponOnuLastDown + "." + idx1:  {Name: OIDGponOnuLastDown + "." + idx1, Value: []byte(recentOffline)},
		},
	}
	drv, err := NewGPONDriver(repo, &config.Config{}, config.OLTRuntimeConfig{})
	if err != nil {
		t.Fatal(err)
	}
	sers, err := drv.FetchOnuSerials(context.Background(), 1, 1)
	if err != nil || len(sers) != 2 || sers[0].ID != 2 || sers[1].ID != 5 {
		t.Fatalf("sorted GPON serials = %+v, err = %v", sers, err)
	}
	d, err := drv.FetchONUDetail(context.Background(), 1, 1, 5)
	if err != nil || d.LastDownTimeDuration == "0 days 0 hours 0 minutes 0 seconds" {
		t.Fatalf("expected non-zero NTP-synced LastDownTimeDuration, got %+v, err=%v", d, err)
	}
}

func TestGPONDriver_FullErrorAndTimestampBranches(t *testing.T) {
	if _, _, _, ok := parseGponOnuName("gpon 0/0/0 onu 1 Zero"); ok {
		t.Error("pon 0 should be rejected")
	}

	// Empty PON entries
	emptyDrv, _ := NewGPONDriver(&mockSNMP{}, &config.Config{}, config.OLTRuntimeConfig{})
	if list, err := emptyDrv.FetchBoardPonONUs(context.Background(), 1, 1); err != nil || len(list) != 0 {
		t.Fatalf("empty FetchBoardPonONUs = (%v, %v)", list, err)
	}
	if sers, err := emptyDrv.FetchOnuSerials(context.Background(), 1, 1); err != nil || len(sers) != 0 {
		t.Fatalf("empty FetchOnuSerials = (%v, %v)", sers, err)
	}

	idx1 := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 1))
	baseNames := []gosnmp.SnmpPDU{{Name: OIDGponOnuName + "." + idx1, Value: []byte("gpon 0/0/1 onu 1 One")}}

	// Serial walk error on list & serials
	serErrDrv, _ := NewGPONDriver(&mockSNMP{
		walkData: map[string][]gosnmp.SnmpPDU{OIDGponOnuName: baseNames},
		walkErr:  map[string]error{OIDGponOnuSerial: errors.New("sn err")},
	}, &config.Config{}, config.OLTRuntimeConfig{})
	if _, err := serErrDrv.FetchBoardPonONUs(context.Background(), 1, 1); err == nil {
		t.Error("expected serial walk error on list")
	}
	if _, err := serErrDrv.FetchOnuSerials(context.Background(), 1, 1); err == nil {
		t.Error("expected serial walk error on serials")
	}

	// Status walk error on list
	statusErrDrv, _ := NewGPONDriver(&mockSNMP{
		walkData: map[string][]gosnmp.SnmpPDU{OIDGponOnuName: baseNames},
		walkErr:  map[string]error{OIDGponOnuStatus: errors.New("status err")},
	}, &config.Config{}, config.OLTRuntimeConfig{})
	if _, err := statusErrDrv.FetchBoardPonONUs(context.Background(), 1, 1); err == nil {
		t.Error("expected status walk error on list")
	}

	// Detail Get error
	getErrDrv, _ := NewGPONDriver(&mockSNMP{
		walkData: map[string][]gosnmp.SnmpPDU{OIDGponOnuName: baseNames},
		getErr:   errors.New("get err"),
	}, &config.Config{}, config.OLTRuntimeConfig{})
	if _, err := getErrDrv.FetchONUDetail(context.Background(), 1, 1, 1); err == nil {
		t.Error("expected get error on detail")
	}

	// Online with regSec > 0 and onlineDurSec == 0 + unsynced old lastDown -> fallback 0 days
	regFallbackDrv, _ := NewGPONDriver(&mockSNMP{
		walkData: map[string][]gosnmp.SnmpPDU{OIDGponOnuName: baseNames},
		getMap: map[string]gosnmp.SnmpPDU{
			OIDGponOnuStatus + "." + idx1:   {Name: OIDGponOnuStatus + "." + idx1, Value: 1},
			OIDGponOnuRegTime + "." + idx1:  {Name: OIDGponOnuRegTime + "." + idx1, Value: 120},
			OIDGponOnuLastDown + "." + idx1: {Name: OIDGponOnuLastDown + "." + idx1, Value: []byte("2020-01-01 00:00:00")},
		},
	}, &config.Config{}, config.OLTRuntimeConfig{})
	if d, err := regFallbackDrv.FetchONUDetail(context.Background(), 1, 1, 1); err != nil || d.LastDownTimeDuration != "0 days 0 hours 0 minutes 0 seconds" {
		t.Fatalf("unsynced detail = %+v, err = %v", d, err)
	}

	// Offline with no lastDown but regSec > 0 -> lastOnline derived from now - regSec
	offRegDrv, _ := NewGPONDriver(&mockSNMP{
		walkData: map[string][]gosnmp.SnmpPDU{OIDGponOnuName: baseNames},
		getMap: map[string]gosnmp.SnmpPDU{
			OIDGponOnuStatus + "." + idx1:  {Name: OIDGponOnuStatus + "." + idx1, Value: 2},
			OIDGponOnuRegTime + "." + idx1: {Name: OIDGponOnuRegTime + "." + idx1, Value: 600},
		},
	}, &config.Config{}, config.OLTRuntimeConfig{})
	if d, err := offRegDrv.FetchONUDetail(context.Background(), 1, 1, 1); err != nil || d.LastOnline == "N/A" {
		t.Fatalf("offline regSec fallback = %+v, err = %v", d, err)
	}
}

func TestGPONDriver_LastDownUsesOLTTimezone(t *testing.T) {
	idx := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 5))
	build := func(status int, lastDown string) *mockSNMP {
		return &mockSNMP{
			walkData: map[string][]gosnmp.SnmpPDU{
				OIDGponOnuName: {{Name: OIDGponOnuName + "." + idx, Value: []byte("gpon 0/0/1 onu 5 Five")}},
			},
			getMap: map[string]gosnmp.SnmpPDU{
				OIDGponOnuName + "." + idx:      {Name: OIDGponOnuName + "." + idx, Value: []byte("gpon 0/0/1 onu 5 Five")},
				OIDGponOnuStatus + "." + idx:    {Name: OIDGponOnuStatus + "." + idx, Value: status},
				OIDGponOnuOnlineDur + "." + idx: {Name: OIDGponOnuOnlineDur + "." + idx, Value: 3600},
				OIDGponOnuLastDown + "." + idx:  {Name: OIDGponOnuLastDown + "." + idx, Value: []byte(lastDown)},
			},
		}
	}
	cfg := &config.Config{}
	cfg.OltCfg.Timezone = "Asia/Jakarta"
	fixed := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC) // 17:00 in Jakarta

	t.Run("online duration uses OLT zone", func(t *testing.T) {
		drv, err := NewGPONDriver(build(1, "2026-12-17 14:00:00"), cfg, config.OLTRuntimeConfig{})
		if err != nil {
			t.Fatal(err)
		}
		drv.(*GPONDriver).now = func() time.Time { return fixed }
		d, err := drv.FetchONUDetail(context.Background(), 1, 1, 5)
		if err != nil {
			t.Fatal(err)
		}
		// online since 16:00 Jakarta, last down 14:00 Jakarta -> 2h
		if d.LastOnline != "2026-12-17 16:00:00" || d.LastDownTimeDuration != "0 days 2 hours 0 minutes 0 seconds" {
			t.Fatalf("got LastOnline=%q duration=%q", d.LastOnline, d.LastDownTimeDuration)
		}
	})

	t.Run("offline last online parsed in OLT zone", func(t *testing.T) {
		drv, err := NewGPONDriver(build(2, "2026-12-17 14:00:00"), cfg, config.OLTRuntimeConfig{})
		if err != nil {
			t.Fatal(err)
		}
		drv.(*GPONDriver).now = func() time.Time { return fixed }
		d, err := drv.FetchONUDetail(context.Background(), 1, 1, 5)
		if err != nil {
			t.Fatal(err)
		}
		if d.LastOnline != "2026-12-17 13:00:00" {
			t.Fatalf("got LastOnline=%q, want 2026-12-17 13:00:00", d.LastOnline)
		}
	})
}

func TestGPONDriver_FetchOccupiedOnuIDs_UnparsedNameFailsSafe(t *testing.T) {
	idx1 := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 1))
	idx2 := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 2))
	repo := &mockSNMP{walkData: map[string][]gosnmp.SnmpPDU{
		OIDGponOnuName: {
			{Name: OIDGponOnuName + "." + idx1, Value: []byte("gpon 0/0/1 onu 1 One")},
			{Name: OIDGponOnuName + "." + idx2, Value: []byte("customer renamed")},
		},
	}}
	drv, err := NewGPONDriver(repo, &config.Config{}, config.OLTRuntimeConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if ids, err := drv.FetchOccupiedOnuIDs(context.Background(), 1, 1); err == nil {
		t.Fatalf("expected error for unparsed ONU name, got ids=%v", ids)
	}
}

func TestResolveOLTLocation(t *testing.T) {
	tests := []struct {
		name string
		cfg  *config.Config
		want string
	}{
		{"nil config defaults to Jakarta", nil, "Asia/Jakarta"},
		{"configured zone", &config.Config{OltCfg: config.OltConfig{Timezone: " Asia/Makassar "}}, "Asia/Makassar"},
		{"invalid zone falls back to UTC", &config.Config{OltCfg: config.OltConfig{Timezone: "Not/AZone"}}, "UTC"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := resolveOLTLocation(tt.cfg).String(); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestUnresolvedInventoryCannotBeUsedForProvisioning(t *testing.T) {
	for _, name := range []string{"label only", ""} {
		for _, oid := range []string{OIDGponOnuName, OIDEponOnuName} {
			m := &mockSNMP{walkData: map[string][]gosnmp.SnmpPDU{oid: {{Name: oid + ".7", Value: name}}}}
			var d driver.OLTDriver
			if oid == OIDGponOnuName {
				d = &GPONDriver{snmpRepo: m, maxOnuPerPon: 128}
			} else {
				d = &EPONDriver{snmpRepo: m, maxOnuPerPon: 64}
			}
			ctx := context.Background()
			if _, err := d.FetchOccupiedOnuIDs(ctx, 1, 1); err == nil {
				t.Errorf("%s accepted missing identity", oid)
			}
			if _, err := d.FetchOnuSerials(ctx, 1, 1); err == nil {
				t.Errorf("%s accepted partial serials", oid)
			}
		}
	}
}
