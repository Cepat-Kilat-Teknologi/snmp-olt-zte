package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
)

func TestNew(t *testing.T) {
	app := New()

	if app == nil {
		t.Fatal("Expected non-nil app instance")
	}

	if app.router != nil {
		t.Error("Expected router to be nil before Start is called")
	}
}

func TestNew_ReturnsAppStruct(t *testing.T) {
	app1 := New()
	app2 := New()

	if app1 == nil || app2 == nil {
		t.Error("Expected both app instances to be non-nil")
	}

	if app1 == app2 {
		t.Error("Expected different app instances")
	}
}

func TestApp_Start_MissingConfig(t *testing.T) {
	t.Setenv("SNMP_HOST", "")
	t.Setenv("SNMP_COMMUNITY", "")

	app := New()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	err := app.Start(ctx)
	if err == nil {
		t.Error("Expected error for missing SNMP config")
	}
}

// TestApp_Start_MalformedTrustedProxies checks that a typo in
// RATE_LIMIT_TRUSTED_PROXIES stops startup before any connection is made.
func TestApp_Start_MalformedTrustedProxies(t *testing.T) {
	t.Setenv("SNMP_HOST", "10.0.0.1")
	t.Setenv("SNMP_COMMUNITY", "public")
	t.Setenv("RATE_LIMIT_TRUSTED_PROXIES", "10.0.0.0/33")

	err := New().Start(context.Background())
	if err == nil || !strings.Contains(err.Error(), "RATE_LIMIT_TRUSTED_PROXIES") {
		t.Fatalf("Start() error = %v, want RATE_LIMIT_TRUSTED_PROXIES error", err)
	}
}

func TestApp_Start_MalformedTrapAllowedSources(t *testing.T) {
	t.Setenv("SNMP_HOST", "192.0.2.1")
	t.Setenv("SNMP_COMMUNITY", "public")
	t.Setenv("TRAP_ALLOWED_SOURCES", "192.0.2.0/33")

	err := New().Start(context.Background())
	if err == nil || !strings.Contains(err.Error(), "TRAP_ALLOWED_SOURCES") {
		t.Fatalf("Start() error = %v, want TRAP_ALLOWED_SOURCES error", err)
	}
}

func TestWaitTrapListener(t *testing.T) {
	t.Run("ready", func(t *testing.T) {
		listening := make(chan bool, 1)
		listening <- true
		errCh := make(chan error, 1)

		if err := waitTrapListener(context.Background(), listening, errCh, time.Second); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("start error", func(t *testing.T) {
		listening := make(chan bool)
		errCh := make(chan error, 1)
		wantErr := errors.New("address already in use")
		errCh <- wantErr

		err := waitTrapListener(context.Background(), listening, errCh, time.Second)
		if !errors.Is(err, wantErr) {
			t.Fatalf("got %v, want wrapped %v", err, wantErr)
		}
	})

	t.Run("start returned nil early", func(t *testing.T) {
		listening := make(chan bool)
		errCh := make(chan error, 1)
		errCh <- nil

		err := waitTrapListener(context.Background(), listening, errCh, time.Second)
		if err == nil {
			t.Fatal("expected error when listener exits before ready")
		}
	})

	t.Run("context canceled", func(t *testing.T) {
		listening := make(chan bool)
		errCh := make(chan error)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		err := waitTrapListener(ctx, listening, errCh, time.Second)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want context.Canceled", err)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		listening := make(chan bool)
		errCh := make(chan error)

		err := waitTrapListener(context.Background(), listening, errCh, time.Millisecond)
		if err == nil || !strings.Contains(err.Error(), "not ready") {
			t.Fatalf("got %v, want timeout error", err)
		}
	})
}

func TestApp_Start_TrapBindFailureContinuesHTTP(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("Failed to start miniredis: %v", err)
	}
	defer mr.Close()

	snmpUDP, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Failed to start SNMP UDP listener: %v", err)
	}
	defer func() { _ = snmpUDP.Close() }()
	snmpPort := snmpUDP.LocalAddr().(*net.UDPAddr).Port

	// Same network and address as the trap listener, so its bind fails on every OS.
	occupiedTrap, err := net.ListenPacket("udp", "0.0.0.0:0")
	if err != nil {
		t.Fatalf("Failed to occupy trap UDP port: %v", err)
	}
	defer func() { _ = occupiedTrap.Close() }()
	trapPort := occupiedTrap.LocalAddr().(*net.UDPAddr).Port

	httpLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Failed to reserve HTTP port: %v", err)
	}
	httpPort := httpLn.Addr().(*net.TCPAddr).Port
	_ = httpLn.Close()

	t.Setenv("SNMP_HOST", "127.0.0.1")
	t.Setenv("SNMP_COMMUNITY", "public")
	t.Setenv("SNMP_PORT", strconv.Itoa(snmpPort))
	t.Setenv("REDIS_HOST", mr.Host())
	t.Setenv("REDIS_PORT", mr.Port())
	t.Setenv("REDIS_PASSWORD", "")
	t.Setenv("SERVER_PORT", strconv.Itoa(httpPort))
	t.Setenv("TRAP_ENABLED", "true")
	t.Setenv("TRAP_PORT", strconv.Itoa(trapPort))
	t.Setenv("CACHE_PREWARM", "false")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	startDone := make(chan error, 1)
	go func() {
		startDone <- New().Start(ctx)
	}()

	// Verify HTTP server comes up despite trap listener bind failure.
	client := &http.Client{Timeout: 200 * time.Millisecond}
	healthURL := fmt.Sprintf("http://127.0.0.1:%d/healthz", httpPort)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.After(5 * time.Second)
	for {
		resp, reqErr := client.Get(healthURL)
		if reqErr == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		select {
		case err := <-startDone:
			t.Fatalf("app.Start exited early: %v", err)
		case <-deadline:
			t.Fatal("HTTP server did not become ready after trap bind failure")
		case <-ticker.C:
		}
	}

	cancel()
	select {
	case err := <-startDone:
		if err != nil {
			t.Fatalf("app.Start returned error on shutdown: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("app.Start did not shut down within deadline")
	}
}

func TestApp_Start_MalformedSNMPTestAllowedCIDRs(t *testing.T) {
	t.Setenv("SNMP_HOST", "192.0.2.1")
	t.Setenv("SNMP_COMMUNITY", "public")
	t.Setenv("SNMP_TEST_ALLOWED_CIDRS", "192.0.2.0/33")

	err := New().Start(context.Background())
	if err == nil || !strings.Contains(err.Error(), "SNMP_TEST_ALLOWED_CIDRS") {
		t.Fatalf("Start() error = %v, want SNMP_TEST_ALLOWED_CIDRS error", err)
	}
}

func TestApp_Start_SNMPSetupFailure(t *testing.T) {
	// Use miniredis for a working Redis, but invalid SNMP host to trigger SNMP failure
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("Failed to start miniredis: %v", err)
	}
	defer mr.Close()

	t.Setenv("SNMP_HOST", "invalid-host-!@#")
	t.Setenv("SNMP_COMMUNITY", "public")
	t.Setenv("SNMP_PORT", "161")
	t.Setenv("REDIS_HOST", mr.Host())
	t.Setenv("REDIS_PORT", mr.Port())
	t.Setenv("REDIS_PASSWORD", "")

	app := New()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Covers: config OK → Redis init → Redis ping SUCCESS → Redis close →
	// SNMP setup FAILURE → return err
	err = app.Start(ctx)
	if err == nil {
		t.Error("Expected error for invalid SNMP host")
	}
}

func TestApp_Start_RedisPingFailure(t *testing.T) {
	// Start miniredis then close it before app.Start to trigger ping failure
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("Failed to start miniredis: %v", err)
	}
	host, port := mr.Host(), mr.Port()
	mr.Close() // Close before Start — ping will fail

	// Start UDP listener for SNMP
	udpListener, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Failed to start UDP listener: %v", err)
	}
	defer func() { _ = udpListener.Close() }()
	snmpAddr := udpListener.LocalAddr().(*net.UDPAddr)

	t.Setenv("SNMP_HOST", "127.0.0.1")
	t.Setenv("SNMP_COMMUNITY", "public")
	t.Setenv("SNMP_PORT", strconv.Itoa(snmpAddr.Port))
	t.Setenv("REDIS_HOST", host)
	t.Setenv("REDIS_PORT", port)
	t.Setenv("REDIS_PASSWORD", "")
	t.Setenv("CACHE_PREWARM", "false")

	app := New()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(300 * time.Millisecond)
		cancel()
	}()

	// Covers: config OK → Redis init → Redis ping FAILURE (non-fatal) →
	// SNMP connect OK → server start → cancel → shutdown
	_ = app.Start(ctx)
}

func TestApp_Start_WithTrapEnabled(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("Failed to start miniredis: %v", err)
	}
	defer mr.Close()

	udpListener, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Failed to start UDP listener: %v", err)
	}
	defer func() { _ = udpListener.Close() }()
	snmpAddr := udpListener.LocalAddr().(*net.UDPAddr)

	t.Setenv("SNMP_HOST", "127.0.0.1")
	t.Setenv("SNMP_COMMUNITY", "public")
	t.Setenv("SNMP_PORT", strconv.Itoa(snmpAddr.Port))
	t.Setenv("REDIS_HOST", mr.Host())
	t.Setenv("REDIS_PORT", mr.Port())
	t.Setenv("REDIS_PASSWORD", "")
	t.Setenv("TRAP_ENABLED", "true")
	t.Setenv("TRAP_PORT", "0")
	t.Setenv("TRAP_WEBHOOK_URL", "http://localhost:19999/test")
	t.Setenv("POWER_MONITOR_ENABLED", "false")
	t.Setenv("CACHE_PREWARM", "false")

	app := New()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(500 * time.Millisecond)
		cancel()
	}()

	_ = app.Start(ctx)
}

func TestApp_Start_WithTrapAndPowerMonitor(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("Failed to start miniredis: %v", err)
	}
	defer mr.Close()

	udpListener, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Failed to start UDP listener: %v", err)
	}
	defer func() { _ = udpListener.Close() }()
	snmpAddr := udpListener.LocalAddr().(*net.UDPAddr)

	t.Setenv("SNMP_HOST", "127.0.0.1")
	t.Setenv("SNMP_COMMUNITY", "public")
	t.Setenv("SNMP_PORT", strconv.Itoa(snmpAddr.Port))
	t.Setenv("REDIS_HOST", mr.Host())
	t.Setenv("REDIS_PORT", mr.Port())
	t.Setenv("REDIS_PASSWORD", "")
	t.Setenv("TRAP_ENABLED", "true")
	t.Setenv("TRAP_PORT", "0")
	t.Setenv("TRAP_WEBHOOK_URL", "http://localhost:19999/test")
	t.Setenv("POWER_MONITOR_ENABLED", "true")
	t.Setenv("POWER_MONITOR_INTERVAL", "9999")
	t.Setenv("CACHE_PREWARM", "false")

	app := New()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(500 * time.Millisecond)
		cancel()
	}()

	_ = app.Start(ctx)
}

func TestApp_Start_WithTrapNoWebhook(t *testing.T) {
	// Test trap enabled but no webhook URL (covers the webhookClient == nil branch)
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("Failed to start miniredis: %v", err)
	}
	defer mr.Close()

	udpListener, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Failed to start UDP listener: %v", err)
	}
	defer func() { _ = udpListener.Close() }()
	snmpAddr := udpListener.LocalAddr().(*net.UDPAddr)

	t.Setenv("SNMP_HOST", "127.0.0.1")
	t.Setenv("SNMP_COMMUNITY", "public")
	t.Setenv("SNMP_PORT", strconv.Itoa(snmpAddr.Port))
	t.Setenv("REDIS_HOST", mr.Host())
	t.Setenv("REDIS_PORT", mr.Port())
	t.Setenv("REDIS_PASSWORD", "")
	t.Setenv("TRAP_ENABLED", "true")
	t.Setenv("TRAP_PORT", "0")
	t.Setenv("TRAP_WEBHOOK_URL", "")
	t.Setenv("POWER_MONITOR_ENABLED", "true")
	t.Setenv("CACHE_PREWARM", "false")

	app := New()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(500 * time.Millisecond)
		cancel()
	}()

	_ = app.Start(ctx)
}

func TestApp_Start_RedisCloseError(t *testing.T) {
	// Test that Redis close error is handled (covers defer close error branch)
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("Failed to start miniredis: %v", err)
	}

	udpListener, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Failed to start UDP listener: %v", err)
	}
	defer func() { _ = udpListener.Close() }()
	snmpAddr := udpListener.LocalAddr().(*net.UDPAddr)

	t.Setenv("SNMP_HOST", "127.0.0.1")
	t.Setenv("SNMP_COMMUNITY", "public")
	t.Setenv("SNMP_PORT", strconv.Itoa(snmpAddr.Port))
	t.Setenv("REDIS_HOST", mr.Host())
	t.Setenv("REDIS_PORT", mr.Port())
	t.Setenv("REDIS_PASSWORD", "")
	t.Setenv("SERVER_PORT", "0")
	t.Setenv("CACHE_PREWARM", "false")

	app := New()
	ctx, cancel := context.WithCancel(context.Background())

	go func() {
		time.Sleep(200 * time.Millisecond)
		// Close miniredis before app shutdown to trigger Redis close error
		mr.Close()
		cancel()
	}()

	_ = app.Start(ctx)
}

func TestApp_Start_FullLifecycle(t *testing.T) {
	// Use miniredis for Redis + local UDP listener for SNMP
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("Failed to start miniredis: %v", err)
	}
	defer mr.Close()

	// Start a local UDP listener to simulate SNMP agent
	udpListener, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Failed to start UDP listener: %v", err)
	}
	defer func() { _ = udpListener.Close() }()
	snmpAddr := udpListener.LocalAddr().(*net.UDPAddr)

	t.Setenv("SNMP_HOST", "127.0.0.1")
	t.Setenv("SNMP_COMMUNITY", "public")
	t.Setenv("SNMP_PORT", strconv.Itoa(snmpAddr.Port))
	t.Setenv("REDIS_HOST", mr.Host())
	t.Setenv("REDIS_PORT", mr.Port())
	t.Setenv("REDIS_PASSWORD", "")
	t.Setenv("CACHE_PREWARM", "false")
	// Don't set SERVER_PORT — let it fall back to default "8081" to cover that branch

	app := New()
	ctx, cancel := context.WithCancel(context.Background())

	// Cancel after short delay to trigger graceful shutdown
	go func() {
		time.Sleep(300 * time.Millisecond)
		cancel()
	}()

	// Covers full lifecycle: config → Redis init → Redis ping OK →
	// SNMP connect OK → repository init → handler init → router init →
	// server start → context cancel → graceful shutdown → Redis close → SNMP close
	_ = app.Start(ctx)
}
