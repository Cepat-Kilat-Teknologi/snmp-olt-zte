package zte

import (
	"context"
	"fmt"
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

// ZTE ZXA10 C600 / C620 / C650 / C680 (Titan GPON) live-verified OIDs under
// enterprise .1.3.6.1.4.1.3902.1082.500.*.
//
// Scoped per-PON walks use {oid}.{ifIndex} where:
//
//	ifIndex = (1<<28) | (1<<24) | (1<<16) | (slot<<8) | port
//
// Example: gpon_olt-1/3/1 => 0x11010301 = 285278977.
const (
	OIDC600OnuSN       = ".1.3.6.1.4.1.3902.1082.500.20.2.1.2.1.3"
	OIDC600OnuType     = ".1.3.6.1.4.1.3902.1082.500.20.2.1.2.1.8"
	OIDC600OnuName     = ".1.3.6.1.4.1.3902.1082.500.10.2.3.3.1.2"
	OIDC600OnuDesc     = ".1.3.6.1.4.1.3902.1082.500.10.2.3.3.1.3"
	OIDC600OnuPhase    = ".1.3.6.1.4.1.3902.1082.500.10.2.3.8.1.4"
	OIDC600OnuDistance = ".1.3.6.1.4.1.3902.1082.500.10.2.3.10.1.2"
	OIDC600OnuRxPower  = ".1.3.6.1.4.1.3902.1082.500.20.2.2.2.1.10"

	c600RxSentinel = 65535
)

func init() {
	driver.Register(config.VendorZTEC600, NewC600Driver)
	driver.Register(config.VendorZTEEPON, NewEPONDriver)
}

func nonEmptyOr(val, fallback string) string {
	if strings.TrimSpace(val) == "" {
		return fallback
	}
	return val
}

// EncodeC600IfIndex computes the 4-component Titan ifIndex for (slot, port).
func EncodeC600IfIndex(slot, port int) int {
	return (1 << 28) | (1 << 24) | (1 << 16) | ((slot & 0xFF) << 8) | (port & 0xFF)
}

// C600Driver implements driver.OLTDriver for ZTE ZXA10 C600/C620/C650/C680 Titan GPON OLTs.
type C600Driver struct {
	snmpRepo     repository.SnmpRepositoryInterface
	maxOnuPerPon int
}

// NewC600Driver constructs a ZTE C600/C620 Titan GPON OLT driver.
func NewC600Driver(snmpRepo repository.SnmpRepositoryInterface, _ *config.Config, olt config.OLTRuntimeConfig) (driver.OLTDriver, error) {
	if snmpRepo == nil {
		return nil, fmt.Errorf("zte c600: snmp repository is required")
	}
	maxOnu := olt.MaxOnuPerPon
	if maxOnu <= 0 {
		maxOnu = config.DefaultZTEC600MaxOnuPerPon
	}
	return &C600Driver{
		snmpRepo:     snmpRepo,
		maxOnuPerPon: maxOnu,
	}, nil
}

func (d *C600Driver) Vendor() string {
	return config.VendorZTEC600
}

func (d *C600Driver) MaxOnuPerPon() int {
	return d.maxOnuPerPon
}

// ClassifyUplinkPort classifies ZTE C600 uplinks (xgei-1/S/P as 10G, gei-1/S/P
// as 1G, plus standard patterns) while rejecting gpon_olt-*, gpon_onu-*, vport-*.
func (d *C600Driver) ClassifyUplinkPort(ifName string) (string, bool) {
	lower := strings.ToLower(strings.TrimSpace(ifName))
	if lower == "" || strings.Contains(lower, "pon") || strings.HasPrefix(lower, "vport") ||
		strings.Contains(lower, "vlan") || strings.HasPrefix(lower, "lo") {
		return "", false
	}
	if strings.HasPrefix(lower, "xgei-") || strings.HasPrefix(lower, "xgei_") {
		return "10G", true
	}
	if strings.HasPrefix(lower, "gei-") || strings.HasPrefix(lower, "gei_") {
		return "1G", true
	}
	return driver.DefaultClassifyUplinkPort(ifName)
}

// decodeC600Phase maps live-verified C600 .10.2.3.8.1.4 phase codes to
// (status, offlineReason). Code 4 = Online (Working), 2 = LOS, 5 = Dying Gasp,
// 7 = Offline.
func decodeC600Phase(raw any) (status, offlineReason string) {
	code, ok := driver.PDUInt(raw)
	if !ok {
		return "Unknown", "Unknown"
	}
	switch code {
	case 4:
		return "Online", "Unknown"
	case 2:
		return "LOS", "LOS"
	case 5:
		return "Dying Gasp", "DyingGasp"
	case 7:
		return "Offline", "OffLine"
	default:
		return "Unknown", "Unknown"
	}
}

// formatC600RxPower converts C600 raw ONU Rx power (raw*0.002 - 30 dBm).
// Sentinel 65535 (or out-of-range values) returns "" -> "N/A".
func formatC600RxPower(raw any) string {
	n, ok := driver.PDUInt(raw)
	if !ok || n <= 0 || n >= c600RxSentinel {
		return ""
	}
	dbm := float64(n)*0.002 - 30.0
	if dbm < -60.0 || dbm > 10.0 {
		return ""
	}
	return fmt.Sprintf("%.2f", dbm)
}

func extractFirstSuffixInt(fullOID, scopedPrefix string) (int, bool) {
	f := strings.TrimPrefix(strings.TrimSpace(fullOID), ".")
	p := strings.TrimPrefix(strings.TrimSpace(scopedPrefix), ".")
	if !strings.HasPrefix(f, p+".") {
		return 0, false
	}
	rest := strings.TrimPrefix(f, p+".")
	first := strings.SplitN(rest, ".", 2)[0]
	n, err := strconv.Atoi(first)
	if err != nil || n < 1 {
		return 0, false
	}
	return n, true
}

func (d *C600Driver) walkScopedPon(ctx context.Context, baseOID string, ifIndex int) (map[int]gosnmp.SnmpPDU, error) {
	scoped := baseOID + "." + strconv.Itoa(ifIndex)
	out := make(map[int]gosnmp.SnmpPDU)
	err := d.snmpRepo.BulkWalk(ctx, scoped, func(pdu gosnmp.SnmpPDU) error {
		if onuID, ok := extractFirstSuffixInt(pdu.Name, scoped); ok && onuID <= d.maxOnuPerPon {
			out[onuID] = pdu
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (d *C600Driver) FetchBoardPonONUs(ctx context.Context, boardID, ponID int) ([]model.ONUInfoPerBoard, error) {
	ifIdx := EncodeC600IfIndex(boardID, ponID)

	typeMap, err := d.walkScopedPon(ctx, OIDC600OnuType, ifIdx)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	snMap, err := d.walkScopedPon(ctx, OIDC600OnuSN, ifIdx)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	phaseMap, err := d.walkScopedPon(ctx, OIDC600OnuPhase, ifIdx)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	// Name and Rx are best-effort so partial firmware tables never abort the list.
	nameMap, _ := d.walkScopedPon(ctx, OIDC600OnuName, ifIdx)
	rxMap, _ := d.walkScopedPon(ctx, OIDC600OnuRxPower, ifIdx)

	idSet := make(map[int]struct{})
	for id := range typeMap {
		idSet[id] = struct{}{}
	}
	for id := range snMap {
		idSet[id] = struct{}{}
	}
	for id := range phaseMap {
		idSet[id] = struct{}{}
	}

	out := make([]model.ONUInfoPerBoard, 0, len(idSet))
	for onuID := range idSet {
		status, _ := decodeC600Phase(phaseMap[onuID].Value)
		out = append(out, model.ONUInfoPerBoard{
			Board:        boardID,
			PON:          ponID,
			ID:           onuID,
			Name:         nonEmptyOr(driver.PDUString(nameMap[onuID].Value), "Unknown"),
			OnuType:      nonEmptyOr(driver.PDUString(typeMap[onuID].Value), "Unknown"),
			SerialNumber: nonEmptyOr(driver.FormatGPONSerial(snMap[onuID].Value), "Unknown"),
			RXPower:      nonEmptyOr(formatC600RxPower(rxMap[onuID].Value), "N/A"),
			Status:       status,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (d *C600Driver) FetchONUDetail(ctx context.Context, boardID, ponID, onuID int) (model.ONUCustomerInfo, error) {
	ifIdx := EncodeC600IfIndex(boardID, ponID)
	suffix := fmt.Sprintf(".%d.%d", ifIdx, onuID)

	oids := []string{
		OIDC600OnuType + suffix,
		OIDC600OnuSN + suffix,
		OIDC600OnuName + suffix,
		OIDC600OnuDesc + suffix,
		OIDC600OnuPhase + suffix,
		OIDC600OnuDistance + suffix,
	}

	pkt, err := d.snmpRepo.Get(ctx, oids)
	if err != nil {
		return model.ONUCustomerInfo{}, apperrors.NewSNMPError("Get", err)
	}
	if pkt == nil || len(pkt.Variables) == 0 {
		return model.ONUCustomerInfo{}, nil
	}

	var (
		onuType, sn, name, desc, status, offlineReason, dist string
		foundAny                                             bool
	)
	for _, pdu := range pkt.Variables {
		if pdu.Type == gosnmp.NoSuchObject || pdu.Type == gosnmp.NoSuchInstance || pdu.Type == gosnmp.EndOfMibView {
			continue
		}
		switch {
		case strings.HasPrefix(pdu.Name, OIDC600OnuType+"."):
			onuType = driver.PDUString(pdu.Value)
			foundAny = true
		case strings.HasPrefix(pdu.Name, OIDC600OnuSN+"."):
			sn = driver.FormatGPONSerial(pdu.Value)
			foundAny = true
		case strings.HasPrefix(pdu.Name, OIDC600OnuName+"."):
			name = driver.PDUString(pdu.Value)
			foundAny = true
		case strings.HasPrefix(pdu.Name, OIDC600OnuDesc+"."):
			desc = driver.PDUString(pdu.Value)
		case strings.HasPrefix(pdu.Name, OIDC600OnuPhase+"."):
			status, offlineReason = decodeC600Phase(pdu.Value)
			foundAny = true
		case strings.HasPrefix(pdu.Name, OIDC600OnuDistance+"."):
			if n, ok := driver.PDUInt(pdu.Value); ok {
				dist = strconv.Itoa(n)
			}
		}
	}

	if !foundAny || (onuType == "" && sn == "" && name == "" && (status == "" || status == "Unknown")) {
		return model.ONUCustomerInfo{}, nil
	}

	// Rx power is indexed {ifIndex}.{onuId}.{onuPort}; walk only the single-ONU subtree.
	var rx string
	_ = d.snmpRepo.BulkWalk(ctx, OIDC600OnuRxPower+suffix, func(pdu gosnmp.SnmpPDU) error {
		if rx == "" {
			rx = formatC600RxPower(pdu.Value)
		}
		return nil
	})

	normStatus := nonEmptyOr(status, "Unknown")
	normName := nonEmptyOr(name, "Unknown")
	normDesc := nonEmptyOr(desc, normName)
	uptime := "N/A"
	if normStatus != "Online" {
		uptime = "0 days 0 hours 0 minutes 0 seconds"
	}

	return model.ONUCustomerInfo{
		Board:                boardID,
		PON:                  ponID,
		ID:                   onuID,
		Name:                 normName,
		Description:          normDesc,
		OnuType:              nonEmptyOr(onuType, "Unknown"),
		SerialNumber:         nonEmptyOr(sn, "Unknown"),
		RXPower:              nonEmptyOr(rx, "N/A"),
		TXPower:              "N/A",
		Status:               normStatus,
		IPAddress:            "0.0.0.0",
		LastOnline:           "N/A",
		LastOffline:          "N/A",
		Uptime:               uptime,
		LastDownTimeDuration: "N/A",
		LastOfflineReason:    nonEmptyOr(offlineReason, "Unknown"),
		GponOpticalDistance:  nonEmptyOr(dist, "Unknown"),
	}, nil
}

func (d *C600Driver) FetchOccupiedOnuIDs(ctx context.Context, boardID, ponID int) ([]int, error) {
	ifIdx := EncodeC600IfIndex(boardID, ponID)
	// A partially populated type column cannot prove that an ID is free.
	rows := make(map[int]struct{})
	for _, column := range []string{OIDC600OnuType, OIDC600OnuSN, OIDC600OnuPhase} {
		values, err := d.walkScopedPon(ctx, column, ifIdx)
		if err != nil {
			return nil, apperrors.NewSNMPError("Walk", err)
		}
		for id := range values {
			rows[id] = struct{}{}
		}
	}
	ids := make([]int, 0, len(rows))
	for id := range rows {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	return ids, nil
}

func (d *C600Driver) FetchOnuSerials(ctx context.Context, boardID, ponID int) ([]model.OnuSerialNumber, error) {
	ifIdx := EncodeC600IfIndex(boardID, ponID)
	snMap, err := d.walkScopedPon(ctx, OIDC600OnuSN, ifIdx)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	out := make([]model.OnuSerialNumber, 0, len(snMap))
	for onuID, pdu := range snMap {
		sn := driver.FormatGPONSerial(pdu.Value)
		out = append(out, model.OnuSerialNumber{
			Board:        boardID,
			PON:          ponID,
			ID:           onuID,
			SerialNumber: sn,
			SerialError:  sn == "",
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ID < out[j].ID
	})
	return out, nil
}
