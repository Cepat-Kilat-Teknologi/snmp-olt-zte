package trap

import (
	"crypto/subtle"
	"fmt"
	"hash/fnv"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/config"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver/nscrtv"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/model"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/pkg/logger"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/pkg/metrics"
	"github.com/gosnmp/gosnmp"
	"go.uber.org/zap"
)

const (
	ZTEEnterpriseOID = ".1.3.6.1.4.1.3902"

	// snmpTrapOID values identifying the trap type
	OIDSnmpTrapOID    = ".1.3.6.1.6.3.1.1.4.1.0"
	OIDTrapOnuOffline = ".1.3.6.1.4.1.3902.1082.500.10.3.1.9"
	OIDTrapOnuOnline  = ".1.3.6.1.4.1.3902.1082.500.10.3.1.10"

	// ONU data OIDs carried inside the trap PDU
	OIDOnuName        = ".1.3.6.1.4.1.3902.1082.500.10.2.3.3.1.2"
	OIDOnuType        = ".1.3.6.1.4.1.3902.1082.500.10.2.3.3.1.1"
	OIDOnuDescription = ".1.3.6.1.4.1.3902.1082.500.10.2.3.3.1.3"
	OIDOnuSerial      = ".1.3.6.1.4.1.3902.1082.500.10.2.3.3.1.18"

	// Legacy OIDs (status/reason — may appear in some firmware versions)
	OIDOnuStatus    = ".1.3.6.1.4.1.3902.1082.500.10.2.3.8.1.4"
	OIDOnuOffReason = ".1.3.6.1.4.1.3902.1082.500.10.2.3.8.1.7"

	// HSGQ EPON enterprise trap OIDs (.1.3.6.1.4.1.50224)
	HSGQEnterpriseOID = ".1.3.6.1.4.1.50224"
	OIDHSGQOnuName    = ".1.3.6.1.4.1.50224.3.3.2.1.2"
	OIDHSGQOnuMAC     = ".1.3.6.1.4.1.50224.3.3.2.1.7"
	OIDHSGQOnuStatus  = ".1.3.6.1.4.1.50224.3.3.2.1.9"

	DropReasonUnauthorizedSource = "unauthorized_source"
	DropReasonInvalidCommunity   = "invalid_community"
	DropReasonQueueFull          = "queue_full"

	defaultWorkerCount = 4
	defaultQueueSize   = 4096
)

type enqueueResult int

const (
	enqueueAccepted enqueueResult = iota
	enqueueQueueFull
	enqueueClosed
)

// ListenerConfig holds configuration for the trap listener
type ListenerConfig struct {
	Port           uint16
	Community      string
	AllowedSources *SourceAllowlist
	Workers        int
	QueueSize      int
	OnEvent        func(event model.TrapEvent)
}

// Listener wraps gosnmp.TrapListener
type Listener struct {
	tl     *gosnmp.TrapListener
	config ListenerConfig
	addr   string

	// One queue per worker: events of one ONU always reach the same worker, so
	// an alarm and its recovery are processed in arrival order.
	queues []chan model.TrapEvent
	stopCh chan struct{}

	mu             sync.Mutex
	workersStarted bool
	closed         bool
	wg             sync.WaitGroup
	closeOnce      sync.Once
}

// NewListener creates a new SNMP trap listener
func NewListener(cfg ListenerConfig) *Listener {
	addr := fmt.Sprintf("0.0.0.0:%d", cfg.Port)

	if cfg.Community == "" {
		logger.Warn("snmp_trap_community_empty_skipping_community_check")
	}

	workers := cfg.Workers
	if workers <= 0 {
		workers = defaultWorkerCount
	}
	queueSize := cfg.QueueSize
	if queueSize <= 0 {
		queueSize = defaultQueueSize
	}

	tl := gosnmp.NewTrapListener()
	tl.Params = &gosnmp.GoSNMP{
		Community: cfg.Community,
		Version:   gosnmp.Version2c,
	}

	queues := make([]chan model.TrapEvent, workers)
	for i := range queues {
		queues[i] = make(chan model.TrapEvent, max(1, queueSize/workers))
	}

	listener := &Listener{
		tl:     tl,
		config: cfg,
		addr:   addr,
		queues: queues,
		stopCh: make(chan struct{}),
	}

	tl.OnNewTrap = listener.handleTrap

	return listener
}

// Start begins listening for SNMP traps (blocking)
func (l *Listener) Start() error {
	logger.Info("starting_snmp_trap_listener", zap.String("addr", l.addr))
	return l.tl.Listen(l.addr)
}

// Listening returns a channel that signals when the listener is ready
func (l *Listener) Listening() <-chan bool {
	return l.tl.Listening()
}

// Close stops the trap listener and waits for worker goroutines to exit.
func (l *Listener) Close() error {
	l.closeOnce.Do(func() {
		logger.Info("closing_snmp_trap_listener")
		l.tl.Close()
	})

	l.mu.Lock()
	if !l.closed {
		l.closed = true
		close(l.stopCh)
	}
	l.mu.Unlock()

	l.wg.Wait()
	return nil
}

func (l *Listener) enqueue(event model.TrapEvent) enqueueResult {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return enqueueClosed
	}
	if !l.workersStarted {
		l.workersStarted = true
		l.wg.Add(len(l.queues))
		for _, queue := range l.queues {
			go l.worker(queue)
		}
	}
	select {
	case l.queues[shardFor(event, len(l.queues))] <- event:
		l.mu.Unlock()
		return enqueueAccepted
	default:
		l.mu.Unlock()
		return enqueueQueueFull
	}
}

// shardFor maps an ONU to a fixed worker index.
func shardFor(event model.TrapEvent, n int) int {
	h := fnv.New32a()
	_, _ = fmt.Fprintf(h, "%s/%d/%d/%d", event.Source, event.Board, event.PON, event.OnuID)
	return int(h.Sum32() % uint32(n))
}

func (l *Listener) worker(queue <-chan model.TrapEvent) {
	defer l.wg.Done()
	for {
		// Prioritize shutdown so Close does not block draining a backlog of slow handlers.
		select {
		case <-l.stopCh:
			return
		default:
		}
		select {
		case <-l.stopCh:
			return
		case event := <-queue:
			l.config.OnEvent(event)
		}
	}
}

// handleTrap validates and parses incoming SNMP trap PDUs and enqueues them for
// background processing so the UDP receive loop never blocks on SNMP or HTTP work.
func (l *Listener) handleTrap(packet *gosnmp.SnmpPacket, addr *net.UDPAddr) {
	if packet == nil {
		return
	}

	var sourceIP net.IP
	source := "unknown"
	if addr != nil && addr.IP != nil {
		sourceIP = addr.IP
		source = addr.IP.String()
	}

	if !l.config.AllowedSources.Allows(sourceIP) {
		metrics.RecordTrapDropped(DropReasonUnauthorizedSource)
		logger.Warn("trap_dropped",
			zap.String("reason", DropReasonUnauthorizedSource),
			zap.String("source", source))
		return
	}

	if l.config.Community != "" &&
		subtle.ConstantTimeCompare([]byte(packet.Community), []byte(l.config.Community)) != 1 {
		metrics.RecordTrapDropped(DropReasonInvalidCommunity)
		logger.Warn("trap_dropped",
			zap.String("reason", DropReasonInvalidCommunity),
			zap.String("source", source))
		return
	}

	logger.Debug("received_snmp_trap",
		zap.String("source", source),
		zap.Int("var_count", len(packet.Variables)))

	event := model.TrapEvent{
		Timestamp: time.Now(),
		Source:    source,
	}

	// Pass 1: determine event type from snmpTrapOID
	for _, v := range packet.Variables {
		if v.Name == OIDSnmpTrapOID {
			if trapOID, ok := v.Value.(string); ok {
				event.EventType, event.Status = mapTrapOID(trapOID)
			}
			break
		}
	}

	// Pass 2: extract ONU data from the remaining variables.
	// Check longer OID prefixes first to avoid collisions
	// (e.g. OIDOnuSerial ".1...1.18" vs OIDOnuType ".1...1.1").
	for _, v := range packet.Variables {
		oid := v.Name

		switch {
		case strings.HasPrefix(oid, OIDOnuSerial+"."):
			serial := extractString(v.Value)
			if idx := strings.Index(serial, ","); idx >= 0 {
				serial = serial[idx+1:]
			}
			event.SerialNumber = serial

		case strings.HasPrefix(oid, OIDOnuDescription+"."):
			event.Description = extractString(v.Value)

		case strings.HasPrefix(oid, OIDOnuName+"."):
			event.Board, event.PON, event.OnuID = parseOnuIndex(oid, OIDOnuName)
			event.Name = extractString(v.Value)

		case strings.HasPrefix(oid, OIDOnuType+"."):
			event.OnuType = extractString(v.Value)

		case strings.HasPrefix(oid, OIDOnuStatus+"."):
			if event.Board == 0 {
				event.Board, event.PON, event.OnuID = parseOnuIndex(oid, OIDOnuStatus)
			}
			if status, ok := v.Value.(int); ok {
				event.Status, event.EventType = mapStatus(status)
			}

		case strings.HasPrefix(oid, OIDOnuOffReason+"."):
			if reason, ok := v.Value.(int); ok {
				event.EventType = mapOfflineReason(reason)
			}

		case strings.HasPrefix(oid, OIDHSGQOnuMAC+"."):
			if pon, onuID, ok := nscrtv.DecodeSuffix(oid, OIDHSGQOnuMAC); ok && event.Board == 0 {
				event.Board, event.PON, event.OnuID = 1, pon, onuID
			}
			if mac := driver.FormatMAC(v.Value); mac != "" {
				event.SerialNumber = mac
			}

		case strings.HasPrefix(oid, OIDHSGQOnuName+"."):
			if pon, onuID, ok := nscrtv.DecodeSuffix(oid, OIDHSGQOnuName); ok && event.Board == 0 {
				event.Board, event.PON, event.OnuID = 1, pon, onuID
			}
			event.Name = extractString(v.Value)

		case strings.HasPrefix(oid, OIDHSGQOnuStatus+"."):
			if pon, onuID, ok := nscrtv.DecodeSuffix(oid, OIDHSGQOnuStatus); ok && event.Board == 0 {
				event.Board, event.PON, event.OnuID = 1, pon, onuID
			}
			norm := driver.NormalizeStatus(v.Value)
			event.Status = strings.ToLower(norm)
			event.EventType = strings.ReplaceAll(norm, " ", "")
		}
	}

	if event.Board == 0 && event.PON == 0 && event.OnuID == 0 {
		event.EventType = "unknown"
		if event.Description == "" {
			event.Description = fmt.Sprintf("Unrecognized trap from %s with %d variables", source, len(packet.Variables))
		}
	}

	if l.config.OnEvent != nil {
		switch l.enqueue(event) {
		case enqueueAccepted:
		case enqueueQueueFull:
			metrics.RecordTrapDropped(DropReasonQueueFull)
			logger.Warn("trap_dropped",
				zap.String("reason", DropReasonQueueFull),
				zap.String("source", source))
			return
		case enqueueClosed:
			return
		}
	}

	logger.Info("trap_event_processed",
		zap.String("source", source),
		zap.Int("board", event.Board),
		zap.Int("pon", event.PON),
		zap.Int("onu_id", event.OnuID),
		zap.String("event_type", event.EventType),
		zap.String("status", event.Status),
		zap.String("name", event.Name),
		zap.String("description", event.Description),
		zap.String("serial", event.SerialNumber))
}

// extractString converts gosnmp OctetString ([]byte) or string value to string
func extractString(value interface{}) string {
	switch v := value.(type) {
	case []byte:
		return string(v)
	case string:
		return v
	default:
		return ""
	}
}

// mapTrapOID maps the snmpTrapOID value to a hint — the actual status
// must be verified via SNMP GET by the handler before alerting.
func mapTrapOID(trapOID string) (eventType, status string) {
	switch trapOID {
	case OIDTrapOnuOffline, OIDTrapOnuOnline:
		return "StatusChange", ""
	default:
		return "", ""
	}
}

// parseOnuIndex extracts board, PON, and ONU ID from an OID suffix
func parseOnuIndex(fullOID, prefix string) (board, pon, onuID int) {
	suffix := strings.TrimPrefix(fullOID, prefix)
	suffix = strings.TrimPrefix(suffix, ".")

	parts := strings.Split(suffix, ".")

	encoded, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, 0, 0
	}

	// Decode the ONU-ID-space ifIndex: encoded = 0x11 | shelf<<16 | slot<<8 | pon
	// (shelf 1). Relative to the shelf-1 base, slot = n / stride and pon = n % stride.
	// This is slot-parametric, so it decodes traps from any GPON slot on C320 and
	// C300 (replacing the old hardcoded board-1/board-2 bases).
	n := encoded - config.OnuIDIfIndexBase
	slot := n / config.OnuIDSlotStride
	ponVal := n % config.OnuIDSlotStride
	if n < 1 || slot < 1 || slot > config.MaxBoardID || ponVal < 1 || ponVal > config.MaxPonID {
		// Not a decodable GPON ONU index; best-effort ONU ID from the last part.
		if id, e := strconv.Atoi(parts[len(parts)-1]); e == nil {
			onuID = id
		}
		return 0, 0, onuID
	}

	board = slot
	pon = ponVal
	if len(parts) >= 2 {
		if id, e := strconv.Atoi(parts[1]); e == nil {
			onuID = id
		}
	}

	return board, pon, onuID
}

// mapStatus maps SNMP status integer to human-readable status and event type
func mapStatus(status int) (statusStr, eventType string) {
	switch status {
	case 1:
		return "logging", "Logging"
	case 2:
		return "offline", "LOS"
	case 3:
		return "syncing", "Synchronization"
	case 4:
		return "online", "Online"
	case 5:
		return "offline", "DyingGasp"
	case 6:
		return "offline", "AuthFailed"
	case 7:
		return "offline", "Offline"
	default:
		return "unknown", "Unknown"
	}
}

// mapOfflineReason maps offline reason integer to event type
func mapOfflineReason(reason int) string {
	switch reason {
	case 1:
		return "Unknown"
	case 2:
		return "LOS"
	case 3:
		return "LOSi"
	case 4:
		return "LOFi"
	case 5:
		return "SFi"
	case 6:
		return "LOAi"
	case 7:
		return "LOAMi"
	case 8:
		return "AuthFail"
	case 9:
		return "PowerOff"
	case 10:
		return "DeactivateSuccess"
	case 11:
		return "DeactivateFail"
	case 12:
		return "Reboot"
	case 13:
		return "Shutdown"
	default:
		return "Unknown"
	}
}
