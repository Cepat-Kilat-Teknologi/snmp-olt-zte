package trap

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/model"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/pkg/logger"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/pkg/metrics"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestNewWebhookClient(t *testing.T) {
	client := NewWebhookClient("http://example.com/webhook", 3, 10, nil)

	if client == nil {
		t.Fatal("expected non-nil WebhookClient")
	}
	if client.url != "http://example.com/webhook" {
		t.Errorf("expected url http://example.com/webhook, got %s", client.url)
	}
	if client.maxRetries != 3 {
		t.Errorf("expected maxRetries 3, got %d", client.maxRetries)
	}
	if client.timeout != 10*time.Second {
		t.Errorf("expected timeout 10s, got %v", client.timeout)
	}
	if client.client == nil {
		t.Fatal("expected http.Client to be initialized")
	}
}

func TestWebhookSend_Success(t *testing.T) {
	var requestCount int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requestCount, 1)

		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("expected Content-Type application/json, got %s", r.Header.Get("Content-Type"))
		}
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}

		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := NewWebhookClient(server.URL, 3, 5, nil)

	event := model.TrapEvent{
		Timestamp: time.Now(),
		Source:    "192.0.2.10",
		Board:     1,
		PON:       5,
		OnuID:     23,
		EventType: "LOS",
		Status:    "offline",
		Name:      "Customer-023",
	}

	client.Send(event)

	if count := atomic.LoadInt32(&requestCount); count != 1 {
		t.Errorf("expected 1 request, got %d", count)
	}
}

func TestWebhookSend_RetryOnFailure(t *testing.T) {
	var requestCount int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count := atomic.AddInt32(&requestCount, 1)

		if count <= 2 {
			// First two attempts fail
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		// Third attempt succeeds
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := NewWebhookClient(server.URL, 3, 5, nil)

	event := model.TrapEvent{
		Timestamp: time.Now(),
		Source:    "192.0.2.10",
		Board:     1,
		PON:       5,
		OnuID:     23,
		EventType: "LOS",
		Status:    "offline",
	}

	client.Send(event)

	if count := atomic.LoadInt32(&requestCount); count != 3 {
		t.Errorf("expected 3 requests (2 failures + 1 success), got %d", count)
	}
}

func TestWebhookSend_AllRetriesExhausted(t *testing.T) {
	var requestCount int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&requestCount, 1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	client := NewWebhookClient(server.URL, 2, 5, nil)

	event := model.TrapEvent{
		Timestamp: time.Now(),
		Source:    "192.0.2.10",
		Board:     1,
		PON:       5,
		OnuID:     23,
		EventType: "DyingGasp",
		Status:    "offline",
	}

	client.Send(event)

	// maxRetries=2 means 1 initial + 2 retries = 3 total requests
	if count := atomic.LoadInt32(&requestCount); count != 3 {
		t.Errorf("expected 3 requests (initial + 2 retries), got %d", count)
	}
}

func TestWebhookSend_ConnectionError(t *testing.T) {
	// Use a server that we immediately close to simulate connection errors
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	serverURL := server.URL
	server.Close() // Close immediately to cause connection errors

	client := NewWebhookClient(serverURL, 1, 1, nil)

	event := model.TrapEvent{
		Timestamp: time.Now(),
		Source:    "192.0.2.10",
		Board:     1,
		PON:       1,
		OnuID:     1,
		EventType: "LOS",
		Status:    "offline",
	}

	// Should not panic even when server is unreachable
	client.Send(event)
}

func TestWebhookSend_Status201Accepted(t *testing.T) {
	var requestCount int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&requestCount, 1)
		w.WriteHeader(http.StatusCreated) // 201 is still 2xx success
	}))
	defer server.Close()

	client := NewWebhookClient(server.URL, 3, 5, nil)

	event := model.TrapEvent{
		Timestamp: time.Now(),
		Source:    "192.0.2.10",
		Board:     1,
		PON:       1,
		OnuID:     1,
		EventType: "PowerOff",
		Status:    "offline",
	}

	client.Send(event)

	if count := atomic.LoadInt32(&requestCount); count != 1 {
		t.Errorf("expected 1 request (201 is success), got %d", count)
	}
}

func TestWebhookSend_DoesNotLogCredential(t *testing.T) {
	const credential = "bot123:CREDENTIAL"
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer ok.Close()
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }))
	defer failing.Close()
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()

	for name, base := range map[string]string{"success": ok.URL, "non-2xx": failing.URL, "network error": closed.URL} {
		t.Run(name, func(t *testing.T) {
			core, logs := observer.New(zap.DebugLevel)
			defer logger.SetForTest(zap.New(core))()

			NewWebhookClient(base+"/"+credential+"/sendMessage", 0, 5, nil).Send(model.TrapEvent{EventType: "LOS"})

			if logs.Len() == 0 {
				t.Fatal("expected log entries")
			}
			for _, entry := range logs.All() {
				if fields := fmt.Sprint(entry.ContextMap()); strings.Contains(fields, credential) {
					t.Errorf("%s logs the webhook credential: %s", entry.Message, fields)
				}
			}
		})
	}
}

func TestRedactURL(t *testing.T) {
	for raw, want := range map[string]string{
		"https://api.telegram.org/bot1:abc/sendMessage": "https://api.telegram.org",
		"https://user:pass@example.com:8443/hook?key=1": "https://example.com:8443",
		"://bad":   "[redacted]",
		"/no-host": "[redacted]",
	} {
		if got := redactURL(raw); got != want {
			t.Errorf("redactURL(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestWithoutURL_KeepsOtherErrors(t *testing.T) {
	err := errors.New("plain")
	if got := withoutURL(err); got != err {
		t.Errorf("withoutURL changed a non-URL error: %v", got)
	}
}

func TestWebhookSend_NonRetryable4xx_LogsRedactedAndIncrementsMetric(t *testing.T) {
	const (
		pathSecret  = "bot123:PATH_SECRET"
		querySecret = "QUERY_SECRET"
	)

	for _, status := range []int{
		http.StatusBadRequest,
		http.StatusUnauthorized,
		http.StatusForbidden,
		http.StatusNotFound,
	} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			var attempts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				attempts.Add(1)
				w.WriteHeader(status)
			}))
			defer server.Close()

			core, logs := observer.New(zap.DebugLevel)
			defer logger.SetForTest(zap.New(core))()

			statusLabel := strconv.Itoa(status)
			before := testutil.ToFloat64(metrics.WebhookRejectedTotal.WithLabelValues(statusLabel))

			rawURL := server.URL + "/" + pathSecret + "/sendMessage?token=" + querySecret
			NewWebhookClient(rawURL, 3, 5, nil).Send(model.TrapEvent{EventType: "LOS"})

			if got := attempts.Load(); got != 1 {
				t.Errorf("non-retryable %d should not retry: got %d attempts, want 1", status, got)
			}

			after := testutil.ToFloat64(metrics.WebhookRejectedTotal.WithLabelValues(statusLabel))
			if after != before+1 {
				t.Errorf("snmp_webhook_rejected_total{status=%q} = %v, want %v", statusLabel, after, before+1)
			}

			rejectedLogs := logs.FilterMessage("webhook_request_rejected")
			if rejectedLogs.Len() != 1 {
				t.Fatalf("expected 1 webhook_request_rejected log entry, got %d", rejectedLogs.Len())
			}
			fields := rejectedLogs.All()[0].ContextMap()
			if fields["url"] != server.URL {
				t.Errorf("logged url = %v, want %q", fields["url"], server.URL)
			}
			for _, entry := range logs.All() {
				text := fmt.Sprint(entry.ContextMap())
				if strings.Contains(text, pathSecret) || strings.Contains(text, querySecret) || strings.Contains(text, "token=") {
					t.Errorf("%s leaked secret or query string: %s", entry.Message, text)
				}
			}
		})
	}
}

func TestWebhookSend_RetryableStatus_DoesNotIncrementRejectedMetric(t *testing.T) {
	for _, status := range []int{
		http.StatusRequestTimeout,
		http.StatusTooManyRequests,
		http.StatusInternalServerError,
	} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(status)
			}))
			defer server.Close()

			statusLabel := strconv.Itoa(status)
			before := testutil.ToFloat64(metrics.WebhookRejectedTotal.WithLabelValues(statusLabel))

			NewWebhookClient(server.URL, 0, 5, nil).Send(model.TrapEvent{EventType: "LOS"})

			after := testutil.ToFloat64(metrics.WebhookRejectedTotal.WithLabelValues(statusLabel))
			if after != before {
				t.Errorf("retryable status %d incremented rejected metric: before=%v after=%v", status, before, after)
			}
		})
	}
}

func TestWebhookSendOnce_SingleAttemptAndContextTimeout(t *testing.T) {
	t.Run("no retry on 500", func(t *testing.T) {
		var attempts atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			attempts.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer server.Close()

		client := NewWebhookClient(server.URL, 5, 10, nil)
		err := client.SendOnce(context.Background(), model.TrapEvent{EventType: "test"})
		if err == nil {
			t.Fatal("expected error on 500 response")
		}
		if got := attempts.Load(); got != 1 {
			t.Errorf("SendOnce made %d attempts, want 1", got)
		}
	})

	t.Run("honors context deadline", func(t *testing.T) {
		release := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}))
		defer server.Close()
		defer close(release)

		client := NewWebhookClient(server.URL, 5, 60, nil)
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()

		err := client.SendOnce(ctx, model.TrapEvent{EventType: "test"})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("SendOnce error = %v, want context.DeadlineExceeded", err)
		}
	})

	t.Run("format failure is returned", func(t *testing.T) {
		client := NewWebhookClient("http://127.0.0.1:1", 3, 5, &failingFormatter{})
		err := client.SendOnce(context.Background(), model.TrapEvent{EventType: "test"})
		if err == nil || !strings.Contains(err.Error(), "format webhook payload") {
			t.Errorf("SendOnce error = %v, want a format error", err)
		}
	})

	t.Run("invalid URL returns redacted error", func(t *testing.T) {
		client := NewWebhookClient("://bad-url/secret?k=1", 3, 5, nil)
		err := client.SendOnce(context.Background(), model.TrapEvent{EventType: "test"})
		if err == nil {
			t.Fatal("expected error for invalid URL")
		}
		if strings.Contains(err.Error(), "secret") {
			t.Errorf("error leaked secret: %v", err)
		}
	})
}
