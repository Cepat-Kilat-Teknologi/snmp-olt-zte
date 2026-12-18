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

// ZTE C300 / C320 EPON line card (ETGO 8-port) live-verified OIDs under
// enterprise .1.3.6.1.4.1.3902.1015.1010.*.
//
// Index layout: (3<<28) | (slot<<19) | ((port-1)<<16) | (onuID<<8)
// Never walks the full .1015.1010 subtree (firmware returns genError after .1.1.1.18).
const (
	OIDEponOnuModel = ".1.3.6.1.4.1.3902.1015.1010.1.1.1.1.1.3"
	OIDEponOnuMAC   = ".1.3.6.1.4.1.3902.1015.1010.1.1.1.1.1.4"
	OIDEponOnuState = ".1.3.6.1.4.1.3902.1015.1010.1.2.1.1.1"
)

// EncodeEPONIndex encodes (slot, port 1..8, onuID) into the ZTE EPON table index.
func EncodeEPONIndex(slot, port, onuID int) int {
	if slot < 1 || slot > 31 || port < 1 || port > config.MaxETGOPorts || onuID < 1 || onuID > 255 {
		return 0
	}
	return (3 << 28) | ((slot & 0x1F) << 19) | (((port - 1) & 0x7) << 16) | ((onuID & 0xFF) << 8)
}

// DecodeEPONIndex decodes a ZTE EPON table index back into (slot, port, onuID).
func DecodeEPONIndex(index int) (slot, port, onuID int, ok bool) {
	if (index>>28) != 3 || (index&0xFF) != 0 {
		return 0, 0, 0, false
	}
	onuID = (index >> 8) & 0xFF
	slot = (index >> 19) & 0x1F
	port = ((index >> 16) & 0x7) + 1
	if EncodeEPONIndex(slot, port, onuID) != index {
		return 0, 0, 0, false
	}
	return slot, port, onuID, true
}

// EPONDriver implements driver.OLTDriver for ZTE C300/C320 EPON line cards (ETGO).
type EPONDriver struct {
	snmpRepo     repository.SnmpRepositoryInterface
	maxOnuPerPon int
}

// NewEPONDriver constructs a ZTE C300/C320 EPON OLT driver.
func NewEPONDriver(snmpRepo repository.SnmpRepositoryInterface, _ *config.Config, olt config.OLTRuntimeConfig) (driver.OLTDriver, error) {
	if snmpRepo == nil {
		return nil, fmt.Errorf("zte epon: snmp repository is required")
	}
	maxOnu := olt.MaxOnuPerPon
	if maxOnu <= 0 {
		maxOnu = config.DefaultZTEEPONMaxOnuPerPon
	}
	return &EPONDriver{
		snmpRepo:     snmpRepo,
		maxOnuPerPon: maxOnu,
	}, nil
}

func (d *EPONDriver) Vendor() string {
	return config.VendorZTEEPON
}

func (d *EPONDriver) MaxOnuPerPon() int {
	return d.maxOnuPerPon
}

func (d *EPONDriver) ClassifyUplinkPort(ifName string) (string, bool) {
	lower := strings.ToLower(strings.TrimSpace(ifName))
	if lower == "" || strings.Contains(lower, "pon") || strings.Contains(lower, "vlan") || strings.HasPrefix(lower, "lo") {
		return "", false
	}
	return driver.DefaultClassifyUplinkPort(ifName)
}

func (d *EPONDriver) walkPonColumn(ctx context.Context, baseOID string, targetSlot, targetPon int) (map[int]gosnmp.SnmpPDU, error) {
	out := make(map[int]gosnmp.SnmpPDU)
	err := d.snmpRepo.BulkWalk(ctx, baseOID, func(pdu gosnmp.SnmpPDU) error {
		rawIdx, ok := extractFirstSuffixInt(pdu.Name, baseOID)
		if !ok {
			return nil
		}
		slot, pon, onuID, decoded := DecodeEPONIndex(rawIdx)
		if !decoded || slot != targetSlot || pon != targetPon || onuID > d.maxOnuPerPon {
			return nil
		}
		out[onuID] = pdu
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (d *EPONDriver) FetchBoardPonONUs(ctx context.Context, boardID, ponID int) ([]model.ONUInfoPerBoard, error) {
	stateMap, err := d.walkPonColumn(ctx, OIDEponOnuState, boardID, ponID)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	macMap, _ := d.walkPonColumn(ctx, OIDEponOnuMAC, boardID, ponID)
	modelMap, _ := d.walkPonColumn(ctx, OIDEponOnuModel, boardID, ponID)

	out := make([]model.ONUInfoPerBoard, 0, len(stateMap))
	for onuID, pdu := range stateMap {
		out = append(out, model.ONUInfoPerBoard{
			Board:        boardID,
			PON:          ponID,
			ID:           onuID,
			Name:         "Unknown",
			OnuType:      nonEmptyOr(driver.PDUString(modelMap[onuID].Value), "Unknown"),
			SerialNumber: nonEmptyOr(driver.FormatMAC(macMap[onuID].Value), "Unknown"),
			RXPower:      "N/A",
			Status:       nonEmptyOr(driver.NormalizeStatus(pdu.Value), "Unknown"),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (d *EPONDriver) FetchONUDetail(ctx context.Context, boardID, ponID, onuID int) (model.ONUCustomerInfo, error) {
	idx := EncodeEPONIndex(boardID, ponID, onuID)
	if idx == 0 || onuID > d.maxOnuPerPon {
		return model.ONUCustomerInfo{}, apperrors.NewValidationError("invalid ETGO index", nil)
	}
	idxStr := strconv.Itoa(idx)
	oids := []string{
		OIDEponOnuState + "." + idxStr,
		OIDEponOnuMAC + "." + idxStr,
		OIDEponOnuModel + "." + idxStr,
	}

	pkt, err := d.snmpRepo.Get(ctx, oids)
	if err != nil {
		return model.ONUCustomerInfo{}, apperrors.NewSNMPError("Get", err)
	}
	if pkt == nil || len(pkt.Variables) == 0 {
		return model.ONUCustomerInfo{}, nil
	}

	var (
		status, mac, onuType string
		foundAny             bool
	)
	for _, pdu := range pkt.Variables {
		if pdu.Type == gosnmp.NoSuchObject || pdu.Type == gosnmp.NoSuchInstance || pdu.Type == gosnmp.EndOfMibView {
			continue
		}
		switch {
		case strings.HasPrefix(pdu.Name, OIDEponOnuState+"."):
			status = driver.NormalizeStatus(pdu.Value)
			foundAny = true
		case strings.HasPrefix(pdu.Name, OIDEponOnuMAC+"."):
			mac = driver.FormatMAC(pdu.Value)
			foundAny = true
		case strings.HasPrefix(pdu.Name, OIDEponOnuModel+"."):
			onuType = driver.PDUString(pdu.Value)
			foundAny = true
		}
	}

	if !foundAny || (mac == "" && onuType == "") {
		return model.ONUCustomerInfo{}, nil
	}

	normStatus := nonEmptyOr(status, "Unknown")
	uptime := "N/A"
	if normStatus != "Online" {
		uptime = "0 days 0 hours 0 minutes 0 seconds"
	}

	return model.ONUCustomerInfo{
		Board:                boardID,
		PON:                  ponID,
		ID:                   onuID,
		Name:                 "Unknown",
		Description:          "Unknown",
		OnuType:              nonEmptyOr(onuType, "Unknown"),
		SerialNumber:         nonEmptyOr(mac, "Unknown"),
		RXPower:              "N/A",
		TXPower:              "N/A",
		Status:               normStatus,
		IPAddress:            "0.0.0.0",
		LastOnline:           "N/A",
		LastOffline:          "N/A",
		Uptime:               uptime,
		LastDownTimeDuration: "N/A",
		LastOfflineReason:    "Unknown",
		GponOpticalDistance:  "Unknown",
	}, nil
}

func (d *EPONDriver) FetchOccupiedOnuIDs(ctx context.Context, boardID, ponID int) ([]int, error) {
	rows, err := d.walkPonColumn(ctx, OIDEponOnuState, boardID, ponID)
	if err != nil {
		return nil, apperrors.NewSNMPError("Walk", err)
	}
	ids := make([]int, 0, len(rows))
	for id := range rows {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	return ids, nil
}

func (d *EPONDriver) FetchOnuSerials(ctx context.Context, boardID, ponID int) ([]model.OnuSerialNumber, error) {
	macMap, err := d.walkPonColumn(ctx, OIDEponOnuMAC, boardID, ponID)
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
