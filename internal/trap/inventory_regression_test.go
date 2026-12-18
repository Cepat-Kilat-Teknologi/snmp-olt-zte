package trap

import (
	"testing"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/model"
)

type auditFetcher struct {
	*mockONUDetailFetcher
	calls int
}

func (f *auditFetcher) ForSource(s string) ONUDetailFetcher {
	f.calls++
	return &mockONUDetailFetcher{result: model.ONUCustomerInfo{ID: 7, Status: "LOS"}}
}
func TestAuditBatch(t *testing.T) {
	iv := map[Severity]time.Duration{SeverityCritical: time.Hour}
	a := model.TrapEvent{Board: 1, PON: 1, OnuID: 7, Source: "192.0.2.1", EventType: "LOS"}
	c := a
	c.Source = "192.0.2.2"
	b := NewBatcher(nil, nil, iv)
	b.Add(a)
	b.Add(c)
	if n := len(b.groups[SeverityCritical]); n != 2 {
		t.Errorf("two sources queued=%d, want 2", n)
	}
	b.Remove(a)
	if n := len(b.groups[SeverityCritical]); n != 1 {
		t.Errorf("after recovery on A queued=%d, want 1", n)
	}
	f := &auditFetcher{mockONUDetailFetcher: &mockONUDetailFetcher{result: model.ONUCustomerInfo{ID: 7, Status: "Online"}}}
	b = NewBatcher(nil, f, iv)
	NewHandler(nil, b, f).HandleEvent(c)
	if f.calls != 1 || len(b.groups[SeverityCritical]) != 1 {
		t.Fatalf("initial calls=%d queued=%d", f.calls, len(b.groups[SeverityCritical]))
	}
	b.flushSeverity(SeverityCritical)
	if f.calls != 2 {
		t.Errorf("after flush source calls=%d want 2, queued=%d", f.calls, len(b.groups[SeverityCritical]))
	}
	unk := &mockONUDetailFetcher{result: model.ONUCustomerInfo{ID: 7, Status: "Unknown"}}
	b = NewBatcher(nil, unk, iv)
	b.Add(a)
	NewHandler(nil, b, unk).HandleEvent(a)
	if len(b.groups[SeverityCritical]) == 0 {
		t.Error("Unknown removed existing LOS alarm")
	}
}

func TestAuditUnknownStatus(t *testing.T) {
	for _, status := range []string{"Unknown", "N/A", "", "vendor-specific"} {
		if !statusUnavailable(status) {
			t.Errorf("%q treated as verified", status)
		}
	}
}
