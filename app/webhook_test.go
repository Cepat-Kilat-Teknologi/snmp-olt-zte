package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/trap"
)

func TestWebhookSource(t *testing.T) {
	t.Setenv("REGISTRY_URL", "")
	if got := webhookSource(); got != "env" {
		t.Errorf("webhookSource()=%q want env", got)
	}
	t.Setenv("REGISTRY_URL", "http://reg")
	if got := webhookSource(); got != "registry" {
		t.Errorf("webhookSource()=%q want registry", got)
	}
}

func TestSettingsKey(t *testing.T) {
	a := trap.WebhookSettings{Enabled: true, URL: "u", Type: "telegram", ChatID: "1", Retries: 3, Timeout: 9}
	b := a
	if settingsKey(a) != settingsKey(b) {
		t.Fatal("identical settings should produce identical keys")
	}
	b.URL = "v"
	if settingsKey(a) == settingsKey(b) {
		t.Fatal("different URL should change the key")
	}
}

func TestCurrentWebhookSettings_Env(t *testing.T) {
	t.Setenv("REGISTRY_URL", "")
	setWhEnv(trap.WebhookSettings{URL: "http://env", Enabled: true})
	got := currentWebhookSettings()
	if got.URL != "http://env" || !got.Enabled {
		t.Fatalf("env path: got %+v", got)
	}
}

func TestCurrentWebhookSettings_Registry(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"url":"http://reg","type":"discord","chat_id":"","enabled":true,"retries":2,"timeout":7}}`))
	}))
	defer srv.Close()
	t.Setenv("REGISTRY_URL", srv.URL)
	t.Setenv("REGISTRY_API_KEY", "")

	got := currentWebhookSettings()
	if got.URL != "http://reg" || got.Type != "discord" || !got.Enabled || got.Retries != 2 || got.Timeout != 7 {
		t.Fatalf("registry path: got %+v", got)
	}
}

func TestCurrentWebhookSettings_RegistryErrorFallsBackToEnv(t *testing.T) {
	t.Setenv("REGISTRY_URL", "http://127.0.0.1:1") // unreachable -> fetch error
	t.Setenv("REGISTRY_API_KEY", "")
	setWhEnv(trap.WebhookSettings{URL: "http://fallback", Enabled: false})

	got := currentWebhookSettings()
	if got.URL != "http://fallback" {
		t.Fatalf("expected env fallback on registry error, got %+v", got)
	}
}

func TestInitWebhook_EnvOnly(t *testing.T) {
	t.Setenv("REGISTRY_URL", "") // no refresher goroutine spawned
	t.Cleanup(initWebhook(trap.WebhookSettings{URL: "http://env", Enabled: true}))
	if getWhEnv().URL != "http://env" {
		t.Fatalf("initWebhook did not capture env settings: %+v", getWhEnv())
	}
}

func TestInitWebhook_RegistrySpawnsRefresher(t *testing.T) {
	// Registry returns a config that changes after the first poll so the refresher
	// loop hits its hot-swap branch.
	var n int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n++
		url := "http://reg-a"
		if n > 1 {
			url = "http://reg-b" // change -> triggers reload branch
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{"url": url, "enabled": true, "retries": 3, "timeout": 5},
		})
	}))
	defer srv.Close()

	t.Setenv("REGISTRY_URL", srv.URL)
	t.Setenv("REGISTRY_API_KEY", "")

	orig := getWebhookRefreshInterval()
	setWebhookRefreshInterval(10 * time.Millisecond)
	defer setWebhookRefreshInterval(orig)

	t.Cleanup(initWebhook(trap.WebhookSettings{URL: "http://env", Enabled: true}))

	// Give the refresher a few ticks to poll + hot-swap.
	deadline := time.After(2 * time.Second)
	for {
		if c := trap.ActiveWebhook(); c != nil {
			break
		}
		select {
		case <-deadline:
			t.Fatal("active webhook never installed by refresher path")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestWebhookTestHandler_Disabled(t *testing.T) {
	t.Setenv("REGISTRY_URL", "")
	setWhEnv(trap.WebhookSettings{URL: "", Enabled: false}) // BuildWebhookClient -> nil

	req := httptest.NewRequest("POST", "/api/v1/webhook/test", nil)
	rr := httptest.NewRecorder()
	webhookTestHandler(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("disabled webhook: status=%d want 400", rr.Code)
	}
}

func TestWebhookTestHandler_Sends(t *testing.T) {
	// Webhook target captures the test notification so the handler reaches its 200.
	hit := make(chan struct{}, 1)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		select {
		case hit <- struct{}{}:
		default:
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	t.Setenv("REGISTRY_URL", "")
	setWhEnv(trap.WebhookSettings{URL: target.URL, Type: "generic", Enabled: true, Retries: 1, Timeout: 2})

	req := httptest.NewRequest("POST", "/api/v1/webhook/test", nil)
	rr := httptest.NewRecorder()
	webhookTestHandler(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("enabled webhook: status=%d want 200", rr.Code)
	}
	if !strings.Contains(rr.Body.String(), "test notification sent") {
		t.Fatalf("unexpected body: %s", rr.Body.String())
	}
}

func TestWebhookNotifyHandler_Disabled(t *testing.T) {
	t.Setenv("REGISTRY_URL", "")
	setWhEnv(trap.WebhookSettings{URL: "", Enabled: false}) // BuildWebhookClient -> nil
	req := httptest.NewRequest("POST", "/api/v1/webhook/notify", strings.NewReader(`{"name":"X","description":"y","status":"error"}`))
	rr := httptest.NewRecorder()
	webhookNotifyHandler(rr, req)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "skipped") {
		t.Fatalf("disabled notify: status=%d body=%s", rr.Code, rr.Body.String())
	}
}

func TestWebhookNotifyHandler_Sends(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	t.Setenv("REGISTRY_URL", "")
	setWhEnv(trap.WebhookSettings{URL: target.URL, Type: "generic", Enabled: true, Retries: 1, Timeout: 2})

	// Empty body exercises the name/status default branches.
	req := httptest.NewRequest("POST", "/api/v1/webhook/notify", strings.NewReader(``))
	rr := httptest.NewRecorder()
	webhookNotifyHandler(rr, req)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "notification sent") {
		t.Fatalf("enabled notify: status=%d body=%s", rr.Code, rr.Body.String())
	}
}

func TestWebhookRefresher_HotReloadAndSteadyState(t *testing.T) {
	// No REGISTRY_URL -> currentWebhookSettings serves the env settings, which
	// this test flips to drive both loop branches: the steady-state `continue`
	// (key unchanged) and the hot-swap reload (key changed).
	t.Setenv("REGISTRY_URL", "")

	orig := getWebhookRefreshInterval()
	setWebhookRefreshInterval(5 * time.Millisecond)
	defer setWebhookRefreshInterval(orig)

	origEnv := getWhEnv()
	defer setWhEnv(origEnv)

	setWhEnv(trap.WebhookSettings{URL: "http://hook-a", Enabled: true, Retries: 1, Timeout: 1})
	before := trap.ActiveWebhook()

	go webhookRefresher(t.Context(), settingsKey(getWhEnv()))

	// A few unchanged ticks first (steady-state branch)...
	time.Sleep(25 * time.Millisecond)
	// ...then flip the settings so the reload branch installs a new client.
	setWhEnv(trap.WebhookSettings{URL: "http://hook-b", Enabled: true, Retries: 2, Timeout: 2})

	deadline := time.After(2 * time.Second)
	for {
		if c := trap.ActiveWebhook(); c != nil && c != before {
			return // hot-swap observed
		}
		select {
		case <-deadline:
			t.Fatal("refresher never hot-swapped the webhook client")
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func TestWebhookHandlers_SingleAttemptAndBoundedTimeout(t *testing.T) {
	handlers := map[string]struct {
		path    string
		handler http.HandlerFunc
	}{
		"test":   {path: "/api/v1/webhook/test", handler: webhookTestHandler},
		"notify": {path: "/api/v1/webhook/notify", handler: webhookNotifyHandler},
	}

	for name, h := range handlers {
		t.Run(name+"/no retry on 500", func(t *testing.T) {
			var attempts atomic.Int32
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				attempts.Add(1)
				w.WriteHeader(http.StatusInternalServerError)
			}))
			defer target.Close()

			t.Setenv("REGISTRY_URL", "")
			setWhEnv(trap.WebhookSettings{URL: target.URL, Type: "generic", Enabled: true, Retries: 5, Timeout: 10})

			req := httptest.NewRequest(http.MethodPost, h.path, nil)
			rr := httptest.NewRecorder()
			h.handler(rr, req)

			if rr.Code != http.StatusBadGateway {
				t.Fatalf("status = %d, want 502; body=%s", rr.Code, rr.Body.String())
			}
			if got := attempts.Load(); got != 1 {
				t.Fatalf("handler made %d attempts, want 1", got)
			}
		})

		t.Run(name+"/bounded by handler timeout", func(t *testing.T) {
			var attempts atomic.Int32
			release := make(chan struct{})
			target := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				select {
				case <-release:
				case <-r.Context().Done():
				}
			}))
			defer target.Close()
			defer close(release)

			origTimeout := getWebhookHandlerTimeout()
			setWebhookHandlerTimeout(50 * time.Millisecond)
			defer setWebhookHandlerTimeout(origTimeout)

			t.Setenv("REGISTRY_URL", "")
			setWhEnv(trap.WebhookSettings{URL: target.URL, Type: "generic", Enabled: true, Retries: 5, Timeout: 60})

			done := make(chan int, 1)
			go func() {
				req := httptest.NewRequest(http.MethodPost, h.path, nil)
				rr := httptest.NewRecorder()
				h.handler(rr, req)
				done <- rr.Code
			}()

			select {
			case code := <-done:
				if code != http.StatusBadGateway {
					t.Fatalf("status = %d, want 502", code)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("handler did not finish within bounded timeout")
			}
			if got := attempts.Load(); got != 1 {
				t.Fatalf("handler made %d attempts, want 1", got)
			}
		})
	}
}

func TestWebhookHandlers_JSONValidation(t *testing.T) {
	var hits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	t.Setenv("REGISTRY_URL", "")
	setWhEnv(trap.WebhookSettings{URL: target.URL, Type: "generic", Enabled: true, Retries: 1, Timeout: 2})

	invalidBodies := map[string]string{
		"malformed":  "{invalid",
		"wrong_type": `{"name": 123}`,
		"trailing":   `{"name":"ok"} trailing`,
	}

	for name, body := range invalidBodies {
		t.Run("notify/"+name, func(t *testing.T) {
			before := hits.Load()
			req := httptest.NewRequest(http.MethodPost, "/api/v1/webhook/notify", strings.NewReader(body))
			rr := httptest.NewRecorder()
			webhookNotifyHandler(rr, req)
			if rr.Code != http.StatusBadRequest {
				t.Fatalf("notify invalid JSON (%s): status = %d, want 400", name, rr.Code)
			}
			if hits.Load() != before {
				t.Fatalf("webhook target was called on invalid JSON")
			}
		})
	}

	for name, body := range map[string]string{
		"malformed": "{invalid",
		"trailing":  `{} trailing`,
	} {
		t.Run("test/"+name, func(t *testing.T) {
			before := hits.Load()
			req := httptest.NewRequest(http.MethodPost, "/api/v1/webhook/test", strings.NewReader(body))
			rr := httptest.NewRecorder()
			webhookTestHandler(rr, req)
			if rr.Code != http.StatusBadRequest {
				t.Fatalf("test invalid JSON (%s): status = %d, want 400", name, rr.Code)
			}
			if hits.Load() != before {
				t.Fatalf("webhook target was called on invalid JSON")
			}
		})
	}

	for name, body := range map[string]string{
		"empty":        "",
		"whitespace":   "   ",
		"empty_object": "{}",
	} {
		t.Run("notify/valid_"+name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/webhook/notify", strings.NewReader(body))
			rr := httptest.NewRecorder()
			webhookNotifyHandler(rr, req)
			if rr.Code != http.StatusOK {
				t.Fatalf("notify valid (%s): status = %d, want 200; body=%s", name, rr.Code, rr.Body.String())
			}
		})

		t.Run("test/valid_"+name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/webhook/test", strings.NewReader(body))
			rr := httptest.NewRecorder()
			webhookTestHandler(rr, req)
			if rr.Code != http.StatusOK {
				t.Fatalf("test valid (%s): status = %d, want 200; body=%s", name, rr.Code, rr.Body.String())
			}
		})
	}

	t.Run("nil_body", func(t *testing.T) {
		req := &http.Request{Method: http.MethodPost}
		rr := httptest.NewRecorder()
		webhookNotifyHandler(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("notify nil body: status = %d, want 200", rr.Code)
		}
	})
}
