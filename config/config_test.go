package config

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGetEnv(t *testing.T) {
	tests := []struct {
		name         string
		key          string
		envValue     string
		setEnv       bool
		defaultValue string
		expected     string
	}{
		{
			name:         "Environment variable exists",
			key:          "TEST_ENV",
			envValue:     "test_value",
			setEnv:       true,
			defaultValue: "default",
			expected:     "test_value",
		},
		{
			name:         "Environment variable empty - use default",
			key:          "TEST_ENV",
			envValue:     "",
			setEnv:       false,
			defaultValue: "default",
			expected:     "default",
		},
		{
			name:         "Environment variable not set - use default",
			key:          "TEST_ENV_NOT_SET",
			envValue:     "",
			setEnv:       false,
			defaultValue: "default",
			expected:     "default",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.setEnv {
				t.Setenv(tt.key, tt.envValue)
			} else {
				t.Setenv(tt.key, "")
			}

			result := getEnv(tt.key, tt.defaultValue)

			if result != tt.expected {
				t.Errorf("Expected '%s', got '%s'", tt.expected, result)
			}
		})
	}
}

func TestGetEnvAsInt(t *testing.T) {
	tests := []struct {
		name         string
		key          string
		envValue     string
		setEnv       bool
		defaultValue int
		expected     int
	}{
		{
			name:         "Valid integer",
			key:          "TEST_INT",
			envValue:     "42",
			setEnv:       true,
			defaultValue: 10,
			expected:     42,
		},
		{
			name:         "Empty value - use default",
			key:          "TEST_INT",
			envValue:     "",
			setEnv:       false,
			defaultValue: 10,
			expected:     10,
		},
		{
			name:         "Invalid integer - use default",
			key:          "TEST_INT",
			envValue:     "invalid",
			setEnv:       true,
			defaultValue: 5,
			expected:     5,
		},
		{
			name:         "Negative integer",
			key:          "TEST_INT",
			envValue:     "-10",
			setEnv:       true,
			defaultValue: 0,
			expected:     -10,
		},
		{
			name:         "Zero",
			key:          "TEST_INT",
			envValue:     "0",
			setEnv:       true,
			defaultValue: 10,
			expected:     0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.setEnv {
				t.Setenv(tt.key, tt.envValue)
			} else {
				t.Setenv(tt.key, "")
			}

			result := getEnvAsInt(tt.key, tt.defaultValue)

			if result != tt.expected {
				t.Errorf("Expected %d, got %d", tt.expected, result)
			}
		})
	}
}

func TestGetEnvAsUint16(t *testing.T) {
	tests := []struct {
		name         string
		key          string
		envValue     string
		setEnv       bool
		defaultValue uint16
		expected     uint16
	}{
		{
			name:         "Valid uint16",
			key:          "TEST_UINT16",
			envValue:     "161",
			setEnv:       true,
			defaultValue: 100,
			expected:     161,
		},
		{
			name:         "Empty value - use default",
			key:          "TEST_UINT16",
			envValue:     "",
			setEnv:       false,
			defaultValue: 100,
			expected:     100,
		},
		{
			name:         "Invalid uint16 - use default",
			key:          "TEST_UINT16",
			envValue:     "invalid",
			setEnv:       true,
			defaultValue: 50,
			expected:     50,
		},
		{
			name:         "Max uint16 value",
			key:          "TEST_UINT16",
			envValue:     "65535",
			setEnv:       true,
			defaultValue: 100,
			expected:     65535,
		},
		{
			name:         "Zero",
			key:          "TEST_UINT16",
			envValue:     "0",
			setEnv:       true,
			defaultValue: 100,
			expected:     0,
		},
		{
			name:         "Negative value - use default",
			key:          "TEST_UINT16",
			envValue:     "-1",
			setEnv:       true,
			defaultValue: 100,
			expected:     100,
		},
		{
			name:         "Value exceeds uint16 - use default",
			key:          "TEST_UINT16",
			envValue:     "70000",
			setEnv:       true,
			defaultValue: 100,
			expected:     100,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.setEnv {
				t.Setenv(tt.key, tt.envValue)
			} else {
				t.Setenv(tt.key, "")
			}

			result := getEnvAsUint16(tt.key, tt.defaultValue)

			if result != tt.expected {
				t.Errorf("Expected %d, got %d", tt.expected, result)
			}
		})
	}
}

func TestGetEnvAsFloat64(t *testing.T) {
	t.Setenv("TEST_FLOAT", "3.14")
	if v := getEnvAsFloat64("TEST_FLOAT", 0); v != 3.14 {
		t.Errorf("Expected 3.14, got %f", v)
	}
	if v := getEnvAsFloat64("NONEXIST_FLOAT", 1.5); v != 1.5 {
		t.Errorf("Expected default 1.5, got %f", v)
	}
	t.Setenv("TEST_FLOAT_INVALID", "abc")
	if v := getEnvAsFloat64("TEST_FLOAT_INVALID", 2.0); v != 2.0 {
		t.Errorf("Expected default 2.0 for invalid float, got %f", v)
	}
}

func TestLoadConfig(t *testing.T) {
	// Set required environment variables
	t.Setenv("SNMP_HOST", "192.168.1.1")
	t.Setenv("SNMP_PORT", "161")
	t.Setenv("SNMP_COMMUNITY", "public")
	t.Setenv("REDIS_HOST", "localhost")
	t.Setenv("REDIS_PORT", "6379")

	cfg, err := LoadConfig()

	if err != nil {
		t.Fatalf("Failed to load config: %v", err)
	}

	if cfg == nil {
		t.Fatal("Expected non-nil config")
	}

	// Check SNMP config
	if cfg.SnmpCfg.IP != "192.168.1.1" {
		t.Errorf("Expected SNMP IP '192.168.1.1', got '%s'", cfg.SnmpCfg.IP)
	}

	if cfg.SnmpCfg.Port != 161 {
		t.Errorf("Expected SNMP Port 161, got %d", cfg.SnmpCfg.Port)
	}

	if cfg.SnmpCfg.Community != "public" {
		t.Errorf("Expected SNMP Community 'public', got '%s'", cfg.SnmpCfg.Community)
	}

	// Check Redis config
	if cfg.RedisCfg.Host != "localhost" {
		t.Errorf("Expected Redis Host 'localhost', got '%s'", cfg.RedisCfg.Host)
	}

	if cfg.RedisCfg.Port != "6379" {
		t.Errorf("Expected Redis Port '6379', got '%s'", cfg.RedisCfg.Port)
	}

	// Check BoardPonMap is initialized
	if cfg.BoardPonMap == nil {
		t.Error("Expected BoardPonMap to be initialized")
	}

	// Check that all 32 configurations exist
	if len(cfg.BoardPonMap) != 32 {
		t.Errorf("Expected 32 board/pon configs, got %d", len(cfg.BoardPonMap))
	}
}

func TestLoadConfig_DefaultValues(t *testing.T) {
	// Set required SNMP env vars, clear everything else
	t.Setenv("SNMP_HOST", "10.0.0.1")
	t.Setenv("SNMP_COMMUNITY", "public")
	t.Setenv("SNMP_PORT", "")
	t.Setenv("REDIS_HOST", "")
	t.Setenv("REDIS_PORT", "")
	t.Setenv("REDIS_DB", "")
	t.Setenv("REDIS_MIN_IDLE_CONNECTIONS", "")
	t.Setenv("REDIS_POOL_SIZE", "")
	t.Setenv("REDIS_POOL_TIMEOUT", "")

	cfg, err := LoadConfig()

	if err != nil {
		t.Fatalf("Failed to load config: %v", err)
	}

	// Check default values
	if cfg.SnmpCfg.Port != 161 {
		t.Errorf("Expected default SNMP Port 161, got %d", cfg.SnmpCfg.Port)
	}

	if cfg.RedisCfg.Host != "localhost" {
		t.Errorf("Expected default Redis Host 'localhost', got '%s'", cfg.RedisCfg.Host)
	}

	if cfg.RedisCfg.Port != "6379" {
		t.Errorf("Expected default Redis Port '6379', got '%s'", cfg.RedisCfg.Port)
	}

	if cfg.RedisCfg.MinIdleConnections != 10 {
		t.Errorf("Expected default MinIdleConnections 10, got %d", cfg.RedisCfg.MinIdleConnections)
	}

	if cfg.RedisCfg.PoolSize != 100 {
		t.Errorf("Expected default PoolSize 100, got %d", cfg.RedisCfg.PoolSize)
	}
}

func TestLoadConfig_MissingSNMPHost(t *testing.T) {
	t.Setenv("SNMP_HOST", "")
	t.Setenv("SNMP_COMMUNITY", "public")

	_, err := LoadConfig()
	if err == nil {
		t.Fatal("Expected error when SNMP_HOST is missing")
	}
	expected := "SNMP_HOST environment variable is required"
	if err.Error() != expected {
		t.Errorf("Expected error '%s', got '%s'", expected, err.Error())
	}
}

func TestLoadConfig_TrustedProxies(t *testing.T) {
	t.Setenv("SNMP_HOST", "10.0.0.1")
	t.Setenv("SNMP_COMMUNITY", "public")
	t.Setenv("RATE_LIMIT_TRUSTED_PROXIES", "10.42.0.0/16")

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.TrustedProxies != "10.42.0.0/16" {
		t.Errorf("TrustedProxies = %q, want the raw env value", cfg.TrustedProxies)
	}
}

func TestLoadConfig_SNMPTestAllowedCIDRs(t *testing.T) {
	t.Run("unset", func(t *testing.T) {
		t.Setenv("SNMP_HOST", "192.0.2.1")
		t.Setenv("SNMP_COMMUNITY", "public")
		t.Setenv("SNMP_TEST_ALLOWED_CIDRS", "")

		cfg, err := LoadConfig()
		if err != nil {
			t.Fatalf("LoadConfig: %v", err)
		}
		if len(cfg.SNMPTestAllowedCIDRs) != 0 {
			t.Errorf("SNMPTestAllowedCIDRs = %v, want empty", cfg.SNMPTestAllowedCIDRs)
		}
	})

	t.Run("valid list with ipv4 ipv6 mapped and trailing comma", func(t *testing.T) {
		t.Setenv("SNMP_HOST", "192.0.2.1")
		t.Setenv("SNMP_COMMUNITY", "public")
		t.Setenv("SNMP_TEST_ALLOWED_CIDRS", "192.0.2.10/24, 2001:db8::1/32, ::ffff:198.51.100.0/120, ")

		cfg, err := LoadConfig()
		if err != nil {
			t.Fatalf("LoadConfig: %v", err)
		}
		want := []string{"192.0.2.0/24", "2001:db8::/32", "198.51.100.0/24"}
		if len(cfg.SNMPTestAllowedCIDRs) != len(want) {
			t.Fatalf("len = %d, want %d (%v)", len(cfg.SNMPTestAllowedCIDRs), len(want), cfg.SNMPTestAllowedCIDRs)
		}
		for i, w := range want {
			if got := cfg.SNMPTestAllowedCIDRs[i].String(); got != w {
				t.Errorf("cidr[%d] = %q, want %q", i, got, w)
			}
		}
	})

	invalidCases := []struct {
		name string
		raw  string
	}{
		{"malformed", "not-a-cidr"},
		{"bare IP without mask", "192.0.2.10"},
		{"out of range prefix", "192.0.2.0/33"},
		{"only commas", " , , "},
		{"second entry bad", "192.0.2.0/24,bad"},
	}
	for _, tc := range invalidCases {
		t.Run("invalid_"+tc.name, func(t *testing.T) {
			t.Setenv("SNMP_HOST", "192.0.2.1")
			t.Setenv("SNMP_COMMUNITY", "public")
			t.Setenv("SNMP_TEST_ALLOWED_CIDRS", tc.raw)

			if _, err := LoadConfig(); err == nil {
				t.Fatalf("LoadConfig(%q): expected error, got nil", tc.raw)
			}
		})
	}
}

func TestLoadConfig_MissingSNMPCommunity(t *testing.T) {
	t.Setenv("SNMP_HOST", "10.0.0.1")
	t.Setenv("SNMP_COMMUNITY", "")

	_, err := LoadConfig()
	if err == nil {
		t.Fatal("Expected error when SNMP_COMMUNITY is missing")
	}
	expected := "SNMP_COMMUNITY environment variable is required"
	if err.Error() != expected {
		t.Errorf("Expected error '%s', got '%s'", expected, err.Error())
	}
}

func TestGetBoardPonConfig(t *testing.T) {
	cfg := &Config{
		BoardPonMap: make(map[BoardPonKey]*BoardPonConfig),
	}

	// Add a test configuration
	testConfig := &BoardPonConfig{
		OnuIDNameOID:       "1.3.6.1.4.1.1",
		OnuTypeOID:         "1.3.6.1.4.1.2",
		OnuSerialNumberOID: "1.3.6.1.4.1.3",
	}

	cfg.BoardPonMap[BoardPonKey{BoardID: 1, PonID: 1}] = testConfig

	tests := []struct {
		name      string
		boardID   int
		ponID     int
		shouldErr bool
	}{
		{
			name:      "Valid board/pon combination",
			boardID:   1,
			ponID:     1,
			shouldErr: false,
		},
		{
			name:      "Invalid board/pon combination",
			boardID:   99,
			ponID:     99,
			shouldErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := cfg.GetBoardPonConfig(tt.boardID, tt.ponID)

			if tt.shouldErr {
				if err == nil {
					t.Error("Expected error, got nil")
				}
				if result != nil {
					t.Error("Expected nil result on error")
				}
			} else {
				if err != nil {
					t.Errorf("Expected no error, got %v", err)
				}
				if result == nil {
					t.Error("Expected non-nil result")
				}
				if result != testConfig {
					t.Error("Expected to get the correct config")
				}
			}
		})
	}
}

func TestValidateConfig_Success(t *testing.T) {
	cfg := &Config{
		BoardPonMap: make(map[BoardPonKey]*BoardPonConfig),
	}

	// Add all 32 required configurations
	for boardID := 1; boardID <= 2; boardID++ {
		for ponID := 1; ponID <= 16; ponID++ {
			cfg.BoardPonMap[BoardPonKey{BoardID: boardID, PonID: ponID}] = &BoardPonConfig{
				OnuIDNameOID: "test",
			}
		}
	}

	err := cfg.ValidateConfig()

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
}

func TestValidateConfig_MissingConfig(t *testing.T) {
	cfg := &Config{
		BoardPonMap: make(map[BoardPonKey]*BoardPonConfig),
	}

	// Add only some configurations (missing Board1Pon1)
	for boardID := 1; boardID <= 2; boardID++ {
		for ponID := 1; ponID <= 16; ponID++ {
			if boardID == 1 && ponID == 1 {
				continue // Skip Board1Pon1
			}
			cfg.BoardPonMap[BoardPonKey{BoardID: boardID, PonID: ponID}] = &BoardPonConfig{
				OnuIDNameOID: "test",
			}
		}
	}

	err := cfg.ValidateConfig()

	if err == nil {
		t.Error("Expected error for missing configuration, got nil")
	}

	expectedError := "missing configuration for Board1Pon1"
	if err != nil && err.Error() != expectedError {
		t.Errorf("Expected error message '%s', got '%s'", expectedError, err.Error())
	}
}

func TestBoardPonKey(t *testing.T) {
	key1 := BoardPonKey{BoardID: 1, PonID: 8}
	key2 := BoardPonKey{BoardID: 1, PonID: 8}
	key3 := BoardPonKey{BoardID: 2, PonID: 8}

	// Test that identical keys are equal (for map lookup)
	testMap := make(map[BoardPonKey]string)
	testMap[key1] = "test"

	if testMap[key2] != "test" {
		t.Error("Expected identical keys to access same map value")
	}

	if testMap[key3] == "test" {
		t.Error("Expected different keys to not access same map value")
	}
}

func TestConfig_StructFields(t *testing.T) {
	cfg := Config{
		SnmpCfg: SnmpConfig{
			IP:        "192.168.1.1",
			Port:      161,
			Community: "public",
		},
		RedisCfg: RedisConfig{
			Host: "localhost",
			Port: "6379",
		},
		OltCfg: OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[BoardPonKey]*BoardPonConfig),
	}

	// Verify all struct fields are accessible
	if cfg.SnmpCfg.IP != "192.168.1.1" {
		t.Error("Failed to access SnmpCfg.IP")
	}

	if cfg.RedisCfg.Host != "localhost" {
		t.Error("Failed to access RedisCfg.Host")
	}

	if cfg.OltCfg.BaseOID1 != "1.3.6.1.4.1" {
		t.Error("Failed to access OltCfg.BaseOID1")
	}

	if cfg.BoardPonMap == nil {
		t.Error("BoardPonMap should not be nil")
	}
}

// parseBoardSpecs clamps an out-of-range defaultPons back to MaxPonID. Driving a
// defaultPons of 0 (and 99) covers the clamp branch.
func TestParseBoardSpecs_DefaultPonsOutOfRange(t *testing.T) {
	for _, dp := range []int{0, 99} {
		_, specs := parseBoardSpecs("3", dp)
		if specs[3] != MaxPonID {
			t.Fatalf("defaultPons=%d: expected slot 3 PON count clamped to %d, got %d", dp, MaxPonID, specs[3])
		}
	}
}

// ValidateConfig clamps an out-of-range per-slot PON count to MaxPonID before
// checking the map.
func TestValidateConfig_PonCountClamped(t *testing.T) {
	m, err := InitializeBoardPonMapFromSpecs(map[int]int{1: MaxPonID})
	if err != nil {
		t.Fatalf("init map: %v", err)
	}
	// BoardPons declares an out-of-range count (99) which ValidateConfig clamps to
	// MaxPonID; the map above has all MaxPonID PONs so validation must pass.
	c := &Config{BoardPons: map[int]int{1: 99}, BoardPonMap: m}
	if err := c.ValidateConfig(); err != nil {
		t.Fatalf("expected validation to pass after clamp, got: %v", err)
	}
}

// LoadConfig falls through to REGISTRY_URL when OLTS/OLTS_FILE are empty, and the
// registry view becomes the OLT registry.
func TestLoadConfig_FromRegistryURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"reg-1","host":"10.9.9.9","port":161,"community":"pub","boards":"1,2"}]}`))
	}))
	defer srv.Close()

	t.Setenv("OLTS", "")
	t.Setenv("OLTS_FILE", "")
	t.Setenv("SNMP_HOST", "")
	t.Setenv("SNMP_COMMUNITY", "")
	t.Setenv("REGISTRY_URL", srv.URL)
	t.Setenv("REGISTRY_API_KEY", "")

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if len(cfg.OLTs) != 1 || cfg.OLTs[0].ID != "reg-1" || cfg.DefaultOLT != "reg-1" {
		t.Fatalf("expected registry-derived OLT, got %+v default=%s", cfg.OLTs, cfg.DefaultOLT)
	}
}

// LoadConfig is fail-fast when REGISTRY_URL is set but unreachable.
func TestLoadConfig_RegistryURLError(t *testing.T) {
	t.Setenv("OLTS", "")
	t.Setenv("OLTS_FILE", "")
	t.Setenv("SNMP_HOST", "")
	t.Setenv("SNMP_COMMUNITY", "")
	t.Setenv("REGISTRY_URL", "http://127.0.0.1:1")

	if _, err := LoadConfig(); err == nil {
		t.Fatal("expected fail-fast error for unreachable REGISTRY_URL")
	}
}

func TestLoadConfig_ProductionRequiresAPIKey(t *testing.T) {
	t.Setenv("SNMP_HOST", "10.0.0.1")
	t.Setenv("SNMP_COMMUNITY", "public")

	// Production with no API_KEY and no API_USERS must fail.
	t.Setenv("APP_ENV", "production")
	t.Setenv("API_KEY", "")
	t.Setenv("API_USERS", "")
	_, err := LoadConfig()
	if err == nil {
		t.Fatal("LoadConfig must fail in production without API_KEY or API_USERS")
	}
	if !strings.Contains(err.Error(), "API_KEY or API_USERS is required") {
		t.Errorf("unexpected error: %v", err)
	}

	// Production with API_KEY set must pass the guard.
	t.Setenv("API_KEY", "test-key")
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig with API_KEY: %v", err)
	}
	if cfg.APIKey != "test-key" {
		t.Errorf("APIKey = %q, want %q", cfg.APIKey, "test-key")
	}

	// Production with API_USERS (no single key) must pass the guard.
	t.Setenv("API_KEY", "")
	t.Setenv("API_USERS", `[{"user_id":1,"api_key":"k1"},{"user_id":0,"api_key":"admin","role":"admin"}]`)
	if _, err := LoadConfig(); err != nil {
		t.Fatalf("LoadConfig with API_USERS: %v", err)
	}

	// Development with no key must pass the guard.
	t.Setenv("APP_ENV", "development")
	t.Setenv("API_KEY", "")
	t.Setenv("API_USERS", "")
	if _, err := LoadConfig(); err != nil {
		t.Fatalf("LoadConfig in development without key: %v", err)
	}
}

func TestParseAllowedSources(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    []string
		wantErr bool
	}{
		{name: "empty", raw: "", want: nil},
		{name: "only separators", raw: " , , ", want: nil},
		{name: "single ipv4", raw: "192.0.2.10", want: []string{"192.0.2.10/32"}},
		{name: "cidr and ipv4 with spaces", raw: " 192.0.2.0/24 , 198.51.100.5 ", want: []string{"192.0.2.0/24", "198.51.100.5/32"}},
		{name: "ipv6 ip and cidr", raw: "2001:db8::/32,2001:db8::1", want: []string{"2001:db8::/32", "2001:db8::1/128"}},
		{name: "ipv4-mapped ipv6 normalized", raw: "::ffff:192.0.2.10,::ffff:192.0.2.0/120", want: []string{"192.0.2.10/32", "192.0.2.0/24"}},
		{name: "bad ip", raw: "192.0.2.999", wantErr: true},
		{name: "bad cidr", raw: "192.0.2.0/33", wantErr: true},
		{name: "hostname rejected", raw: "olt.example.com", wantErr: true},
		{name: "one bad entry fails all", raw: "192.0.2.10,not-an-ip", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseAllowedSources(tt.raw)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q, got nil", tt.raw)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for %q: %v", tt.raw, err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("len(got) = %d, want %d (%v)", len(got), len(tt.want), got)
			}
			for i, p := range got {
				if p.String() != tt.want[i] {
					t.Errorf("prefix[%d] = %q, want %q", i, p.String(), tt.want[i])
				}
			}
		})
	}
}

func TestLoadConfig_TrapAllowedSources(t *testing.T) {
	t.Setenv("SNMP_HOST", "192.0.2.1")
	t.Setenv("SNMP_COMMUNITY", "public")
	t.Setenv("TRAP_ALLOWED_SOURCES", "192.0.2.0/24,198.51.100.7")

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.TrapCfg.AllowedSources != "192.0.2.0/24,198.51.100.7" {
		t.Errorf("AllowedSources = %q, want raw env value", cfg.TrapCfg.AllowedSources)
	}
	if len(cfg.TrapCfg.AllowedSourcePrefixes) != 2 {
		t.Fatalf("len(AllowedSourcePrefixes) = %d, want 2", len(cfg.TrapCfg.AllowedSourcePrefixes))
	}

	t.Setenv("TRAP_ALLOWED_SOURCES", "192.0.2.0/33")
	_, err = LoadConfig()
	if err == nil || !strings.Contains(err.Error(), "TRAP_ALLOWED_SOURCES") {
		t.Fatalf("LoadConfig error = %v, want TRAP_ALLOWED_SOURCES error", err)
	}
}
