package cdata

import (
	"testing"

	"github.com/gosnmp/gosnmp"
)

func TestAuditScale(t *testing.T) {
	if rx := parseCDataGponRxPower(-4000, 1000); rx != "" {
		t.Errorf("RX sentinel -4000 -> %s dBm", rx)
	}
}
func TestAuditCData(t *testing.T) {
	repo := &mockSNMP{walkData: map[string][]gosnmp.SnmpPDU{
		OIDGponOnuName:   {{Name: OIDGponOnuName + ".4718593", Value: "gpon 0/0/1 onu 1 A"}},
		OIDGponOnuSerial: {{Name: OIDGponOnuSerial + ".4718593", Value: "TEST00000001"}, {Name: OIDGponOnuSerial + ".4718594", Value: "TEST00000002"}},
	}}
	d := &GPONDriver{snmpRepo: repo, maxOnuPerPon: 128}
	if ids, err := d.FetchOccupiedOnuIDs(t.Context(), 1, 1); err == nil && len(ids) == 1 {
		t.Errorf("unmapped serial index ignored: occupied=%v err=nil", ids)
	}
	repo.walkData[OIDGponOnuName] = append(repo.walkData[OIDGponOnuName], gosnmp.SnmpPDU{Name: OIDGponOnuName + ".4718594", Value: "label-only"})
	for _, p := range []int{1, 2} {
		if _, err := d.FetchBoardPonONUs(t.Context(), 1, p); err != nil {
			t.Errorf("single bad label makes PON %d return error %v", p, err)
		}
	}
}
