package zte

import (
	"fmt"
	"testing"

	"github.com/gosnmp/gosnmp"
)

func TestAuditC600(t *testing.T) {
	k := fmt.Sprintf("%s.%d", OIDC600OnuPhase, EncodeC600IfIndex(3, 1))
	row := gosnmp.SnmpPDU{Name: k + ".5", Value: 4}
	repo := &mockSNMP{walkData: map[string][]gosnmp.SnmpPDU{k: {row}}, getMap: map[string]gosnmp.SnmpPDU{row.Name: row}}
	d := &C600Driver{snmpRepo: repo, maxOnuPerPon: 128}
	list, err := d.FetchBoardPonONUs(t.Context(), 3, 1)
	if err != nil {
		t.Fatal(err)
	}
	detail, err := d.FetchONUDetail(t.Context(), 3, 1, 5)
	if err != nil {
		t.Fatal(err)
	}
	occupied, err := d.FetchOccupiedOnuIDs(t.Context(), 3, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) > 0 && detail.ID == 0 {
		t.Errorf("phase only: list ID=%d status=%s occupied=%v detail ID=%d", list[0].ID, list[0].Status, occupied, detail.ID)
	}
}
func TestAuditETGO(t *testing.T) {
	i := EncodeEPONIndex(3, 5, 7)
	if s, p, o, ok := DecodeEPONIndex(i | (1 << 24)); ok {
		t.Errorf("noncanonical %#x and %#x alias %d/%d/%d", i, i|(1<<24), s, p, o)
	}
}
