package cdata

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/config"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver/nscrtv"
	apperrors "github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/errors"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/model"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/repository"
	"github.com/gosnmp/gosnmp"
)

// C-Data / ODM EPON MIB (NSCRTV-EPON-ONU-MIB, .1.3.6.1.4.1.17409.2.3.4.*).
// Security: NEVER read .22/.23/.24 (trap host / SNMP read & write communities).
const (
	OIDEponOnuName     = ".1.3.6.1.4.1.17409.2.3.4.1.1.2"
	OIDEponOnuType     = ".1.3.6.1.4.1.17409.2.3.4.1.1.3"
	OIDEponOnuIP       = ".1.3.6.1.4.1.17409.2.3.4.1.1.4"
	OIDEponOnuMAC      = ".1.3.6.1.4.1.17409.2.3.4.1.1.7"
	OIDEponOnuStatus   = ".1.3.6.1.4.1.17409.2.3.4.1.1.8"
	OIDEponOnuDistance = ".1.3.6.1.4.1.17409.2.3.4.1.1.15"
	OIDEponOnuRegTime  = ".1.3.6.1.4.1.17409.2.3.4.1.1.18"
	OIDEponOnuVendor   = ".1.3.6.1.4.1.17409.2.3.4.1.1.25"
	OIDEponOnuModel    = ".1.3.6.1.4.1.17409.2.3.4.1.1.26"

	OIDEponOnuRxPower = ".1.3.6.1.4.1.17409.2.3.4.2.1.4"
	OIDEponOnuTxPower = ".1.3.6.1.4.1.17409.2.3.4.2.1.5"
)

var (
	eponOnuNameRegex = regexp.MustCompile(`(?i)^epon\s+\d+/\d+/(\d+)\s+onu\s+(\d+)(?:\s+(.*))?$`)
	cdataXGERegex    = regexp.MustCompile(`(?i)^xge[\s_-]*\d`)
	cdataGERegex     = regexp.MustCompile(`(?i)^ge[\s_-]*\d`)
)

func init() {
	driver.Register(config.VendorCDataEPON, NewEPONDriver)
	driver.Register(config.VendorCDataGPON, NewGPONDriver)
}

func nonEmptyOr(val, fallback string) string {
	if strings.TrimSpace(val) == "" {
		return fallback
	}
	return val
}

func formatVendorModel(vendor, modelName, fallbackType string) string {
	v := strings.TrimSpace(vendor)
	m := strings.TrimSpace(modelName)
	switch {
	case v != "" && m != "":
		return v + "/" + m
	case m != "":
		return m
	case v != "":
		return v
	default:
		return strings.TrimSpace(fallbackType)
	}
}

func formatUptimeSeconds(sec int64) string {
	if sec < 0 {
		sec = 0
	}
	days := sec / 86400
	sec %= 86400
	hours := sec / 3600
	sec %= 3600
	minutes := sec / 60
	seconds := sec % 60
	return fmt.Sprintf("%d days %d hours %d minutes %d seconds", days, hours, minutes, seconds)
}

func classifyCDataUplinkPort(ifName string) (string, bool) {
	trimmed := strings.TrimSpace(ifName)
	lower := strings.ToLower(trimmed)
	if lower == "" || strings.Contains(lower, "pon") || strings.Contains(lower, "vlan") ||
		strings.Contains(lower, ".") || strings.HasPrefix(lower, "lo") {
		return "", false
	}
	if cdataXGERegex.MatchString(trimmed) {
		return "10G", true
	}
	if cdataGERegex.MatchString(trimmed) {
		return "1G", true
	}
	return driver.DefaultClassifyUplinkPort(ifName)
}

// EPONDriver implements driver.OLTDriver for C-Data / ODM EPON OLTs
// (FD1104S, FD1108S, FD1204S, FD1208S, FD1304E, FD1504).
type EPONDriver struct {
	snmpRepo     repository.SnmpRepositoryInterface
	maxOnuPerPon int
	rxScale      float64
}

// NewEPONDriver constructs a C-Data EPON OLT driver.
func NewEPONDriver(snmpRepo repository.SnmpRepositoryInterface, _ *config.Config, olt config.OLTRuntimeConfig) (driver.OLTDriver, error) {
	if snmpRepo == nil {
		return nil, fmt.Errorf("cdata epon: snmp repository is required")
	}
	maxOnu := olt.MaxOnuPerPon
	if maxOnu <= 0 {
		maxOnu = config.DefaultCDataEPONMaxOnuPerPon
	}
	scale := olt.RxScale
	if scale <= 0 {
		scale = config.DefaultCDataRxScale
	}
	return &EPONDriver{
		snmpRepo:     snmpRepo,
		maxOnuPerPon: maxOnu,
		rxScale:      scale,
	}, nil
}

func (d *EPONDriver) Vendor() string {
	return config.VendorCDataEPON
}

func (d *EPONDriver) MaxOnuPerPon() int {
	return d.maxOnuPerPon
}

func (d *EPONDriver) ClassifyUplinkPort(ifName string) (string, bool) {
	return classifyCDataUplinkPort(ifName)
}

type eponSlotEntry struct {
	deviceIdx int
	ponID     int
	onuID     int
	label     string
}

func parseEponOnuName(raw string) (ponID, onuID int, label string, ok bool) {
	s := strings.TrimSpace(raw)
	m := eponOnuNameRegex.FindStringSubmatch(s)
	if len(m) < 3 {
		return 0, 0, "", false
	}
	p, err1 := strconv.Atoi(m[1])
	o, err2 := strconv.Atoi(m[2])
	if err1 != nil || err2 != nil || p < 1 || o < 1 {
		return 0, 0, "", false
	}
	lbl := ""
	if len(m) >= 4 {
		lbl = strings.TrimSpace(m[3])
	}
	return p, o, lbl, true
}

func extractTrailingInt(fullOID, prefix string) (int, bool) {
	f := strings.TrimPrefix(strings.TrimSpace(fullOID), ".")
	p := strings.TrimPrefix(strings.TrimSpace(prefix), ".")
	if !strings.HasPrefix(f, p+".") {
		return 0, false
	}
	rest := strings.TrimPrefix(f, p+".")
	first := strings.SplitN(rest, ".", 2)[0]
	n, err := strconv.Atoi(first)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

func (d *EPONDriver) walkByDeviceIndex(ctx context.Context, oidPrefix string) (map[int]gosnmp.SnmpPDU, error) {
	out := make(map[int]gosnmp.SnmpPDU)
	err := d.snmpRepo.BulkWalk(ctx, oidPrefix, func(pdu gosnmp.SnmpPDU) error {
		if idx, ok := extractTrailingInt(pdu.Name, oidPrefix); ok {
			out[idx] = pdu
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (d *EPONDriver) resolvePonEntries(ctx context.Context, targetPonID int, strict bool) (map[int]eponSlotEntry, error) {
	nameMap, err := d.walkByDeviceIndex(ctx, OIDEponOnuName)
	if err != nil {
		return nil, err
	}
	if strict {
		for _, col := range []string{OIDEponOnuMAC, OIDEponOnuStatus} {
			data, err := d.walkByDeviceIndex(ctx, col)
			if err != nil {
				return nil, err
			}
			for idx := range data {
				if _, ok := nameMap[idx]; !ok {
					return nil, fmt.Errorf("missing ONU identity at index %d", idx)
				}
			}
		}
	}
	entries := make(map[int]eponSlotEntry)
	for devIdx, pdu := range nameMap {
		rawName := driver.PDUString(pdu.Value)
		ponID, onuID, label, parsed := parseEponOnuName(rawName)
		if !parsed && devIdx > 0 && uint64(devIdx) <= 0xffffffff {
			ponID, onuID, parsed = nscrtv.DecodeIndex(uint32(devIdx))
			label = rawName
		}
		if !parsed {
			if !strict {
				continue
			}
			return nil, fmt.Errorf("unresolved EPON identity at index %d", devIdx)
		}
		if ponID != targetPonID || onuID < 1 || onuID > d.maxOnuPerPon {
			continue
		}
		if _, exists := entries[onuID]; exists {
			return nil, fmt.Errorf("duplicate ONU identity %d/%d", ponID, onuID)
		}
		entries[onuID] = eponSlotEntry{
			deviceIdx: devIdx,
			ponID:     ponID,
			onuID:     onuID,
			label:     label,
		}
	}
	return entries, nil
}

func (d *EPONDriver) FetchBoardPonONUs(ctx context.Context, boardID, ponID int) ([]model.ONUInfoPerBoard, error) {
	entries, err := d.resolvePonEntries(ctx, ponID, false)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	if len(entries) == 0 {
		return []model.ONUInfoPerBoard{}, nil
	}

	macMap, err := d.walkByDeviceIndex(ctx, OIDEponOnuMAC)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	statusMap, err := d.walkByDeviceIndex(ctx, OIDEponOnuStatus)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	// Best-effort columns
	vendorMap, _ := d.walkByDeviceIndex(ctx, OIDEponOnuVendor)
	modelMap, _ := d.walkByDeviceIndex(ctx, OIDEponOnuModel)
	typeMap, _ := d.walkByDeviceIndex(ctx, OIDEponOnuType)
	rxMap, _ := d.walkByDeviceIndex(ctx, OIDEponOnuRxPower)

	out := make([]model.ONUInfoPerBoard, 0, len(entries))
	for _, e := range entries {
		idx := e.deviceIdx
		onuType := formatVendorModel(
			driver.PDUString(vendorMap[idx].Value),
			driver.PDUString(modelMap[idx].Value),
			driver.PDUString(typeMap[idx].Value),
		)
		out = append(out, model.ONUInfoPerBoard{
			Board:        boardID,
			PON:          ponID,
			ID:           e.onuID,
			Name:         nonEmptyOr(e.label, "Unknown"),
			OnuType:      nonEmptyOr(onuType, "Unknown"),
			SerialNumber: nonEmptyOr(driver.FormatMAC(macMap[idx].Value), "Unknown"),
			RXPower:      nonEmptyOr(driver.FormatOpticalPower(rxMap[idx].Value, d.rxScale), "N/A"),
			Status:       nonEmptyOr(driver.NormalizeStatus(statusMap[idx].Value), "Unknown"),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (d *EPONDriver) FetchONUDetail(ctx context.Context, boardID, ponID, onuID int) (model.ONUCustomerInfo, error) {
	entries, err := d.resolvePonEntries(ctx, ponID, false)
	if err != nil {
		return model.ONUCustomerInfo{}, apperrors.NewSNMPError("Walk", err)
	}
	entry, ok := entries[onuID]
	if !ok {
		return model.ONUCustomerInfo{}, nil
	}

	idxStr := strconv.Itoa(entry.deviceIdx)
	oids := []string{
		OIDEponOnuType + "." + idxStr,
		OIDEponOnuIP + "." + idxStr,
		OIDEponOnuMAC + "." + idxStr,
		OIDEponOnuStatus + "." + idxStr,
		OIDEponOnuDistance + "." + idxStr,
		OIDEponOnuRegTime + "." + idxStr,
		OIDEponOnuVendor + "." + idxStr,
		OIDEponOnuModel + "." + idxStr,
		OIDEponOnuRxPower + "." + idxStr,
		OIDEponOnuTxPower + "." + idxStr,
	}

	pkt, err := d.snmpRepo.Get(ctx, oids)
	if err != nil {
		return model.ONUCustomerInfo{}, apperrors.NewSNMPError("Get", err)
	}

	var (
		rawType, vendor, modelName, ipAddr, mac, status, dist, rx, tx, uptime string
	)
	if pkt != nil {
		for _, pdu := range pkt.Variables {
			if pdu.Type == gosnmp.NoSuchObject || pdu.Type == gosnmp.NoSuchInstance || pdu.Type == gosnmp.EndOfMibView {
				continue
			}
			switch {
			case strings.HasPrefix(pdu.Name, OIDEponOnuType+"."):
				rawType = driver.PDUString(pdu.Value)
			case strings.HasPrefix(pdu.Name, OIDEponOnuIP+"."):
				ipAddr = driver.FormatIPAddress(pdu.Value)
			case strings.HasPrefix(pdu.Name, OIDEponOnuMAC+"."):
				mac = driver.FormatMAC(pdu.Value)
			case strings.HasPrefix(pdu.Name, OIDEponOnuStatus+"."):
				status = driver.NormalizeStatus(pdu.Value)
			case strings.HasPrefix(pdu.Name, OIDEponOnuDistance+"."):
				if n, ok := driver.PDUInt(pdu.Value); ok {
					dist = strconv.Itoa(n)
				}
			case strings.HasPrefix(pdu.Name, OIDEponOnuRegTime+"."):
				if n, ok := driver.PDUInt(pdu.Value); ok && n > 0 {
					if pdu.Type == gosnmp.TimeTicks {
						uptime = formatUptimeSeconds(int64(n) / 100)
					} else {
						uptime = formatUptimeSeconds(int64(n))
					}
				}
			case strings.HasPrefix(pdu.Name, OIDEponOnuVendor+"."):
				vendor = driver.PDUString(pdu.Value)
			case strings.HasPrefix(pdu.Name, OIDEponOnuModel+"."):
				modelName = driver.PDUString(pdu.Value)
			case strings.HasPrefix(pdu.Name, OIDEponOnuRxPower+"."):
				rx = driver.FormatOpticalPower(pdu.Value, d.rxScale)
			case strings.HasPrefix(pdu.Name, OIDEponOnuTxPower+"."):
				tx = driver.FormatTxPower(pdu.Value, d.rxScale)
			}
		}
	}

	normStatus := nonEmptyOr(status, "Unknown")
	normName := nonEmptyOr(entry.label, "Unknown")
	if normStatus != "Online" {
		uptime = "0 days 0 hours 0 minutes 0 seconds"
	} else if uptime == "" {
		uptime = "N/A"
	}

	return model.ONUCustomerInfo{
		Board:                boardID,
		PON:                  ponID,
		ID:                   onuID,
		Name:                 normName,
		Description:          normName,
		OnuType:              nonEmptyOr(formatVendorModel(vendor, modelName, rawType), "Unknown"),
		SerialNumber:         nonEmptyOr(mac, "Unknown"),
		RXPower:              nonEmptyOr(rx, "N/A"),
		TXPower:              nonEmptyOr(tx, "N/A"),
		Status:               normStatus,
		IPAddress:            nonEmptyOr(ipAddr, "0.0.0.0"),
		LastOnline:           "N/A",
		LastOffline:          "N/A",
		Uptime:               uptime,
		LastDownTimeDuration: "N/A",
		LastOfflineReason:    "Unknown",
		GponOpticalDistance:  nonEmptyOr(dist, "Unknown"),
	}, nil
}

func (d *EPONDriver) FetchOccupiedOnuIDs(ctx context.Context, _ int, ponID int) ([]int, error) {
	entries, err := d.resolvePonEntries(ctx, ponID, true)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	ids := make([]int, 0, len(entries))
	for onuID := range entries {
		ids = append(ids, onuID)
	}
	sort.Ints(ids)
	return ids, nil
}

func (d *EPONDriver) FetchOnuSerials(ctx context.Context, boardID, ponID int) ([]model.OnuSerialNumber, error) {
	entries, err := d.resolvePonEntries(ctx, ponID, true)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	if len(entries) == 0 {
		return []model.OnuSerialNumber{}, nil
	}
	macMap, err := d.walkByDeviceIndex(ctx, OIDEponOnuMAC)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	out := make([]model.OnuSerialNumber, 0, len(entries))
	for _, e := range entries {
		mac := driver.FormatMAC(macMap[e.deviceIdx].Value)
		out = append(out, model.OnuSerialNumber{
			Board:        boardID,
			PON:          ponID,
			ID:           e.onuID,
			SerialNumber: mac,
			SerialError:  mac == "",
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ID < out[j].ID
	})
	return out, nil
}
