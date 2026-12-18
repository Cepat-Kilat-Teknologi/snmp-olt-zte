package zte

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/config"
	"github.com/gosnmp/gosnmp"
)

func TestEncodeDecodeEPONIndex_And_NewDriver(t *testing.T) {
	idx := EncodeEPONIndex(8, 3, 12)
	slot, pon, onu, ok := DecodeEPONIndex(idx)
	if !ok || slot != 8 || pon != 3 || onu != 12 {
		t.Fatalf("DecodeEPONIndex(0x%x) = (%d,%d,%d,%v), want (8,3,12,true)", idx, slot, pon, onu, ok)
	}
	if _, _, _, ok := DecodeEPONIndex(0x10010100); ok {
		t.Error("expected non-0x3 prefix to fail DecodeEPONIndex")
	}
	if _, _, _, ok := DecodeEPONIndex(idx | 0x01); ok {
		t.Error("expected non-zero LSB to fail DecodeEPONIndex")
	}

	if _, err := NewEPONDriver(nil, nil, config.OLTRuntimeConfig{}); err == nil {
		t.Fatal("expected error for nil snmpRepo")
	}
	drv, err := NewEPONDriver(&mockSNMP{}, nil, config.OLTRuntimeConfig{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if drv.Vendor() != config.VendorZTEEPON || drv.MaxOnuPerPon() != config.DefaultZTEEPONMaxOnuPerPon {
		t.Fatalf("vendor=%q maxOnu=%d", drv.Vendor(), drv.MaxOnuPerPon())
	}
	if _, ok := drv.ClassifyUplinkPort("epon_1/8/1"); ok {
		t.Error("epon_1/8/1 must not be classified as uplink")
	}
	if k, ok := drv.ClassifyUplinkPort("xgei_1/19/1"); !ok || k != "10G" {
		t.Errorf("xgei_1/19/1 = (%q,%v), want (10G,true)", k, ok)
	}
}

func TestEPONDriver_FetchListDetailOccupiedAndSerials(t *testing.T) {
	idx1 := strconv.Itoa(EncodeEPONIndex(8, 1, 1))
	idx2 := strconv.Itoa(EncodeEPONIndex(8, 1, 2))
	idxOther := strconv.Itoa(EncodeEPONIndex(8, 2, 1))

	repo := &mockSNMP{
		walkData: map[string][]gosnmp.SnmpPDU{
			OIDEponOnuState: {
				{Name: OIDEponOnuState + "." + idx1, Value: 1},
				{Name: OIDEponOnuState + "." + idx2, Value: 2},
				{Name: OIDEponOnuState + "." + idxOther, Value: 1},
			},
			OIDEponOnuMAC: {
				{Name: OIDEponOnuMAC + "." + idx1, Value: []byte{0x02, 0x00, 0x00, 0x00, 0x00, 0x01}},
				{Name: OIDEponOnuMAC + "." + idx2, Value: []byte{0x02, 0x00, 0x00, 0x00, 0x00, 0x02}},
			},
			OIDEponOnuModel: {
				{Name: OIDEponOnuModel + "." + idx1, Value: []byte("F663")},
				{Name: OIDEponOnuModel + "." + idx2, Value: []byte("F401")},
			},
		},
		getMap: map[string]gosnmp.SnmpPDU{
			OIDEponOnuState + "." + idx1: {Name: OIDEponOnuState + "." + idx1, Value: 1},
			OIDEponOnuMAC + "." + idx1:   {Name: OIDEponOnuMAC + "." + idx1, Value: []byte{0x02, 0x00, 0x00, 0x00, 0x00, 0x01}},
			OIDEponOnuModel + "." + idx1: {Name: OIDEponOnuModel + "." + idx1, Value: []byte("F663")},

			OIDEponOnuState + "." + idx2: {Name: OIDEponOnuState + "." + idx2, Value: 2},
			OIDEponOnuMAC + "." + idx2:   {Name: OIDEponOnuMAC + "." + idx2, Value: []byte{0x02, 0x00, 0x00, 0x00, 0x00, 0x02}},
			OIDEponOnuModel + "." + idx2: {Name: OIDEponOnuModel + "." + idx2, Value: []byte("F401")},
		},
	}

	drv, _ := NewEPONDriver(repo, nil, config.OLTRuntimeConfig{})
	ctx := context.Background()

	list, err := drv.FetchBoardPonONUs(ctx, 8, 1)
	if err != nil || len(list) != 2 {
		t.Fatalf("FetchBoardPonONUs: len=%d err=%v", len(list), err)
	}
	if list[0].OnuType != "F663" || list[0].SerialNumber != "02:00:00:00:00:01" || list[0].Status != "Online" || list[0].RXPower != "N/A" {
		t.Errorf("EPON ONU 1 mismatch: %+v", list[0])
	}
	if list[1].Status != "Offline" {
		t.Errorf("EPON ONU 2 mismatch: %+v", list[1])
	}

	det1, err := drv.FetchONUDetail(ctx, 8, 1, 1)
	if err != nil || det1.OnuType != "F663" || det1.SerialNumber != "02:00:00:00:00:01" || det1.Status != "Online" {
		t.Errorf("det1 mismatch: %+v err=%v", det1, err)
	}
	det2, err := drv.FetchONUDetail(ctx, 8, 1, 2)
	if err != nil || det2.Status != "Offline" || det2.Uptime != "0 days 0 hours 0 minutes 0 seconds" {
		t.Errorf("det2 mismatch: %+v err=%v", det2, err)
	}
	emptyDet, err := drv.FetchONUDetail(ctx, 8, 1, 40)
	if err != nil || emptyDet.ID != 0 {
		t.Errorf("expected zero struct for empty slot, got %+v err=%v", emptyDet, err)
	}

	occ, err := drv.FetchOccupiedOnuIDs(ctx, 8, 1)
	if err != nil || len(occ) != 2 || occ[0] != 1 || occ[1] != 2 {
		t.Errorf("occupied = %v err=%v", occ, err)
	}
	sns, err := drv.FetchOnuSerials(ctx, 8, 1)
	if err != nil || len(sns) != 2 || sns[0].SerialNumber != "02:00:00:00:00:01" {
		t.Errorf("serials = %+v err=%v", sns, err)
	}

	boom := errors.New("timeout")
	dErr, _ := NewEPONDriver(&mockSNMP{walkErr: map[string]error{OIDEponOnuState: boom, OIDEponOnuMAC: boom}, getErr: boom}, nil, config.OLTRuntimeConfig{})
	if _, err := dErr.FetchBoardPonONUs(ctx, 8, 1); err == nil {
		t.Error("expected walk error")
	}
	if _, err := dErr.FetchONUDetail(ctx, 8, 1, 1); err == nil {
		t.Error("expected get error")
	}
	if _, err := dErr.FetchOccupiedOnuIDs(ctx, 8, 1); err == nil {
		t.Error("expected occupied walk error")
	}
	if _, err := dErr.FetchOnuSerials(ctx, 8, 1); err == nil {
		t.Error("expected serials walk error")
	}
}

func TestEPONDriver_DecodeAndWalkEdgeCases(t *testing.T) {
	if _, _, _, ok := DecodeEPONIndex(0); ok {
		t.Error("0 index should fail DecodeEPONIndex")
	}
	if _, _, _, ok := DecodeEPONIndex(EncodeEPONIndex(0, 1, 1)); ok {
		t.Error("slot 0 should fail DecodeEPONIndex")
	}

	errRepo := &mockSNMP{
		walkErr: map[string]error{
			OIDEponOnuMAC:   errors.New("walk err"),
			OIDEponOnuModel: errors.New("walk err"),
			OIDEponOnuState: errors.New("walk err"),
		},
	}
	drv, err := NewEPONDriver(errRepo, &config.Config{}, config.OLTRuntimeConfig{UseWalk: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := drv.FetchBoardPonONUs(context.Background(), 8, 1); err == nil {
		t.Error("expected FetchBoardPonONUs error")
	}
}

func TestEPONDriver_RemainingBranches(t *testing.T) {
	// Invalid suffix in walkPonColumn + Get error in FetchONUDetail
	drv, _ := NewEPONDriver(&mockSNMP{
		walkData: map[string][]gosnmp.SnmpPDU{
			OIDEponOnuState: {{Name: OIDEponOnuState + ".notanint", Value: 1}},
		},
		getErr: errors.New("get err"),
	}, &config.Config{}, config.OLTRuntimeConfig{})
	if list, err := drv.FetchBoardPonONUs(context.Background(), 8, 1); err != nil || len(list) != 0 {
		t.Fatalf("bad suffix should be skipped: %v, %v", list, err)
	}
	if _, err := drv.FetchONUDetail(context.Background(), 8, 1, 1); err == nil {
		t.Error("expected Get error on detail")
	}
}

func TestEPONDriver_DetailStatusOnlyIsNotFound(t *testing.T) {
	idx := strconv.Itoa(EncodeEPONIndex(8, 1, 5))
	repo := &mockSNMP{getMap: map[string]gosnmp.SnmpPDU{
		OIDEponOnuState + "." + idx: {Name: OIDEponOnuState + "." + idx, Value: 1},
	}}
	drv, _ := NewEPONDriver(repo, nil, config.OLTRuntimeConfig{})
	det, err := drv.FetchONUDetail(context.Background(), 8, 1, 5)
	if err != nil || det.ID != 0 {
		t.Errorf("status-only slot must be not-found, got %+v err=%v", det, err)
	}
}

func TestETGOPortBoundary(t *testing.T) {
	for _, port := range []int{0, 9, 16} {
		if EncodeEPONIndex(1, port, 1) != 0 {
			t.Fatalf("accepted port %d", port)
		}
	}
	for port := 1; port <= 8; port++ {
		_, got, _, ok := DecodeEPONIndex(EncodeEPONIndex(1, port, 1))
		if !ok || got != port {
			t.Fatalf("port %d decoded as %d", port, got)
		}
	}
}
