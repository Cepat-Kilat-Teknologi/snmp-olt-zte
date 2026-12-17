package hsgq

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/config"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver/nscrtv"
	apperrors "github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/errors"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/model"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/repository"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/utils"
	"github.com/gosnmp/gosnmp"
)

// HSGQ Native GPON MIB (.1.3.6.1.4.1.50224.3.12) OID constants.
// Shares the same enterprise index formula as EPON: 0x01000000 | (PON << 8) | ONU.
// Never walks .50224.3.1.1 or .50224.3.1.5 (credential subtrees).
const (
	GPONBaseOID = ".1.3.6.1.4.1.50224.3.12"

	OIDGponOnuName       = ".1.3.6.1.4.1.50224.3.12.2.1.2"
	OIDGponOnuStatus     = ".1.3.6.1.4.1.50224.3.12.2.1.3"
	OIDGponOnuVendor     = ".1.3.6.1.4.1.50224.3.12.2.1.8"
	OIDGponOnuModel      = ".1.3.6.1.4.1.50224.3.12.2.1.9"
	OIDGponOnuSerial     = ".1.3.6.1.4.1.50224.3.12.2.1.15"
	OIDGponOnuDistance   = ".1.3.6.1.4.1.50224.3.12.2.1.19"
	OIDGponOnuLastUp     = ".1.3.6.1.4.1.50224.3.12.2.1.20"
	OIDGponOnuDownReason = ".1.3.6.1.4.1.50224.3.12.2.1.22"
	OIDGponOnuOnlineTime = ".1.3.6.1.4.1.50224.3.12.2.1.23"

	OIDGponOnuRxPower = ".1.3.6.1.4.1.50224.3.12.3.1.4"
	OIDGponOnuTxPower = ".1.3.6.1.4.1.50224.3.12.3.1.5"
)

func init() {
	driver.Register(config.VendorHSGQGPON, NewGPONDriver)
}

// GPONDriver implements driver.OLTDriver for HSGQ GPON OLTs (G01/G02/G02ID/
// G04ID/G04L/G08L/G16L using enterprise .50224.3.12.* + optional /ontinfo_table
// HTTP enrichment).
type GPONDriver struct {
	snmpRepo     repository.SnmpRepositoryInterface
	maxOnuPerPon int
	rxScale      float64
	enricher     *httpEnricher
	oltLoc       *time.Location
}

// NewGPONDriver constructs an HSGQ GPON OLT driver.
func NewGPONDriver(snmpRepo repository.SnmpRepositoryInterface, cfg *config.Config, olt config.OLTRuntimeConfig) (driver.OLTDriver, error) {
	if snmpRepo == nil {
		return nil, fmt.Errorf("hsgq_gpon: snmp repository is required")
	}
	maxOnu := olt.MaxOnuPerPon
	if maxOnu <= 0 {
		maxOnu = config.DefaultHSGQGPONMaxOnuPerPon
	}
	rxScale := olt.RxScale
	if rxScale <= 0 {
		rxScale = config.DefaultHSGQRxScale
	}

	return &GPONDriver{
		snmpRepo:     snmpRepo,
		maxOnuPerPon: maxOnu,
		rxScale:      rxScale,
		enricher:     newHTTPEnricherWithMode(olt, true),
		oltLoc:       resolveOLTLocation(cfg),
	}, nil
}

func (d *GPONDriver) Vendor() string {
	return config.VendorHSGQGPON
}

func (d *GPONDriver) MaxOnuPerPon() int {
	return d.maxOnuPerPon
}

func (d *GPONDriver) ClassifyUplinkPort(ifName string) (string, bool) {
	return driver.DefaultClassifyUplinkPort(ifName)
}

func (d *GPONDriver) InvalidatePonCache(_ int, ponID int) {
	d.enricher.InvalidatePon(ponID)
}

func (d *GPONDriver) FetchBoardPonONUs(ctx context.Context, boardID, ponID int) ([]model.ONUInfoPerBoard, error) {
	snMap, err := d.walkPonColumn(ctx, OIDGponOnuSerial, ponID)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	nameMap, err := d.walkPonColumn(ctx, OIDGponOnuName, ponID)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	statusMap, err := d.walkPonColumn(ctx, OIDGponOnuStatus, ponID)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	vendorMap, _ := d.walkPonColumn(ctx, OIDGponOnuVendor, ponID)
	modelMap, _ := d.walkPonColumn(ctx, OIDGponOnuModel, ponID)
	rxMap, _ := d.walkPonColumn(ctx, OIDGponOnuRxPower, ponID)

	idSet := make(map[int]struct{})
	for id := range snMap {
		idSet[id] = struct{}{}
	}
	for id := range nameMap {
		idSet[id] = struct{}{}
	}
	for id := range statusMap {
		idSet[id] = struct{}{}
	}

	var httpRows map[int]httpOnuRow
	if d.enricher != nil {
		for onuID := range idSet {
			if formatOnuType(driver.PDUString(vendorMap[onuID].Value), driver.PDUString(modelMap[onuID].Value)) == "" {
				enrichCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				httpRows, _ = d.enricher.FetchPon(enrichCtx, ponID)
				cancel()
				break
			}
		}
	}

	out := make([]model.ONUInfoPerBoard, 0, len(idSet))
	for onuID := range idSet {
		combinedType := formatOnuType(driver.PDUString(vendorMap[onuID].Value), driver.PDUString(modelMap[onuID].Value))
		if combinedType == "" && httpRows != nil {
			if row, ok := httpRows[onuID]; ok {
				combinedType = strings.TrimSpace(row.OnuType)
			}
		}
		item := model.ONUInfoPerBoard{
			Board:        boardID,
			PON:          ponID,
			ID:           onuID,
			Name:         nonEmptyOr(driver.PDUString(nameMap[onuID].Value), "Unknown"),
			OnuType:      nonEmptyOr(combinedType, "Unknown"),
			SerialNumber: nonEmptyOr(driver.FormatGPONSerial(snMap[onuID].Value), "Unknown"),
			RXPower:      nonEmptyOr(driver.FormatOpticalPower(rxMap[onuID].Value, d.rxScale), "N/A"),
			Status:       nonEmptyOr(driver.NormalizeStatus(statusMap[onuID].Value), "Unknown"),
		}
		out = append(out, item)
	}

	sort.Slice(out, func(i, j int) bool {
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (d *GPONDriver) FetchONUDetail(ctx context.Context, boardID, ponID, onuID int) (model.ONUCustomerInfo, error) {
	idx := strconv.FormatUint(uint64(nscrtv.EncodeIndex(ponID, onuID)), 10)

	oids := []string{
		OIDGponOnuName + "." + idx,
		OIDGponOnuStatus + "." + idx,
		OIDGponOnuVendor + "." + idx,
		OIDGponOnuModel + "." + idx,
		OIDGponOnuSerial + "." + idx,
		OIDGponOnuDistance + "." + idx,
		OIDGponOnuLastUp + "." + idx,
		OIDGponOnuDownReason + "." + idx,
		OIDGponOnuOnlineTime + "." + idx,
		OIDGponOnuRxPower + "." + idx + ".0.0",
		OIDGponOnuTxPower + "." + idx + ".0.0",
	}

	pkt, err := d.snmpRepo.Get(ctx, oids)
	if err != nil {
		return model.ONUCustomerInfo{}, apperrors.NewSNMPError("Get", err)
	}
	if pkt == nil || len(pkt.Variables) == 0 {
		return model.ONUCustomerInfo{}, nil
	}

	var (
		name, vendor, modelStr, sn, status, dist, rx, tx string
		lastUpRaw, downReasonRaw                         string
		onlineCentis                                     int
		hasOnlineCentis, foundAny                        bool
	)
	for _, pdu := range pkt.Variables {
		if pdu.Type == gosnmp.NoSuchObject || pdu.Type == gosnmp.NoSuchInstance || pdu.Type == gosnmp.EndOfMibView {
			continue
		}
		switch {
		case strings.HasPrefix(pdu.Name, OIDGponOnuName+"."):
			name = driver.PDUString(pdu.Value)
			foundAny = true
		case strings.HasPrefix(pdu.Name, OIDGponOnuStatus+"."):
			status = driver.NormalizeStatus(pdu.Value)
			foundAny = true
		case strings.HasPrefix(pdu.Name, OIDGponOnuVendor+"."):
			vendor = driver.PDUString(pdu.Value)
			foundAny = true
		case strings.HasPrefix(pdu.Name, OIDGponOnuModel+"."):
			modelStr = driver.PDUString(pdu.Value)
			foundAny = true
		case strings.HasPrefix(pdu.Name, OIDGponOnuSerial+"."):
			sn = driver.FormatGPONSerial(pdu.Value)
			foundAny = true
		case strings.HasPrefix(pdu.Name, OIDGponOnuDistance+"."):
			if n, ok := driver.PDUInt(pdu.Value); ok {
				dist = strconv.Itoa(n)
			}
			foundAny = true
		case strings.HasPrefix(pdu.Name, OIDGponOnuLastUp+"."):
			lastUpRaw = driver.PDUString(pdu.Value)
			foundAny = true
		case strings.HasPrefix(pdu.Name, OIDGponOnuDownReason+"."):
			downReasonRaw = driver.PDUString(pdu.Value)
			foundAny = true
		case strings.HasPrefix(pdu.Name, OIDGponOnuOnlineTime+"."):
			if n, ok := driver.PDUInt(pdu.Value); ok && n >= 0 {
				onlineCentis = n
				hasOnlineCentis = true
			}
			foundAny = true
		case strings.HasPrefix(pdu.Name, OIDGponOnuRxPower+"."):
			rx = driver.FormatOpticalPower(pdu.Value, d.rxScale)
			foundAny = true
		case strings.HasPrefix(pdu.Name, OIDGponOnuTxPower+"."):
			tx = driver.FormatTxPower(pdu.Value, d.rxScale)
			foundAny = true
		}
	}

	if !foundAny || (name == "" && sn == "" && status == "") {
		return model.ONUCustomerInfo{}, nil
	}

	normStatus := nonEmptyOr(status, "Unknown")
	combinedType := formatOnuType(vendor, modelStr)
	desc := ""
	lastOnline := ""
	lastOffline := ""
	uptime := ""
	lastDownDur := ""
	offlineReason := ""

	if onStr, _, ok := parseHSGQTimestamp(lastUpRaw, d.oltLoc); ok {
		lastOnline = onStr
	}
	if downReasonRaw != "" {
		offlineReason = normalizeHSGQOfflineReason(downReasonRaw)
	}
	if normStatus == "Online" && hasOnlineCentis {
		uptime = utils.ConvertDurationToString(time.Duration(onlineCentis) * 10 * time.Millisecond)
	}

	if d.enricher != nil {
		if row, ok := d.enricher.FetchONU(ctx, ponID, onuID); ok && row != nil {
			now := time.Now().In(d.oltLoc)
			if clkPkt, clkErr := d.snmpRepo.Get(ctx, []string{OIDSystemTime}); clkErr == nil && clkPkt != nil && len(clkPkt.Variables) > 0 {
				if clkT, okClk := parseOLTClock(driver.PDUString(clkPkt.Variables[0].Value), d.oltLoc); okClk {
					now = clkT
				}
			}
			if dStr := strings.TrimSpace(row.OnuDesc); dStr != "" {
				desc = dStr
			}
			if combinedType == "" {
				combinedType = strings.TrimSpace(row.OnuType)
			}
			onStr, onT, hasOn := parseHSGQTimestamp(row.RegisterTime, now.Location())
			offStr, offT, hasOff := parseHSGQTimestamp(row.LastDownTime, now.Location())
			if hasOn {
				lastOnline = onStr
			}
			if hasOff {
				lastOffline = offStr
			}
			httpUptime, httpDownDur := computeDurations(normStatus, hasOn, onT, hasOff, offT, now)
			if uptime == "" || normStatus != "Online" {
				uptime = httpUptime
			}
			lastDownDur = httpDownDur
			if r := strings.TrimSpace(row.LastDownReason); r != "" {
				offlineReason = normalizeHSGQOfflineReason(r)
			}
		}
	}
	if normStatus != "Online" && uptime == "" {
		uptime = "0 days 0 hours 0 minutes 0 seconds"
	}

	normName := nonEmptyOr(name, "Unknown")
	return model.ONUCustomerInfo{
		Board:                boardID,
		PON:                  ponID,
		ID:                   onuID,
		Name:                 normName,
		Description:          nonEmptyOr(desc, normName),
		OnuType:              nonEmptyOr(combinedType, "Unknown"),
		SerialNumber:         nonEmptyOr(sn, "Unknown"),
		RXPower:              nonEmptyOr(rx, "N/A"),
		TXPower:              nonEmptyOr(tx, "N/A"),
		Status:               normStatus,
		IPAddress:            "0.0.0.0",
		LastOnline:           nonEmptyOr(lastOnline, "N/A"),
		LastOffline:          nonEmptyOr(lastOffline, "N/A"),
		Uptime:               nonEmptyOr(uptime, "N/A"),
		LastDownTimeDuration: nonEmptyOr(lastDownDur, "N/A"),
		LastOfflineReason:    nonEmptyOr(offlineReason, "Unknown"),
		GponOpticalDistance:  nonEmptyOr(dist, "Unknown"),
	}, nil
}

func (d *GPONDriver) FetchOccupiedOnuIDs(ctx context.Context, _ int, ponID int) ([]int, error) {
	rows, err := d.walkPonColumn(ctx, OIDGponOnuSerial, ponID)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	if len(rows) == 0 {
		if nameRows, nameErr := d.walkPonColumn(ctx, OIDGponOnuName, ponID); nameErr == nil {
			rows = nameRows
		}
	}

	ids := make([]int, 0, len(rows))
	for onuID := range rows {
		ids = append(ids, onuID)
	}
	sort.Ints(ids)
	return ids, nil
}

func (d *GPONDriver) FetchOnuSerials(ctx context.Context, boardID, ponID int) ([]model.OnuSerialNumber, error) {
	snMap, err := d.walkPonColumn(ctx, OIDGponOnuSerial, ponID)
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

func (d *GPONDriver) walkPonColumn(ctx context.Context, oidPrefix string, targetPonID int) (map[int]gosnmp.SnmpPDU, error) {
	result := make(map[int]gosnmp.SnmpPDU)
	err := d.snmpRepo.BulkWalk(ctx, oidPrefix, func(pdu gosnmp.SnmpPDU) error {
		ponID, onuID, ok := nscrtv.DecodeSuffix(pdu.Name, oidPrefix)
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
