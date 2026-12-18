package hsgq

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/config"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver/nscrtv"
	"github.com/gosnmp/gosnmp"
)

func TestGPONDriver_SNMPAndHybridHTTP(t *testing.T) {
	if _, err := NewGPONDriver(nil, &config.Config{}, config.OLTRuntimeConfig{}); err == nil {
		t.Fatal("expected error when snmpRepo is nil")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/userlogin":
			w.Header().Set("X-Token", "gpon-tok")
			_, _ = w.Write([]byte(`{"code":1,"message":"success"}`))
		case "/ontinfo_table":
			_, _ = w.Write([]byte(`{"code":1,"data":[
				{"port_id":1,"ont_id":1,"identifier":"HG8145V5","ont_description":"Jl. Melati 10","last_u_time":"2026/12/01 10:00:00","last_d_time":"2026/12/01 09:30:00","last_d_cause":"Power down"},
				{"port_id":1,"ont_id":2,"identifier":"F609","ont_description":"","last_u_time":"2026/11/30 08:00:00","last_d_time":"2026/12/02 08:00:00","last_d_cause":"Laser out"},
				{"port_id":2,"ont_id":1,"identifier":"OTHER","ont_description":"Other PON"}
			]}`))
		}
	}))
	defer srv.Close()

	idx1 := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 1))
	idx2 := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 2))
	idxP2 := fmt.Sprintf("%d", nscrtv.EncodeIndex(2, 1))

	repo := &mockSNMP{
		walkFn: func(_ context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
			switch oid {
			case OIDGponOnuSerial:
				_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx1, Value: []byte{'H', 'W', 'T', 'C', 0x00, 0x00, 0x00, 0x01}})
				_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx2, Value: "ZTEG11223344"})
				_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idxP2, Value: "ZTEG99999999"})
			case OIDGponOnuName:
				_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx1, Value: []byte("Pelanggan-GPON-1")})
				_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx2, Value: []byte("Pelanggan-GPON-2")})
			case OIDGponOnuStatus:
				_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx1, Value: 1})
				_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx2, Value: 0})
			case OIDGponOnuVendor:
				_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx1, Value: []byte("HWTC")})
			case OIDGponOnuModel:
				_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx1, Value: []byte("HG8145V5")})
			case OIDGponOnuRxPower:
				_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx1 + ".0.0", Value: -1936})
				_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx2 + ".0.0", Value: 0})
			}
			return nil
		},
		getFn: func(_ context.Context, oids []string) (*gosnmp.SnmpPacket, error) {
			vars := make([]gosnmp.SnmpPDU, 0, len(oids))
			for _, oid := range oids {
				switch oid {
				case OIDGponOnuName + "." + idx1:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("Pelanggan-GPON-1")})
				case OIDGponOnuStatus + "." + idx1:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 1})
				case OIDGponOnuVendor + "." + idx1:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("HWTC")})
				case OIDGponOnuModel + "." + idx1:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("HG8145V5")})
				case OIDGponOnuSerial + "." + idx1:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte{'H', 'W', 'T', 'C', 0x00, 0x00, 0x00, 0x01}})
				case OIDGponOnuDistance + "." + idx1:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 1250})
				case OIDGponOnuLastUp + "." + idx1:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("2026-12-01 10:00:00")})
				case OIDGponOnuDownReason + "." + idx1:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("Power down")})
				case OIDGponOnuOnlineTime + "." + idx1:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 17280000}) // 2 days in centiseconds
				case OIDGponOnuRxPower + "." + idx1 + ".0.0":
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: -1936})
				case OIDGponOnuTxPower + "." + idx1 + ".0.0":
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 210})
				case OIDGponOnuName + "." + idx2:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("Pelanggan-GPON-2")})
				case OIDGponOnuStatus + "." + idx2:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: 0})
				case OIDGponOnuSerial + "." + idx2:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: "ZTEG11223344"})
				case OIDGponOnuDownReason + "." + idx2:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Value: []byte("Laser out")})
				default:
					vars = append(vars, gosnmp.SnmpPDU{Name: oid, Type: gosnmp.NoSuchInstance})
				}
			}
			return &gosnmp.SnmpPacket{Variables: vars}, nil
		},
	}

	drv, err := NewGPONDriver(repo, &config.Config{}, config.OLTRuntimeConfig{
		Vendor:   config.VendorHSGQGPON,
		HTTPURL:  srv.URL,
		HTTPUser: "admin",
		HTTPPass: "pass123",
	})
	if err != nil {
		t.Fatalf("NewGPONDriver: %v", err)
	}
	drv.(*GPONDriver).now = func() time.Time { return time.Date(2026, 12, 3, 10, 0, 0, 0, time.FixedZone("WIB", 7*3600)) }
	if drv.Vendor() != config.VendorHSGQGPON || drv.MaxOnuPerPon() != config.DefaultHSGQGPONMaxOnuPerPon {
		t.Fatalf("vendor=%q maxOnu=%d", drv.Vendor(), drv.MaxOnuPerPon())
	}

	list, err := drv.FetchBoardPonONUs(context.Background(), 1, 1)
	if err != nil || len(list) != 2 {
		t.Fatalf("FetchBoardPonONUs = %d, err=%v", len(list), err)
	}
	if list[0].SerialNumber != "HWTC00000001" || list[0].OnuType != "HWTC/HG8145V5" || list[0].RXPower != "-19.36" || list[0].Status != "Online" {
		t.Fatalf("list[0] mismatch: %+v", list[0])
	}
	if list[1].SerialNumber != "ZTEG11223344" || list[1].OnuType != "F609" || list[1].RXPower != "N/A" || list[1].Status != "Offline" {
		t.Fatalf("list[1] mismatch: %+v", list[1])
	}

	d1, err := drv.FetchONUDetail(context.Background(), 1, 1, 1)
	if err != nil {
		t.Fatalf("FetchONUDetail(1): %v", err)
	}
	if d1.Description != "Jl. Melati 10" || d1.SerialNumber != "HWTC00000001" ||
		d1.Uptime != "2 days 0 hours 0 minutes 0 seconds" ||
		d1.LastDownTimeDuration != "0 days 0 hours 30 minutes 0 seconds" ||
		d1.LastOfflineReason != "PowerOff" || d1.GponOpticalDistance != "1250" ||
		d1.IPAddress != "0.0.0.0" {
		t.Fatalf("detail 1 mismatch: %+v", d1)
	}

	d2, err := drv.FetchONUDetail(context.Background(), 1, 1, 2)
	if err != nil {
		t.Fatalf("FetchONUDetail(2): %v", err)
	}
	if d2.Description != "Pelanggan-GPON-2" || d2.OnuType != "F609" ||
		d2.Uptime != "0 days 0 hours 0 minutes 0 seconds" ||
		d2.LastOfflineReason != "LOS" || d2.RXPower != "N/A" || d2.TXPower != "N/A" {
		t.Fatalf("detail 2 mismatch: %+v", d2)
	}

	// Empty slot returns zero struct (404 parity)
	dEmpty, err := drv.FetchONUDetail(context.Background(), 1, 1, 99)
	if err != nil || dEmpty.ID != 0 {
		t.Fatalf("expected empty ONU for slot 99, got %+v err=%v", dEmpty, err)
	}

	occupied, err := drv.FetchOccupiedOnuIDs(context.Background(), 1, 1)
	if err != nil || len(occupied) != 2 || occupied[0] != 1 || occupied[1] != 2 {
		t.Fatalf("occupied = %v err=%v", occupied, err)
	}

	serials, err := drv.FetchOnuSerials(context.Background(), 1, 1)
	if err != nil || len(serials) != 2 || serials[0].SerialNumber != "HWTC00000001" {
		t.Fatalf("serials = %+v err=%v", serials, err)
	}

	drv.(*GPONDriver).InvalidatePonCache(1, 1)
}

func TestGPONDriver_ClassifyErrorsAndEdgeCases(t *testing.T) {
	if _, err := NewGPONDriver(nil, &config.Config{}, config.OLTRuntimeConfig{}); err == nil {
		t.Fatal("expected error for nil repo")
	}

	repo := &mockSNMP{
		walkFn: func(context.Context, string, func(gosnmp.SnmpPDU) error) error {
			return errors.New("walk err")
		},
		getFn: func(context.Context, []string) (*gosnmp.SnmpPacket, error) {
			return nil, errors.New("get err")
		},
	}
	drv, err := NewGPONDriver(repo, &config.Config{}, config.OLTRuntimeConfig{UseWalk: true})
	if err != nil {
		t.Fatal(err)
	}
	if kind, ok := drv.ClassifyUplinkPort("GE01"); !ok || kind != "1G" {
		t.Fatalf("ClassifyUplinkPort(GE01) = (%q, %v)", kind, ok)
	}
	if _, err := drv.FetchBoardPonONUs(context.Background(), 1, 1); err == nil {
		t.Error("expected FetchBoardPonONUs error")
	}
	if _, err := drv.FetchOccupiedOnuIDs(context.Background(), 1, 1); err == nil {
		t.Error("expected FetchOccupiedOnuIDs error")
	}
	if _, err := drv.FetchOnuSerials(context.Background(), 1, 1); err == nil {
		t.Error("expected FetchOnuSerials error")
	}
	if _, err := drv.FetchONUDetail(context.Background(), 1, 1, 1); err == nil {
		t.Error("expected FetchONUDetail error")
	}

	idx1 := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 2))
	idxOther := fmt.Sprintf("%d", nscrtv.EncodeIndex(2, 1))
	repo.walkFn = func(_ context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
		if oid == OIDGponOnuSerial {
			_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx1, Value: []byte("HWTC\x01\x02\x03\x04")})
			_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idxOther, Value: []byte("HWTC\x05\x06\x07\x08")})
			_ = fn(gosnmp.SnmpPDU{Name: oid + ".bad", Value: []byte("HWTC\x00\x00\x00\x00")})
		}
		return nil
	}
	occ, err := drv.FetchOccupiedOnuIDs(context.Background(), 1, 1)
	if err != nil || len(occ) != 1 || occ[0] != 2 {
		t.Fatalf("FetchOccupiedOnuIDs = %v, err = %v", occ, err)
	}
	sers, err := drv.FetchOnuSerials(context.Background(), 1, 1)
	if err != nil || len(sers) != 1 || sers[0].SerialNumber != "HWTC01020304" {
		t.Fatalf("FetchOnuSerials = %+v, err = %v", sers, err)
	}
	repo.getFn = func(context.Context, []string) (*gosnmp.SnmpPacket, error) {
		return &gosnmp.SnmpPacket{}, nil
	}
	if _, err := drv.FetchONUDetail(context.Background(), 1, 1, 9); err != nil {
		t.Errorf("empty GPON detail packet should return fallback struct without error, got %v", err)
	}
}

func TestGPONDriver_AdditionalCoverageBranches(t *testing.T) {
	idx1 := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 5))
	idx2 := fmt.Sprintf("%d", nscrtv.EncodeIndex(1, 2))
	repo := &mockSNMP{
		walkFn: func(_ context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
			if oid == OIDGponOnuName {
				_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx1, Value: []byte("G-5")})
				_ = fn(gosnmp.SnmpPDU{Name: oid + "." + idx2, Value: []byte("G-2")})
			}
			return nil
		},
	}
	drv, err := NewGPONDriver(repo, &config.Config{}, config.OLTRuntimeConfig{})
	if err != nil {
		t.Fatal(err)
	}
	occ, err := drv.FetchOccupiedOnuIDs(context.Background(), 1, 1)
	if err != nil || len(occ) != 2 || occ[0] != 2 || occ[1] != 5 {
		t.Fatalf("GPON occupied fallback = %v, err = %v", occ, err)
	}

	// Status & Name walk error branches
	repo.walkFn = func(_ context.Context, oid string, _ func(gosnmp.SnmpPDU) error) error {
		if oid == OIDGponOnuStatus {
			return errors.New("status err")
		}
		return nil
	}
	if _, err := drv.FetchBoardPonONUs(context.Background(), 1, 1); err == nil {
		t.Error("expected status walk error")
	}
	repo.walkFn = func(_ context.Context, oid string, _ func(gosnmp.SnmpPDU) error) error {
		if oid == OIDGponOnuName {
			return errors.New("name err")
		}
		return nil
	}
	if _, err := drv.FetchBoardPonONUs(context.Background(), 1, 1); err == nil {
		t.Error("expected name walk error")
	}
}
