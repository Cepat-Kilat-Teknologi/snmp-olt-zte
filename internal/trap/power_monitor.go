package trap

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/model"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/pkg/logger"
	"github.com/robfig/cron/v3"
	"go.uber.org/zap"
)

// ONUListFetcher fetches the cached ONU list for a board/PON
type ONUListFetcher interface {
	GetByBoardIDAndPonID(ctx context.Context, boardID, ponID int) ([]model.ONUInfoPerBoard, error)
}

// PowerMonitorTarget describes a single OLT to be scanned by PowerMonitor.
type PowerMonitorTarget struct {
	ID        string
	Source    string
	BoardPons map[int]int
	Fetcher   ONUListFetcher
}

// PowerMonitorConfig holds configuration for the power monitor
type PowerMonitorConfig struct {
	Interval      time.Duration
	Cron          string  // cron expression (5-field), e.g. "0 8,12,15,17,0 * * *"
	Timezone      string  // IANA timezone, e.g. "Asia/Jakarta" (empty = local)
	HighThreshold float64 // dBm, above this = overload alert
	LowThreshold  float64 // dBm, below this = weak signal alert
	Source        string  // OLT IP for event source field
	Boards        []int   // physical GPON slots to scan (C320 -> {1,2}, C300 -> e.g. {3,5}); empty = {1,2}
	PonsPerBoard  int     // PON ports per card to scan; <1 = 16
	Targets       func() []PowerMonitorTarget
}

// PowerMonitor periodically checks ONU RX power levels and sends alerts
type PowerMonitor struct {
	config     PowerMonitorConfig
	fetcher    ONUListFetcher
	webhook    *WebhookClient
	batcher    *Batcher
	ctx        context.Context
	cancel     context.CancelFunc
	scanMu     sync.Mutex
	mu         sync.Mutex
	alerted    map[string]time.Time // track alerted ONUs to avoid spam
	cronRunner *cron.Cron           // nil if cron not configured
	closeOnce  sync.Once
}

// NewPowerMonitor creates a new power monitor
func NewPowerMonitor(cfg PowerMonitorConfig, fetcher ONUListFetcher, webhook *WebhookClient) *PowerMonitor {
	ctx, cancel := context.WithCancel(context.Background())
	pm := &PowerMonitor{
		ctx: ctx, cancel: cancel,
		config:  cfg,
		fetcher: fetcher,
		webhook: webhook,

		alerted: make(map[string]time.Time),
	}

	// Setup cron scheduler if cron expression is provided
	if cfg.Cron != "" {
		var opts []cron.Option

		// Parse timezone
		if cfg.Timezone != "" {
			loc, err := time.LoadLocation(cfg.Timezone)
			if err != nil {
				logger.Warn("invalid_timezone_fallback_local",
					zap.String("timezone", cfg.Timezone),
					zap.Error(err))
			} else {
				opts = append(opts, cron.WithLocation(loc))
			}
		}

		cronRunner := cron.New(opts...)
		_, err := cronRunner.AddFunc(cfg.Cron, pm.safeScan)
		if err != nil {
			logger.Error("invalid_cron_expression_scheduling_disabled",
				zap.String("cron", cfg.Cron),
				zap.Error(err))
		} else {
			pm.cronRunner = cronRunner
		}
	}

	return pm
}

// SetBatcher routes power alerts through the batcher instead of direct webhook.
func (pm *PowerMonitor) SetBatcher(b *Batcher) {
	pm.batcher = b
}

// Start begins the periodic power monitoring loop
func (pm *PowerMonitor) Start() {
	hasInterval := pm.config.Interval > 0
	hasCron := pm.cronRunner != nil

	if !hasInterval && !hasCron {
		logger.Warn("power_monitor_disabled_nothing_to_do")
		return
	}

	logger.Info("starting_rx_power_monitor",
		zap.Duration("interval", pm.config.Interval),
		zap.String("cron", pm.config.Cron),
		zap.String("timezone", pm.config.Timezone),
		zap.Float64("high_threshold", pm.config.HighThreshold),
		zap.Float64("low_threshold", pm.config.LowThreshold))

	// Start cron scheduler if configured
	if hasCron {
		pm.cronRunner.Start()
		logger.Info("power_monitor_cron_scheduler_started", zap.String("cron", pm.config.Cron))
	}

	// Run interval ticker if configured
	if hasInterval {
		ticker := time.NewTicker(pm.config.Interval)
		defer ticker.Stop()

		for {
			select {
			case <-ticker.C:
				pm.safeScan()
			case <-pm.ctx.Done():
				logger.Info("power_monitor_stopped")
				return
			}
		}
	} else {
		// Cron-only mode: block until stop signal
		<-pm.ctx.Done()
		logger.Info("power_monitor_stopped")
	}
}

// Close stops the power monitor
func (pm *PowerMonitor) Close() error {
	pm.closeOnce.Do(func() {
		if pm.cronRunner != nil {
			pm.cronRunner.Stop()
		}
		pm.cancel()
	})
	return nil
}

// safeScan wraps scan with panic recovery to prevent goroutine crashes
func (pm *PowerMonitor) safeScan() {
	defer func() {
		if r := recover(); r != nil {
			logger.Error("power_monitor_scan_panic_recovered", zap.Any("panic", r))
		}
	}()
	pm.scan()
}

type scanStats struct{ scanned, failed, skipped, alerts int }

func (pm *PowerMonitor) targets() []PowerMonitorTarget {
	if pm.config.Targets != nil {
		return pm.config.Targets()
	}
	boards := pm.config.Boards
	if len(boards) == 0 {
		boards = []int{1, 2}
	}
	ports := pm.config.PonsPerBoard
	if ports < 1 {
		ports = 16
	}
	specs := make(map[int]int, len(boards))
	for _, board := range boards {
		specs[board] = ports
	}
	return []PowerMonitorTarget{{Source: pm.config.Source, Fetcher: pm.fetcher, BoardPons: specs}}
}

// Each OLT gets its own time budget so a stalled device cannot exhaust
// another device's deadline. The interval and cron schedules can overlap.
func (pm *PowerMonitor) scan() scanStats {
	var stats scanStats
	if !pm.scanMu.TryLock() {
		logger.Warn("power_monitor_scan_already_running")
		return stats
	}
	defer pm.scanMu.Unlock()
	pm.pruneAlerted()
	for _, target := range pm.targets() {
		if pm.ctx.Err() != nil {
			return stats
		}
		pm.scanTarget(target, &stats)
	}
	if stats.failed+stats.skipped > 0 || stats.scanned == 0 {
		logger.Warn("power_monitor_scan_incomplete", zap.Int("scanned", stats.scanned), zap.Int("failed", stats.failed), zap.Int("skipped", stats.skipped), zap.Int("alerts", stats.alerts))
	} else if stats.alerts > 0 {
		logger.Warn("power_monitor_abnormal_rx_power_detected", zap.Int("alerts", stats.alerts))
	} else {
		logger.Debug("power_monitor_scan_complete_all_normal")
	}
	return stats
}

func (pm *PowerMonitor) scanTarget(target PowerMonitorTarget, stats *scanStats) {
	if target.Fetcher == nil || len(target.BoardPons) == 0 {
		stats.skipped++
		return
	}
	ctx, cancel := context.WithTimeout(pm.ctx, 60*time.Second)
	defer cancel()
	slots := make([]int, 0, len(target.BoardPons))
	for s := range target.BoardPons {
		slots = append(slots, s)
	}
	sort.Ints(slots)
	for _, board := range slots {
		ports := target.BoardPons[board]
		for pon := 1; pon <= ports; pon++ {
			if ctx.Err() != nil {
				stats.skipped += ports - pon + 1
				break
			}
			n, err := pm.scanBoardPon(ctx, target.ID, target.Source, target.Fetcher, board, pon)
			if err != nil {
				stats.failed++
				logger.Debug("power_monitor_fetch_failed", zap.String("olt_id", target.ID), zap.Int("board", board), zap.Int("pon", pon), zap.Error(err))
				continue
			}
			stats.scanned++
			stats.alerts += n
		}
	}
}

func powerEligible(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "offline", "los", "dying gasp", "dyinggasp", "poweroff":
		return false
	}
	return true
}

func (pm *PowerMonitor) scanBoardPon(ctx context.Context, targetID, source string, fetcher ONUListFetcher, boardID, ponID int) (int, error) {
	onus, err := fetcher.GetByBoardIDAndPonID(ctx, boardID, ponID)
	if err != nil {
		return 0, err
	}

	alerts := 0
	for _, onu := range onus {
		if !powerEligible(onu.Status) {
			continue
		}
		raw := strings.TrimSpace(onu.RXPower)
		power, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(power) || math.IsInf(power, 0) || power <= -40 || power >= 0 || raw == "-1" {
			continue
		}

		alertKey := fmt.Sprintf("%d-%d-%d", boardID, ponID, onu.ID)
		if targetID != "" {
			alertKey = targetID + "-" + alertKey
		}

		if power > pm.config.HighThreshold {
			if pm.shouldAlert(alertKey) {
				pm.sendAlertWithSource(source, onu, "HighRxPower", fmt.Sprintf(
					"ONU %d/%d/%d RX Power %.2f dBm exceeds high threshold %.1f dBm (overload risk)",
					boardID, ponID, onu.ID, power, pm.config.HighThreshold,
				))
				alerts++
			}
			continue
		}

		if power < pm.config.LowThreshold {
			if pm.shouldAlert(alertKey) {
				pm.sendAlertWithSource(source, onu, "LowRxPower", fmt.Sprintf(
					"ONU %d/%d/%d RX Power %.2f dBm below low threshold %.1f dBm (weak signal)",
					boardID, ponID, onu.ID, power, pm.config.LowThreshold,
				))
				alerts++
			}
			continue
		}

		pm.mu.Lock()
		delete(pm.alerted, alertKey)
		pm.mu.Unlock()
	}
	return alerts, nil
}

// alertDedupeWindow is how long an ONU stays silenced after an alert.
const alertDedupeWindow = 30 * time.Minute

// pruneAlerted drops entries older than the dedupe window so the map cannot
// grow without bound as ONUs come and go.
func (pm *PowerMonitor) pruneAlerted() {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	for k, t := range pm.alerted {
		if time.Since(t) >= alertDedupeWindow {
			delete(pm.alerted, k)
		}
	}
}

// shouldAlert checks if we should send an alert (avoid spamming same ONU)
// Only alert once per 30 minutes per ONU
func (pm *PowerMonitor) shouldAlert(key string) bool {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	if lastAlert, exists := pm.alerted[key]; exists {
		if time.Since(lastAlert) < alertDedupeWindow {
			return false
		}
	}
	pm.alerted[key] = time.Now()
	return true
}

// sendAlertWithSource creates a TrapEvent and sends via webhook
func (pm *PowerMonitor) sendAlertWithSource(source string, onu model.ONUInfoPerBoard, eventType, description string) {
	if source == "" {
		source = pm.config.Source
	}
	event := model.TrapEvent{
		Timestamp:    time.Now(),
		Source:       source,
		Board:        onu.Board,
		PON:          onu.PON,
		OnuID:        onu.ID,
		EventType:    eventType,
		Status:       onu.Status,
		Name:         onu.Name,
		OnuType:      onu.OnuType,
		SerialNumber: onu.SerialNumber,
		RXPower:      onu.RXPower,
		Description:  description,
	}

	logger.Warn("rx_power_alert",
		zap.Int("board", onu.Board),
		zap.Int("pon", onu.PON),
		zap.Int("onu_id", onu.ID),
		zap.String("rx_power", onu.RXPower),
		zap.String("event_type", eventType),
		zap.String("name", onu.Name))

	if pm.batcher != nil {
		pm.batcher.Add(event)
	} else if wc := resolveWebhook(pm.webhook); wc != nil {
		go wc.Send(event)
	}
}
