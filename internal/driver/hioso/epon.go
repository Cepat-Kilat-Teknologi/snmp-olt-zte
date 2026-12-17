package hioso

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/config"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver"
	apperrors "github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/errors"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/model"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/repository"
	"github.com/gosnmp/gosnmp"
)

// HiOSO EPON MIB (.1.3.6.1.4.1.25355) canonical OID constants (verified live
// on HA7304 4-PON and HA7302 2-PON flat-LLID OLTs).
//
// Index layout: {baseOID}.{PON}.{ONU} (two trailing dotted segments).
// Never walks .25355.3.2.6.2.1.* (massive MAC table, very slow).
// Never infers offline status from Rx "na": link-state .39.1 is authoritative.
const (
	EnterpriseOID  = ".1.3.6.1.4.1.25355"
	OIDFirmwareSig = ".1.3.6.1.4.1.25355.3.1.8.1.1.2.1"

	OIDOnuMAC        = ".1.3.6.1.4.1.25355.3.2.6.3.2.1.11.1"
	OIDOnuChipVendor = ".1.3.6.1.4.1.25355.3.2.6.3.2.1.14.1"
	OIDOnuChipModel  = ".1.3.6.1.4.1.25355.3.2.6.3.2.1.15.1"
	OIDOnuDistance   = ".1.3.6.1.4.1.25355.3.2.6.3.2.1.25.1"
	OIDOnuName       = ".1.3.6.1.4.1.25355.3.2.6.3.2.1.37.1"
	OIDOnuStatus     = ".1.3.6.1.4.1.25355.3.2.6.3.2.1.39.1"
	OIDOnuTxPower    = ".1.3.6.1.4.1.25355.3.2.6.14.2.1.4.1"
	OIDOnuRxPower    = ".1.3.6.1.4.1.25355.3.2.6.14.2.1.8.1"

	zeroMAC = "00:00:00:00:00:00"
)

var (
	hioso1GUplinkRegex  = regexp.MustCompile(`^g\d+$`)
	hioso10GUplinkRegex = regexp.MustCompile(`^xg\d+$`)
)

func init() {
	driver.Register(config.VendorHiOSO, NewEPONDriver)
}

func nonEmptyOr(val, fallback string) string {
	if strings.TrimSpace(val) == "" {
		return fallback
	}
	return val
}

// EPONDriver implements driver.OLTDriver for HiOSO EPON OLTs (HA7304 4-PON,
// HA7302 2-PON flat-LLID, and compatible .25355 EPON devices).
type EPONDriver struct {
	snmpRepo     repository.SnmpRepositoryInterface
	maxOnuPerPon int
}

// NewEPONDriver constructs a HiOSO EPON OLT driver.
func NewEPONDriver(snmpRepo repository.SnmpRepositoryInterface, _ *config.Config, olt config.OLTRuntimeConfig) (driver.OLTDriver, error) {
	if snmpRepo == nil {
		return nil, fmt.Errorf("hioso: snmp repository is required")
	}
	maxOnu := olt.MaxOnuPerPon
	if maxOnu <= 0 {
		maxOnu = config.DefaultHiOSOMaxOnuPerPon
	}
	return &EPONDriver{
		snmpRepo:     snmpRepo,
		maxOnuPerPon: maxOnu,
	}, nil
}

func (d *EPONDriver) Vendor() string {
	return config.VendorHiOSO
}

func (d *EPONDriver) MaxOnuPerPon() int {
	return d.maxOnuPerPon
}

// ClassifyUplinkPort classifies HiOSO uplink ports (G1..G4 as 1G, XG1..XG4 as
// 10G, plus standard GE/XGE patterns) while explicitly rejecting internal
// Pon-Nni* ports that HA7304 exposes in IF-MIB.
func (d *EPONDriver) ClassifyUplinkPort(ifName string) (string, bool) {
	lower := strings.ToLower(strings.TrimSpace(ifName))
	if lower == "" || strings.Contains(lower, "pon") || strings.Contains(lower, "vlan") || strings.Contains(lower, ".") || strings.HasPrefix(lower, "lo") {
		return "", false
	}
	if hioso10GUplinkRegex.MatchString(lower) {
		return "10G", true
	}
	if hioso1GUplinkRegex.MatchString(lower) {
		return "1G", true
	}
	return driver.DefaultClassifyUplinkPort(ifName)
}

func (d *EPONDriver) FetchBoardPonONUs(ctx context.Context, boardID, ponID int) ([]model.ONUInfoPerBoard, error) {
	macMap, err := d.walkPonColumn(ctx, OIDOnuMAC, ponID)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	nameMap, err := d.walkPonColumn(ctx, OIDOnuName, ponID)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	statusMap, err := d.walkPonColumn(ctx, OIDOnuStatus, ponID)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	// Rx power and chip vendor/model are best-effort; "na" means DDM not reported, NEVER offline.
	rxMap, _ := d.walkPonColumn(ctx, OIDOnuRxPower, ponID)
	vendorMap, _ := d.walkPonColumn(ctx, OIDOnuChipVendor, ponID)
	modelMap, _ := d.walkPonColumn(ctx, OIDOnuChipModel, ponID)

	idSet := make(map[int]struct{})
	for id := range macMap {
		idSet[id] = struct{}{}
	}
	for id := range nameMap {
		idSet[id] = struct{}{}
	}
	for id := range statusMap {
		idSet[id] = struct{}{}
	}

	out := make([]model.ONUInfoPerBoard, 0, len(idSet))
	for onuID := range idSet {
		mac := driver.FormatMAC(macMap[onuID].Value)
		if mac == "" || mac == zeroMAC {
			continue
		}
		item := model.ONUInfoPerBoard{
			Board:        boardID,
			PON:          ponID,
			ID:           onuID,
			Name:         nonEmptyOr(driver.PDUString(nameMap[onuID].Value), "Unknown"),
			OnuType:      nonEmptyOr(formatHiOSOOnuType(vendorMap[onuID].Value, modelMap[onuID].Value), "Unknown"),
			SerialNumber: nonEmptyOr(mac, "Unknown"),
			RXPower:      nonEmptyOr(parseHiOSORxPower(rxMap[onuID].Value), "N/A"),
			Status:       nonEmptyOr(driver.NormalizeStatus(statusMap[onuID].Value), "Unknown"),
		}
		out = append(out, item)
	}

	sort.Slice(out, func(i, j int) bool {
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (d *EPONDriver) FetchONUDetail(ctx context.Context, boardID, ponID, onuID int) (model.ONUCustomerInfo, error) {
	suffix := fmt.Sprintf(".%d.%d", ponID, onuID)
	oids := []string{
		OIDOnuName + suffix,
		OIDOnuMAC + suffix,
		OIDOnuChipVendor + suffix,
		OIDOnuChipModel + suffix,
		OIDOnuStatus + suffix,
		OIDOnuRxPower + suffix,
		OIDOnuTxPower + suffix,
		OIDOnuDistance + suffix,
	}

	pkt, err := d.snmpRepo.Get(ctx, oids)
	if err != nil {
		return model.ONUCustomerInfo{}, apperrors.NewSNMPError("Get", err)
	}
	if pkt == nil || len(pkt.Variables) == 0 {
		return model.ONUCustomerInfo{}, nil
	}

	var (
		name, mac, status, rx, tx, dist string
		chipVendorRaw, chipModelRaw     any
		foundAny                        bool
	)
	for _, pdu := range pkt.Variables {
		if pdu.Type == gosnmp.NoSuchObject || pdu.Type == gosnmp.NoSuchInstance || pdu.Type == gosnmp.EndOfMibView {
			continue
		}
		switch {
		case strings.HasPrefix(pdu.Name, OIDOnuName+"."):
			name = driver.PDUString(pdu.Value)
			foundAny = true
		case strings.HasPrefix(pdu.Name, OIDOnuMAC+"."):
			mac = driver.FormatMAC(pdu.Value)
			foundAny = true
		case strings.HasPrefix(pdu.Name, OIDOnuChipVendor+"."):
			chipVendorRaw = pdu.Value
		case strings.HasPrefix(pdu.Name, OIDOnuChipModel+"."):
			chipModelRaw = pdu.Value
		case strings.HasPrefix(pdu.Name, OIDOnuStatus+"."):
			status = driver.NormalizeStatus(pdu.Value)
			foundAny = true
		case strings.HasPrefix(pdu.Name, OIDOnuRxPower+"."):
			rx = parseHiOSORxPower(pdu.Value)
			foundAny = true
		case strings.HasPrefix(pdu.Name, OIDOnuTxPower+"."):
			tx = parseHiOSOTxPower(pdu.Value)
			foundAny = true
		case strings.HasPrefix(pdu.Name, OIDOnuDistance+"."):
			if n, ok := driver.PDUInt(pdu.Value); ok {
				dist = strconv.Itoa(n)
			}
			foundAny = true
		}
	}

	if !foundAny || mac == zeroMAC || (name == "" && mac == "") {
		return model.ONUCustomerInfo{}, nil
	}

	normStatus := nonEmptyOr(status, "Unknown")
	normName := nonEmptyOr(name, "Unknown")
	uptime := "N/A"
	if normStatus != "Online" {
		uptime = "0 days 0 hours 0 minutes 0 seconds"
	}

	return model.ONUCustomerInfo{
		Board:                boardID,
		PON:                  ponID,
		ID:                   onuID,
		Name:                 normName,
		Description:          normName,
		OnuType:              nonEmptyOr(formatHiOSOOnuType(chipVendorRaw, chipModelRaw), "Unknown"),
		SerialNumber:         nonEmptyOr(mac, "Unknown"),
		RXPower:              nonEmptyOr(rx, "N/A"),
		TXPower:              nonEmptyOr(tx, "N/A"),
		Status:               normStatus,
		IPAddress:            "0.0.0.0",
		LastOnline:           "N/A",
		LastOffline:          "N/A",
		Uptime:               uptime,
		LastDownTimeDuration: "N/A",
		LastOfflineReason:    "Unknown",
		GponOpticalDistance:  nonEmptyOr(dist, "Unknown"),
	}, nil
}

func (d *EPONDriver) FetchOccupiedOnuIDs(ctx context.Context, _ int, ponID int) ([]int, error) {
	rows, err := d.walkPonColumn(ctx, OIDOnuMAC, ponID)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	if len(rows) == 0 {
		if nameRows, nameErr := d.walkPonColumn(ctx, OIDOnuName, ponID); nameErr == nil {
			rows = nameRows
		}
	}

	ids := make([]int, 0, len(rows))
	for onuID, pdu := range rows {
		if driver.FormatMAC(pdu.Value) == zeroMAC {
			continue
		}
		ids = append(ids, onuID)
	}
	sort.Ints(ids)
	return ids, nil
}

func (d *EPONDriver) FetchOnuSerials(ctx context.Context, boardID, ponID int) ([]model.OnuSerialNumber, error) {
	macMap, err := d.walkPonColumn(ctx, OIDOnuMAC, ponID)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}

	out := make([]model.OnuSerialNumber, 0, len(macMap))
	for onuID, pdu := range macMap {
		mac := driver.FormatMAC(pdu.Value)
		if mac == zeroMAC {
			continue
		}
		out = append(out, model.OnuSerialNumber{
			Board:        boardID,
			PON:          ponID,
			ID:           onuID,
			SerialNumber: mac,
			SerialError:  mac == "",
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// walkPonColumn walks only the target PON subtree ({oidPrefix}.{ponID}) and
// keys the resulting PDUs by ONU ID (1..maxOnuPerPon).
func (d *EPONDriver) walkPonColumn(ctx context.Context, oidPrefix string, targetPonID int) (map[int]gosnmp.SnmpPDU, error) {
	ponPrefix := oidPrefix + "." + strconv.Itoa(targetPonID)
	result := make(map[int]gosnmp.SnmpPDU)
	err := d.snmpRepo.BulkWalk(ctx, ponPrefix, func(pdu gosnmp.SnmpPDU) error {
		ponID, onuID, ok := decodePonOnuSuffix(pdu.Name, oidPrefix)
		if !ok || ponID != targetPonID || onuID < 1 || onuID > d.maxOnuPerPon {
			return nil
		}
		result[onuID] = pdu
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func decodePonOnuSuffix(fullOID, prefix string) (ponID, onuID int, ok bool) {
	f := strings.TrimPrefix(strings.TrimSpace(fullOID), ".")
	p := strings.TrimPrefix(strings.TrimSpace(prefix), ".")
	if !strings.HasPrefix(f, p+".") {
		return 0, 0, false
	}
	rest := strings.TrimPrefix(f, p+".")
	parts := strings.Split(rest, ".")
	if len(parts) < 2 {
		return 0, 0, false
	}
	pon, err1 := strconv.Atoi(parts[0])
	onu, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || pon < 1 || onu < 1 {
		return 0, 0, false
	}
	return pon, onu, true
}

func parseHiOSORxPower(raw any) string {
	s := strings.ToLower(driver.PDUString(raw))
	if s == "" || s == "na" || s == "n/a" || s == "--" {
		return ""
	}
	return driver.FormatOpticalPower(raw, 100)
}

func parseHiOSOTxPower(raw any) string {
	s := strings.ToLower(driver.PDUString(raw))
	if s == "" || s == "na" || s == "n/a" || s == "--" {
		return ""
	}
	return driver.FormatTxPower(raw, 100)
}

// formatHiOSOOnuType combines HiOSO chip vendor (.14.1, e.g. "524c" -> "RL")
// and chip model (.15.1, e.g. "9602") into "RL/9602". Returns "" when unset or
// zero-filled ("0000").
func formatHiOSOOnuType(vendorRaw, modelRaw any) string {
	model := strings.TrimSpace(driver.PDUString(modelRaw))
	if model == "" || strings.Trim(model, "0") == "" {
		return ""
	}
	vendorHex := strings.TrimSpace(driver.PDUString(vendorRaw))
	vendor := decodeASCIIHex(vendorHex)
	if vendor == "" {
		vendor = vendorHex
	}
	if vendor != "" && strings.Trim(vendor, "0") != "" {
		return vendor + "/" + model
	}
	return model
}

func decodeASCIIHex(s string) string {
	if len(s) == 0 || len(s)%2 != 0 {
		return ""
	}
	var b strings.Builder
	for i := 0; i < len(s); i += 2 {
		v, err := strconv.ParseUint(s[i:i+2], 16, 8)
		if err != nil || v < 0x21 || v > 0x7E {
			return ""
		}
		b.WriteByte(byte(v))
	}
	return b.String()
}
