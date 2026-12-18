package hsgq

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/config"
)

func TestAuditLogin(t *testing.T) {
	started, unblock, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-unblock
		w.Header().Set("X-Token", "x")
		w.Write([]byte("{\"code\":1}"))
	}))
	defer srv.Close()
	e := newHTTPEnricher(config.OLTRuntimeConfig{HTTPURL: srv.URL, HTTPUser: "test", HTTPPass: "test"})
	go func() { defer close(done); _, _ = e.ensureToken(t.Context()) }()
	<-started
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	result := make(chan error, 1)
	go func() { _, err := e.ensureToken(ctx); result <- err }()
	select {
	case err := <-result:
		if err != context.Canceled {
			t.Errorf("want canceled, got %v", err)
		}
	case <-time.After(time.Second):
		t.Error("canceled waiter blocked")
	}
	close(unblock)
	<-done
}
