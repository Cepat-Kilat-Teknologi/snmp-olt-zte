package config

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
)

// resolveOLTSJSON decides the source of the OLTS registry JSON. An inline OLTS
// value wins; otherwise, when oltsFile points at a path, that file is read.
// Resolution is fail-fast: a configured-but-unreadable file (or an empty one)
// is an error rather than a silent fallback to legacy SNMP_* — a misconfigured
// network device should fail loudly at startup, not run against the wrong OLT.
// When neither source is set it returns "" so the caller uses legacy mode.
func resolveOLTSJSON(oltsInline, oltsFile string) (string, error) {
	if strings.TrimSpace(oltsInline) != "" {
		return oltsInline, nil
	}
	if strings.TrimSpace(oltsFile) == "" {
		return "", nil
	}
	data, err := os.ReadFile(oltsFile)
	if err != nil {
		return "", fmt.Errorf("OLTS_FILE %q: %w", oltsFile, err)
	}
	if strings.TrimSpace(string(data)) == "" {
		return "", fmt.Errorf("OLTS_FILE %q is empty", oltsFile)
	}
	return string(data), nil
}

// Supported OLT vendor identifiers, MIB profiles, and per-vendor defaults.
const (
	VendorZTE       = "zte"
	VendorHSGQEPON  = "hsgq_epon"
	VendorHSGQGPON  = "hsgq_gpon"
	VendorHiOSO     = "hioso"
	VendorCDataEPON = "cdata_epon"
	VendorCDataGPON = "cdata_gpon"
	VendorZTEC600   = "zte_c600"
	VendorZTEEPON   = "zte_epon"
	VendorAuto      = "auto"

	MIBProfileAuto   = "auto"
	MIBProfileHSGQ   = "50224"
	MIBProfileNSCRTV = "17409"

	// MaxOnuPerPonLimit is the largest ONU ID the 8-bit SNMP index encodings can carry.
	MaxOnuPerPonLimit = 255
	MaxETGOPorts      = 8

	DefaultZTEMaxOnuPerPon       = 128
	DefaultZTEC600MaxOnuPerPon   = 128
	DefaultZTEEPONMaxOnuPerPon   = 64
	DefaultHSGQMaxOnuPerPon      = 64
	DefaultHSGQGPONMaxOnuPerPon  = 128
	DefaultHiOSOMaxOnuPerPon     = 64
	DefaultCDataEPONMaxOnuPerPon = 64
	DefaultCDataGPONMaxOnuPerPon = 128
	DefaultHSGQRxScale           = 100.0
	DefaultCDataRxScale          = 100.0
)

// NormalizeVendor normalizes a configured vendor string. Empty input defaults
// to VendorZTE for 100% backward compatibility with existing ZTE deployments.
func NormalizeVendor(raw string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case "", VendorZTE:
		return VendorZTE, nil
	case "hsgq", VendorHSGQEPON, "hsgq-epon":
		return VendorHSGQEPON, nil
	case VendorHSGQGPON, "hsgq-gpon":
		return VendorHSGQGPON, nil
	case VendorHiOSO, "hioso_epon", "hioso-epon",
		"hisfocus", "hisfocus_epon", "hisfocus-epon",
		"joelink", "joelink_epon", "joelink-epon":
		return VendorHiOSO, nil
	case "cdata", VendorCDataEPON, "cdata-epon":
		return VendorCDataEPON, nil
	case VendorCDataGPON, "cdata-gpon":
		return VendorCDataGPON, nil
	case VendorZTEC600, "c600", "c620", "zte-c600", "zte_c620", "zte-c620", "zte_titan":
		return VendorZTEC600, nil
	case VendorZTEEPON, "zte-epon":
		return VendorZTEEPON, nil
	case VendorAuto:
		return VendorAuto, nil
	default:
		return "", fmt.Errorf("unsupported vendor %q (allowed: zte, zte_c600, zte_epon, hsgq_epon, hsgq_gpon, hioso, cdata_epon, cdata_gpon, auto)", raw)
	}
}

// ParseEnabledVendors parses a comma-separated ENABLED_VENDORS list into a
// lookup set. Empty input returns nil, meaning all registered vendors are allowed.
func ParseEnabledVendors(raw string) map[string]bool {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	set := make(map[string]bool)
	for _, part := range strings.Split(raw, ",") {
		v := strings.ToLower(strings.TrimSpace(part))
		if v == "" {
			continue
		}
		switch v {
		case "hsgq", "hsgq-epon":
			v = VendorHSGQEPON
		case "hsgq-gpon":
			v = VendorHSGQGPON
		case "hioso_epon", "hioso-epon",
			"hisfocus", "hisfocus_epon", "hisfocus-epon",
			"joelink", "joelink_epon", "joelink-epon":
			v = VendorHiOSO
		case "cdata", "cdata-epon":
			v = VendorCDataEPON
		case "cdata-gpon":
			v = VendorCDataGPON
		case "c600", "c620", "zte-c600", "zte_c620", "zte-c620", "zte_titan":
			v = VendorZTEC600
		case "zte-epon":
			v = VendorZTEEPON
		}
		set[v] = true
	}
	if len(set) == 0 {
		return nil
	}
	return set
}

// OLTRuntimeConfig is one OLT in the multi-OLT registry: its identity, SNMP
// connection parameters, and the GPON/EPON slot/PON topology (plus the resulting
// per-OLT OID map). One instance can serve many of these — ZTE C320/C300 and
// HSGQ EPON side by side.
type OLTRuntimeConfig struct {
	CacheGeneration string
	BoardsImplicit  bool
	ID              string
	UserID          int    // owner (tenant) id; 0 = unowned (admin-only when API_USERS is set)
	Vendor          string // "zte" (default), "hsgq_epon", or "auto"
	MIBProfile      string // "auto" (default for HSGQ), "50224", or "17409"
	MaxOnuPerPon    int    // max ONU IDs per PON (128 for ZTE GPON, 64 for HSGQ EPON)
	RxScale         float64
	Host            string
	Port            uint16
	Community       string
	MaxConcurrent   int
	Boards          []int       // sorted GPON/EPON slot list
	BoardPons       map[int]int // per-slot PON count (GTGO=8, GTGH=16)
	PonsPerBoard    int         // default PON count for bare slots
	BoardPonMap     map[BoardPonKey]*BoardPonConfig
	// UseWalk forces GetNext (Walk) instead of GetBulk for this OLT. Set it for
	// OLTs reached over a lossy/high-latency link (e.g. the public internet)
	// where large GetBulk responses get dropped. LAN OLTs leave it false (fast).
	UseWalk bool

	// Optional HTTP enrichment settings (e.g. HSGQ Web API /onu_allow_list) for
	// fields not exposed by the OLT's SNMP MIB (last_online, last_offline,
	// uptime, last_down_time_duration, offline_reason, description).
	HTTPURL        string
	HTTPUser       string
	HTTPPass       string
	HTTPKey        string
	HTTPInsecure   bool
	HTTPTimeoutSec int
}

// oltJSON is the wire shape of one entry in the OLTS env var (a JSON array).
type oltJSON struct {
	CacheGeneration string  `json:"cache_generation"`
	ID              string  `json:"id"`
	UserID          int     `json:"user_id"` // owner (tenant) id; 0/omitted = unowned
	Vendor          string  `json:"vendor"`
	MIBProfile      string  `json:"mib_profile"`
	MaxOnuPerPon    int     `json:"max_onu_per_pon"`
	RxScale         float64 `json:"rx_scale"`
	Host            string  `json:"host"`
	Port            int     `json:"port"`
	Community       string  `json:"community"`
	MaxConcurrent   int     `json:"maxConcurrent"`
	Boards          string  `json:"boards"` // CSV slots, optionally slot:pons, e.g. "3:16,5:8"
	PonsPerBoard    int     `json:"ponsPerBoard"`
	Walk            bool    `json:"walk"` // use GetNext walk (robust over slow/public links)
	HTTPURL         string  `json:"http_url"`
	HTTPUser        string  `json:"http_user"`
	HTTPPass        string  `json:"http_pass"`
	HTTPKey         string  `json:"http_key"`
	HTTPInsecure    bool    `json:"http_insecure"`
	HTTPTimeoutSec  int     `json:"http_timeout_seconds"`
}

// oltIDPattern restricts OLT ids to URL-path-safe characters (they appear in
// /api/v1/olt/{id}/... and in Redis cache key prefixes).
var oltIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// BuildOLTRegistry constructs the OLT registry. When oltsJSON is non-empty it is
// parsed as a JSON array (multi-OLT mode); otherwise a single OLT is synthesized
// from the supplied legacy descriptor (back-compat with SNMP_* / OLT_BOARDS).
// It returns the registry, the default OLT id (served by the bare /board routes),
// and any validation error.
func BuildOLTRegistry(oltsJSON, defaultOLTEnv string, legacy OLTRuntimeConfig) ([]OLTRuntimeConfig, string, error) {
	var olts []OLTRuntimeConfig

	if oltsJSON == "" {
		// Legacy single-OLT mode: SNMP_HOST / SNMP_COMMUNITY are required here
		// (set OLTS instead to run multiple OLTs in one instance).
		if legacy.Host == "" {
			return nil, "", fmt.Errorf("SNMP_HOST environment variable is required")
		}
		if legacy.Community == "" {
			return nil, "", fmt.Errorf("SNMP_COMMUNITY environment variable is required")
		}
		if legacy.ID == "" {
			legacy.ID = "default"
		}
		v, err := NormalizeVendor(legacy.Vendor)
		if err != nil {
			return nil, "", err
		}
		legacy.Vendor = v
		applyVendorDefaults(&legacy)
		olts = []OLTRuntimeConfig{legacy}
	} else {
		var entries []oltJSON
		if err := json.Unmarshal([]byte(oltsJSON), &entries); err != nil {
			return nil, "", fmt.Errorf("invalid OLTS JSON: %w", err)
		}
		if len(entries) == 0 {
			return nil, "", fmt.Errorf("OLTS must contain at least one OLT")
		}
		for i, e := range entries {
			o, err := oltFromJSON(e, legacy.MaxConcurrent)
			if err != nil {
				return nil, "", fmt.Errorf("OLTS[%d]: %w", i, err)
			}
			olts = append(olts, o)
		}
	}

	// Validate unique, URL-safe ids.
	seen := make(map[string]bool, len(olts))
	for _, o := range olts {
		if !oltIDPattern.MatchString(o.ID) {
			return nil, "", fmt.Errorf("OLT id %q is invalid (allowed: letters, digits, '-', '_')", o.ID)
		}
		if seen[o.ID] {
			return nil, "", fmt.Errorf("duplicate OLT id %q", o.ID)
		}
		seen[o.ID] = true
		if o.MaxOnuPerPon > MaxOnuPerPonLimit {
			return nil, "", fmt.Errorf("OLT %q: max_onu_per_pon %d exceeds %d", o.ID, o.MaxOnuPerPon, MaxOnuPerPonLimit)
		}
	}

	defaultOLT := defaultOLTEnv
	if defaultOLT == "" {
		defaultOLT = olts[0].ID
	}
	if !seen[defaultOLT] {
		return nil, "", fmt.Errorf("DEFAULT_OLT %q is not one of the configured OLTs", defaultOLT)
	}

	return olts, defaultOLT, nil
}

// applyVendorDefaults fills sensible defaults for MaxOnuPerPon, RxScale, and
// MIBProfile based on the normalized Vendor when omitted.
func applyVendorDefaults(o *OLTRuntimeConfig) {
	if o.Vendor == "" {
		o.Vendor = VendorZTE
	}
	if o.MaxOnuPerPon <= 0 {
		switch o.Vendor {
		case VendorHSGQEPON:
			o.MaxOnuPerPon = DefaultHSGQMaxOnuPerPon
		case VendorHSGQGPON:
			o.MaxOnuPerPon = DefaultHSGQGPONMaxOnuPerPon
		case VendorHiOSO:
			o.MaxOnuPerPon = DefaultHiOSOMaxOnuPerPon
		case VendorCDataEPON:
			o.MaxOnuPerPon = DefaultCDataEPONMaxOnuPerPon
		case VendorCDataGPON:
			o.MaxOnuPerPon = DefaultCDataGPONMaxOnuPerPon
		case VendorZTEC600:
			o.MaxOnuPerPon = DefaultZTEC600MaxOnuPerPon
		case VendorZTEEPON:
			o.MaxOnuPerPon = DefaultZTEEPONMaxOnuPerPon
		case VendorAuto:
			// Leave 0 so app/registry.go applies the detected vendor's default
			// (64 for EPON, 128 for GPON) after live SNMP detection.
		default:
			o.MaxOnuPerPon = DefaultZTEMaxOnuPerPon
		}
	}
	switch o.Vendor {
	case VendorHSGQEPON:
		if strings.TrimSpace(o.MIBProfile) == "" {
			o.MIBProfile = MIBProfileAuto
		}
		if o.RxScale <= 0 {
			o.RxScale = DefaultHSGQRxScale
		}
	case VendorHSGQGPON:
		if strings.TrimSpace(o.MIBProfile) == "" {
			o.MIBProfile = MIBProfileHSGQ
		}
		if o.RxScale <= 0 {
			o.RxScale = DefaultHSGQRxScale
		}
	case VendorCDataEPON, VendorCDataGPON:
		if o.RxScale <= 0 {
			o.RxScale = DefaultCDataRxScale
		}
	}
}

// oltFromJSON validates and normalizes one OLTS entry, applying defaults and
// generating its BoardPonMap.
func oltFromJSON(e oltJSON, defaultMaxConcurrent int) (OLTRuntimeConfig, error) {
	if e.ID == "" {
		return OLTRuntimeConfig{}, fmt.Errorf("id is required")
	}
	if e.Host == "" {
		return OLTRuntimeConfig{}, fmt.Errorf("host is required (id=%s)", e.ID)
	}
	if e.Community == "" {
		return OLTRuntimeConfig{}, fmt.Errorf("community is required (id=%s)", e.ID)
	}
	vendor, err := NormalizeVendor(e.Vendor)
	if err != nil {
		return OLTRuntimeConfig{}, fmt.Errorf("id=%s: %w", e.ID, err)
	}

	if e.Port < 0 || e.Port > 65535 {
		return OLTRuntimeConfig{}, fmt.Errorf("id=%s: invalid SNMP port %d", e.ID, e.Port)
	}
	port := uint16(e.Port)
	if port == 0 {
		port = 161
	}
	maxConc := e.MaxConcurrent
	if maxConc < 1 {
		maxConc = defaultMaxConcurrent
	}
	if maxConc < 1 {
		maxConc = 5
	}
	defaultPons := e.PonsPerBoard
	if defaultPons < 1 || defaultPons > MaxPonID {
		defaultPons = MaxPonID
	}
	// "boards" supports per-slot PON counts, e.g. "3:16,5:8" (GTGH + GTGO).
	boards, boardPons := parseBoardSpecs(e.Boards, defaultPons)
	bpMap, err := InitializeBoardPonMapFromSpecs(boardPons)
	if err != nil {
		return OLTRuntimeConfig{}, fmt.Errorf("id=%s: %w", e.ID, err)
	}

	out := OLTRuntimeConfig{
		CacheGeneration: e.CacheGeneration,
		BoardsImplicit:  strings.TrimSpace(e.Boards) == "",
		ID:              e.ID,
		UserID:          e.UserID,
		Vendor:          vendor,
		MIBProfile:      strings.TrimSpace(e.MIBProfile),
		MaxOnuPerPon:    e.MaxOnuPerPon,
		RxScale:         e.RxScale,
		Host:            e.Host,
		Port:            port,
		Community:       e.Community,
		MaxConcurrent:   maxConc,
		Boards:          boards,
		BoardPons:       boardPons,
		PonsPerBoard:    defaultPons,
		BoardPonMap:     bpMap,
		UseWalk:         e.Walk,
		HTTPURL:         strings.TrimSpace(e.HTTPURL),
		HTTPUser:        strings.TrimSpace(e.HTTPUser),
		HTTPPass:        e.HTTPPass,
		HTTPKey:         strings.TrimSpace(e.HTTPKey),
		HTTPInsecure:    e.HTTPInsecure,
		HTTPTimeoutSec:  e.HTTPTimeoutSec,
	}
	applyVendorDefaults(&out)
	return out, nil
}

// ForOLT returns a *Config view scoped to a single OLT: the shared sub-configs
// (OltCfg base OIDs, CacheCfg, RedisCfg) are preserved, while SnmpCfg, Boards,
// PonsPerBoard and BoardPonMap reflect that OLT. The per-OLT usecase is built
// from this so its OID generation and board lookups target the right device.
func (c *Config) ForOLT(o OLTRuntimeConfig) *Config {
	clone := *c
	clone.SnmpCfg = SnmpConfig{IP: o.Host, Port: o.Port, Community: o.Community, MaxConcurrent: o.MaxConcurrent}
	clone.MaxOnuPerPon = o.MaxOnuPerPon
	clone.Boards = o.Boards
	clone.BoardPons = o.BoardPons
	clone.PonsPerBoard = o.PonsPerBoard
	clone.BoardPonMap = o.BoardPonMap
	clone.OLTs = nil
	return &clone
}
