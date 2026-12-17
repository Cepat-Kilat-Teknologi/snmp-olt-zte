package nscrtv

import (
	"strconv"
	"strings"
)

// NSCRTV-EPON-ONU-MIB (.1.3.6.1.4.1.17409.2.3.4) constants shared across
// OEM EPON OLT firmware (HSGQ OEM, C-Data EPON, Hioso EPON).
const (
	BaseOID = ".1.3.6.1.4.1.17409.2.3.4"

	OIDOnuDeviceIndex = ".1.3.6.1.4.1.17409.2.3.4.1.1.1"
	OIDOnuName        = ".1.3.6.1.4.1.17409.2.3.4.1.1.2"
	OIDOnuType        = ".1.3.6.1.4.1.17409.2.3.4.1.1.3"
	OIDOnuMAC         = ".1.3.6.1.4.1.17409.2.3.4.1.1.7"
	OIDOnuStatus      = ".1.3.6.1.4.1.17409.2.3.4.1.1.8"
	OIDOnuDistance    = ".1.3.6.1.4.1.17409.2.3.4.1.1.15"

	OIDOnuRxPower = ".1.3.6.1.4.1.17409.2.3.4.2.1.4"
	OIDOnuTxPower = ".1.3.6.1.4.1.17409.2.3.4.2.1.5"
)

const compositeBase uint32 = 0x01000000

// EncodeIndex encodes (ponID, onuID) into the 32-bit EPON ONU composite index:
//
//	0x01000000 | (ponID << 8) | onuID
//
// Values outside 1..255 do not fit a byte and would alias another ONU, so
// they return 0, an index no device answers for.
func EncodeIndex(ponID, onuID int) uint32 {
	if ponID < 1 || ponID > 0xFF || onuID < 1 || onuID > 0xFF {
		return 0
	}
	return compositeBase | (uint32(ponID&0xFF) << 8) | uint32(onuID&0xFF)
}

// DecodeIndex decodes a 32-bit EPON ONU composite index into (ponID, onuID).
func DecodeIndex(idx uint32) (ponID, onuID int, ok bool) {
	if idx>>16 != compositeBase>>16 {
		return 0, 0, false
	}
	ponID = int((idx >> 8) & 0xFF)
	onuID = int(idx & 0xFF)
	if ponID < 1 || onuID < 1 {
		return 0, 0, false
	}
	return ponID, onuID, true
}

// DecodeSuffix extracts (ponID, onuID) from an SNMP OID returned under prefix.
// Supports both:
//   - 32-bit composite integer index: <prefix>.<idx> or <prefix>.<idx>.0.0
//   - dotted PON/ONU suffix:          <prefix>.<pon>.<onu>
func DecodeSuffix(oid, prefix string) (ponID, onuID int, ok bool) {
	normOID := strings.TrimPrefix(strings.TrimSpace(oid), ".")
	normPrefix := strings.TrimPrefix(strings.TrimSpace(prefix), ".")
	if !strings.HasPrefix(normOID, normPrefix+".") {
		return 0, 0, false
	}
	suffix := strings.TrimPrefix(normOID, normPrefix+".")
	if suffix == "" {
		return 0, 0, false
	}
	parts := strings.Split(suffix, ".")
	first, err := strconv.ParseUint(parts[0], 10, 32)
	if err != nil {
		return 0, 0, false
	}
	if first >= uint64(compositeBase) {
		return DecodeIndex(uint32(first))
	}
	if len(parts) >= 2 {
		p, err1 := strconv.Atoi(parts[0])
		o, err2 := strconv.Atoi(parts[1])
		if err1 == nil && err2 == nil && p >= 1 && o >= 1 {
			return p, o, true
		}
	}
	return 0, 0, false
}
