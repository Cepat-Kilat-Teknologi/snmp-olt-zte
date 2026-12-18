package driver

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/config"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/repository"
	"github.com/gosnmp/gosnmp"
)

const (
	oidSysObjectID = "1.3.6.1.2.1.1.2.0"
	// OIDHiOSOFirmwareSig is probed as a fallback when a HiOSO OLT reports a
	// generic Net-SNMP sysObjectID (.1.3.6.1.4.1.8072.*) on Linux 2.6.x.
	OIDHiOSOFirmwareSig = "1.3.6.1.4.1.25355.3.1.8.1.1.2.1"
	// OIDCDataModel is probed when a C-Data V3 OLT reports shared NSCRTV
	// sysObjectID (.1.3.6.1.4.1.17409) with a generic sysDescr (e.g. "olt").
	OIDCDataModel = "1.3.6.1.4.1.17409.2.3.1.2.1.1.3.1"
)

var (
	hsgqGPONDescrRegex  = regexp.MustCompile(`(?i)(?:hsgq[-_\s]*g\d|\bgpon\b)`)
	hsgqEPONDescrRegex  = regexp.MustCompile(`(?i)(?:hsgq[-_\s]*x?e\d|\bepon\b)`)
	hiosoDescrRegex     = regexp.MustCompile(`(?i)(?:hioso|ha730|hisfocus|joelink)`)
	cdataGPONModelRegex = regexp.MustCompile(`(?i)(?:fd16\d{2}|fd1216|c-?data.*\bgpon\b)`)
	cdataEPONModelRegex = regexp.MustCompile(`(?i)(?:fd11\d{2}|fd120\d|fd13\d{2}|fd15\d{2}|c-?data.*\bepon\b)`)
	zteC600DescrRegex   = regexp.MustCompile(`(?i)\bc6(?:00|20|50|80)\b`)
	zteEPONDescrRegex   = regexp.MustCompile(`(?i)(?:\betgo\b|\betgh\b|\bepon\b)`)
)

// DetectVendorFromSysObjectID maps an SNMP sysObjectID.0 value to a normalized
// vendor identifier, an optional MIB profile hint, and whether a driver is
// currently implemented and supported.
func DetectVendorFromSysObjectID(sysObjectID string) (vendor, mibProfile string, supported bool) {
	oid := strings.TrimSpace(sysObjectID)
	if oid == "" {
		return "unknown", "", false
	}
	if !strings.HasPrefix(oid, ".") {
		oid = "." + oid
	}

	switch {
	case hasEnterprisePrefix(oid, ".1.3.6.1.4.1.3902.1082.1001.600"),
		hasEnterprisePrefix(oid, ".1.3.6.1.4.1.3902.1082.1001.620"),
		hasEnterprisePrefix(oid, ".1.3.6.1.4.1.3902.1082.1001.650"),
		hasEnterprisePrefix(oid, ".1.3.6.1.4.1.3902.1082.1001.680"):
		return config.VendorZTEC600, "", true
	case hasEnterprisePrefix(oid, ".1.3.6.1.4.1.3902"):
		return config.VendorZTE, "", true
	case hasEnterprisePrefix(oid, ".1.3.6.1.4.1.50224"):
		return config.VendorHSGQEPON, config.MIBProfileHSGQ, true
	case hasEnterprisePrefix(oid, ".1.3.6.1.4.1.17409"):
		return config.VendorHSGQEPON, config.MIBProfileNSCRTV, true
	case hasEnterprisePrefix(oid, ".1.3.6.1.4.1.34592"):
		return config.VendorCDataGPON, "", true
	case hasEnterprisePrefix(oid, ".1.3.6.1.4.1.25355"):
		return config.VendorHiOSO, "", true
	case hasEnterprisePrefix(oid, ".1.3.6.1.4.1.2011"):
		return "huawei", "", false
	case hasEnterprisePrefix(oid, ".1.3.6.1.4.1.37950"):
		return "vsol", "", false
	default:
		return "unknown", "", false
	}
}

func hasEnterprisePrefix(oid, prefix string) bool {
	return oid == prefix || strings.HasPrefix(oid, prefix+".")
}

// DetectVendorFromSysInfo refines DetectVendorFromSysObjectID using sysDescr.0.
// Both HSGQ EPON (.50224.3.3) and HSGQ GPON (.50224.3.12) share enterprise
// .50224, so model strings such as "HSGQ-G02ID" / "HSGQ-G08L" resolve to
// hsgq_gpon while "HSGQ-XE08ID" / "HSGQ-XE04ID" / "HSGQ-E08R" resolve to
// hsgq_epon.
func DetectVendorFromSysInfo(sysObjectID, sysDescr string) (vendor, mibProfile string, supported bool) {
	vendor, mibProfile, supported = DetectVendorFromSysObjectID(sysObjectID)
	descr := strings.TrimSpace(sysDescr)
	if vendor == config.VendorZTE && descr != "" {
		if zteC600DescrRegex.MatchString(descr) {
			return config.VendorZTEC600, "", true
		}
		if zteEPONDescrRegex.MatchString(descr) {
			return config.VendorZTEEPON, "", true
		}
	}
	if vendor == config.VendorHSGQEPON && mibProfile == config.MIBProfileHSGQ {
		if descr != "" && hsgqGPONDescrRegex.MatchString(descr) && !hsgqEPONDescrRegex.MatchString(descr) {
			return config.VendorHSGQGPON, config.MIBProfileHSGQ, true
		}
	}
	if vendor == config.VendorHSGQEPON && mibProfile == config.MIBProfileNSCRTV && descr != "" {
		if cdataGPONModelRegex.MatchString(descr) {
			return config.VendorCDataGPON, "", true
		}
		if cdataEPONModelRegex.MatchString(descr) {
			return config.VendorCDataEPON, "", true
		}
	}
	if vendor == config.VendorCDataGPON && descr != "" && cdataEPONModelRegex.MatchString(descr) && !cdataGPONModelRegex.MatchString(descr) {
		return config.VendorCDataEPON, "", true
	}
	if !supported && descr != "" && hiosoDescrRegex.MatchString(descr) {
		return config.VendorHiOSO, "", true
	}
	return vendor, mibProfile, supported
}

// DetectVendorLive queries sysObjectID.0 and sysDescr.0 over SNMP and returns
// the detected vendor, MIB profile hint, and raw sysObjectID string.
func DetectVendorLive(ctx context.Context, snmpRepo repository.SnmpRepositoryInterface) (vendor, mibProfile, sysObjectID string, err error) {
	pkt, err := snmpRepo.Get(ctx, []string{oidSysObjectID, OIDSysDescr})
	if err != nil {
		return "", "", "", fmt.Errorf("snmp get sysObjectID: %w", err)
	}
	if pkt == nil || len(pkt.Variables) == 0 {
		return "", "", "", fmt.Errorf("snmp get sysObjectID: empty response")
	}
	sysObjectID = PDUString(pkt.Variables[0].Value)
	var sysDescr string
	if len(pkt.Variables) >= 2 &&
		pkt.Variables[1].Type != gosnmp.NoSuchObject &&
		pkt.Variables[1].Type != gosnmp.NoSuchInstance {
		sysDescr = PDUString(pkt.Variables[1].Value)
	}
	vendor, mibProfile, _, err = ResolveVendor(sysObjectID, sysDescr, func(oids []string) (*gosnmp.SnmpPacket, error) { return snmpRepo.Get(ctx, oids) })
	return vendor, mibProfile, sysObjectID, err
}

// ResolveVendor uses the same fallback probes for registration and connection tests.
func ResolveVendor(sysObjectID, sysDescr string, get func([]string) (*gosnmp.SnmpPacket, error)) (vendor, mibProfile string, supported bool, err error) {
	vendor, mibProfile, supported = DetectVendorFromSysInfo(sysObjectID, sysDescr)
	if vendor == config.VendorHSGQEPON && mibProfile == config.MIBProfileNSCRTV {
		// C-Data V3 GPON/EPON OLTs also report sysObjectID = .17409 (sometimes
		// with a generic sysDescr like "olt"). Probe the C-Data model OID to
		// disambiguate FD16xx (GPON) and FD11xx/12xx/13xx/15xx (EPON).
		mdlPkt, mdlErr := get([]string{OIDCDataModel})
		if mdlErr != nil {
			mdlPkt, mdlErr = get([]string{OIDCDataModel})
		}
		if mdlErr != nil {
			// Guessing here would classify a C-Data OLT as HSGQ for good.
			return "", "", false, fmt.Errorf("snmp get C-Data model: %w", mdlErr)
		}
		if mdlPkt != nil && len(mdlPkt.Variables) > 0 &&
			mdlPkt.Variables[0].Type != gosnmp.NoSuchObject &&
			mdlPkt.Variables[0].Type != gosnmp.NoSuchInstance {
			if mdl := PDUString(mdlPkt.Variables[0].Value); mdl != "" {
				if v2, p2, ok2 := DetectVendorFromSysInfo(sysObjectID, mdl); ok2 && v2 != vendor {
					return v2, p2, true, nil
				}
			}
		}
	}
	if !supported {
		// Fallback for HiOSO devices running Net-SNMP (.1.3.6.1.4.1.8072.*)
		// whose sysDescr was customized without "HIOSO"/"HA730".
		if sigPkt, sigErr := get([]string{OIDHiOSOFirmwareSig}); sigErr == nil &&
			sigPkt != nil && len(sigPkt.Variables) > 0 &&
			sigPkt.Variables[0].Type != gosnmp.NoSuchObject &&
			sigPkt.Variables[0].Type != gosnmp.NoSuchInstance &&
			PDUString(sigPkt.Variables[0].Value) != "" {
			return config.VendorHiOSO, "", true, nil
		}
	}
	return vendor, mibProfile, supported, nil
}
