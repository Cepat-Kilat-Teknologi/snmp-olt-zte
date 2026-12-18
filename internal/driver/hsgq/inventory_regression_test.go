package hsgq

import (
	"context"
	"testing"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/config"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver"
	"github.com/gosnmp/gosnmp"
)

func TestAuditInventory(t *testing.T) {
	for _, gpon := range []bool{true, false} {
		primary, name, status := OIDOnuMAC, OIDOnuName, OIDOnuStatus
		if gpon {
			primary, name, status = OIDGponOnuSerial, OIDGponOnuName, OIDGponOnuStatus
		}
		fail := false
		repo := &mockSNMP{walkFn: func(_ context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
			if fail {
				if oid == name {
					return context.DeadlineExceeded
				}
				return nil
			}
			switch oid {
			case primary:
				return fn(gosnmp.SnmpPDU{Name: oid + ".1.1", Value: "aabbccddeeff"})
			case name:
				return fn(gosnmp.SnmpPDU{Name: oid + ".1.2", Value: "ONU-2"})
			case status:
				return fn(gosnmp.SnmpPDU{Name: oid + ".1.2", Value: 1})
			}
			return nil
		}}
		var d driver.OLTDriver
		var err error
		if gpon {
			d, err = NewGPONDriver(repo, nil, config.OLTRuntimeConfig{})
		} else {
			d, err = NewEPONDriver(repo, nil, config.OLTRuntimeConfig{MIBProfile: config.MIBProfileHSGQ})
		}
		if err != nil {
			t.Fatal(err)
		}
		rows, err := d.FetchBoardPonONUs(t.Context(), 1, 1)
		if err != nil || len(rows) != 2 {
			t.Fatalf("bad fixture %v %v", rows, err)
		}
		ids, err := d.FetchOccupiedOnuIDs(t.Context(), 1, 1)
		if err == nil && len(ids) != 2 {
			t.Errorf("%s list=[%d %d] occupied=%v", d.Vendor(), rows[0].ID, rows[1].ID, ids)
		}
		fail = true
		ids, err = d.FetchOccupiedOnuIDs(t.Context(), 1, 1)
		if err == nil {
			t.Errorf("%s timeout in fallback -> occupied=%v error=nil", d.Vendor(), ids)
		}
	}
}
