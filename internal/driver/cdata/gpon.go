package cdata

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/config"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver"
	apperrors "github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/errors"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/model"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/repository"
	"github.com/gosnmp/gosnmp"
)

// C-Data GPON primary MIB: NSCRTV-FTTX-GPON-MIB (.1.3.6.1.4.1.17409.2.8.4.*),
// verified live on FD1608S-B1 (V3.3.86) and FD1601S-B1 (V3.2.5).
//
// Security: NEVER walk .1.3.6.1.4.1.17409.2.8.4.3.1.13/.14 (ONU WAN credentials).
const (
	OIDGponOnuName      = ".1.3.6.1.4.1.17409.2.8.4.1.1.2"
	OIDGponOnuSerial    = ".1.3.6.1.4.1.17409.2.8.4.1.1.3"
	OIDGponOnuVendor    = ".1.3.6.1.4.1.17409.2.8.4.1.1.5"
	OIDGponOnuModel     = ".1.3.6.1.4.1.17409.2.8.4.1.1.6"
	OIDGponOnuStatus    = ".1.3.6.1.4.1.17409.2.8.4.1.1.7"
	OIDGponOnuDistance  = ".1.3.6.1.4.1.17409.2.8.4.1.1.9"
	OIDGponOnuRegTime   = ".1.3.6.1.4.1.17409.2.8.4.1.1.12"
	OIDGponOnuOnlineDur = ".1.3.6.1.4.1.17409.2.8.4.1.1.13"
	OIDGponOnuLastDown  = ".1.3.6.1.4.1.17409.2.8.4.1.1.102"
	OIDGponOnuDownCause = ".1.3.6.1.4.1.17409.2.8.4.1.1.103"

	OIDGponOnuRxPower = ".1.3.6.1.4.1.17409.2.8.4.4.1.4"
	OIDGponOnuTxPower = ".1.3.6.1.4.1.17409.2.8.4.4.1.5"
)

var gponOnuNameRegex = regexp.MustCompile(`(?i)^gpon\s+\d+/\d+/(\d+)\s+onu\s+(\d+)(?:\s+(.*))?$`)

// GPONDriver implements driver.OLTDriver for C-Data GPON OLTs
// (FD1601S, FD1602S, FD1604S, FD1608S, FD1616GS, FD1216S).
type GPONDriver struct {
	snmpRepo     repository.SnmpRepositoryInterface
	maxOnuPerPon int
	rxScale      float64
	// oltLoc is the OLT clock zone: last-down times are OLT wall-clock strings.
	oltLoc *time.Location
	now    func() time.Time
}

// NewGPONDriver constructs a C-Data GPON OLT driver.
func NewGPONDriver(snmpRepo repository.SnmpRepositoryInterface, cfg *config.Config, olt config.OLTRuntimeConfig) (driver.OLTDriver, error) {
	if snmpRepo == nil {
		return nil, fmt.Errorf("cdata gpon: snmp repository is required")
	}
	maxOnu := olt.MaxOnuPerPon
	if maxOnu <= 0 {
		maxOnu = config.DefaultCDataGPONMaxOnuPerPon
	}
	scale := olt.RxScale
	if scale <= 0 {
		scale = config.DefaultCDataRxScale
	}
	return &GPONDriver{
		snmpRepo:     snmpRepo,
		maxOnuPerPon: maxOnu,
		rxScale:      scale,
		oltLoc:       resolveOLTLocation(cfg),
		now:          time.Now,
	}, nil
}

func resolveOLTLocation(cfg *config.Config) *time.Location {
	tz := "Asia/Jakarta"
	if cfg != nil && strings.TrimSpace(cfg.OltCfg.Timezone) != "" {
		tz = strings.TrimSpace(cfg.OltCfg.Timezone)
	}
	if loc, err := time.LoadLocation(tz); err == nil {
		return loc
	}
	return time.UTC
}

func (d *GPONDriver) Vendor() string {
	return config.VendorCDataGPON
}

func (d *GPONDriver) MaxOnuPerPon() int {
	return d.maxOnuPerPon
}

func (d *GPONDriver) ClassifyUplinkPort(ifName string) (string, bool) {
	return classifyCDataUplinkPort(ifName)
}

type gponSlotEntry struct {
	onuIndex int
	ponID    int
	onuID    int
	label    string
}

// parseGponOnuName parses C-Data GPON onuName ("gpon F/S/P onu N <label>"),
// handling trailing NUL bytes from Hex-STRING PDUs.
func parseGponOnuName(raw any) (ponID, onuID int, label string, ok bool) {
	s := strings.TrimSpace(strings.TrimRight(driver.PDUString(raw), "\x00"))
	m := gponOnuNameRegex.FindStringSubmatch(s)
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

func parseCDataGponRxPower(raw any, scale float64) string {
	return driver.FormatOpticalPower(raw, scale)
}

func parseCDataGponTxPower(raw any, scale float64) string {
	return driver.FormatTxPower(raw, scale)
}

func normalizeCDataDownCause(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || s == "--" || strings.EqualFold(s, "n/a") || strings.EqualFold(s, "none") {
		return ""
	}
	switch strings.ToLower(s) {
	case "dying-gasp", "dyinggasp":
		return "DyingGasp"
	case "los", "losi":
		return "LOS"
	default:
		return s
	}
}

func (d *GPONDriver) walkByOnuIndex(ctx context.Context, oidPrefix string) (map[int]gosnmp.SnmpPDU, error) {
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

func (d *GPONDriver) resolvePonEntries(ctx context.Context, targetPonID int) (map[int]gponSlotEntry, error) {
	entries, _, err := d.resolvePonEntriesCounted(ctx, targetPonID)
	return entries, err
}

// resolvePonEntriesCounted also reports how many non-empty names did not match
// the "gpon F/S/P onu N" format, so their PON and ONU ID are unknown.
func (d *GPONDriver) resolvePonEntriesCounted(ctx context.Context, targetPonID int) (map[int]gponSlotEntry, int, error) {
	nameMap, err := d.walkByOnuIndex(ctx, OIDGponOnuName)
	if err != nil {
		return nil, 0, err
	}
	entries := make(map[int]gponSlotEntry)
	unparsed := 0
	for onuIdx, pdu := range nameMap {
		ponID, onuID, label, ok := parseGponOnuName(pdu.Value)
		if !ok {
			if strings.TrimSpace(strings.TrimRight(driver.PDUString(pdu.Value), "\x00")) != "" {
				unparsed++
			}
			continue
		}
		if ponID != targetPonID || onuID < 1 || onuID > d.maxOnuPerPon {
			continue
		}
		entries[onuID] = gponSlotEntry{
			onuIndex: onuIdx,
			ponID:    ponID,
			onuID:    onuID,
			label:    label,
		}
	}
	return entries, unparsed, nil
}

func (d *GPONDriver) FetchBoardPonONUs(ctx context.Context, boardID, ponID int) ([]model.ONUInfoPerBoard, error) {
	entries, err := d.resolvePonEntries(ctx, ponID)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	if len(entries) == 0 {
		return []model.ONUInfoPerBoard{}, nil
	}

	serialMap, err := d.walkByOnuIndex(ctx, OIDGponOnuSerial)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	statusMap, err := d.walkByOnuIndex(ctx, OIDGponOnuStatus)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	// Best-effort columns
	vendorMap, _ := d.walkByOnuIndex(ctx, OIDGponOnuVendor)
	modelMap, _ := d.walkByOnuIndex(ctx, OIDGponOnuModel)
	rxMap, _ := d.walkByOnuIndex(ctx, OIDGponOnuRxPower)

	out := make([]model.ONUInfoPerBoard, 0, len(entries))
	for _, e := range entries {
		idx := e.onuIndex
		onuType := formatVendorModel(
			driver.PDUString(vendorMap[idx].Value),
			driver.PDUString(modelMap[idx].Value),
			"",
		)
		out = append(out, model.ONUInfoPerBoard{
			Board:        boardID,
			PON:          ponID,
			ID:           e.onuID,
			Name:         nonEmptyOr(e.label, "Unknown"),
			OnuType:      nonEmptyOr(onuType, "Unknown"),
			SerialNumber: nonEmptyOr(driver.FormatGPONSerial(serialMap[idx].Value), "Unknown"),
			RXPower:      nonEmptyOr(parseCDataGponRxPower(rxMap[idx].Value, d.rxScale), "N/A"),
			Status:       nonEmptyOr(driver.NormalizeStatus(statusMap[idx].Value), "Unknown"),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (d *GPONDriver) FetchONUDetail(ctx context.Context, boardID, ponID, onuID int) (model.ONUCustomerInfo, error) {
	entries, err := d.resolvePonEntries(ctx, ponID)
	if err != nil {
		return model.ONUCustomerInfo{}, apperrors.NewSNMPError("Walk", err)
	}
	entry, ok := entries[onuID]
	if !ok {
		return model.ONUCustomerInfo{}, nil
	}

	idxStr := strconv.Itoa(entry.onuIndex)
	oids := []string{
		OIDGponOnuSerial + "." + idxStr,
		OIDGponOnuVendor + "." + idxStr,
		OIDGponOnuModel + "." + idxStr,
		OIDGponOnuStatus + "." + idxStr,
		OIDGponOnuDistance + "." + idxStr,
		OIDGponOnuRegTime + "." + idxStr,
		OIDGponOnuOnlineDur + "." + idxStr,
		OIDGponOnuLastDown + "." + idxStr,
		OIDGponOnuDownCause + "." + idxStr,
	}

	pkt, err := d.snmpRepo.Get(ctx, oids)
	if err != nil {
		return model.ONUCustomerInfo{}, apperrors.NewSNMPError("Get", err)
	}

	var (
		serial, vendor, modelName, status, dist, lastDown, downCause string
		regSec, onlineDurSec                                         int64
	)
	if pkt != nil {
		for _, pdu := range pkt.Variables {
			if pdu.Type == gosnmp.NoSuchObject || pdu.Type == gosnmp.NoSuchInstance || pdu.Type == gosnmp.EndOfMibView {
				continue
			}
			switch {
			case strings.HasPrefix(pdu.Name, OIDGponOnuSerial+"."):
				serial = driver.FormatGPONSerial(pdu.Value)
			case strings.HasPrefix(pdu.Name, OIDGponOnuVendor+"."):
				vendor = driver.PDUString(pdu.Value)
			case strings.HasPrefix(pdu.Name, OIDGponOnuModel+"."):
				modelName = driver.PDUString(pdu.Value)
			case strings.HasPrefix(pdu.Name, OIDGponOnuStatus+"."):
				status = driver.NormalizeStatus(pdu.Value)
			case strings.HasPrefix(pdu.Name, OIDGponOnuDistance+"."):
				if n, ok := driver.PDUInt(pdu.Value); ok {
					dist = strconv.Itoa(n)
				}
			case strings.HasPrefix(pdu.Name, OIDGponOnuRegTime+"."):
				if n, ok := driver.PDUInt(pdu.Value); ok && n > 0 {
					regSec = int64(n)
				}
			case strings.HasPrefix(pdu.Name, OIDGponOnuOnlineDur+"."):
				if n, ok := driver.PDUInt(pdu.Value); ok && n > 0 {
					onlineDurSec = int64(n)
				}
			case strings.HasPrefix(pdu.Name, OIDGponOnuLastDown+"."):
				s := strings.TrimSpace(driver.PDUString(pdu.Value))
				if s != "" && s != "--" {
					lastDown = s
				}
			case strings.HasPrefix(pdu.Name, OIDGponOnuDownCause+"."):
				downCause = normalizeCDataDownCause(driver.PDUString(pdu.Value))
			}
		}
	}

	// Optical suffixes vary by model (FD1608S: .<onuIdx>.0.0, FD1601S: .<onuIdx>.0.1310721),
	// so walk only the single-ONU subtree .<onuIdx>.
	var rx, tx string
	_ = d.snmpRepo.BulkWalk(ctx, OIDGponOnuRxPower+"."+idxStr, func(pdu gosnmp.SnmpPDU) error {
		if rx == "" {
			rx = parseCDataGponRxPower(pdu.Value, d.rxScale)
		}
		return nil
	})
	_ = d.snmpRepo.BulkWalk(ctx, OIDGponOnuTxPower+"."+idxStr, func(pdu gosnmp.SnmpPDU) error {
		if tx == "" {
			tx = parseCDataGponTxPower(pdu.Value, d.rxScale)
		}
		return nil
	})

	normStatus := nonEmptyOr(status, "Unknown")
	normName := nonEmptyOr(entry.label, "Unknown")

	var uptime, lastOnline, lastDownDur string
	if normStatus == "Online" {
		upSec := onlineDurSec
		if upSec <= 0 {
			upSec = regSec
		}
		if upSec > 0 {
			uptime = formatUptimeSeconds(upSec)
			tOnline := d.now().In(d.oltLoc).Add(-time.Duration(upSec) * time.Second)
			lastOnline = tOnline.Format("2006-01-02 15:04:05")
			if lastDown != "" {
				if tOff, parseErr := time.ParseInLocation("2006-01-02 15:04:05", lastDown, d.oltLoc); parseErr == nil {
					if diff := int64(tOnline.Sub(tOff).Seconds()); diff > 0 && diff < 365*86400 {
						lastDownDur = formatUptimeSeconds(diff)
					}
				}
			}
		}
		if lastDownDur == "" {
			lastDownDur = "0 days 0 hours 0 minutes 0 seconds"
		}
	} else {
		uptime = "0 days 0 hours 0 minutes 0 seconds"
		if regSec > onlineDurSec && regSec > 0 {
			lastDownDur = formatUptimeSeconds(regSec - onlineDurSec)
		}
		if lastDown != "" && onlineDurSec > 0 {
			if t, parseErr := time.ParseInLocation("2006-01-02 15:04:05", lastDown, d.oltLoc); parseErr == nil {
				lastOnline = t.Add(-time.Duration(onlineDurSec) * time.Second).Format("2006-01-02 15:04:05")
			}
		} else if regSec > 0 {
			lastOnline = d.now().In(d.oltLoc).Add(-time.Duration(regSec) * time.Second).Format("2006-01-02 15:04:05")
		}
	}

	return model.ONUCustomerInfo{
		Board:                boardID,
		PON:                  ponID,
		ID:                   onuID,
		Name:                 normName,
		Description:          normName,
		OnuType:              nonEmptyOr(formatVendorModel(vendor, modelName, ""), "Unknown"),
		SerialNumber:         nonEmptyOr(serial, "Unknown"),
		RXPower:              nonEmptyOr(rx, "N/A"),
		TXPower:              nonEmptyOr(tx, "N/A"),
		Status:               normStatus,
		IPAddress:            "0.0.0.0",
		LastOnline:           nonEmptyOr(lastOnline, "N/A"),
		LastOffline:          nonEmptyOr(lastDown, "N/A"),
		Uptime:               nonEmptyOr(uptime, "N/A"),
		LastDownTimeDuration: nonEmptyOr(lastDownDur, "N/A"),
		LastOfflineReason:    nonEmptyOr(downCause, "Unknown"),
		GponOpticalDistance:  nonEmptyOr(dist, "Unknown"),
	}, nil
}

func (d *GPONDriver) FetchOccupiedOnuIDs(ctx context.Context, _ int, ponID int) ([]int, error) {
	entries, unparsed, err := d.resolvePonEntriesCounted(ctx, ponID)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	// An ONU whose name we cannot parse may sit on this PON; offering its ID
	// as free would collide, so refuse instead of guessing.
	if unparsed > 0 {
		return nil, apperrors.NewSNMPError("Walk", fmt.Errorf("%d ONU names not in 'gpon F/S/P onu N' format; occupied IDs unknown", unparsed))
	}
	ids := make([]int, 0, len(entries))
	for onuID := range entries {
		ids = append(ids, onuID)
	}
	sort.Ints(ids)
	return ids, nil
}

func (d *GPONDriver) FetchOnuSerials(ctx context.Context, boardID, ponID int) ([]model.OnuSerialNumber, error) {
	entries, err := d.resolvePonEntries(ctx, ponID)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	if len(entries) == 0 {
		return []model.OnuSerialNumber{}, nil
	}
	serialMap, err := d.walkByOnuIndex(ctx, OIDGponOnuSerial)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	out := make([]model.OnuSerialNumber, 0, len(entries))
	for _, e := range entries {
		sn := driver.FormatGPONSerial(serialMap[e.onuIndex].Value)
		out = append(out, model.OnuSerialNumber{
			Board:        boardID,
			PON:          ponID,
			ID:           e.onuID,
			SerialNumber: sn,
			SerialError:  sn == "",
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ID < out[j].ID
	})
	return out, nil
}
