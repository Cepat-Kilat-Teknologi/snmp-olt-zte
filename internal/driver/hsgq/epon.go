package hsgq

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/config"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver/nscrtv"
	apperrors "github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/errors"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/model"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/repository"
	"github.com/gosnmp/gosnmp"
)

// HSGQ Native EPON MIB (.1.3.6.1.4.1.50224.3.3) OID constants.
const (
	NativeBaseOID = ".1.3.6.1.4.1.50224.3.3"

	OIDOnuName      = ".1.3.6.1.4.1.50224.3.3.2.1.2"
	OIDOnuIPAddress = ".1.3.6.1.4.1.50224.3.3.2.1.4"
	OIDOnuMAC       = ".1.3.6.1.4.1.50224.3.3.2.1.7"
	OIDOnuStatus    = ".1.3.6.1.4.1.50224.3.3.2.1.9"
	OIDOnuDescAlt   = ".1.3.6.1.4.1.50224.3.3.2.1.11"
	OIDOnuDistance  = ".1.3.6.1.4.1.50224.3.3.2.1.15"
	OIDOnuVendor    = ".1.3.6.1.4.1.50224.3.3.2.1.25"
	OIDOnuModel     = ".1.3.6.1.4.1.50224.3.3.2.1.26"
	OIDOnuDesc      = ".1.3.6.1.4.1.50224.3.3.2.1.28"

	OIDOnuRxPower = ".1.3.6.1.4.1.50224.3.3.3.1.4"
	OIDOnuTxPower = ".1.3.6.1.4.1.50224.3.3.3.1.5"
	OIDSystemTime = ".1.3.6.1.4.1.50224.3.1.1.2.0"
)

func init() {
	driver.Register(config.VendorHSGQEPON, NewEPONDriver)
}

type oidProfile struct {
	name       string
	onuName    string
	onuDesc    string
	onuDescAlt string
	onuType    string
	onuModel   string
	onuIP      string
	onuMAC     string
	onuStat    string
	onuDist    string
	onuRx      string
	onuTx      string
	optTrail   string // ".0.0" for HSGQ native, "" for NSCRTV
}

var (
	nativeProfile = oidProfile{
		name:       config.MIBProfileHSGQ,
		onuName:    OIDOnuName,
		onuDesc:    OIDOnuDesc,
		onuDescAlt: OIDOnuDescAlt,
		onuType:    OIDOnuVendor,
		onuModel:   OIDOnuModel,
		onuIP:      OIDOnuIPAddress,
		onuMAC:     OIDOnuMAC,
		onuStat:    OIDOnuStatus,
		onuDist:    OIDOnuDistance,
		onuRx:      OIDOnuRxPower,
		onuTx:      OIDOnuTxPower,
		optTrail:   ".0.0",
	}
	nscrtvProfile = oidProfile{
		name:     config.MIBProfileNSCRTV,
		onuName:  nscrtv.OIDOnuName,
		onuType:  nscrtv.OIDOnuType,
		onuModel: "",
		onuIP:    "",
		onuMAC:   nscrtv.OIDOnuMAC,
		onuStat:  nscrtv.OIDOnuStatus,
		onuDist:  nscrtv.OIDOnuDistance,
		onuRx:    nscrtv.OIDOnuRxPower,
		onuTx:    nscrtv.OIDOnuTxPower,
		optTrail: "",
	}
)

func resolveOLTLocation(cfg *config.Config) *time.Location {
	tz := "Asia/Jakarta"
	if cfg != nil && strings.TrimSpace(cfg.OltCfg.Timezone) != "" {
		tz = strings.TrimSpace(cfg.OltCfg.Timezone)
	}
	if loc, err := time.LoadLocation(tz); err == nil {
		return loc
	}
	return time.FixedZone("WIB", 7*3600)
}

func formatOnuType(vendor, model string) string {
	v := strings.TrimSpace(vendor)
	m := strings.TrimSpace(model)
	switch {
	case v != "" && m != "":
		if strings.EqualFold(v, m) {
			return v
		}
		return v + "/" + m
	case v != "":
		return v
	default:
		return m
	}
}

func nonEmptyOr(val, fallback string) string {
	if strings.TrimSpace(val) == "" {
		return fallback
	}
	return val
}

// EPONDriver implements driver.OLTDriver for HSGQ EPON OLTs (supporting both
// HSGQ native .50224 and NSCRTV OEM .17409 MIB profiles).
type EPONDriver struct {
	snmpRepo     repository.SnmpRepositoryInterface
	maxOnuPerPon int
	rxScale      float64
	enricher     *httpEnricher
	oltLoc       *time.Location

	profileMu sync.Mutex
	profile   oidProfile
	resolved  bool
}

// NewEPONDriver constructs an HSGQ EPON OLT driver.
func NewEPONDriver(snmpRepo repository.SnmpRepositoryInterface, cfg *config.Config, olt config.OLTRuntimeConfig) (driver.OLTDriver, error) {
	if snmpRepo == nil {
		return nil, fmt.Errorf("hsgq_epon: snmp repository is required")
	}
	maxOnu := olt.MaxOnuPerPon
	if maxOnu <= 0 {
		maxOnu = config.DefaultHSGQMaxOnuPerPon
	}
	rxScale := olt.RxScale
	if rxScale <= 0 {
		rxScale = config.DefaultHSGQRxScale
	}

	d := &EPONDriver{
		snmpRepo:     snmpRepo,
		maxOnuPerPon: maxOnu,
		rxScale:      rxScale,
		enricher:     newHTTPEnricher(olt),
		oltLoc:       resolveOLTLocation(cfg),
	}

	switch strings.TrimSpace(olt.MIBProfile) {
	case config.MIBProfileHSGQ:
		d.profile = nativeProfile
		d.resolved = true
	case config.MIBProfileNSCRTV:
		d.profile = nscrtvProfile
		d.resolved = true
	default:
		// Auto-detect on first SNMP call via sysObjectID.0 (falls back to 50224).
		d.profile = nativeProfile
	}

	return d, nil
}

func (d *EPONDriver) Vendor() string {
	return config.VendorHSGQEPON
}

func (d *EPONDriver) MaxOnuPerPon() int {
	return d.maxOnuPerPon
}

func (d *EPONDriver) ClassifyUplinkPort(ifName string) (string, bool) {
	return driver.DefaultClassifyUplinkPort(ifName)
}

func (d *EPONDriver) InvalidatePonCache(_ int, ponID int) {
	d.enricher.InvalidatePon(ponID)
}

func (d *EPONDriver) activeProfile(ctx context.Context) oidProfile {
	d.profileMu.Lock()
	defer d.profileMu.Unlock()
	if d.resolved {
		return d.profile
	}
	_, mibProf, _, err := driver.DetectVendorLive(ctx, d.snmpRepo)
	if err != nil {
		// A transient SNMP failure must not pin the wrong profile until restart:
		// serve native for this call and retry detection on the next one.
		return nativeProfile
	}
	if mibProf == config.MIBProfileNSCRTV {
		d.profile = nscrtvProfile
	} else {
		d.profile = nativeProfile
	}
	d.resolved = true
	return d.profile
}

func (d *EPONDriver) FetchBoardPonONUs(ctx context.Context, boardID, ponID int) ([]model.ONUInfoPerBoard, error) {
	prof := d.activeProfile(ctx)

	macMap, err := d.walkPonColumn(ctx, prof.onuMAC, ponID)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	nameMap, err := d.walkPonColumn(ctx, prof.onuName, ponID)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	statusMap, err := d.walkPonColumn(ctx, prof.onuStat, ponID)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	typeMap, _ := d.walkPonColumn(ctx, prof.onuType, ponID)
	var modelMap map[int]gosnmp.SnmpPDU
	if prof.onuModel != "" {
		modelMap, _ = d.walkPonColumn(ctx, prof.onuModel, ponID)
	}
	rxMap, _ := d.walkPonColumn(ctx, prof.onuRx, ponID)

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

	var httpRows map[int]httpOnuRow
	if d.enricher != nil {
		for onuID := range idSet {
			if formatOnuType(driver.PDUString(typeMap[onuID].Value), driver.PDUString(modelMap[onuID].Value)) == "" {
				enrichCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				httpRows, _ = d.enricher.FetchPon(enrichCtx, ponID)
				cancel()
				break
			}
		}
	}

	out := make([]model.ONUInfoPerBoard, 0, len(idSet))
	for onuID := range idSet {
		combinedType := formatOnuType(driver.PDUString(typeMap[onuID].Value), driver.PDUString(modelMap[onuID].Value))
		if combinedType == "" && httpRows != nil {
			if row, ok := httpRows[onuID]; ok {
				combinedType = formatOnuType(row.DevType, row.OnuType)
			}
		}
		item := model.ONUInfoPerBoard{
			Board:        boardID,
			PON:          ponID,
			ID:           onuID,
			Name:         nonEmptyOr(driver.PDUString(nameMap[onuID].Value), "Unknown"),
			OnuType:      nonEmptyOr(combinedType, "Unknown"),
			SerialNumber: nonEmptyOr(driver.FormatMAC(macMap[onuID].Value), "Unknown"),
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

func (d *EPONDriver) FetchONUDetail(ctx context.Context, boardID, ponID, onuID int) (model.ONUCustomerInfo, error) {
	prof := d.activeProfile(ctx)
	idx := strconv.FormatUint(uint64(nscrtv.EncodeIndex(ponID, onuID)), 10)

	oids := []string{
		prof.onuName + "." + idx,
		prof.onuType + "." + idx,
		prof.onuMAC + "." + idx,
		prof.onuStat + "." + idx,
		prof.onuDist + "." + idx,
		prof.onuRx + "." + idx + prof.optTrail,
		prof.onuTx + "." + idx + prof.optTrail,
	}
	if prof.onuModel != "" {
		oids = append(oids, prof.onuModel+"."+idx)
	}
	if prof.onuIP != "" {
		oids = append(oids, prof.onuIP+"."+idx)
	}
	if prof.onuDesc != "" {
		oids = append(oids, prof.onuDesc+"."+idx)
	}
	if prof.onuDescAlt != "" {
		oids = append(oids, prof.onuDescAlt+"."+idx)
	}

	pkt, err := d.snmpRepo.Get(ctx, oids)
	if err != nil {
		return model.ONUCustomerInfo{}, apperrors.NewSNMPError("Get", err)
	}
	if pkt == nil || len(pkt.Variables) == 0 {
		return model.ONUCustomerInfo{}, nil
	}

	var (
		name, desc, descAlt, onuType, onuModel, mac, status, dist, rx, tx, ipAddr string
		foundAny                                                                  bool
	)
	for _, pdu := range pkt.Variables {
		if pdu.Type == gosnmp.NoSuchObject || pdu.Type == gosnmp.NoSuchInstance || pdu.Type == gosnmp.EndOfMibView {
			continue
		}
		switch {
		case strings.HasPrefix(pdu.Name, prof.onuName+"."):
			name = driver.PDUString(pdu.Value)
			foundAny = true
		case prof.onuDesc != "" && strings.HasPrefix(pdu.Name, prof.onuDesc+"."):
			desc = driver.PDUString(pdu.Value)
			foundAny = true
		case prof.onuDescAlt != "" && strings.HasPrefix(pdu.Name, prof.onuDescAlt+"."):
			descAlt = driver.PDUString(pdu.Value)
			foundAny = true
		case strings.HasPrefix(pdu.Name, prof.onuType+"."):
			onuType = driver.PDUString(pdu.Value)
			foundAny = true
		case prof.onuModel != "" && strings.HasPrefix(pdu.Name, prof.onuModel+"."):
			onuModel = driver.PDUString(pdu.Value)
			foundAny = true
		case prof.onuIP != "" && strings.HasPrefix(pdu.Name, prof.onuIP+"."):
			ipAddr = driver.FormatIPAddress(pdu.Value)
			foundAny = true
		case strings.HasPrefix(pdu.Name, prof.onuMAC+"."):
			mac = driver.FormatMAC(pdu.Value)
			foundAny = true
		case strings.HasPrefix(pdu.Name, prof.onuStat+"."):
			status = driver.NormalizeStatus(pdu.Value)
			foundAny = true
		case strings.HasPrefix(pdu.Name, prof.onuDist+"."):
			if n, ok := driver.PDUInt(pdu.Value); ok {
				dist = strconv.Itoa(n)
			}
			foundAny = true
		case strings.HasPrefix(pdu.Name, prof.onuRx+"."):
			rx = driver.FormatOpticalPower(pdu.Value, d.rxScale)
			foundAny = true
		case strings.HasPrefix(pdu.Name, prof.onuTx+"."):
			tx = driver.FormatTxPower(pdu.Value, d.rxScale)
			foundAny = true
		}
	}

	if !foundAny || (name == "" && mac == "" && status == "") {
		return model.ONUCustomerInfo{}, nil
	}

	normStatus := nonEmptyOr(status, "Unknown")
	combinedType := formatOnuType(onuType, onuModel)
	desc = nonEmptyOr(desc, descAlt)
	if desc == "N/A" {
		desc = ""
	}
	lastOnline := ""
	lastOffline := ""
	uptime := ""
	lastDownDur := ""
	offlineReason := ""

	if d.enricher != nil {
		enrichCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		row, ok := d.enricher.FetchONU(enrichCtx, ponID, onuID)
		cancel()
		if ok && row != nil {
			now := time.Now().In(d.oltLoc)
			if prof.name == config.MIBProfileHSGQ {
				if clkPkt, clkErr := d.snmpRepo.Get(ctx, []string{OIDSystemTime}); clkErr == nil && clkPkt != nil && len(clkPkt.Variables) > 0 {
					if clkT, okClk := parseOLTClock(driver.PDUString(clkPkt.Variables[0].Value), d.oltLoc); okClk {
						now = clkT
					}
				}
			}
			if dStr := strings.TrimSpace(row.OnuDesc); dStr != "" {
				desc = dStr
			}
			if combinedType == "" {
				combinedType = formatOnuType(row.DevType, row.OnuType)
			}
			onStr, onT, hasOn := parseHSGQTimestamp(row.RegisterTime, now.Location())
			offStr, offT, hasOff := parseHSGQTimestamp(row.LastDownTime, now.Location())
			if hasOn {
				lastOnline = onStr
			}
			if hasOff {
				lastOffline = offStr
			}
			uptime, lastDownDur = computeDurations(normStatus, hasOn, onT, hasOff, offT, now)
			offlineReason = normalizeHSGQOfflineReason(row.LastDownReason)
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
		SerialNumber:         nonEmptyOr(mac, "Unknown"),
		RXPower:              nonEmptyOr(rx, "N/A"),
		TXPower:              nonEmptyOr(tx, "N/A"),
		Status:               normStatus,
		IPAddress:            nonEmptyOr(ipAddr, "0.0.0.0"),
		LastOnline:           nonEmptyOr(lastOnline, "N/A"),
		LastOffline:          nonEmptyOr(lastOffline, "N/A"),
		Uptime:               nonEmptyOr(uptime, "N/A"),
		LastDownTimeDuration: nonEmptyOr(lastDownDur, "N/A"),
		LastOfflineReason:    nonEmptyOr(offlineReason, "Unknown"),
		GponOpticalDistance:  nonEmptyOr(dist, "Unknown"),
	}, nil
}

func (d *EPONDriver) FetchOccupiedOnuIDs(ctx context.Context, _ int, ponID int) ([]int, error) {
	prof := d.activeProfile(ctx)

	rows, err := d.walkPonColumn(ctx, prof.onuMAC, ponID)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	if len(rows) == 0 {
		if nameRows, nameErr := d.walkPonColumn(ctx, prof.onuName, ponID); nameErr == nil {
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

func (d *EPONDriver) FetchOnuSerials(ctx context.Context, boardID, ponID int) ([]model.OnuSerialNumber, error) {
	prof := d.activeProfile(ctx)

	macMap, err := d.walkPonColumn(ctx, prof.onuMAC, ponID)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}

	out := make([]model.OnuSerialNumber, 0, len(macMap))
	for onuID, pdu := range macMap {
		mac := driver.FormatMAC(pdu.Value)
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

func (d *EPONDriver) walkPonColumn(ctx context.Context, oidPrefix string, targetPonID int) (map[int]gosnmp.SnmpPDU, error) {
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
