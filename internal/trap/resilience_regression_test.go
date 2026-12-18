package trap

import (
	"context"
	"testing"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/model"
)

type auditShutdown struct {
	mockONUDetailFetcher
	start, resume chan struct{}
}

func (f *auditShutdown) GetByBoardIDPonIDAndOnuID(context.Context, int, int, int) (model.ONUCustomerInfo, error) {
	close(f.start)
	<-f.resume
	return model.ONUCustomerInfo{ID: 7, Status: "Online"}, nil
}
func TestAuditShutdown(t *testing.T) {
	f := &auditShutdown{start: make(chan struct{}), resume: make(chan struct{})}
	b := NewBatcher(nil, f, map[Severity]time.Duration{SeverityCritical: time.Hour})
	b.Add(model.TrapEvent{Board: 1, PON: 1, OnuID: 7, Source: "192.0.2.1", EventType: "LOS"})
	done := make(chan struct{})
	go func() { b.Start(); close(done) }()
	drained := make(chan error, 1)
	go func() { drained <- b.Shutdown(t.Context()) }()
	select {
	case <-f.start:
	case <-time.After(time.Second):
		t.Fatal("flush never started")
	}
	select {
	case <-drained:
		t.Fatal("returned before verification")
	default:
	}
	close(f.resume)
	<-done
	if err := <-drained; err != nil {
		t.Fatal(err)
	}
}
func TestAuditOfflinePower(t *testing.T) {
	f := &mockONUListFetcher{onus: map[string][]model.ONUInfoPerBoard{"1-1": {{ID: 7, Status: "LOS", RXPower: "-4.00"}, {ID: 8, Status: "Dying Gasp", RXPower: "-30.00"}}}}
	pm := NewPowerMonitor(PowerMonitorConfig{HighThreshold: -8, LowThreshold: -25, Boards: []int{1}, PonsPerBoard: 1}, f, nil)
	defer pm.Close()
	b := NewBatcher(nil, nil, map[Severity]time.Duration{SeverityMedium: time.Hour})
	pm.SetBatcher(b)
	if got := pm.scan(); got.alerts != 0 {
		t.Errorf("LOS + Dying Gasp yielded %d fresh power alarms", got.alerts)
	}
}
