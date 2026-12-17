package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/config"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver"
	apperrors "github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/errors"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/reqctx"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/utils"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/pkg/logger"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/pkg/snmp"
	"github.com/gosnmp/gosnmp"
	"go.uber.org/zap"
)

const snmpTestGenericFailureMsg = "SNMP connection test failed"

var (
	ipv4Broadcast   = netip.AddrFrom4([4]byte{255, 255, 255, 255})
	ipv4ThisNetwork = netip.MustParsePrefix("0.0.0.0/8")
	awsIPv6Metadata = netip.MustParseAddr("fd00:ec2::254")

	// deniedPrefixes are ranges that are never an OLT management address:
	// carrier-grade NAT, IETF protocol assignments, and IPv6 transition
	// prefixes that can embed an arbitrary IPv4 target.
	deniedPrefixes = []netip.Prefix{
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("64:ff9b::/96"),
		netip.MustParsePrefix("2002::/16"),
		netip.MustParsePrefix("2001::/32"),
	}
)

// hostResolver resolves hostnames to IP addresses. *net.Resolver implements it.
type hostResolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// snmpProbeFunc runs a read-only SNMP probe against an already-validated IP
// address and returns the formatted sysUpTime string.
type snmpProbeFunc func(ctx context.Context, ip string, port uint16, community string) (string, error)

type snmpProbeDetails struct {
	SysUpTime       string
	SysObjectID     string
	SysDescr        string
	DetectedVendor  string
	VendorSupported bool
}

type snmpProbeDetailsFunc func(ctx context.Context, ip string, port uint16, community string) (snmpProbeDetails, error)

// snmpTester handles POST /api/v1/test with SSRF validation and injectable
// resolution and probing dependencies.
type snmpTester struct {
	allowedCIDRs []netip.Prefix
	resolver     hostResolver
	probe        snmpProbeFunc
	probeDetails snmpProbeDetailsFunc
}

func newSNMPTester(allowedCIDRs []netip.Prefix) *snmpTester {
	var cidrs []netip.Prefix
	if len(allowedCIDRs) > 0 {
		cidrs = make([]netip.Prefix, len(allowedCIDRs))
		copy(cidrs, allowedCIDRs)
	}
	return &snmpTester{
		allowedCIDRs: cidrs,
		resolver:     net.DefaultResolver,
		probeDetails: defaultSNMPProbeDetails,
	}
}

func defaultSNMPProbe(ctx context.Context, ip string, port uint16, community string) (string, error) {
	d, err := defaultSNMPProbeDetails(ctx, ip, port, community)
	if err != nil {
		return "", err
	}
	return d.SysUpTime, nil
}

func defaultSNMPProbeDetails(ctx context.Context, ip string, port uint16, community string) (snmpProbeDetails, error) {
	client, err := snmp.SetupSnmpConnectionWith(ip, port, community)
	if err != nil {
		return snmpProbeDetails{}, fmt.Errorf("snmp connect: %w", err)
	}
	defer func() { _ = client.Conn.Close() }()
	client.Context = ctx

	res, err := client.Get([]string{
		"1.3.6.1.2.1.1.3.0", // sysUpTime.0
		"1.3.6.1.2.1.1.2.0", // sysObjectID.0
		"1.3.6.1.2.1.1.1.0", // sysDescr.0
	})
	if err != nil {
		return snmpProbeDetails{}, fmt.Errorf("snmp get sysUpTime: %w", err)
	}
	if res == nil || len(res.Variables) == 0 {
		return snmpProbeDetails{}, fmt.Errorf("snmp get sysUpTime: empty response")
	}

	details := snmpProbeDetails{
		SysUpTime: fmt.Sprintf("%v", res.Variables[0].Value),
	}
	if len(res.Variables) >= 3 {
		details.SysDescr = driver.PDUString(res.Variables[2].Value)
	}
	if len(res.Variables) >= 2 {
		details.SysObjectID = driver.PDUString(res.Variables[1].Value)
		vendor, mibProfile, supported := driver.DetectVendorFromSysInfo(details.SysObjectID, details.SysDescr)
		details.DetectedVendor = vendor
		details.VendorSupported = supported
		if vendor == config.VendorHSGQEPON && mibProfile == config.MIBProfileNSCRTV {
			if mdlRes, mdlErr := client.Get([]string{driver.OIDCDataModel}); mdlErr == nil &&
				mdlRes != nil && len(mdlRes.Variables) > 0 &&
				mdlRes.Variables[0].Type != gosnmp.NoSuchObject &&
				mdlRes.Variables[0].Type != gosnmp.NoSuchInstance {
				if mdl := driver.PDUString(mdlRes.Variables[0].Value); mdl != "" {
					if v2, _, ok2 := driver.DetectVendorFromSysInfo(details.SysObjectID, mdl); ok2 && v2 != vendor {
						details.DetectedVendor = v2
						details.VendorSupported = true
					}
				}
			}
		}
	}
	if !details.VendorSupported {
		if sigRes, sigErr := client.Get([]string{driver.OIDHiOSOFirmwareSig}); sigErr == nil &&
			sigRes != nil && len(sigRes.Variables) > 0 &&
			sigRes.Variables[0].Type != gosnmp.NoSuchObject &&
			sigRes.Variables[0].Type != gosnmp.NoSuchInstance &&
			driver.PDUString(sigRes.Variables[0].Value) != "" {
			details.DetectedVendor = config.VendorHiOSO
			details.VendorSupported = true
		}
	}
	return details, nil
}

// ServeHTTP performs a read-only SNMP probe (sysUpTime GET) against a target
// supplied in the request body so an operator UI can verify reachability before
// saving an OLT.
func (t *snmpTester) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if p, ok := reqctx.PrincipalFromContext(r.Context()); ok && !p.Admin {
		utils.ErrorForbidden(w, r, apperrors.NewForbiddenError("admin role required"))
		return
	}

	var b struct {
		Host      string `json:"host"`
		Port      *int   `json:"port"`
		Community string `json:"community"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{"message": "invalid JSON body"})
		return
	}

	host := strings.TrimSpace(b.Host)
	if host == "" || b.Community == "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{"message": "host and community are required"})
		return
	}

	port := uint16(161)
	if b.Port != nil {
		if *b.Port < 1 || *b.Port > 65535 {
			writeJSONStatus(w, http.StatusBadRequest, map[string]string{"message": "port must be between 1 and 65535"})
			return
		}
		port = uint16(*b.Port)
	}

	targetIP, status, msg, err := t.resolveTarget(r.Context(), host)
	if err != nil {
		log := logger.WithRequestID(r.Context())
		log.Warn("snmp_test_target_rejected",
			zap.String("host", host),
			zap.Uint16("port", port),
			zap.Int("status", status),
			zap.Error(err),
		)
		writeJSONStatus(w, status, map[string]string{"message": msg})
		return
	}

	var (
		details  snmpProbeDetails
		probeErr error
	)
	if t.probe != nil {
		details.SysUpTime, probeErr = t.probe(r.Context(), targetIP, port, b.Community)
	} else {
		details, probeErr = t.probeDetails(r.Context(), targetIP, port, b.Community)
	}
	if probeErr != nil {
		log := logger.WithRequestID(r.Context())
		log.Warn("snmp_test_failed",
			zap.String("target_ip", targetIP),
			zap.Uint16("port", port),
			zap.Error(probeErr),
		)
		writeJSONStatus(w, http.StatusBadGateway, map[string]string{"message": snmpTestGenericFailureMsg})
		return
	}

	data := map[string]any{
		"ok":        true,
		"sysUpTime": details.SysUpTime,
	}
	if details.SysObjectID != "" {
		data["sysObjectID"] = details.SysObjectID
	}
	if details.SysDescr != "" {
		data["sysDescr"] = details.SysDescr
	}
	if details.DetectedVendor != "" {
		data["detected_vendor"] = details.DetectedVendor
		data["vendor_supported"] = details.VendorSupported
	}

	writeJSONStatus(w, http.StatusOK, map[string]any{
		"code": 200, "status": "success",
		"data": data,
	})
}

// resolveTarget resolves host once and validates every returned address. It
// returns the validated IP literal to dial so DNS rebinding cannot redirect the
// probe after validation.
func (t *snmpTester) resolveTarget(ctx context.Context, host string) (string, int, string, error) {
	var addrs []netip.Addr
	if addr, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{addr}
	} else {
		resolved, lookupErr := t.resolver.LookupNetIP(ctx, "ip", host)
		if lookupErr != nil {
			return "", http.StatusBadGateway, snmpTestGenericFailureMsg, fmt.Errorf("resolve host: %w", lookupErr)
		}
		if len(resolved) == 0 {
			return "", http.StatusBadGateway, snmpTestGenericFailureMsg, fmt.Errorf("resolve host: no addresses returned")
		}
		addrs = resolved
	}

	for _, addr := range addrs {
		if err := validateSNMPTestAddr(addr, t.allowedCIDRs); err != nil {
			return "", http.StatusBadRequest, "target host is not allowed", err
		}
	}

	return addrs[0].Unmap().String(), 0, "", nil
}

// validateSNMPTestAddr rejects loopback, unspecified, link-local, multicast,
// broadcast, and cloud metadata addresses (including IPv4-mapped IPv6 forms),
// while permitting private RFC1918 and ULA unicast OLTs. When allowedCIDRs is
// non-empty, the address must also fall inside one of those prefixes.
func validateSNMPTestAddr(addr netip.Addr, allowedCIDRs []netip.Prefix) error {
	if !addr.IsValid() {
		return fmt.Errorf("invalid IP address")
	}
	if addr.Zone() != "" {
		return fmt.Errorf("scoped IP address %q is not allowed", addr)
	}

	a := addr.Unmap()
	switch {
	case a.IsLoopback():
		return fmt.Errorf("loopback address %s is not allowed", a)
	case a.IsUnspecified() || ipv4ThisNetwork.Contains(a):
		return fmt.Errorf("unspecified address %s is not allowed", a)
	case a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast():
		return fmt.Errorf("link-local address %s is not allowed", a)
	case a.IsInterfaceLocalMulticast() || a.IsMulticast():
		return fmt.Errorf("multicast address %s is not allowed", a)
	case a == ipv4Broadcast:
		return fmt.Errorf("broadcast address %s is not allowed", a)
	case a == awsIPv6Metadata:
		return fmt.Errorf("metadata address %s is not allowed", a)
	}
	for _, p := range deniedPrefixes {
		if p.Contains(a) {
			return fmt.Errorf("address %s in reserved range %s is not allowed", a, p)
		}
	}

	if len(allowedCIDRs) > 0 {
		for _, p := range allowedCIDRs {
			if p.Contains(a) {
				return nil
			}
		}
		return fmt.Errorf("address %s is outside SNMP_TEST_ALLOWED_CIDRS", a)
	}
	return nil
}
