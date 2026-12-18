package trap

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	apperrors "github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/errors"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/model"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/pkg/logger"
	"go.uber.org/zap"
)

const (
	// maxConsecutiveVerifyFailures stops a flush early when the OLT does not
	// answer, so a long queue does not wait for one SNMP timeout per ONU.
	maxConsecutiveVerifyFailures = 3
	// maxUnverifiedAge is how long an alarm is kept while every check fails.
	maxUnverifiedAge = 24 * time.Hour
)

// errStatusUnavailable means the ONU exists but its status could not be read.
var errStatusUnavailable = errors.New("ONU status unavailable")

// Batcher collects trap events and flushes them periodically per severity,
// with deduplication by board/pon/onu within each batch window.
type batcherEntry struct {
	event           model.TrapEvent
	lastNotified    time.Time
	unverifiedSince time.Time // first failed check since the last successful one
}

type Batcher struct {
	webhook         *WebhookClient
	fetcher         ONUDetailFetcher
	intervals       map[Severity]time.Duration
	RepeatIntervals map[Severity]time.Duration
	HighThreshold   float64
	LowThreshold    float64
	mu              sync.Mutex
	groups          map[Severity]map[string]*batcherEntry
	stopCh          chan struct{}
	done            chan struct{}
	closeOnce       sync.Once
}

// NewBatcher creates a new event batcher with per-severity flush intervals.
// fetcher is used to re-verify ONU status at flush time (pass nil to skip verification).
func NewBatcher(webhook *WebhookClient, fetcher ONUDetailFetcher, intervals map[Severity]time.Duration) *Batcher {
	return &Batcher{
		webhook:         webhook,
		fetcher:         fetcher,
		intervals:       intervals,
		RepeatIntervals: make(map[Severity]time.Duration),
		groups:          make(map[Severity]map[string]*batcherEntry),
		stopCh:          make(chan struct{}), done: make(chan struct{}),
	}
}

func onuKey(event model.TrapEvent) string {
	key := fmt.Sprintf("%d-%d-%d", event.Board, event.PON, event.OnuID)
	if event.Source != "" {
		return event.Source + "/" + key
	}
	return key
}

// addLocked inserts event into the queue for sev, removing key from all other
// severity queues, and returns the new queue size. The caller must hold b.mu.
func (b *Batcher) addLocked(sev Severity, key string, event model.TrapEvent) int {
	for s := range b.groups {
		if s != sev {
			delete(b.groups[s], key)
		}
	}
	if b.groups[sev] == nil {
		b.groups[sev] = make(map[string]*batcherEntry)
	}
	if existing, ok := b.groups[sev][key]; ok {
		// A new entry lets a running flush see that the event is newer than
		// the one it checked.
		b.groups[sev][key] = &batcherEntry{event: event, lastNotified: existing.lastNotified}
	} else {
		b.groups[sev][key] = &batcherEntry{event: event}
	}
	return len(b.groups[sev])
}

// Add queues an event for batched sending, deduplicating by board/pon/onu.
// An ONU can only exist in one severity queue — adding removes from others.
// The exception is an RX power alert: it never replaces a queued status alarm,
// because the power monitor reads a cached list that can predate the outage.
func (b *Batcher) Add(event model.TrapEvent) {
	sev := eventSeverity(event.EventType)
	key := onuKey(event)

	b.mu.Lock()
	if sev == SeverityMedium && b.hasStatusAlarm(key) {
		b.mu.Unlock()
		logger.Debug("batcher_power_alert_skipped_status_alarm_queued",
			zap.String("event_type", event.EventType),
			zap.String("onu_key", key))
		return
	}
	count := b.addLocked(sev, key, event)
	b.mu.Unlock()

	logger.Debug("batcher_event_queued",
		zap.String("event_type", event.EventType),
		zap.String("severity", severityLabel(sev)),
		zap.String("onu_key", key),
		zap.Int("queue_size", count))
}

// hasStatusAlarm reports whether a status alarm for the ONU is waiting in a
// queue that gets flushed. Queues without an interval are ignored: their
// entries are never sent or re-verified.
// The caller must hold b.mu.
func (b *Batcher) hasStatusAlarm(key string) bool {
	for _, sev := range []Severity{SeverityCritical, SeverityHigh, SeverityLow} {
		if _, ok := b.groups[sev][key]; ok && b.intervals[sev] > 0 {
			return true
		}
	}
	return false
}

// AddUnverified queues a trap whose ONU status could not be read. It waits in
// the CRITICAL queue as "Offline" and is sent only after a flush confirms an
// abnormal status. An alarm already queued for the ONU is left as it is.
func (b *Batcher) AddUnverified(event model.TrapEvent) {
	key := onuKey(event)
	event.EventType = "Offline"

	b.mu.Lock()
	if b.hasStatusAlarm(key) || b.intervals[SeverityCritical] <= 0 {
		b.mu.Unlock()
		return
	}
	count := b.addLocked(SeverityCritical, key, event)
	b.mu.Unlock()

	logger.Debug("batcher_event_queued",
		zap.String("event_type", event.EventType),
		zap.String("severity", severityLabel(SeverityCritical)),
		zap.String("onu_key", key),
		zap.Int("queue_size", count))
}

// canRetryVerification reports whether a failed status check may succeed later.
// A board or PON that is not configured keeps failing.
func canRetryVerification(err error) bool {
	var appErr *apperrors.AppError
	return !errors.As(err, &appErr) || appErr.Type != apperrors.ErrorTypeConfig
}

// keepUnverified records a failed check and reports whether the alarm should
// stay queued for the next flush.
func (b *Batcher) keepUnverified(entry *batcherEntry) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if entry.unverifiedSince.IsZero() {
		entry.unverifiedSince = time.Now()
	}
	return time.Since(entry.unverifiedSince) < maxUnverifiedAge
}

// Remove deletes an ONU from all severity queues (e.g. when ONU comes back online).
func (b *Batcher) Remove(event model.TrapEvent) {
	key := onuKey(event)
	b.mu.Lock()
	for sev := range b.groups {
		if _, ok := b.groups[sev][key]; ok {
			delete(b.groups[sev], key)
			logger.Debug("batcher_event_removed",
				zap.String("onu_key", key),
				zap.String("severity", severityLabel(sev)))
		}
	}
	b.mu.Unlock()
}

// Start begins per-severity flush loops (blocking).
func (b *Batcher) Start() {
	defer close(b.done)
	var wg sync.WaitGroup

	for sev, interval := range b.intervals {
		if interval <= 0 {
			continue
		}
		wg.Add(1)
		go func(s Severity, d time.Duration) {
			defer wg.Done()
			logger.Info("batcher_severity_timer_started",
				zap.String("severity", severityLabel(s)),
				zap.Duration("interval", d))

			ticker := time.NewTicker(d)
			defer ticker.Stop()

			for {
				select {
				case <-ticker.C:
					b.flushSeverity(s)
				case <-b.stopCh:
					b.flushSeverity(s)
					return
				}
			}
		}(sev, interval)
	}

	wg.Wait()
	logger.Info("batcher_stopped")
}

// Shutdown waits for Start to finish its final flush within the caller's budget.
func (b *Batcher) Shutdown(ctx context.Context) error {
	_ = b.Close()
	select {
	case <-b.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close requests a final flush without waiting.
func (b *Batcher) Close() error {
	b.closeOnce.Do(func() {
		close(b.stopCh)
	})
	return nil
}

// flushSeverity sends all queued events for a specific severity.
// Entries are kept in queue for repeat notifications if RepeatIntervals is set.
func (b *Batcher) flushSeverity(sev Severity) {
	b.mu.Lock()
	entries, ok := b.groups[sev]
	if !ok || len(entries) == 0 {
		b.mu.Unlock()
		return
	}

	// Collect keys to process (snapshot under lock)
	keys := make([]string, 0, len(entries))
	for k := range entries {
		keys = append(keys, k)
	}
	b.mu.Unlock()

	repeatInterval := b.RepeatIntervals[sev]
	toRemove := make(map[string]*batcherEntry)
	verifyFailures := 0
	list := make([]model.TrapEvent, 0, len(keys))
	var sent []*batcherEntry // queue entries behind list, in the same order

	for _, key := range keys {
		b.mu.Lock()
		entry, ok := entries[key]
		if !ok {
			b.mu.Unlock()
			continue
		}
		e := entry.event
		lastNotified := entry.lastNotified
		b.mu.Unlock()

		// Skip if already notified and repeat interval hasn't passed
		if !lastNotified.IsZero() {
			if repeatInterval <= 0 {
				continue
			}
			if time.Since(lastNotified) < repeatInterval {
				continue
			}
		}

		// Re-verify ONU status via SNMP
		if b.fetcher != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			fetcher := b.fetcher
			if sf, ok := fetcher.(SourceAwareFetcher); ok && e.Source != "" {
				if routed := sf.ForSource(e.Source); routed != nil {
					fetcher = routed
				}
			}
			_ = fetcher.InvalidateONUCache(ctx, e.Board, e.PON, e.OnuID)
			detail, err := fetcher.GetByBoardIDPonIDAndOnuID(ctx, e.Board, e.PON, e.OnuID)
			cancel()
			if err == nil && detail.ID != 0 && statusUnavailable(detail.Status) && sev != SeverityMedium {
				err = errStatusUnavailable
			}
			if err != nil && canRetryVerification(err) {
				if !b.keepUnverified(entry) {
					logger.Warn("batcher_unverified_alarm_expired",
						zap.Error(err),
						zap.Int("board", e.Board), zap.Int("pon", e.PON), zap.Int("onu_id", e.OnuID))
					toRemove[key] = entry
				}
				verifyFailures++
				if verifyFailures >= maxConsecutiveVerifyFailures {
					logger.Warn("batcher_verification_postponed",
						zap.Error(err),
						zap.String("severity", severityLabel(sev)))
					break
				}
				continue
			}
			verifyFailures = 0
			if err != nil || detail.ID == 0 {
				toRemove[key] = entry
				continue
			}
			b.mu.Lock()
			entry.unverifiedSince = time.Time{}
			b.mu.Unlock()
			if sev == SeverityMedium {
				rxPower, err := strconv.ParseFloat(detail.RXPower, 64)
				if !powerEligible(detail.Status) || err != nil || (rxPower >= b.LowThreshold && rxPower <= b.HighThreshold) {
					logger.Info("batcher_rx_power_normalized_skipping",
						zap.String("name", detail.Name),
						zap.String("rx_power", detail.RXPower),
						zap.Int("board", e.Board), zap.Int("pon", e.PON), zap.Int("onu_id", e.OnuID))
					toRemove[key] = entry
					continue
				}
				if rxPower > b.HighThreshold {
					e.EventType = "HighRxPower"
				} else {
					e.EventType = "LowRxPower"
				}
				e.Status = detail.Status
			} else {
				eventType := resolveEventType(detail.Status, detail.LastOfflineReason)
				if !alertEventTypes[eventType] {
					logger.Info("batcher_onu_recovered_skipping",
						zap.String("name", detail.Name),
						zap.String("verified_status", detail.Status),
						zap.Int("board", e.Board), zap.Int("pon", e.PON), zap.Int("onu_id", e.OnuID))
					toRemove[key] = entry
					continue
				}
				if eventSeverity(eventType) != sev {
					logger.Info("batcher_severity_changed_moving",
						zap.String("name", detail.Name),
						zap.String("event_type", eventType),
						zap.String("old_severity", severityLabel(sev)),
						zap.String("new_severity", severityLabel(eventSeverity(eventType))))
					b.mu.Lock()
					current := entries[key] == entry
					b.mu.Unlock()
					if current {
						e.EventType = eventType
						e.Status = detail.Status
						b.Add(e)
					}
					continue
				}
				e.EventType = eventType
				e.Status = detail.Status
			}
			e.RXPower = detail.RXPower
			e.LastOffline = detail.LastOffline
			e.LastOnline = detail.LastOnline
			if detail.Name != "" {
				e.Name = detail.Name
			}
			if detail.Description != "" {
				e.Description = detail.Description
			}
			e.SerialNumber = detail.SerialNumber
		}
		list = append(list, e)
		sent = append(sent, entry)
	}

	// Clean up recovered/changed ONUs
	b.mu.Lock()
	for key, entry := range toRemove {
		if entries[key] == entry {
			delete(entries, key)
		}
	}
	b.mu.Unlock()

	if len(list) == 0 {
		logger.Info("batcher_nothing_to_send",
			zap.String("severity", severityLabel(sev)))
		return
	}

	logger.Info("batcher_flushing",
		zap.String("severity", severityLabel(sev)),
		zap.Int("count", len(list)))

	if err := b.sendBatch(sev, list); err != nil {
		if !errors.Is(err, errWebhookRejected) {
			logger.Warn("batcher_send_failed_keeping_alarms",
				zap.Error(err),
				zap.String("severity", severityLabel(sev)),
				zap.Int("count", len(list)))
			return
		}
		logger.Error("batcher_alarms_rejected_by_webhook",
			zap.Error(err),
			zap.String("severity", severityLabel(sev)),
			zap.Int("count", len(list)))
	}

	// Mark the entries as notified, or remove them if no repeat is configured.
	// An entry replaced by a newer event during the flush is left alone.
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	for i, entry := range sent {
		key := onuKey(list[i])
		if entries[key] != entry {
			continue
		}
		if repeatInterval <= 0 {
			delete(entries, key)
			continue
		}
		entry.lastNotified = now
		entry.event = list[i]
	}
}

// sendBatch delivers a batch. It returns nil when there is nothing to retry:
// the batch was sent, the webhook is disabled, or the batch cannot be formatted.
func (b *Batcher) sendBatch(sev Severity, list []model.TrapEvent) error {
	wc := resolveWebhook(b.webhook)
	if wc == nil {
		return nil
	}
	payload, err := wc.formatter.FormatBatch(sev, list)
	if err != nil {
		logger.Error("batcher_format_failed",
			zap.Error(err),
			zap.String("severity", severityLabel(sev)))
		return nil //nolint:nilerr // formatting the same events again fails the same way
	}
	return wc.sendPayload(payload)
}
