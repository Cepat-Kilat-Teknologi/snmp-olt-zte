package driver

import (
	"context"
	"encoding/hex"
	"fmt"
	"math"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/config"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/model"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/repository"
)

// OIDSysDescr is the standard SNMPv2-MIB sysDescr.0 OID.
const OIDSysDescr = "1.3.6.1.2.1.1.1.0"

// OLTDriver defines the vendor-specific SNMP data-fetching contract.
// Shared orchestration (Redis caching, singleflight, pagination, pre-warming,
// uplink aggregation) lives in internal/usecase/driver_usecase.go so new vendors
// (HSGQ, Hioso, C-Data, Huawei) only implement SNMP OID mapping & decoding.
type OLTDriver interface {
	Vendor() string
	MaxOnuPerPon() int
	FetchBoardPonONUs(ctx context.Context, boardID, ponID int) ([]model.ONUInfoPerBoard, error)
	FetchONUDetail(ctx context.Context, boardID, ponID, onuID int) (model.ONUCustomerInfo, error)
	FetchOccupiedOnuIDs(ctx context.Context, boardID, ponID int) ([]int, error)
	FetchOnuSerials(ctx context.Context, boardID, ponID int) ([]model.OnuSerialNumber, error)
	ClassifyUplinkPort(ifName string) (kind string, ok bool)
}

// PonCacheInvalidator is optionally implemented by drivers that maintain an
// internal per-PON cache (such as HSGQ HTTP enrichment) so explicit cache
// clears and SNMP trap verification always read fresh device state.
type PonCacheInvalidator interface {
	InvalidatePonCache(boardID, ponID int)
}

// Factory constructs an OLTDriver for a single registered OLT instance.
type Factory func(snmpRepo repository.SnmpRepositoryInterface, cfg *config.Config, olt config.OLTRuntimeConfig) (OLTDriver, error)

var (
	regMu     sync.RWMutex
	factories = make(map[string]Factory)
)

// Register registers a driver factory for a normalized vendor identifier.
// Typically called from each vendor package's init().
func Register(vendor string, factory Factory) {
	v := strings.ToLower(strings.TrimSpace(vendor))
	if v == "" || factory == nil {
		return
	}
	regMu.Lock()
	defer regMu.Unlock()
	factories[v] = factory
}

// Build instantiates an OLTDriver for the given vendor.
func Build(vendor string, snmpRepo repository.SnmpRepositoryInterface, cfg *config.Config, olt config.OLTRuntimeConfig) (OLTDriver, error) {
	v := strings.ToLower(strings.TrimSpace(vendor))
	regMu.RLock()
	factory, ok := factories[v]
	regMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("no OLT driver registered for vendor %q", vendor)
	}
	return factory(snmpRepo, cfg, olt)
}

// IsRegistered reports whether a non-ZTE driver factory is registered for vendor.
func IsRegistered(vendor string) bool {
	v := strings.ToLower(strings.TrimSpace(vendor))
	regMu.RLock()
	_, ok := factories[v]
	regMu.RUnlock()
	return ok
}

// RegisteredVendors returns the sorted list of registered driver vendor names.
func RegisteredVendors() []string {
	regMu.RLock()
	defer regMu.RUnlock()
	out := make([]string, 0, len(factories))
	for k := range factories {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// PDUInt extracts an int from any gosnmp integer representation.
func PDUInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int8:
		return int(n), true
	case int16:
		return int(n), true
	case int32:
		return int(n), true
	case int64:
		return int(n), true
	case uint:
		return int(n), true
	case uint8:
		return int(n), true
	case uint16:
		return int(n), true
	case uint32:
		return int(n), true
	case uint64:
		return int(n), true
	default:
		return 0, false
	}
}

// PDUString safely converts a gosnmp OctetString/string PDU value to a trimmed string.
func PDUString(v any) string {
	switch s := v.(type) {
	case string:
		return strings.TrimRight(strings.TrimSpace(s), "\x00")
	case []byte:
		return strings.TrimRight(strings.TrimSpace(string(s)), "\x00")
	default:
		return ""
	}
}

// FormatMAC normalizes an SNMP MAC address (6-byte OctetString or hex/delimited
// string such as "aabbccddeeff", "aa-bb-cc-dd-ee-ff", "AA:BB:CC:DD:EE:FF")
// into canonical IEEE 802 uppercase colon-separated format: "AA:BB:CC:DD:EE:FF".
// Returns "" if the input is not a valid 6-byte / 12-hex MAC address.
func FormatMAC(raw any) string {
	switch v := raw.(type) {
	case []byte:
		if len(v) == 6 {
			return fmt.Sprintf("%02X:%02X:%02X:%02X:%02X:%02X", v[0], v[1], v[2], v[3], v[4], v[5])
		}
		return formatMACString(string(v))
	case string:
		return formatMACString(v)
	default:
		return ""
	}
}

func formatMACString(s string) string {
	s = strings.TrimRight(strings.TrimSpace(s), "\x00")
	if s == "" {
		return ""
	}
	var hexBuf strings.Builder
	hexBuf.Grow(12)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			hexBuf.WriteByte(c)
		case c >= 'a' && c <= 'f':
			hexBuf.WriteByte(c - 'a' + 'A')
		case c >= 'A' && c <= 'F':
			hexBuf.WriteByte(c)
		case c == ':' || c == '-' || c == '.' || c == ' ':
			continue
		default:
			return ""
		}
	}
	hex := hexBuf.String()
	if len(hex) != 12 {
		return ""
	}
	return fmt.Sprintf("%s:%s:%s:%s:%s:%s", hex[0:2], hex[2:4], hex[4:6], hex[6:8], hex[8:10], hex[10:12])
}

// FormatOpticalPower converts a raw SNMP optical RX power value (scaled integer
// or numeric string) into a 2-decimal dBm string (e.g. "-19.42").
// Readings outside (-40.0, 0.0) dBm are treated as invalid and return "". That
// drops the vendor sentinels for offline ONUs: raw 0, raw -1 and the -40 dBm floor.
func FormatOpticalPower(raw any, scale float64) string {
	return formatOpticalRange(raw, scale, -40.0, -0.0001)
}

// FormatTxPower converts a raw SNMP optical TX power value into a 2-decimal
// dBm string (e.g. "2.10"). Rejects raw 0, raw -1 and values outside (-40.0, 15.0].
func FormatTxPower(raw any, scale float64) string {
	return formatOpticalRange(raw, scale, -40.0, 15.0)
}

func formatOpticalRange(raw any, scale, minDBm, maxDBm float64) string {
	if scale <= 0 {
		scale = config.DefaultHSGQRxScale
	}
	var val float64
	if n, ok := PDUInt(raw); ok {
		if n == 0 || n == -1 || n == -4000 || n == 65535 {
			return ""
		}
		val = float64(n) / scale
	} else {
		s := PDUString(raw)
		if s == "" || s == "-1" {
			return ""
		}
		s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(s, "dBm"), "dbm"))
		parsed, err := strconv.ParseFloat(s, 64)
		if err != nil || parsed == 0 {
			return ""
		}
		val = parsed
	}
	if math.IsNaN(val) || math.IsInf(val, 0) || val <= minDBm || val > maxDBm {
		return ""
	}
	return strconv.FormatFloat(val, 'f', 2, 64)
}

// NormalizeStatus maps vendor integer or string ONU status values to the
// canonical ZTE API status strings ("Online", "Offline", "LOS", "Dying Gasp",
// "Auth Failed", "Logging", "Synchronization", "Unknown").
func NormalizeStatus(raw any) string {
	if n, ok := PDUInt(raw); ok {
		switch n {
		case 1:
			return "Online"
		case 2, 0:
			return "Offline"
		case 3:
			return "LOS"
		case 4:
			return "Dying Gasp"
		case 5:
			return "Auth Failed"
		default:
			return "Unknown"
		}
	}
	s := strings.ToLower(PDUString(raw))
	if s == "" {
		return "Unknown"
	}
	switch {
	case strings.Contains(s, "online"), s == "up", s == "1", s == "registered":
		return "Online"
	case strings.Contains(s, "dying"):
		return "Dying Gasp"
	case strings.Contains(s, "los") && !strings.Contains(s, "closed"):
		return "LOS"
	case strings.Contains(s, "auth"):
		return "Auth Failed"
	case strings.Contains(s, "logging"):
		return "Logging"
	case strings.Contains(s, "sync"):
		return "Synchronization"
	case strings.Contains(s, "offline"), strings.Contains(s, "down"), s == "0", s == "deregistered":
		return "Offline"
	default:
		return "Unknown"
	}
}

var (
	uplink10GRegex = regexp.MustCompile(`^(xgei_|xge\d|10g|xgigabit|ten-gigabit)`)
	uplink1GRegex  = regexp.MustCompile(`^(gei_|ge\d|gigabit|sfp\d|eth\d)`)
)

// DefaultClassifyUplinkPort classifies standard IF-MIB ifName values for
// multi-vendor OLTs (ZTE xgei_/gei_, HSGQ/C-Data/Huawei GE01/XGE01/ge/xge/gigabit/sfp)
// while rejecting PON ports and customer ONU names that some EPON OLTs expose in ifName.
func DefaultClassifyUplinkPort(ifName string) (string, bool) {
	lower := strings.ToLower(strings.TrimSpace(ifName))
	if lower == "" || strings.Contains(lower, "pon") || strings.Contains(lower, "vlan") || strings.HasPrefix(lower, "lo") {
		return "", false
	}
	switch {
	case uplink10GRegex.MatchString(lower):
		return "10G", true
	case uplink1GRegex.MatchString(lower):
		return "1G", true
	default:
		return "", false
	}
}

// FormatIPAddress normalizes an SNMP IP address PDU (net.IP, 4/16-byte slice,
// or string) into a canonical IP string, returning "" for nil, invalid, or
// unspecified addresses (0.0.0.0 / ::).
func FormatIPAddress(raw any) string {
	var ip net.IP
	switch v := raw.(type) {
	case net.IP:
		ip = v
	case []byte:
		if len(v) == net.IPv4len || len(v) == net.IPv6len {
			ip = net.IP(v)
		} else {
			ip = net.ParseIP(strings.TrimRight(strings.TrimSpace(string(v)), "\x00"))
		}
	case string:
		ip = net.ParseIP(strings.TrimRight(strings.TrimSpace(v), "\x00"))
	default:
		return ""
	}
	if ip == nil || ip.IsUnspecified() {
		return ""
	}
	return ip.String()
}

// FormatGPONSerial normalizes a GPON ONU serial number (8-byte raw OctetString
// of 4 ASCII vendor bytes + 4 hex bytes, 16-char hex string, or ASCII string)
// into canonical ZTE-compatible GPON format such as "HWTC00000001".
func FormatGPONSerial(raw any) string {
	switch v := raw.(type) {
	case []byte:
		if len(v) == 8 {
			return formatGPON8Bytes(v)
		}
		return formatGPONSerialString(string(v))
	case string:
		return formatGPONSerialString(v)
	default:
		return ""
	}
}

func formatGPON8Bytes(b []byte) string {
	if isASCIIAlnum(b[:4]) {
		return fmt.Sprintf("%s%02X%02X%02X%02X", strings.ToUpper(string(b[:4])), b[4], b[5], b[6], b[7])
	}
	return strings.ToUpper(hex.EncodeToString(b))
}

func formatGPONSerialString(s string) string {
	s = strings.TrimRight(strings.TrimSpace(s), "\x00")
	if s == "" {
		return ""
	}
	var cleaned strings.Builder
	cleaned.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '-' || c == ':' || c == ' ' {
			continue
		}
		cleaned.WriteByte(c)
	}
	out := cleaned.String()
	if out == "" {
		return ""
	}
	if len(out) == 16 {
		if decoded, err := hex.DecodeString(out); err == nil && len(decoded) == 8 && isASCIIAlnum(decoded[:4]) {
			return formatGPON8Bytes(decoded)
		}
	}
	return strings.ToUpper(out)
}

func isASCIIAlnum(b []byte) bool {
	for _, c := range b {
		isUpper := c >= 'A' && c <= 'Z'
		isLower := c >= 'a' && c <= 'z'
		isDigit := c >= '0' && c <= '9'
		if !isUpper && !isLower && !isDigit {
			return false
		}
	}
	return true
}
