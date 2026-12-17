package nscrtv

import "testing"

func TestEncodeAndDecodeIndex(t *testing.T) {
	idx := EncodeIndex(2, 15)
	if idx != 0x0100020F {
		t.Fatalf("EncodeIndex(2, 15) = 0x%X, want 0x0100020F", idx)
	}
	pon, onu, ok := DecodeIndex(idx)
	if !ok || pon != 2 || onu != 15 {
		t.Fatalf("DecodeIndex(0x%X) = (%d, %d, %v), want (2, 15, true)", idx, pon, onu, ok)
	}
	if _, _, ok := DecodeIndex(123); ok {
		t.Fatal("expected false for index < compositeBase")
	}
}

func TestDecodeSuffix(t *testing.T) {
	cases := []struct {
		name    string
		oid     string
		prefix  string
		wantPon int
		wantOnu int
		wantOK  bool
	}{
		{"composite index", ".1.3.6.1.4.1.50224.3.3.2.1.7.16777733", ".1.3.6.1.4.1.50224.3.3.2.1.7", 2, 5, true},
		{"composite with .0.0", "1.3.6.1.4.1.50224.3.3.3.1.4.16777473.0.0", ".1.3.6.1.4.1.50224.3.3.3.1.4", 1, 1, true},
		{"dotted pon.onu", ".1.3.6.1.4.1.17409.2.3.4.1.1.7.3.12", ".1.3.6.1.4.1.17409.2.3.4.1.1.7", 3, 12, true},
		{"mismatched prefix", ".1.3.6.1.4.1.9999.1.1", ".1.3.6.1.4.1.50224.3.3.2.1.7", 0, 0, false},
		{"non numeric", ".1.3.6.1.4.1.50224.3.3.2.1.7.abc", ".1.3.6.1.4.1.50224.3.3.2.1.7", 0, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pon, onu, ok := DecodeSuffix(tc.oid, tc.prefix)
			if ok != tc.wantOK || pon != tc.wantPon || onu != tc.wantOnu {
				t.Errorf("DecodeSuffix(%q, %q) = (%d,%d,%v), want (%d,%d,%v)",
					tc.oid, tc.prefix, pon, onu, ok, tc.wantPon, tc.wantOnu, tc.wantOK)
			}
		})
	}
}

func TestDecodeIndexAndSuffix_EdgeCases(t *testing.T) {
	if _, _, ok := DecodeIndex(0); ok {
		t.Error("expected ok=false for 0 index")
	}
	if _, _, ok := DecodeSuffix(".1.3.6.1.4.1.17409.2.3.4", ".1.3.6.1.4.1.17409.2.3.4"); ok {
		t.Error("expected ok=false when suffix is empty")
	}
	if _, _, ok := DecodeSuffix(".1.3.6.1.4.1.99999.1", ".1.3.6.1.4.1.17409.2.3.4"); ok {
		t.Error("expected ok=false on prefix mismatch")
	}
	if _, _, ok := DecodeSuffix(".1.3.6.1.4.1.17409.2.3.4.notanint", ".1.3.6.1.4.1.17409.2.3.4"); ok {
		t.Error("expected ok=false on non-integer suffix")
	}
}

func TestDecodeIndexAndSuffix_RemainingBranches(t *testing.T) {
	if _, _, ok := DecodeIndex(0x01000000); ok {
		t.Error("pon=0 onu=0 composite index should fail")
	}
	if _, _, ok := DecodeSuffix(".1.3.6.1.4.1.17409.2.3.4.", ".1.3.6.1.4.1.17409.2.3.4"); ok {
		t.Error("trailing dot empty suffix should fail")
	}
	if _, _, ok := DecodeSuffix(".1.3.6.1.4.1.17409.2.3.4.5", ".1.3.6.1.4.1.17409.2.3.4"); ok {
		t.Error("single non-composite integer suffix should fail")
	}
}

func TestDecodeIndex_RejectsForeignUpperBytes(t *testing.T) {
	for _, idx := range []uint32{0x0101020F, 0x0200020F, 0x0001020F, 0xFF00020F} {
		if _, _, ok := DecodeIndex(idx); ok {
			t.Errorf("DecodeIndex(0x%X) accepted an index outside the 0x0100xxxx range", idx)
		}
	}
}

func TestEncodeIndex_OutOfRangeDoesNotAlias(t *testing.T) {
	for _, tc := range [][2]int{{0, 1}, {1, 0}, {256, 1}, {1, 256}, {-1, 1}} {
		if got := EncodeIndex(tc[0], tc[1]); got != 0 {
			t.Errorf("EncodeIndex(%d, %d) = 0x%X, want 0", tc[0], tc[1], got)
		}
	}
	if got := EncodeIndex(255, 255); got != 0x0100FFFF {
		t.Errorf("EncodeIndex(255, 255) = 0x%X, want 0x0100FFFF", got)
	}
}
