package trap

import (
	"bytes"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/model"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/pkg/logger"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/pkg/metrics"
	"github.com/gosnmp/gosnmp"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func allowAllTestSources(t *testing.T, raw string) *SourceAllowlist {
	t.Helper()
	return NewSourceAllowlist(mustParseSources(t, raw), nil)
}

func waitEvent(t *testing.T, ch <-chan model.TrapEvent) model.TrapEvent {
	t.Helper()
	select {
	case ev := <-ch:
		return ev
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for trap event")
		return model.TrapEvent{}
	}
}

func captureZapLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	enc := zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig())
	core := zapcore.NewCore(enc, zapcore.AddSync(&buf), zapcore.DebugLevel)
	restore := logger.SetForTest(zap.New(core))
	t.Cleanup(restore)
	return &buf
}

func TestNewListener(t *testing.T) {
	cfg := ListenerConfig{
		Port:      1620,
		Community: "public",
	}

	l := NewListener(cfg)

	if l == nil {
		t.Fatal("expected non-nil Listener")
	}
	if l.addr != "0.0.0.0:1620" {
		t.Errorf("expected addr 0.0.0.0:1620, got %s", l.addr)
	}
	if l.config.Port != 1620 {
		t.Errorf("expected port 1620, got %d", l.config.Port)
	}
	if l.config.Community != "public" {
		t.Errorf("expected community public, got %s", l.config.Community)
	}
	if l.tl == nil {
		t.Fatal("expected trap listener to be initialized")
	}
	if l.tl.Params == nil {
		t.Fatal("expected Params to be set")
	}
	if l.tl.Params.Community != "public" {
		t.Errorf("expected Params.Community public, got %s", l.tl.Params.Community)
	}
}

func TestNewListener_CustomPort(t *testing.T) {
	cfg := ListenerConfig{
		Port:      9999,
		Community: "private",
	}

	l := NewListener(cfg)
	if l.addr != "0.0.0.0:9999" {
		t.Errorf("expected addr 0.0.0.0:9999, got %s", l.addr)
	}
}

func TestParseOnuIndex(t *testing.T) {
	tests := []struct {
		name      string
		fullOID   string
		prefix    string
		wantBoard int
		wantPON   int
		wantOnuID int
	}{
		{
			name:      "board1_pon1",
			fullOID:   OIDOnuStatus + ".285278465.23",
			prefix:    OIDOnuStatus,
			wantBoard: 1,
			wantPON:   1,
			wantOnuID: 23,
		},
		{
			name:      "board1_pon6",
			fullOID:   OIDOnuStatus + ".285278470.5",
			prefix:    OIDOnuStatus,
			wantBoard: 1,
			wantPON:   6,
			wantOnuID: 5,
		},
		{
			name:      "board2_pon1",
			fullOID:   OIDOnuStatus + ".285278721.10",
			prefix:    OIDOnuStatus,
			wantBoard: 2,
			wantPON:   1,
			wantOnuID: 10,
		},
		{
			name:      "board2_pon8",
			fullOID:   OIDOnuStatus + ".285278728.1",
			prefix:    OIDOnuStatus,
			wantBoard: 2,
			wantPON:   8,
			wantOnuID: 1,
		},
		{
			name:      "board1_no_onu_id",
			fullOID:   OIDOnuStatus + ".285278465",
			prefix:    OIDOnuStatus,
			wantBoard: 1,
			wantPON:   1,
			wantOnuID: 0,
		},
		{
			name:      "invalid_encoded_value",
			fullOID:   OIDOnuStatus + ".999999999.5",
			prefix:    OIDOnuStatus,
			wantBoard: 0,
			wantPON:   0,
			wantOnuID: 5,
		},
		{
			name:      "non_numeric_suffix",
			fullOID:   OIDOnuStatus + ".abc",
			prefix:    OIDOnuStatus,
			wantBoard: 0,
			wantPON:   0,
			wantOnuID: 0,
		},
		{
			name:      "empty_suffix",
			fullOID:   OIDOnuStatus,
			prefix:    OIDOnuStatus,
			wantBoard: 0,
			wantPON:   0,
			wantOnuID: 0,
		},
		{
			name:      "with_onu_index_prefix",
			fullOID:   OIDOnuName + ".285278465.42",
			prefix:    OIDOnuName,
			wantBoard: 1,
			wantPON:   1,
			wantOnuID: 42,
		},
		{
			name:      "default_branch_non_numeric_last_part",
			fullOID:   OIDOnuStatus + ".999999999.abc",
			prefix:    OIDOnuStatus,
			wantBoard: 0,
			wantPON:   0,
			wantOnuID: 0,
		},
		{
			name:      "board1_pon16",
			fullOID:   OIDOnuStatus + ".285278480.1",
			prefix:    OIDOnuStatus,
			wantBoard: 1,
			wantPON:   16,
			wantOnuID: 1,
		},
		{
			name:      "board2_pon16",
			fullOID:   OIDOnuStatus + ".285278736.1",
			prefix:    OIDOnuStatus,
			wantBoard: 2,
			wantPON:   16,
			wantOnuID: 1,
		},
		{
			name:      "board1_pon1_non_numeric_onuid",
			fullOID:   OIDOnuStatus + ".285278465.xyz",
			prefix:    OIDOnuStatus,
			wantBoard: 1,
			wantPON:   1,
			wantOnuID: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			board, pon, onuID := parseOnuIndex(tt.fullOID, tt.prefix)
			if board != tt.wantBoard {
				t.Errorf("board: got %d, want %d", board, tt.wantBoard)
			}
			if pon != tt.wantPON {
				t.Errorf("pon: got %d, want %d", pon, tt.wantPON)
			}
			if onuID != tt.wantOnuID {
				t.Errorf("onuID: got %d, want %d", onuID, tt.wantOnuID)
			}
		})
	}
}

func TestMapStatus(t *testing.T) {
	tests := []struct {
		code       int
		wantStatus string
		wantEvent  string
	}{
		{1, "logging", "Logging"},
		{2, "offline", "LOS"},
		{3, "syncing", "Synchronization"},
		{4, "online", "Online"},
		{5, "offline", "DyingGasp"},
		{6, "offline", "AuthFailed"},
		{7, "offline", "Offline"},
		{0, "unknown", "Unknown"},
		{99, "unknown", "Unknown"},
		{-1, "unknown", "Unknown"},
	}

	for _, tt := range tests {
		t.Run(tt.wantEvent, func(t *testing.T) {
			status, event := mapStatus(tt.code)
			if status != tt.wantStatus {
				t.Errorf("status: got %q, want %q", status, tt.wantStatus)
			}
			if event != tt.wantEvent {
				t.Errorf("event: got %q, want %q", event, tt.wantEvent)
			}
		})
	}
}

func TestMapOfflineReason(t *testing.T) {
	tests := []struct {
		code int
		want string
	}{
		{1, "Unknown"},
		{2, "LOS"},
		{3, "LOSi"},
		{4, "LOFi"},
		{5, "SFi"},
		{6, "LOAi"},
		{7, "LOAMi"},
		{8, "AuthFail"},
		{9, "PowerOff"},
		{10, "DeactivateSuccess"},
		{11, "DeactivateFail"},
		{12, "Reboot"},
		{13, "Shutdown"},
		{0, "Unknown"},
		{99, "Unknown"},
		{-1, "Unknown"},
	}

	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			got := mapOfflineReason(tt.code)
			if got != tt.want {
				t.Errorf("mapOfflineReason(%d) = %q, want %q", tt.code, got, tt.want)
			}
		})
	}
}

func TestClose_WithoutStart(t *testing.T) {
	cfg := ListenerConfig{
		Port:      1620,
		Community: "public",
	}

	l := NewListener(cfg)

	// Close without Start should not panic
	err := l.Close()
	if err != nil {
		t.Errorf("expected no error on close, got %v", err)
	}
}

func TestHandleTrap_ONUStatus(t *testing.T) {
	ch := make(chan model.TrapEvent, 1)
	listener := NewListener(ListenerConfig{
		Port:           1620,
		Community:      "public",
		AllowedSources: allowAllTestSources(t, "192.0.2.1"),
		OnEvent: func(event model.TrapEvent) {
			ch <- event
		},
	})
	defer func() { _ = listener.Close() }()

	addr := &net.UDPAddr{IP: net.ParseIP("192.0.2.1"), Port: 162}
	packet := &gosnmp.SnmpPacket{
		Community: "public",
		Variables: []gosnmp.SnmpPDU{
			{
				Name:  ".1.3.6.1.4.1.3902.1082.500.10.2.3.8.1.4.285278465.23",
				Type:  gosnmp.Integer,
				Value: 2, // LOS
			},
		},
	}

	listener.handleTrap(packet, addr)
	received := waitEvent(t, ch)

	if received.Board != 1 || received.PON != 1 || received.OnuID != 23 {
		t.Errorf("Expected board=1 pon=1 onu=23, got board=%d pon=%d onu=%d", received.Board, received.PON, received.OnuID)
	}
	if received.EventType != "LOS" {
		t.Errorf("Expected LOS, got %s", received.EventType)
	}
	if received.Source != "192.0.2.1" {
		t.Errorf("Expected source 192.0.2.1, got %s", received.Source)
	}
}

func TestHandleTrap_ONUOfflineReason(t *testing.T) {
	ch := make(chan model.TrapEvent, 1)
	listener := NewListener(ListenerConfig{
		Port:           1620,
		Community:      "public",
		AllowedSources: allowAllTestSources(t, "198.51.100.1"),
		OnEvent: func(event model.TrapEvent) {
			ch <- event
		},
	})
	defer func() { _ = listener.Close() }()

	addr := &net.UDPAddr{IP: net.ParseIP("198.51.100.1"), Port: 162}
	packet := &gosnmp.SnmpPacket{
		Community: "public",
		Variables: []gosnmp.SnmpPDU{
			{
				Name:  ".1.3.6.1.4.1.3902.1082.500.10.2.3.8.1.4.285278465.10",
				Type:  gosnmp.Integer,
				Value: 5, // DyingGasp
			},
			{
				Name:  ".1.3.6.1.4.1.3902.1082.500.10.2.3.8.1.7.285278465.10",
				Type:  gosnmp.Integer,
				Value: 9, // PowerOff
			},
		},
	}

	listener.handleTrap(packet, addr)
	received := waitEvent(t, ch)

	if received.EventType != "PowerOff" {
		t.Errorf("Expected PowerOff from offline reason, got %s", received.EventType)
	}
	if received.Board != 1 || received.PON != 1 || received.OnuID != 10 {
		t.Errorf("Expected board=1 pon=1 onu=10, got board=%d pon=%d onu=%d", received.Board, received.PON, received.OnuID)
	}
}

func TestHandleTrap_ONUIndex_ByteName(t *testing.T) {
	ch := make(chan model.TrapEvent, 1)
	listener := NewListener(ListenerConfig{
		Port:           1620,
		Community:      "public",
		AllowedSources: allowAllTestSources(t, "192.0.2.1"),
		OnEvent: func(event model.TrapEvent) {
			ch <- event
		},
	})
	defer func() { _ = listener.Close() }()

	addr := &net.UDPAddr{IP: net.ParseIP("192.0.2.1"), Port: 162}
	packet := &gosnmp.SnmpPacket{
		Community: "public",
		Variables: []gosnmp.SnmpPDU{
			{
				Name:  ".1.3.6.1.4.1.3902.1082.500.10.2.3.3.1.2.285278721.5",
				Type:  gosnmp.OctetString,
				Value: []byte("ONU-Customer-1"),
			},
		},
	}

	listener.handleTrap(packet, addr)
	received := waitEvent(t, ch)

	if received.Board != 2 || received.PON != 1 || received.OnuID != 5 {
		t.Errorf("Expected board=2 pon=1 onu=5, got board=%d pon=%d onu=%d", received.Board, received.PON, received.OnuID)
	}
	if received.Name != "ONU-Customer-1" {
		t.Errorf("Expected name ONU-Customer-1, got %s", received.Name)
	}
}

func TestHandleTrap_ONUIndex_StringName(t *testing.T) {
	ch := make(chan model.TrapEvent, 1)
	listener := NewListener(ListenerConfig{
		Port:           1620,
		Community:      "public",
		AllowedSources: allowAllTestSources(t, "192.0.2.1"),
		OnEvent: func(event model.TrapEvent) {
			ch <- event
		},
	})
	defer func() { _ = listener.Close() }()

	addr := &net.UDPAddr{IP: net.ParseIP("192.0.2.1"), Port: 162}
	packet := &gosnmp.SnmpPacket{
		Community: "public",
		Variables: []gosnmp.SnmpPDU{
			{
				Name:  ".1.3.6.1.4.1.3902.1082.500.10.2.3.3.1.2.285278470.3",
				Type:  gosnmp.OctetString,
				Value: "ONU-String-Name",
			},
		},
	}

	listener.handleTrap(packet, addr)
	received := waitEvent(t, ch)

	if received.Board != 1 || received.PON != 6 || received.OnuID != 3 {
		t.Errorf("Expected board=1 pon=6 onu=3, got board=%d pon=%d onu=%d", received.Board, received.PON, received.OnuID)
	}
	if received.Name != "ONU-String-Name" {
		t.Errorf("Expected name ONU-String-Name, got %s", received.Name)
	}
}

func TestHandleTrap_UnknownOIDs(t *testing.T) {
	ch := make(chan model.TrapEvent, 1)
	listener := NewListener(ListenerConfig{
		Port:           1620,
		Community:      "public",
		AllowedSources: allowAllTestSources(t, "198.51.100.5"),
		OnEvent: func(event model.TrapEvent) {
			ch <- event
		},
	})
	defer func() { _ = listener.Close() }()

	addr := &net.UDPAddr{IP: net.ParseIP("198.51.100.5"), Port: 162}
	packet := &gosnmp.SnmpPacket{
		Community: "public",
		Variables: []gosnmp.SnmpPDU{
			{
				Name:  ".1.3.6.1.2.1.1.3.0",
				Type:  gosnmp.TimeTicks,
				Value: 12345,
			},
		},
	}

	listener.handleTrap(packet, addr)
	received := waitEvent(t, ch)

	if received.EventType != "unknown" {
		t.Errorf("Expected event_type unknown, got %s", received.EventType)
	}
	if received.Source != "198.51.100.5" {
		t.Errorf("Expected source 198.51.100.5, got %s", received.Source)
	}
}

func TestHandleTrap_EmptyVariables(t *testing.T) {
	ch := make(chan model.TrapEvent, 1)
	listener := NewListener(ListenerConfig{
		Port:           1620,
		Community:      "public",
		AllowedSources: allowAllTestSources(t, "192.0.2.1"),
		OnEvent: func(event model.TrapEvent) {
			ch <- event
		},
	})
	defer func() { _ = listener.Close() }()

	addr := &net.UDPAddr{IP: net.ParseIP("192.0.2.1"), Port: 162}
	packet := &gosnmp.SnmpPacket{
		Community: "public",
		Variables: []gosnmp.SnmpPDU{},
	}

	listener.handleTrap(packet, addr)
	received := waitEvent(t, ch)

	if received.EventType != "unknown" {
		t.Errorf("Expected event_type unknown for empty vars, got %s", received.EventType)
	}
}

func TestHandleTrap_NilOnEvent(t *testing.T) {
	listener := NewListener(ListenerConfig{
		Port:           1620,
		Community:      "public",
		AllowedSources: allowAllTestSources(t, "192.0.2.1"),
		OnEvent:        nil,
	})
	defer func() { _ = listener.Close() }()

	addr := &net.UDPAddr{IP: net.ParseIP("192.0.2.1"), Port: 162}
	packet := &gosnmp.SnmpPacket{
		Community: "public",
		Variables: []gosnmp.SnmpPDU{
			{
				Name:  ".1.3.6.1.4.1.3902.1082.500.10.2.3.8.1.4.285278465.1",
				Type:  gosnmp.Integer,
				Value: 4,
			},
		},
	}

	// Should not panic even with nil OnEvent
	listener.handleTrap(packet, addr)
}

func TestHandleTrap_StatusWithDescription(t *testing.T) {
	ch := make(chan model.TrapEvent, 1)
	listener := NewListener(ListenerConfig{
		Port:           1620,
		Community:      "public",
		AllowedSources: allowAllTestSources(t, "192.0.2.1"),
		OnEvent: func(event model.TrapEvent) {
			ch <- event
		},
	})
	defer func() { _ = listener.Close() }()

	addr := &net.UDPAddr{IP: net.ParseIP("192.0.2.1"), Port: 162}
	packet := &gosnmp.SnmpPacket{
		Community: "public",
		Variables: []gosnmp.SnmpPDU{
			{
				Name:  ".1.3.6.1.4.1.3902.1082.500.10.2.3.8.1.4.285278465.1",
				Type:  gosnmp.Integer,
				Value: 4, // Online
			},
		},
	}

	listener.handleTrap(packet, addr)
	received := waitEvent(t, ch)

	if received.Board != 1 || received.PON != 1 || received.OnuID != 1 {
		t.Errorf("Expected board=1 pon=1 onu=1, got board=%d pon=%d onu=%d", received.Board, received.PON, received.OnuID)
	}
}

func TestListener_StartAndClose(t *testing.T) {
	listener := NewListener(ListenerConfig{
		Port:      0,
		Community: "public",
		OnEvent:   func(event model.TrapEvent) {},
	})

	errCh := make(chan error, 1)
	go func() {
		errCh <- listener.Start()
	}()

	select {
	case <-listener.Listening():
	case <-time.After(5 * time.Second):
		t.Fatal("Listener did not start within 5 seconds")
	}

	// Close should stop it
	_ = listener.Close()
}

// --- mapTrapOID ---

func TestMapTrapOID(t *testing.T) {
	tests := []struct {
		trapOID       string
		wantEventType string
		wantStatus    string
	}{
		{OIDTrapOnuOffline, "StatusChange", ""},
		{OIDTrapOnuOnline, "StatusChange", ""},
		{".1.3.6.1.4.1.3902.1082.500.20.3.1.1", "", ""},
		{"", "", ""},
	}

	for _, tt := range tests {
		t.Run(tt.trapOID, func(t *testing.T) {
			eventType, status := mapTrapOID(tt.trapOID)
			if eventType != tt.wantEventType {
				t.Errorf("mapTrapOID(%q) eventType = %q, want %q", tt.trapOID, eventType, tt.wantEventType)
			}
			if status != tt.wantStatus {
				t.Errorf("mapTrapOID(%q) status = %q, want %q", tt.trapOID, status, tt.wantStatus)
			}
		})
	}
}

// --- extractString ---

func TestExtractString(t *testing.T) {
	tests := []struct {
		name  string
		value interface{}
		want  string
	}{
		{"bytes", []byte("hello"), "hello"},
		{"string", "world", "world"},
		{"int", 42, ""},
		{"nil", nil, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := extractString(tt.value); got != tt.want {
				t.Errorf("extractString(%v) = %q, want %q", tt.value, got, tt.want)
			}
		})
	}
}

// --- handleTrap with full trap data (snmpTrapOID + ONU data) ---

func TestHandleTrap_FullTrapWithSnmpTrapOID(t *testing.T) {
	ch := make(chan model.TrapEvent, 1)
	listener := NewListener(ListenerConfig{
		Port:           1620,
		Community:      "public",
		AllowedSources: allowAllTestSources(t, "192.0.2.10"),
		OnEvent: func(event model.TrapEvent) {
			ch <- event
		},
	})
	defer func() { _ = listener.Close() }()

	addr := &net.UDPAddr{IP: net.ParseIP("192.0.2.10"), Port: 162}
	packet := &gosnmp.SnmpPacket{
		Community: "public",
		Variables: []gosnmp.SnmpPDU{
			{Name: ".1.3.6.1.2.1.1.3.0", Type: gosnmp.TimeTicks, Value: 12345},
			{Name: OIDSnmpTrapOID, Type: gosnmp.ObjectIdentifier, Value: OIDTrapOnuOffline},
			{Name: OIDOnuName + ".285278465.29", Type: gosnmp.OctetString, Value: []byte("Pelanggan I")},
			{Name: OIDOnuType + ".285278465.29", Type: gosnmp.OctetString, Value: []byte("ZTE_F660")},
			{Name: OIDOnuDescription + ".285278465.29", Type: gosnmp.OctetString, Value: []byte("Jl. Contoh No. 3")},
			{Name: OIDOnuSerial + ".285278465.29", Type: gosnmp.OctetString, Value: []byte("1,CDTC00000007")},
		},
	}

	listener.handleTrap(packet, addr)
	received := waitEvent(t, ch)

	if received.EventType != "StatusChange" {
		t.Errorf("EventType = %q, want StatusChange", received.EventType)
	}
	if received.Board != 1 || received.PON != 1 || received.OnuID != 29 {
		t.Errorf("Board/PON/ONU = %d/%d/%d, want 1/1/29", received.Board, received.PON, received.OnuID)
	}
	if received.Name != "Pelanggan I" {
		t.Errorf("Name = %q, want Pelanggan I", received.Name)
	}
	if received.OnuType != "ZTE_F660" {
		t.Errorf("OnuType = %q, want ZTE_F660", received.OnuType)
	}
	if received.Description != "Jl. Contoh No. 3" {
		t.Errorf("Description = %q, want Jl. Contoh No. 3", received.Description)
	}
	if received.SerialNumber != "CDTC00000007" {
		t.Errorf("SerialNumber = %q, want CDTC00000007", received.SerialNumber)
	}
}

func TestHandleTrap_OnlineTrapOID(t *testing.T) {
	ch := make(chan model.TrapEvent, 1)
	listener := NewListener(ListenerConfig{
		Port:           1620,
		Community:      "public",
		AllowedSources: allowAllTestSources(t, "192.0.2.1"),
		OnEvent:        func(event model.TrapEvent) { ch <- event },
	})
	defer func() { _ = listener.Close() }()

	addr := &net.UDPAddr{IP: net.ParseIP("192.0.2.1"), Port: 162}
	packet := &gosnmp.SnmpPacket{
		Community: "public",
		Variables: []gosnmp.SnmpPDU{
			{Name: OIDSnmpTrapOID, Type: gosnmp.ObjectIdentifier, Value: OIDTrapOnuOnline},
			{Name: OIDOnuName + ".285278475.12", Type: gosnmp.OctetString, Value: []byte("Customer")},
		},
	}

	listener.handleTrap(packet, addr)
	received := waitEvent(t, ch)

	if received.EventType != "StatusChange" {
		t.Errorf("EventType = %q, want StatusChange", received.EventType)
	}
	if received.Board != 1 || received.PON != 11 || received.OnuID != 12 {
		t.Errorf("Board/PON/ONU = %d/%d/%d, want 1/11/12", received.Board, received.PON, received.OnuID)
	}
}

func TestHandleTrap_SerialWithoutComma(t *testing.T) {
	ch := make(chan model.TrapEvent, 1)
	listener := NewListener(ListenerConfig{
		Port:           1620,
		Community:      "public",
		AllowedSources: allowAllTestSources(t, "192.0.2.1"),
		OnEvent:        func(event model.TrapEvent) { ch <- event },
	})
	defer func() { _ = listener.Close() }()

	addr := &net.UDPAddr{IP: net.ParseIP("192.0.2.1"), Port: 162}
	packet := &gosnmp.SnmpPacket{
		Community: "public",
		Variables: []gosnmp.SnmpPDU{
			{Name: OIDOnuName + ".285278465.1", Type: gosnmp.OctetString, Value: []byte("Test")},
			{Name: OIDOnuSerial + ".285278465.1", Type: gosnmp.OctetString, Value: []byte("PLAIN_SERIAL")},
		},
	}

	listener.handleTrap(packet, addr)
	received := waitEvent(t, ch)

	if received.SerialNumber != "PLAIN_SERIAL" {
		t.Errorf("SerialNumber = %q, want PLAIN_SERIAL", received.SerialNumber)
	}
}

func TestHandleTrap_DescriptionFromOIDOnuDescription(t *testing.T) {
	ch := make(chan model.TrapEvent, 1)
	listener := NewListener(ListenerConfig{
		Port:           1620,
		Community:      "public",
		AllowedSources: allowAllTestSources(t, "192.0.2.1"),
		OnEvent:        func(event model.TrapEvent) { ch <- event },
	})
	defer func() { _ = listener.Close() }()

	addr := &net.UDPAddr{IP: net.ParseIP("192.0.2.1"), Port: 162}
	packet := &gosnmp.SnmpPacket{
		Community: "public",
		Variables: []gosnmp.SnmpPDU{
			{Name: OIDOnuName + ".285278465.1", Type: gosnmp.OctetString, Value: []byte("Customer")},
			{Name: OIDOnuDescription + ".285278465.1", Type: gosnmp.OctetString, Value: "String address via string type"},
		},
	}

	listener.handleTrap(packet, addr)
	received := waitEvent(t, ch)

	if received.Description != "String address via string type" {
		t.Errorf("Description = %q, want string address", received.Description)
	}
}

func TestHandleTrap_AuthRejectionAndRedaction(t *testing.T) {
	logs := captureZapLogs(t)

	var called atomic.Int32
	listener := NewListener(ListenerConfig{
		Port:           1620,
		Community:      "super-secret-expected",
		AllowedSources: allowAllTestSources(t, "192.0.2.10"),
		OnEvent: func(event model.TrapEvent) {
			called.Add(1)
		},
	})
	defer func() { _ = listener.Close() }()

	beforeSrc := testutil.ToFloat64(metrics.SNMPTrapsDroppedTotal.WithLabelValues(DropReasonUnauthorizedSource))
	beforeComm := testutil.ToFloat64(metrics.SNMPTrapsDroppedTotal.WithLabelValues(DropReasonInvalidCommunity))

	// Nil packet is ignored safely.
	listener.handleTrap(nil, &net.UDPAddr{IP: net.ParseIP("192.0.2.10"), Port: 162})

	// Nil addr drops as unauthorized_source.
	listener.handleTrap(&gosnmp.SnmpPacket{Community: "super-secret-expected"}, nil)

	// Untrusted IP with valid community drops as unauthorized_source.
	listener.handleTrap(
		&gosnmp.SnmpPacket{Community: "super-secret-expected"},
		&net.UDPAddr{IP: net.ParseIP("203.0.113.99"), Port: 162},
	)

	// Allowed IP with wrong community drops as invalid_community.
	listener.handleTrap(
		&gosnmp.SnmpPacket{Community: "attacker-supplied-secret"},
		&net.UDPAddr{IP: net.ParseIP("192.0.2.10"), Port: 162},
	)

	if got := testutil.ToFloat64(metrics.SNMPTrapsDroppedTotal.WithLabelValues(DropReasonUnauthorizedSource)); got != beforeSrc+2 {
		t.Errorf("unauthorized_source count = %v, want %v", got, beforeSrc+2)
	}
	if got := testutil.ToFloat64(metrics.SNMPTrapsDroppedTotal.WithLabelValues(DropReasonInvalidCommunity)); got != beforeComm+1 {
		t.Errorf("invalid_community count = %v, want %v", got, beforeComm+1)
	}
	if called.Load() != 0 {
		t.Errorf("expected OnEvent not to be called, got %d", called.Load())
	}

	out := logs.String()
	if strings.Contains(out, "super-secret-expected") {
		t.Error("configured community string must never appear in logs")
	}
	if strings.Contains(out, "attacker-supplied-secret") {
		t.Error("received community string must never appear in logs")
	}
	if !strings.Contains(out, DropReasonUnauthorizedSource) || !strings.Contains(out, DropReasonInvalidCommunity) {
		t.Errorf("expected drop reasons in warning logs, got %s", out)
	}
}

func TestHandleTrap_EmptyCommunitySkipsOnlyCommunityCheck(t *testing.T) {
	logs := captureZapLogs(t)

	ch := make(chan model.TrapEvent, 2)
	listener := NewListener(ListenerConfig{
		Port:           1620,
		Community:      "",
		AllowedSources: allowAllTestSources(t, "192.0.2.10"),
		OnEvent:        func(event model.TrapEvent) { ch <- event },
	})
	defer func() { _ = listener.Close() }()

	if count := strings.Count(logs.String(), "snmp_trap_community_empty_skipping_community_check"); count != 1 {
		t.Fatalf("expected 1 startup warning for empty community, got %d", count)
	}

	// Unauthorized source is still rejected even when community is empty.
	beforeSrc := testutil.ToFloat64(metrics.SNMPTrapsDroppedTotal.WithLabelValues(DropReasonUnauthorizedSource))
	listener.handleTrap(
		&gosnmp.SnmpPacket{Community: "anything"},
		&net.UDPAddr{IP: net.ParseIP("203.0.113.5"), Port: 162},
	)
	if got := testutil.ToFloat64(metrics.SNMPTrapsDroppedTotal.WithLabelValues(DropReasonUnauthorizedSource)); got != beforeSrc+1 {
		t.Errorf("unauthorized_source count = %v, want %v", got, beforeSrc+1)
	}

	// Allowed source (including IPv4-mapped IPv6) is accepted with any community.
	listener.handleTrap(
		&gosnmp.SnmpPacket{Community: "anything"},
		&net.UDPAddr{IP: net.ParseIP("::ffff:192.0.2.10"), Port: 162},
	)
	ev := waitEvent(t, ch)
	if ev.Source != "192.0.2.10" {
		t.Errorf("Source = %q, want 192.0.2.10", ev.Source)
	}

	// Startup warning must not repeat per packet.
	if count := strings.Count(logs.String(), "snmp_trap_community_empty_skipping_community_check"); count != 1 {
		t.Errorf("expected still 1 empty-community warning, got %d", count)
	}
}

func TestListener_BoundedWorkerPoolNonBlockingAndQueueFull(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var processed atomic.Int32

	listener := NewListener(ListenerConfig{
		Port:           1620,
		Community:      "public",
		AllowedSources: allowAllTestSources(t, "192.0.2.10"),
		Workers:        1,
		QueueSize:      1,
		OnEvent: func(event model.TrapEvent) {
			if processed.Add(1) == 1 {
				close(started)
				<-release
			}
		},
	})

	addr := &net.UDPAddr{IP: net.ParseIP("192.0.2.10"), Port: 162}
	pkt := &gosnmp.SnmpPacket{Community: "public"}

	beforeFull := testutil.ToFloat64(metrics.SNMPTrapsDroppedTotal.WithLabelValues(DropReasonQueueFull))

	// First trap occupies the single worker; handleTrap returns without waiting for OnEvent.
	listener.handleTrap(pkt, addr)
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not pick up first event")
	}

	// Second trap fills the single-slot buffer.
	listener.handleTrap(pkt, addr)

	// Third trap overflows the queue and must drop without blocking.
	listener.handleTrap(pkt, addr)

	if got := testutil.ToFloat64(metrics.SNMPTrapsDroppedTotal.WithLabelValues(DropReasonQueueFull)); got != beforeFull+1 {
		t.Errorf("queue_full count = %v, want %v", got, beforeFull+1)
	}

	// Closing while the worker is blocked and another item is buffered must
	// unblock and stop the worker once the in-flight handler returns.
	closedCh := make(chan struct{})
	go func() {
		_ = listener.Close()
		close(closedCh)
	}()

	<-listener.stopCh
	close(release)

	select {
	case <-closedCh:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not finish after worker unblocked")
	}

	// Second Close is a no-op and handleTrap after Close is dropped cleanly.
	if err := listener.Close(); err != nil {
		t.Fatalf("second Close returned error: %v", err)
	}
	beforeFullAfterClose := testutil.ToFloat64(metrics.SNMPTrapsDroppedTotal.WithLabelValues(DropReasonQueueFull))
	listener.handleTrap(pkt, addr)
	if got := testutil.ToFloat64(metrics.SNMPTrapsDroppedTotal.WithLabelValues(DropReasonQueueFull)); got != beforeFullAfterClose {
		t.Errorf("trap after Close should not increment queue_full")
	}
}

func TestShardFor_SameONUSameWorker(t *testing.T) {
	alarm := model.TrapEvent{Source: "192.0.2.10", Board: 1, PON: 2, OnuID: 3, EventType: "LOS"}
	recovery := alarm
	recovery.EventType = "Online"
	if shardFor(alarm, 4) != shardFor(recovery, 4) {
		t.Fatal("events of one ONU must share a worker")
	}
	used := map[int]bool{}
	for id := 1; id <= 128; id++ {
		alarm.OnuID = id
		shard := shardFor(alarm, 4)
		if shard < 0 || shard >= 4 {
			t.Fatalf("shard %d out of range", shard)
		}
		used[shard] = true
	}
	if len(used) < 2 {
		t.Fatal("expected ONUs to spread over workers")
	}
}

func TestHandleTrap_HSGQEPON(t *testing.T) {
	ch := make(chan model.TrapEvent, 1)
	l := NewListener(ListenerConfig{
		Port:           1620,
		Community:      "public",
		AllowedSources: allowAllTestSources(t, "192.0.2.50"),
		Workers:        1,
		QueueSize:      8,
		OnEvent: func(ev model.TrapEvent) {
			ch <- ev
		},
	})
	defer func() { _ = l.Close() }()

	pkt := &gosnmp.SnmpPacket{
		Community: "public",
		Variables: []gosnmp.SnmpPDU{
			{Name: OIDHSGQOnuName + ".16777733", Value: []byte("HSGQ-ONU-5")}, // PON 2, ONU 5
			{Name: OIDHSGQOnuMAC + ".16777733", Value: "aabbccddeeff"},
			{Name: OIDHSGQOnuStatus + ".16777733", Value: 3}, // LOS
		},
	}
	l.handleTrap(pkt, &net.UDPAddr{IP: net.ParseIP("192.0.2.50"), Port: 12345})

	ev := waitEvent(t, ch)
	if ev.Board != 1 || ev.PON != 2 || ev.OnuID != 5 {
		t.Fatalf("index=(%d,%d,%d), want (1,2,5)", ev.Board, ev.PON, ev.OnuID)
	}
	if ev.SerialNumber != "AA:BB:CC:DD:EE:FF" || ev.Name != "HSGQ-ONU-5" || ev.EventType != "LOS" {
		t.Fatalf("event mismatch: %+v", ev)
	}
}
