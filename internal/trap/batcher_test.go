package trap

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	apperrors "github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/errors"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/model"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/pkg/logger"
	"go.uber.org/zap"
)

func TestNewBatcher(t *testing.T) {
	webhook := NewWebhookClient("http://example.com", 0, 5, nil)
	intervals := map[Severity]time.Duration{
		SeverityCritical: 100 * time.Millisecond,
	}
	b := NewBatcher(webhook, nil, intervals)
	if b == nil {
		t.Fatal("expected non-nil Batcher")
	}
	if b.webhook != webhook {
		t.Error("expected webhook to be set")
	}
}

func TestOnuKey(t *testing.T) {
	event := model.TrapEvent{Board: 1, PON: 5, OnuID: 23}
	if got := onuKey(event); got != "1-5-23" {
		t.Errorf("onuKey() = %q, want 1-5-23", got)
	}
}

func TestBatcher_Add_Dedup(t *testing.T) {
	webhook := NewWebhookClient("http://example.com", 0, 5, nil)
	intervals := map[Severity]time.Duration{
		SeverityCritical: 1 * time.Hour,
	}
	b := NewBatcher(webhook, nil, intervals)

	e1 := model.TrapEvent{Board: 1, PON: 5, OnuID: 23, EventType: "LOS", Name: "First"}
	e2 := model.TrapEvent{Board: 1, PON: 5, OnuID: 23, EventType: "LOS", Name: "Updated"}
	e3 := model.TrapEvent{Board: 1, PON: 5, OnuID: 24, EventType: "LOS", Name: "Different"}

	b.Add(e1)
	b.Add(e2)
	b.Add(e3)

	b.mu.Lock()
	group := b.groups[SeverityCritical]
	b.mu.Unlock()

	if len(group) != 2 {
		t.Fatalf("expected 2 unique ONUs, got %d", len(group))
	}
	if group["1-5-23"].event.Name != "Updated" {
		t.Errorf("expected dedup to keep latest, got %q", group["1-5-23"].event.Name)
	}
}

func TestBatcher_Remove(t *testing.T) {
	webhook := NewWebhookClient("http://example.com", 0, 5, nil)
	b := NewBatcher(webhook, nil, map[Severity]time.Duration{SeverityCritical: time.Hour})

	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "LOS", Name: "Customer-A"})
	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 2, EventType: "LOS", Name: "Customer-B"})

	b.Remove(model.TrapEvent{Board: 1, PON: 1, OnuID: 1})

	b.mu.Lock()
	group := b.groups[SeverityCritical]
	b.mu.Unlock()

	if len(group) != 1 {
		t.Fatalf("expected 1 after remove, got %d", len(group))
	}
	if _, ok := group["1-1-1"]; ok {
		t.Error("ONU 1-1-1 should have been removed")
	}
	if group["1-1-2"].event.Name != "Customer-B" {
		t.Error("ONU 1-1-2 should still exist")
	}
}

func TestBatcher_Remove_NotFound(t *testing.T) {
	webhook := NewWebhookClient("http://example.com", 0, 5, nil)
	b := NewBatcher(webhook, nil, map[Severity]time.Duration{})

	b.Remove(model.TrapEvent{Board: 1, PON: 1, OnuID: 99})
}

func TestBatcher_Add_MovesBetweenSeverities(t *testing.T) {
	webhook := NewWebhookClient("http://example.com", 0, 5, nil)
	b := NewBatcher(webhook, nil, map[Severity]time.Duration{
		SeverityCritical: time.Hour,
		SeverityLow:      time.Hour,
	})

	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "DyingGasp", Name: "ONU-A"})

	b.mu.Lock()
	if len(b.groups[SeverityLow]) != 1 {
		t.Errorf("expected 1 in LOW, got %d", len(b.groups[SeverityLow]))
	}
	b.mu.Unlock()

	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "LOS", Name: "ONU-A"})

	b.mu.Lock()
	lowCount := len(b.groups[SeverityLow])
	critCount := len(b.groups[SeverityCritical])
	b.mu.Unlock()

	if lowCount != 0 {
		t.Errorf("expected 0 in LOW after severity change, got %d", lowCount)
	}
	if critCount != 1 {
		t.Errorf("expected 1 in CRITICAL after severity change, got %d", critCount)
	}
}

func TestBatcher_FlushSeverity_SeverityChanged_Skipped(t *testing.T) {
	var webhookCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		webhookCalls.Add(1)
		w.WriteHeader(204)
	}))
	defer server.Close()

	fetcher := &mockONUDetailFetcher{
		result: model.ONUCustomerInfo{
			ID: 1, Name: "Changed", Status: "LOS",
		},
	}

	webhook := NewWebhookClient(server.URL, 0, 5, &GenericFormatter{})
	b := NewBatcher(webhook, fetcher, map[Severity]time.Duration{SeverityLow: time.Hour})

	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "DyingGasp"})
	b.flushSeverity(SeverityLow)

	time.Sleep(200 * time.Millisecond)

	if webhookCalls.Load() != 0 {
		t.Errorf("expected 0 webhook (severity changed from LOW to CRITICAL), got %d", webhookCalls.Load())
	}
}

func TestBatcher_FlushSeverity(t *testing.T) {
	var webhookCalls atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		webhookCalls.Add(1)
		w.WriteHeader(204)
	}))
	defer server.Close()

	webhook := NewWebhookClient(server.URL, 0, 5, &GenericFormatter{})
	intervals := map[Severity]time.Duration{
		SeverityCritical: 1 * time.Hour,
	}
	b := NewBatcher(webhook, nil, intervals)

	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "LOS"})
	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 2, EventType: "LOS"})

	b.flushSeverity(SeverityCritical)

	time.Sleep(200 * time.Millisecond)

	if webhookCalls.Load() != 1 {
		t.Errorf("expected 1 webhook call (batched), got %d", webhookCalls.Load())
	}

	b.mu.Lock()
	remaining := len(b.groups[SeverityCritical])
	b.mu.Unlock()
	if remaining != 0 {
		t.Errorf("expected 0 remaining events, got %d", remaining)
	}
}

func TestBatcher_FlushSeverity_Empty(t *testing.T) {
	webhook := NewWebhookClient("http://example.com", 0, 5, &GenericFormatter{})
	b := NewBatcher(webhook, nil, map[Severity]time.Duration{})

	b.flushSeverity(SeverityCritical)
}

func TestBatcher_FlushSeverity_FormatError(t *testing.T) {
	webhook := NewWebhookClient("http://example.com", 0, 5, &failingFormatter{})
	b := NewBatcher(webhook, nil, map[Severity]time.Duration{SeverityCritical: time.Hour})

	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "LOS"})
	b.flushSeverity(SeverityCritical)
}

func TestBatcher_StartAndClose(t *testing.T) {
	var webhookCalls atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		webhookCalls.Add(1)
		w.WriteHeader(204)
	}))
	defer server.Close()

	webhook := NewWebhookClient(server.URL, 0, 5, &GenericFormatter{})
	intervals := map[Severity]time.Duration{
		SeverityCritical: 100 * time.Millisecond,
		SeverityLow:      100 * time.Millisecond,
	}
	b := NewBatcher(webhook, nil, intervals)

	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "LOS"})
	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 2, EventType: "DyingGasp"})

	done := make(chan struct{})
	go func() {
		b.Start()
		close(done)
	}()

	time.Sleep(300 * time.Millisecond)
	_ = b.Close()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("batcher did not stop")
	}

	if webhookCalls.Load() < 2 {
		t.Errorf("expected at least 2 webhook calls (2 severities), got %d", webhookCalls.Load())
	}
}

func TestBatcher_CloseFlushesRemaining(t *testing.T) {
	var webhookCalls atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		webhookCalls.Add(1)
		w.WriteHeader(204)
	}))
	defer server.Close()

	webhook := NewWebhookClient(server.URL, 0, 5, &GenericFormatter{})
	intervals := map[Severity]time.Duration{
		SeverityCritical: 1 * time.Hour,
	}
	b := NewBatcher(webhook, nil, intervals)

	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "LOS"})

	done := make(chan struct{})
	go func() {
		b.Start()
		close(done)
	}()

	time.Sleep(50 * time.Millisecond)
	_ = b.Close()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("batcher did not stop")
	}

	time.Sleep(200 * time.Millisecond)

	if webhookCalls.Load() != 1 {
		t.Errorf("expected 1 webhook call on close flush, got %d", webhookCalls.Load())
	}
}

func TestBatcher_FlushSeverity_WithFetcherVerification(t *testing.T) {
	var webhookCalls atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		webhookCalls.Add(1)
		w.WriteHeader(204)
	}))
	defer server.Close()

	fetcher := &mockONUDetailFetcher{
		result: model.ONUCustomerInfo{
			ID: 1, Name: "Still-Offline", Status: "LOS",
			Description: "Alamat X", SerialNumber: "SN123", RXPower: "-20.00",
			LastOffline: "2026-04-20 19:00:00",
		},
	}

	webhook := NewWebhookClient(server.URL, 0, 5, &GenericFormatter{})
	b := NewBatcher(webhook, fetcher, map[Severity]time.Duration{SeverityCritical: time.Hour})

	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "LOS"})
	b.flushSeverity(SeverityCritical)

	time.Sleep(200 * time.Millisecond)

	if webhookCalls.Load() != 1 {
		t.Errorf("expected 1 webhook for verified offline ONU, got %d", webhookCalls.Load())
	}
}

func TestBatcher_FlushSeverity_FetcherSaysOnline_Skipped(t *testing.T) {
	var webhookCalls atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		webhookCalls.Add(1)
		w.WriteHeader(204)
	}))
	defer server.Close()

	fetcher := &mockONUDetailFetcher{
		result: model.ONUCustomerInfo{
			ID: 1, Name: "Recovered", Status: "Online",
		},
	}

	webhook := NewWebhookClient(server.URL, 0, 5, &GenericFormatter{})
	b := NewBatcher(webhook, fetcher, map[Severity]time.Duration{SeverityCritical: time.Hour})

	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "LOS"})
	b.flushSeverity(SeverityCritical)

	time.Sleep(200 * time.Millisecond)

	if webhookCalls.Load() != 0 {
		t.Errorf("expected 0 webhook for recovered ONU, got %d", webhookCalls.Load())
	}
}

func TestBatcher_FlushSeverity_FetcherError_Skipped(t *testing.T) {
	fetcher := &mockONUDetailFetcher{
		err: context.DeadlineExceeded,
	}

	webhook := NewWebhookClient("http://example.com", 0, 5, &GenericFormatter{})
	b := NewBatcher(webhook, fetcher, map[Severity]time.Duration{SeverityCritical: time.Hour})

	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "LOS"})
	b.flushSeverity(SeverityCritical)
}

func TestBatcher_FlushSeverity_FetcherZeroID_Skipped(t *testing.T) {
	fetcher := &mockONUDetailFetcher{
		result: model.ONUCustomerInfo{ID: 0},
	}

	webhook := NewWebhookClient("http://example.com", 0, 5, &GenericFormatter{})
	b := NewBatcher(webhook, fetcher, map[Severity]time.Duration{SeverityCritical: time.Hour})

	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "LOS"})
	b.flushSeverity(SeverityCritical)
}

func TestBatcher_FlushSeverity_FetcherUpdatesEventData(t *testing.T) {
	fetcher := &mockONUDetailFetcher{
		result: model.ONUCustomerInfo{
			ID: 1, Name: "SNMP-Name", Description: "SNMP-Addr",
			Status: "Dying Gasp", SerialNumber: "SN999",
			RXPower: "-15.00", LastOffline: "2026-04-20 19:30:00",
		},
	}

	var webhookCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		webhookCalls.Add(1)
		w.WriteHeader(204)
	}))
	defer server.Close()

	webhook := NewWebhookClient(server.URL, 0, 5, &GenericFormatter{})
	b := NewBatcher(webhook, fetcher, map[Severity]time.Duration{SeverityLow: time.Hour})

	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "DyingGasp", Name: "Old-Name"})
	b.flushSeverity(SeverityLow)

	time.Sleep(200 * time.Millisecond)

	if webhookCalls.Load() != 1 {
		t.Errorf("expected 1 webhook, got %d", webhookCalls.Load())
	}
}

func TestBatcher_FlushSeverity_Medium_StillAbnormal(t *testing.T) {
	var webhookCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		webhookCalls.Add(1)
		w.WriteHeader(204)
	}))
	defer server.Close()

	fetcher := &mockONUDetailFetcher{
		result: model.ONUCustomerInfo{
			ID: 1, Name: "Low-Power", Status: "Online",
			RXPower: "-30.00", SerialNumber: "SN123",
		},
	}

	webhook := NewWebhookClient(server.URL, 0, 5, &GenericFormatter{})
	b := NewBatcher(webhook, fetcher, map[Severity]time.Duration{SeverityMedium: time.Hour})
	b.HighThreshold = -8.0
	b.LowThreshold = -28.0

	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "LowRxPower"})
	b.flushSeverity(SeverityMedium)
	time.Sleep(200 * time.Millisecond)

	if webhookCalls.Load() != 1 {
		t.Errorf("expected 1 webhook for still-abnormal RX power, got %d", webhookCalls.Load())
	}
}

func TestBatcher_FlushSeverity_Medium_HighRxPower(t *testing.T) {
	var webhookCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		webhookCalls.Add(1)
		w.WriteHeader(204)
	}))
	defer server.Close()

	fetcher := &mockONUDetailFetcher{
		result: model.ONUCustomerInfo{
			ID: 1, Name: "High-Power", Status: "Online",
			RXPower: "-5.00", SerialNumber: "SN456",
		},
	}

	webhook := NewWebhookClient(server.URL, 0, 5, &GenericFormatter{})
	b := NewBatcher(webhook, fetcher, map[Severity]time.Duration{SeverityMedium: time.Hour})
	b.HighThreshold = -8.0
	b.LowThreshold = -28.0

	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "HighRxPower"})
	b.flushSeverity(SeverityMedium)
	time.Sleep(200 * time.Millisecond)

	if webhookCalls.Load() != 1 {
		t.Errorf("expected 1 webhook for high RX power, got %d", webhookCalls.Load())
	}
}

func TestBatcher_FlushSeverity_Medium_Normalized_Skipped(t *testing.T) {
	var webhookCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		webhookCalls.Add(1)
		w.WriteHeader(204)
	}))
	defer server.Close()

	fetcher := &mockONUDetailFetcher{
		result: model.ONUCustomerInfo{
			ID: 1, Name: "Normal-Now", Status: "Online",
			RXPower: "-18.00",
		},
	}

	webhook := NewWebhookClient(server.URL, 0, 5, &GenericFormatter{})
	b := NewBatcher(webhook, fetcher, map[Severity]time.Duration{SeverityMedium: time.Hour})
	b.HighThreshold = -8.0
	b.LowThreshold = -28.0

	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "LowRxPower"})
	b.flushSeverity(SeverityMedium)
	time.Sleep(200 * time.Millisecond)

	if webhookCalls.Load() != 0 {
		t.Errorf("expected 0 webhook for normalized RX power, got %d", webhookCalls.Load())
	}
}

func TestBatcher_FlushSeverity_Medium_BadRxPower_Skipped(t *testing.T) {
	fetcher := &mockONUDetailFetcher{
		result: model.ONUCustomerInfo{
			ID: 1, Status: "Online", RXPower: "not-a-number",
		},
	}

	webhook := NewWebhookClient("http://example.com", 0, 5, &GenericFormatter{})
	b := NewBatcher(webhook, fetcher, map[Severity]time.Duration{SeverityMedium: time.Hour})
	b.HighThreshold = -8.0
	b.LowThreshold = -28.0

	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "LowRxPower"})
	b.flushSeverity(SeverityMedium)
}

func TestPowerMonitor_SetBatcher(t *testing.T) {
	fetcher := &mockONUListFetcher{onus: map[string][]model.ONUInfoPerBoard{}}
	pm := NewPowerMonitor(PowerMonitorConfig{}, fetcher, nil)

	webhook := NewWebhookClient("http://example.com", 0, 5, &GenericFormatter{})
	b := NewBatcher(webhook, nil, map[Severity]time.Duration{})

	pm.SetBatcher(b)
	if pm.batcher != b {
		t.Error("expected batcher to be set")
	}
}

func TestPowerMonitor_SendAlert_UsesBatcher(t *testing.T) {
	webhook := NewWebhookClient("http://example.com", 0, 5, &GenericFormatter{})
	b := NewBatcher(webhook, nil, map[Severity]time.Duration{SeverityMedium: time.Hour})

	fetcher := &mockONUListFetcher{
		onus: map[string][]model.ONUInfoPerBoard{
			"1-1": {{Board: 1, PON: 1, ID: 1, Name: "Test", RXPower: "-5.00", Status: "Online"}},
		},
	}

	pm := NewPowerMonitor(PowerMonitorConfig{
		HighThreshold: -8.0, LowThreshold: -25.0, Source: "test",
	}, fetcher, nil)
	pm.SetBatcher(b)

	pm.scan()
	time.Sleep(100 * time.Millisecond)

	b.mu.Lock()
	count := len(b.groups[SeverityMedium])
	b.mu.Unlock()

	if count != 1 {
		t.Errorf("expected 1 event in MEDIUM batcher queue, got %d", count)
	}
}

func TestBatcher_RepeatInterval_SkipsRecentlyNotified(t *testing.T) {
	var webhookCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		webhookCalls.Add(1)
		w.WriteHeader(204)
	}))
	defer server.Close()

	fetcher := &mockONUDetailFetcher{
		result: model.ONUCustomerInfo{
			ID: 1, Name: "Still-LOS", Status: "LOS",
		},
	}

	webhook := NewWebhookClient(server.URL, 0, 5, &GenericFormatter{})
	b := NewBatcher(webhook, fetcher, map[Severity]time.Duration{SeverityCritical: 100 * time.Millisecond})
	b.RepeatIntervals[SeverityCritical] = 1 * time.Hour

	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "LOS"})

	// First flush — should send
	b.flushSeverity(SeverityCritical)
	time.Sleep(200 * time.Millisecond)
	if webhookCalls.Load() != 1 {
		t.Fatalf("expected 1 webhook on first flush, got %d", webhookCalls.Load())
	}

	// Second flush immediately — should skip (repeat interval not passed)
	b.flushSeverity(SeverityCritical)
	time.Sleep(200 * time.Millisecond)
	if webhookCalls.Load() != 1 {
		t.Errorf("expected still 1 webhook (repeat skipped), got %d", webhookCalls.Load())
	}

	// Entry should still be in queue
	b.mu.Lock()
	count := len(b.groups[SeverityCritical])
	b.mu.Unlock()
	if count != 1 {
		t.Errorf("expected entry kept in queue for repeat, got %d", count)
	}
}

func TestBatcher_RepeatInterval_SendsAfterInterval(t *testing.T) {
	var webhookCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		webhookCalls.Add(1)
		w.WriteHeader(204)
	}))
	defer server.Close()

	fetcher := &mockONUDetailFetcher{
		result: model.ONUCustomerInfo{
			ID: 1, Name: "Still-LOS", Status: "LOS",
		},
	}

	webhook := NewWebhookClient(server.URL, 0, 5, &GenericFormatter{})
	b := NewBatcher(webhook, fetcher, map[Severity]time.Duration{SeverityCritical: 100 * time.Millisecond})
	b.RepeatIntervals[SeverityCritical] = 50 * time.Millisecond

	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "LOS"})

	b.flushSeverity(SeverityCritical)
	time.Sleep(200 * time.Millisecond)
	if webhookCalls.Load() != 1 {
		t.Fatalf("expected 1 on first flush, got %d", webhookCalls.Load())
	}

	// Wait for repeat interval to pass
	time.Sleep(100 * time.Millisecond)

	b.flushSeverity(SeverityCritical)
	time.Sleep(200 * time.Millisecond)
	if webhookCalls.Load() != 2 {
		t.Errorf("expected 2 (repeat sent), got %d", webhookCalls.Load())
	}
}

func TestBatcher_RepeatInterval_ZeroRepeat_SkipsAlreadyNotified(t *testing.T) {
	fetcher := &mockONUDetailFetcher{
		result: model.ONUCustomerInfo{ID: 1, Name: "LOS", Status: "LOS"},
	}

	var webhookCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		webhookCalls.Add(1)
		w.WriteHeader(204)
	}))
	defer server.Close()

	webhook := NewWebhookClient(server.URL, 0, 5, &GenericFormatter{})
	b := NewBatcher(webhook, fetcher, map[Severity]time.Duration{SeverityCritical: 100 * time.Millisecond})
	// No repeat (default 0) but manually set lastNotified to simulate already notified + kept
	b.mu.Lock()
	b.groups[SeverityCritical] = map[string]*batcherEntry{
		"1-1-1": {event: model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "LOS"}, lastNotified: time.Now()},
	}
	b.mu.Unlock()

	b.flushSeverity(SeverityCritical)
	time.Sleep(200 * time.Millisecond)

	if webhookCalls.Load() != 0 {
		t.Errorf("expected 0 webhook (already notified, no repeat), got %d", webhookCalls.Load())
	}
}

func TestBatcher_FlushSeverity_EntryRemovedDuringIteration(t *testing.T) {
	// Simulate entry removed between keys snapshot and per-key lookup
	// by using a fetcher whose InvalidateONUCache deletes the second entry
	deletingFetcher := &sideEffectFetcher{
		result: model.ONUCustomerInfo{ID: 1, Name: "LOS", Status: "LOS"},
	}

	var webhookCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		webhookCalls.Add(1)
		w.WriteHeader(204)
	}))
	defer server.Close()

	webhook := NewWebhookClient(server.URL, 0, 5, &GenericFormatter{})
	b := NewBatcher(webhook, deletingFetcher, map[Severity]time.Duration{SeverityCritical: time.Hour})
	deletingFetcher.batcher = b
	deletingFetcher.deleteKey = "1-1-2"

	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "LOS"})
	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 2, EventType: "LOS"})

	b.flushSeverity(SeverityCritical)
	time.Sleep(200 * time.Millisecond)
}

type sideEffectFetcher struct {
	result    model.ONUCustomerInfo
	batcher   *Batcher
	deleteKey string
	called    bool
}

func (f *sideEffectFetcher) GetByBoardIDPonIDAndOnuID(_ context.Context, _, _, _ int) (model.ONUCustomerInfo, error) {
	if !f.called && f.batcher != nil && f.deleteKey != "" {
		f.called = true
		f.batcher.mu.Lock()
		delete(f.batcher.groups[SeverityCritical], f.deleteKey)
		f.batcher.mu.Unlock()
	}
	return f.result, nil
}

func (f *sideEffectFetcher) InvalidateONUCache(_ context.Context, _, _, _ int) error {
	return nil
}

func TestBatcher_NoRepeat_RemovesAfterSend(t *testing.T) {
	var webhookCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		webhookCalls.Add(1)
		w.WriteHeader(204)
	}))
	defer server.Close()

	fetcher := &mockONUDetailFetcher{
		result: model.ONUCustomerInfo{ID: 1, Name: "LOS", Status: "LOS"},
	}

	webhook := NewWebhookClient(server.URL, 0, 5, &GenericFormatter{})
	b := NewBatcher(webhook, fetcher, map[Severity]time.Duration{SeverityCritical: 100 * time.Millisecond})
	// No repeat interval set (default 0)

	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "LOS"})
	b.flushSeverity(SeverityCritical)
	time.Sleep(200 * time.Millisecond)

	b.mu.Lock()
	count := len(b.groups[SeverityCritical])
	b.mu.Unlock()
	if count != 0 {
		t.Errorf("expected entry removed after send (no repeat), got %d", count)
	}
}

func TestBatcher_EmptyIntervals(t *testing.T) {
	webhook := NewWebhookClient("http://example.com", 0, 5, &GenericFormatter{})
	b := NewBatcher(webhook, nil, map[Severity]time.Duration{})

	done := make(chan struct{})
	go func() {
		b.Start()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(1 * time.Second):
		t.Fatal("batcher with empty intervals should return immediately")
		_ = b.Close()
	}
}

func TestBatcher_ZeroIntervalSkipped(t *testing.T) {
	webhook := NewWebhookClient("http://example.com", 0, 5, &GenericFormatter{})
	intervals := map[Severity]time.Duration{
		SeverityCritical: 0,
	}
	b := NewBatcher(webhook, nil, intervals)

	done := make(chan struct{})
	go func() {
		b.Start()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(1 * time.Second):
		t.Fatal("batcher with zero interval should return immediately")
		_ = b.Close()
	}
}

func TestBatcher_Add_PowerAlertKeepsStatusAlarm(t *testing.T) {
	for _, statusEvent := range []string{"LOS", "Logging", "DyingGasp"} {
		t.Run(statusEvent, func(t *testing.T) {
			sev := eventSeverity(statusEvent)
			b := NewBatcher(nil, nil, map[Severity]time.Duration{sev: time.Hour, SeverityMedium: time.Hour})

			b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: statusEvent})
			b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "LowRxPower"})
			b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 2, EventType: "LowRxPower"})

			if len(b.groups[sev]) != 1 {
				t.Errorf("%s alarm was replaced by a power alert", statusEvent)
			}
			if len(b.groups[SeverityMedium]) != 1 {
				t.Errorf("expected only the other ONU in MEDIUM, got %d", len(b.groups[SeverityMedium]))
			}
		})
	}
}

func TestBatcher_Add_StatusAlarmReplacesPowerAlert(t *testing.T) {
	b := NewBatcher(nil, nil, map[Severity]time.Duration{SeverityCritical: time.Hour, SeverityMedium: time.Hour})

	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "LowRxPower"})
	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "LOS"})

	if len(b.groups[SeverityCritical]) != 1 || len(b.groups[SeverityMedium]) != 0 {
		t.Errorf("expected the alarm to move to CRITICAL, got critical=%d medium=%d",
			len(b.groups[SeverityCritical]), len(b.groups[SeverityMedium]))
	}
}

func TestBatcher_Add_DisabledQueueDoesNotBlockPowerAlert(t *testing.T) {
	b := NewBatcher(nil, nil, map[Severity]time.Duration{SeverityMedium: time.Hour})

	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "DyingGasp"})
	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "LowRxPower"})

	if len(b.groups[SeverityMedium]) != 1 {
		t.Error("a queue that is never flushed blocked the power alert")
	}
}

// countingWebhook returns a client for a server that answers with the status
// stored in code, and a counter of the requests it received.
func countingWebhook(t *testing.T, code *atomic.Int32) (*WebhookClient, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(int(code.Load()))
	}))
	t.Cleanup(server.Close)
	return NewWebhookClient(server.URL, 0, 5, &GenericFormatter{}), &calls
}

// funcFetcher lets a test decide the result of every status check.
type funcFetcher func(onuID int) (model.ONUCustomerInfo, error)

func (f funcFetcher) GetByBoardIDPonIDAndOnuID(_ context.Context, _, _, onuID int) (model.ONUCustomerInfo, error) {
	return f(onuID)
}

func (f funcFetcher) InvalidateONUCache(context.Context, int, int, int) error { return nil }

func TestBatcher_FailedCheck_RetriesOnNextFlush(t *testing.T) {
	for name, failed := range map[string]mockONUDetailFetcher{
		"SNMP error":        {err: context.DeadlineExceeded},
		"status unreadable": {result: model.ONUCustomerInfo{ID: 1}},
	} {
		t.Run(name, func(t *testing.T) {
			var code atomic.Int32
			code.Store(http.StatusOK)
			webhook, calls := countingWebhook(t, &code)
			fetcher := failed
			b := NewBatcher(webhook, &fetcher, map[Severity]time.Duration{SeverityCritical: time.Hour})

			b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "LOS"})
			b.flushSeverity(SeverityCritical)
			if calls.Load() != 0 {
				t.Fatal("an unconfirmed alarm was sent")
			}

			fetcher = mockONUDetailFetcher{result: model.ONUCustomerInfo{ID: 1, Status: "LOS"}}
			b.flushSeverity(SeverityCritical)
			b.flushSeverity(SeverityCritical)
			if calls.Load() != 1 {
				t.Errorf("expected exactly 1 alarm after the OLT answered, got %d", calls.Load())
			}
		})
	}
}

func TestBatcher_FailedCheck_DropsWhenRetryCannotHelp(t *testing.T) {
	expired := time.Now().Add(-maxUnverifiedAge)
	for name, tc := range map[string]struct {
		err   error
		since time.Time
	}{
		"unconfigured board": {err: apperrors.NewConfigError("invalid board/pon combination", nil)},
		"failing for 24h":    {err: context.DeadlineExceeded, since: expired},
	} {
		t.Run(name, func(t *testing.T) {
			b := NewBatcher(nil, &mockONUDetailFetcher{err: tc.err}, map[Severity]time.Duration{SeverityCritical: time.Hour})
			b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "LOS"})
			b.groups[SeverityCritical]["1-1-1"].unverifiedSince = tc.since

			b.flushSeverity(SeverityCritical)

			if len(b.groups[SeverityCritical]) != 0 {
				t.Error("expected the alarm to be dropped")
			}
		})
	}
}

func TestBatcher_FailedCheck_StopsFlushEarly(t *testing.T) {
	checks := 0
	fetcher := funcFetcher(func(int) (model.ONUCustomerInfo, error) {
		checks++
		return model.ONUCustomerInfo{}, context.DeadlineExceeded
	})
	b := NewBatcher(nil, fetcher, map[Severity]time.Duration{SeverityCritical: time.Hour})
	for id := 1; id <= 20; id++ {
		b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: id, EventType: "LOS"})
	}

	b.flushSeverity(SeverityCritical)

	if checks != maxConsecutiveVerifyFailures {
		t.Errorf("expected %d checks, got %d", maxConsecutiveVerifyFailures, checks)
	}
	if len(b.groups[SeverityCritical]) != 20 {
		t.Errorf("expected all 20 alarms to stay queued, got %d", len(b.groups[SeverityCritical]))
	}
}

func TestBatcher_SeverityChanged_MovesAlarm(t *testing.T) {
	fetcher := &mockONUDetailFetcher{result: model.ONUCustomerInfo{ID: 1, Status: "Dying Gasp"}}
	b := NewBatcher(nil, fetcher, map[Severity]time.Duration{SeverityCritical: time.Hour, SeverityLow: time.Hour})

	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "LOS"})
	b.flushSeverity(SeverityCritical)

	if len(b.groups[SeverityCritical]) != 0 {
		t.Error("expected the alarm to leave CRITICAL")
	}
	if entry := b.groups[SeverityLow]["1-1-1"]; entry == nil || entry.event.EventType != "DyingGasp" {
		t.Errorf("expected a DyingGasp alarm in LOW, got %+v", entry)
	}
}

func TestBatcher_RecoveredCheck_KeepsNewerEvent(t *testing.T) {
	var b *Batcher
	los := model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "LOS"}
	fetcher := funcFetcher(func(int) (model.ONUCustomerInfo, error) {
		b.Add(los) // the ONU drops again while the flush reads "Online"
		return model.ONUCustomerInfo{ID: 1, Status: "Online"}, nil
	})
	b = NewBatcher(nil, fetcher, map[Severity]time.Duration{SeverityCritical: time.Hour})

	b.Add(los)
	b.flushSeverity(SeverityCritical)

	if len(b.groups[SeverityCritical]) != 1 {
		t.Error("the newer alarm was removed by an older check")
	}
}

func TestBatcher_AddUnverified(t *testing.T) {
	event := model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "StatusChange"}

	b := NewBatcher(nil, nil, map[Severity]time.Duration{SeverityCritical: time.Hour, SeverityLow: time.Hour})
	b.AddUnverified(event)
	if entry := b.groups[SeverityCritical]["1-1-1"]; entry == nil || entry.event.EventType != "Offline" {
		t.Errorf("expected an Offline alarm in CRITICAL, got %+v", entry)
	}

	b = NewBatcher(nil, nil, map[Severity]time.Duration{SeverityCritical: time.Hour, SeverityLow: time.Hour})
	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "DyingGasp"})
	b.AddUnverified(event)
	if len(b.groups[SeverityLow]) != 1 || len(b.groups[SeverityCritical]) != 0 {
		t.Error("a queued alarm was replaced by an unverified one")
	}

	b = NewBatcher(nil, nil, map[Severity]time.Duration{SeverityLow: time.Hour})
	b.AddUnverified(event)
	if len(b.groups[SeverityCritical]) != 0 {
		t.Error("queued into a CRITICAL queue that is never flushed")
	}
}

func TestBatcher_AddUnverified_ConcurrentWithAdd(t *testing.T) {
	defer logger.SetForTest(zap.NewNop())()

	const iterations = 1000
	b := NewBatcher(nil, nil, map[Severity]time.Duration{
		SeverityCritical: time.Hour,
		SeverityLow:      time.Hour,
	})

	for i := 1; i <= iterations; i++ {
		verified := model.TrapEvent{Board: 1, PON: 1, OnuID: i, EventType: "DyingGasp"}
		unverified := model.TrapEvent{Board: 1, PON: 1, OnuID: i, EventType: "StatusChange"}

		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			b.Add(verified)
		}()
		go func() {
			defer wg.Done()
			<-start
			b.AddUnverified(unverified)
		}()
		close(start)
		wg.Wait()

		key := onuKey(verified)
		b.mu.Lock()
		lowEntry := b.groups[SeverityLow][key]
		critEntry := b.groups[SeverityCritical][key]
		b.mu.Unlock()

		// In both serializable orders (AddUnverified then Add, or Add then AddUnverified),
		// the verified DyingGasp alarm must win and no Offline entry may remain.
		if lowEntry == nil || lowEntry.event.EventType != "DyingGasp" || critEntry != nil {
			t.Fatalf("iteration %d: unverified alarm overwrote verified alarm (low=%+v, critical=%+v)", i, lowEntry, critEntry)
		}
	}
}

func TestBatcher_WebhookFailure(t *testing.T) {
	for _, tc := range []struct {
		status int
		kept   bool
	}{
		{http.StatusInternalServerError, true},
		{http.StatusTooManyRequests, true},
		{http.StatusRequestTimeout, true},
		{http.StatusBadRequest, false},
	} {
		for name, repeat := range map[string]time.Duration{"once": 0, "repeat": time.Hour} {
			t.Run(http.StatusText(tc.status)+"/"+name, func(t *testing.T) {
				var status, delivered atomic.Int32
				status.Store(int32(tc.status))
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					if status.Load() == http.StatusOK {
						delivered.Add(1)
					}
					w.WriteHeader(int(status.Load()))
				}))
				defer server.Close()

				b := NewBatcher(NewWebhookClient(server.URL, 0, 5, nil), nil, map[Severity]time.Duration{SeverityCritical: time.Hour})
				b.RepeatIntervals[SeverityCritical] = repeat
				b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "LOS"})
				b.flushSeverity(SeverityCritical)

				status.Store(http.StatusOK)
				b.flushSeverity(SeverityCritical)
				b.flushSeverity(SeverityCritical)

				want := int32(0)
				if tc.kept {
					want = 1
				}
				if delivered.Load() != want {
					t.Errorf("expected %d alarms after the webhook recovered, got %d", want, delivered.Load())
				}
			})
		}
	}
}

func TestBatcher_NewerEventDuringSend_StaysQueued(t *testing.T) {
	los := model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "LOS"}
	var b *Batcher
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		b.Remove(los) // the ONU recovers and drops again while the batch is sent
		b.Add(los)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	b = NewBatcher(NewWebhookClient(server.URL, 0, 5, nil), nil, map[Severity]time.Duration{SeverityCritical: time.Hour})

	b.Add(los)
	b.flushSeverity(SeverityCritical)

	if len(b.groups[SeverityCritical]) != 1 {
		t.Error("the newer alarm was removed with the one that was sent")
	}
}

// A disabled webhook has nothing to retry, so the queue must not grow.
func TestBatcher_NoWebhook_DropsBatch(t *testing.T) {
	b := NewBatcher(nil, nil, map[Severity]time.Duration{SeverityCritical: time.Hour})

	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 1, EventType: "LOS"})
	b.flushSeverity(SeverityCritical)

	if n := len(b.groups[SeverityCritical]); n != 0 {
		t.Errorf("expected the queue to be empty without a webhook, got %d", n)
	}
}
