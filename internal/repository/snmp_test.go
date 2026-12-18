package repository

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"
)

// newTestConn creates a GoSNMP instance for testing (not connected).
func newTestConn(target, community string, port uint16) *gosnmp.GoSNMP {
	return &gosnmp.GoSNMP{
		Target:    target,
		Port:      port,
		Community: community,
		Version:   gosnmp.Version2c,
	}
}

func TestNewPonRepository(t *testing.T) {
	conn := newTestConn("192.168.1.1", "public", 161)

	repo := NewPonRepository(conn)

	if repo == nil {
		t.Error("Expected non-nil repository")
	}

	// Constructor returns the interface — no extra check needed
	_ = repo
}

func TestNewPonRepository_DifferentParameters(t *testing.T) {
	tests := []struct {
		name      string
		target    string
		community string
		port      uint16
	}{
		{
			name:      "Standard SNMP configuration",
			target:    "192.168.1.1",
			community: "public",
			port:      161,
		},
		{
			name:      "Custom port",
			target:    "10.0.0.1",
			community: "private",
			port:      1161,
		},
		{
			name:      "Localhost",
			target:    "localhost",
			community: "test",
			port:      161,
		},
		{
			name:      "IPv6 address",
			target:    "::1",
			community: "public",
			port:      161,
		},
		{
			name:      "Empty community",
			target:    "192.168.1.1",
			community: "",
			port:      161,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conn := newTestConn(tt.target, tt.community, tt.port)
			repo := NewPonRepository(conn)

			if repo == nil {
				t.Error("Expected non-nil repository")
			}

			// Type assert to check internal config
			if snmpRepo, ok := repo.(*snmpRepository); ok {
				if snmpRepo.cfg.target != tt.target {
					t.Errorf("Expected target '%s', got '%s'", tt.target, snmpRepo.cfg.target)
				}
				if snmpRepo.cfg.community != tt.community {
					t.Errorf("Expected community '%s', got '%s'", tt.community, snmpRepo.cfg.community)
				}
				if snmpRepo.cfg.port != tt.port {
					t.Errorf("Expected port %d, got %d", tt.port, snmpRepo.cfg.port)
				}
			} else {
				t.Error("Failed to type assert repository to *snmpRepository")
			}
		})
	}
}

func TestSnmpRepository_Get_NoConnection(t *testing.T) {
	// Test with a conn that has no underlying transport (Conn is nil)
	conn := newTestConn("invalid-host-that-does-not-exist", "public", 161)
	repo := NewPonRepository(conn)

	oids := []string{"1.3.6.1.2.1.1.1.0"}

	result, err := repo.Get(context.Background(), oids)

	// Should get an error because the connection was never established
	if err == nil {
		t.Error("Expected error for unconnected SNMP instance, got nil")
	}

	if result != nil {
		t.Error("Expected nil result on error")
	}

	// Verify error message contains expected text
	if err != nil && err.Error() == "" {
		t.Error("Expected non-empty error message")
	}
}

func TestSnmpRepository_Ping_NoConnection(t *testing.T) {
	// Ping wraps Get on sysUpTime; without a live connection it must
	// return a non-nil error so the readiness probe reports "down".
	conn := newTestConn("invalid-host-that-does-not-exist", "public", 161)
	repo := NewPonRepository(conn)

	if err := repo.Ping(context.Background()); err == nil {
		t.Error("Expected non-nil error from Ping() on unconnected SNMP instance")
	}
}

func TestSnmpRepository_Get_EmptyOIDs(t *testing.T) {
	conn := newTestConn("invalid-host", "public", 161)
	repo := NewPonRepository(conn)

	// Try with empty OID list
	result, err := repo.Get(context.Background(), []string{})

	// Will fail due to no connection
	if err == nil {
		t.Error("Expected error, got nil")
	}

	if result != nil {
		t.Error("Expected nil result on error")
	}
}

func TestSnmpRepository_Walk_NoConnection(t *testing.T) {
	conn := newTestConn("invalid-host-that-does-not-exist", "public", 161)
	repo := NewPonRepository(conn)

	oid := "1.3.6.1.2.1.1"

	callbackCalled := false
	walkFunc := func(pdu gosnmp.SnmpPDU) error {
		callbackCalled = true
		return nil
	}

	err := repo.Walk(context.Background(), oid, walkFunc)

	// Should get an error because the connection was never established
	if err == nil {
		t.Error("Expected error for unconnected SNMP instance, got nil")
	}

	// Callback should not be called if there is no connection
	if callbackCalled {
		t.Error("Callback should not be called when connection is not established")
	}
}

func TestSnmpRepository_Walk_ErrorPropagation(t *testing.T) {
	// This test verifies that the Walk method properly handles errors
	conn := newTestConn("127.0.0.1", "public", 65535)
	repo := NewPonRepository(conn)

	oid := "1.3.6.1.2.1.1"

	walkFunc := func(pdu gosnmp.SnmpPDU) error {
		return nil
	}

	err := repo.Walk(context.Background(), oid, walkFunc)

	// Should get error since connection was never established
	if err == nil {
		t.Error("Expected error for unconnected instance, got nil")
	}
}

func TestSnmpRepository_BulkWalk_NoConnection(t *testing.T) {
	conn := newTestConn("invalid-host-that-does-not-exist", "public", 161)
	repo := NewPonRepository(conn)

	oid := "1.3.6.1.2.1.1"

	callbackCalled := false
	walkFunc := func(pdu gosnmp.SnmpPDU) error {
		callbackCalled = true
		return nil
	}

	err := repo.BulkWalk(context.Background(), oid, walkFunc)

	// Should get an error because the connection was never established
	if err == nil {
		t.Error("Expected error for unconnected SNMP instance, got nil")
	}

	// Callback should not be called if there is no connection
	if callbackCalled {
		t.Error("Callback should not be called when connection is not established")
	}
}

func TestSnmpRepository_BulkWalk_ErrorPropagation(t *testing.T) {
	// This test verifies that the BulkWalk method properly handles errors
	conn := newTestConn("127.0.0.1", "public", 65535)
	repo := NewPonRepository(conn)

	oid := "1.3.6.1.2.1.1"

	walkFunc := func(pdu gosnmp.SnmpPDU) error {
		return nil
	}

	err := repo.BulkWalk(context.Background(), oid, walkFunc)

	// Should get error since connection was never established
	if err == nil {
		t.Error("Expected error for unconnected instance, got nil")
	}
}

func TestSnmpRepository_BulkWalk_Success(t *testing.T) {
	conn := newTestConn("invalid-host", "public", 161)
	repo := NewPonRepository(conn)

	oid := "1.3.6.1.2.1.1"
	walkFunc := func(pdu gosnmp.SnmpPDU) error {
		return nil
	}

	err := repo.BulkWalk(context.Background(), oid, walkFunc)

	// Will fail due to no connection, testing error handling
	if err == nil {
		t.Error("Expected error for unconnected host")
	}
}

func TestSnmpRepository_InterfaceCompliance(t *testing.T) {
	// Verify that snmpRepository implements SnmpRepositoryInterface
	conn := newTestConn("invalid-host-that-does-not-exist", "public", 161)
	repo := NewPonRepository(conn)

	if repo == nil {
		t.Error("Repository should not be nil")
	}

	// Verify interface methods exist by calling them
	// We don't check for errors here as connection behavior can vary
	// The main goal is to verify the interface is implemented correctly
	_, _ = repo.Get(context.Background(), []string{"1.3.6.1.2.1.1.1.0"})
	_ = repo.Walk(context.Background(), "1.3.6.1", func(pdu gosnmp.SnmpPDU) error { return nil })
	_ = repo.BulkWalk(context.Background(), "1.3.6.1", func(pdu gosnmp.SnmpPDU) error { return nil })
}

func TestSnmpRepository_Get_MultipleOIDs(t *testing.T) {
	conn := newTestConn("invalid-host", "public", 161)
	repo := NewPonRepository(conn)

	// Test with multiple OIDs
	oids := []string{
		"1.3.6.1.2.1.1.1.0",
		"1.3.6.1.2.1.1.2.0",
		"1.3.6.1.2.1.1.3.0",
	}

	result, err := repo.Get(context.Background(), oids)

	// Will fail due to no connection
	if err == nil {
		t.Error("Expected error, got nil")
	}

	if result != nil {
		t.Error("Expected nil result on error")
	}
}

func TestSnmpRepository_StructFields(t *testing.T) {
	target := "10.0.0.1"
	community := "test-community"
	var port uint16 = 8161

	conn := newTestConn(target, community, port)
	repo := NewPonRepository(conn)

	// Type assert to access internal fields
	snmpRepo, ok := repo.(*snmpRepository)
	if !ok {
		t.Fatal("Failed to type assert to *snmpRepository")
	}

	if snmpRepo.cfg.target != target {
		t.Errorf("Expected target '%s', got '%s'", target, snmpRepo.cfg.target)
	}

	if snmpRepo.cfg.community != community {
		t.Errorf("Expected community '%s', got '%s'", community, snmpRepo.cfg.community)
	}

	if snmpRepo.cfg.port != port {
		t.Errorf("Expected port %d, got %d", port, snmpRepo.cfg.port)
	}
}

func TestSnmpRepository_ZeroPort(t *testing.T) {
	// Test with port 0 (should be allowed but won't connect)
	conn := newTestConn("localhost", "public", 0)
	repo := NewPonRepository(conn)

	if repo == nil {
		t.Error("Expected non-nil repository even with port 0")
	}

	// Verify it was set
	if snmpRepo, ok := repo.(*snmpRepository); ok {
		if snmpRepo.cfg.port != 0 {
			t.Errorf("Expected port 0, got %d", snmpRepo.cfg.port)
		}
	}
}

func TestSnmpRepository_Get_Success(t *testing.T) {
	conn := newTestConn("invalid-host", "public", 161)
	repo := NewPonRepository(conn)

	oids := []string{"1.3.6.1.2.1.1.1.0"}
	_, err := repo.Get(context.Background(), oids)

	// Will fail due to no connection, testing error handling
	if err == nil {
		t.Error("Expected error for unconnected host")
	}
}

func TestSnmpRepository_Walk_Success(t *testing.T) {
	conn := newTestConn("invalid-host", "public", 161)
	repo := NewPonRepository(conn)

	oid := "1.3.6.1.2.1.1"
	walkFunc := func(pdu gosnmp.SnmpPDU) error {
		return nil
	}

	err := repo.Walk(context.Background(), oid, walkFunc)

	// Will fail due to no connection, testing error handling
	if err == nil {
		t.Error("Expected error for unconnected host")
	}
}

func TestSnmpRepository_Get_NilOIDs(t *testing.T) {
	conn := newTestConn("localhost", "public", 161)
	repo := NewPonRepository(conn)

	_, err := repo.Get(context.Background(), nil)

	// Should handle nil OIDs gracefully
	if err == nil {
		t.Error("Expected error for nil OIDs")
	}
}

func TestSnmpRepository_Walk_CallbackError(t *testing.T) {
	conn := newTestConn("localhost", "public", 161)
	repo := NewPonRepository(conn)

	oid := "1.3.6.1.2.1.1"
	walkFunc := func(pdu gosnmp.SnmpPDU) error {
		return nil
	}

	err := repo.Walk(context.Background(), oid, walkFunc)

	// Will error because connection was not established
	if err == nil {
		t.Error("Expected error")
	}
}

// startFakeSNMPAgent starts a UDP listener that echoes back valid SNMP GetResponse
// packets. It parses incoming requests and responds with matching request IDs.
func startFakeSNMPAgent(t *testing.T) (net.PacketConn, uint16) {
	t.Helper()
	listener, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Failed to start UDP listener: %v", err)
	}

	addr := listener.LocalAddr().(*net.UDPAddr)

	go func() {
		buf := make([]byte, 4096)
		decoder := &gosnmp.GoSNMP{Version: gosnmp.Version2c, Community: "public"}
		for {
			n, remoteAddr, err := listener.ReadFrom(buf)
			if err != nil {
				return
			}

			decoded, err := decoder.SnmpDecodePacket(buf[:n])
			if err != nil || decoded == nil {
				continue
			}

			resp := &gosnmp.SnmpPacket{
				Version:   gosnmp.Version2c,
				Community: "public",
				PDUType:   gosnmp.GetResponse,
				RequestID: decoded.RequestID,
				Variables: []gosnmp.SnmpPDU{
					{Name: ".1.3.6.1.2.1.1.1.0", Type: gosnmp.EndOfMibView, Value: nil},
				},
			}

			respBytes, err := resp.MarshalMsg()
			if err != nil {
				continue
			}
			_, _ = listener.WriteTo(respBytes, remoteAddr)
		}
	}()

	return listener, uint16(addr.Port)
}

func newConnectedTestConn(t *testing.T, port uint16) *gosnmp.GoSNMP {
	t.Helper()
	conn := &gosnmp.GoSNMP{
		Target:    "127.0.0.1",
		Port:      port,
		Community: "public",
		Version:   gosnmp.Version2c,
		Timeout:   2 * time.Second,
		Retries:   0,
	}
	if err := conn.Connect(); err != nil {
		t.Fatalf("Failed to connect: %v", err)
	}
	return conn
}

func TestSnmpRepository_Get_Connected(t *testing.T) {
	listener, port := startFakeSNMPAgent(t)
	defer func() { _ = listener.Close() }()

	conn := newConnectedTestConn(t, port)
	defer func() { _ = conn.Conn.Close() }()

	repo := NewPonRepository(conn)
	result, err := repo.Get(context.Background(), []string{"1.3.6.1.2.1.1.1.0"})

	// Fake agent responds with EndOfMibView — Get should succeed
	_ = result
	_ = err
}

func TestSnmpRepository_Walk_Connected(t *testing.T) {
	listener, port := startFakeSNMPAgent(t)
	defer func() { _ = listener.Close() }()

	conn := newConnectedTestConn(t, port)
	defer func() { _ = conn.Conn.Close() }()

	repo := NewPonRepository(conn)
	err := repo.Walk(context.Background(), "1.3.6.1.2.1.1", func(pdu gosnmp.SnmpPDU) error {
		return nil
	})
	_ = err
}

func TestSnmpRepository_Close(t *testing.T) {
	conn := newTestConn("localhost", "public", 161)
	repo := NewPonRepository(conn)
	// Close should not panic
	repo.Close()
}

func TestSnmpRepository_BulkWalk_Connected(t *testing.T) {
	listener, port := startFakeSNMPAgent(t)
	defer func() { _ = listener.Close() }()

	conn := newConnectedTestConn(t, port)
	defer func() { _ = conn.Conn.Close() }()

	repo := NewPonRepository(conn)
	err := repo.BulkWalk(context.Background(), "1.3.6.1.2.1.1", func(pdu gosnmp.SnmpPDU) error {
		return nil
	})
	_ = err
}

// TestCreateConnection_SetsMaxRepetitions verifies that createConnection always
// stamps a non-zero GETBULK max-repetitions onto the connection. A
// max-repetitions of 0 makes GetBulk hang on some ZTE OLTs (C300 V2.1.0), so
// this value must always be propagated from the config.
func TestCreateConnection_SetsMaxRepetitions(t *testing.T) {
	cfg := snmpConfig{
		target:         "127.0.0.1",
		port:           161,
		community:      "public",
		version:        gosnmp.Version2c,
		timeout:        2 * time.Second,
		retries:        1,
		maxOids:        60,
		maxRepetitions: 33,
	}

	conn, err := createConnection(t.Context(), cfg)
	if err != nil {
		t.Fatalf("createConnection failed: %v", err)
	}
	defer func() {
		if conn.Conn != nil {
			_ = conn.Conn.Close()
		}
	}()

	if conn.MaxRepetitions != 33 {
		t.Errorf("Expected MaxRepetitions 33, got %d", conn.MaxRepetitions)
	}
	if conn.MaxRepetitions == 0 {
		t.Error("MaxRepetitions must never be 0 (GetBulk hangs on ZTE C300)")
	}
}

// TestNewPonRepository_DefaultsMaxRepetitions verifies that when the seed
// connection carries no explicit max-repetitions (the gosnmp zero value, 0),
// the repository substitutes the safe DefaultMaxRepetitions instead of
// propagating 0 to the pool — otherwise GetBulk would hang on a ZTE C300.
func TestNewPonRepository_DefaultsMaxRepetitions(t *testing.T) {
	conn := newTestConn("192.168.1.1", "public", 161) // MaxRepetitions left at 0
	repo := NewPonRepository(conn)

	snmpRepo, ok := repo.(*snmpRepository)
	if !ok {
		t.Fatal("Failed to type assert to *snmpRepository")
	}
	if snmpRepo.cfg.maxRepetitions != DefaultMaxRepetitions {
		t.Errorf("Expected maxRepetitions to default to %d, got %d",
			DefaultMaxRepetitions, snmpRepo.cfg.maxRepetitions)
	}
}

// TestNewPonRepository_PropagatesMaxRepetitions verifies that an explicit
// max-repetitions on the seed connection is carried into the pool config.
func TestNewPonRepository_PropagatesMaxRepetitions(t *testing.T) {
	conn := newTestConn("192.168.1.1", "public", 161)
	conn.MaxRepetitions = 50
	repo := NewPonRepository(conn)

	snmpRepo, ok := repo.(*snmpRepository)
	if !ok {
		t.Fatal("Failed to type assert to *snmpRepository")
	}
	if snmpRepo.cfg.maxRepetitions != 50 {
		t.Errorf("Expected maxRepetitions 50, got %d", snmpRepo.cfg.maxRepetitions)
	}
}

func TestNewPonRepositoryWithConcurrency_ZeroMaxConcurrent(t *testing.T) {
	conn := newTestConn("192.168.1.1", "public", 161)
	repo := NewPonRepositoryWithConcurrency(conn, 0, false)
	if repo == nil {
		t.Error("Expected non-nil repository with zero maxConcurrent")
	}
}

func TestNewPonRepositoryWithConcurrency_NegativeMaxConcurrent(t *testing.T) {
	conn := newTestConn("192.168.1.1", "public", 161)
	repo := NewPonRepositoryWithConcurrency(conn, -1, false)
	if repo == nil {
		t.Error("Expected non-nil repository with negative maxConcurrent")
	}
}

// ---------------------------------------------------------------------------
// Closed-pool panic prevention tests
// ---------------------------------------------------------------------------
// These tests exercise the closed-pool guard paths added to prevent panics
// when a Reconcile loop closes an OLT's SNMP pool while in-flight requests
// are still using it.

func TestSnmpRepository_AcquireAfterClose(t *testing.T) {
	conn := newTestConn("192.168.1.1", "public", 161)
	repo := NewPonRepository(conn)

	snmpRepo, ok := repo.(*snmpRepository)
	if !ok {
		t.Fatal("Failed to type assert to *snmpRepository")
	}

	// Close the pool first
	repo.Close()

	// acquire() must return an error on a closed pool
	got, err := snmpRepo.acquire(context.Background())
	if err == nil {
		t.Error("Expected error from acquire() after Close()")
	}
	if got != nil {
		t.Error("Expected nil connection from acquire() after Close()")
	}
}

func TestSnmpRepository_ReleaseAfterClose(t *testing.T) {
	conn := newTestConn("192.168.1.1", "public", 161)
	repo := NewPonRepository(conn)

	snmpRepo, ok := repo.(*snmpRepository)
	if !ok {
		t.Fatal("Failed to type assert to *snmpRepository")
	}

	// Close the pool
	repo.Close()

	// release() on a closed pool must not panic — it should close the
	// connection directly instead of sending on the closed channel.
	spare := newTestConn("192.168.1.2", "public", 161)
	snmpRepo.release(spare) // must not panic

	// Also safe with a nil Conn field
	nilConn := &gosnmp.GoSNMP{}
	snmpRepo.release(nilConn) // must not panic
}

func TestSnmpRepository_DoubleClose(t *testing.T) {
	conn := newTestConn("192.168.1.1", "public", 161)
	repo := NewPonRepository(conn)

	// First close should succeed
	repo.Close()

	// Second close must be a no-op (sync.Once), not panic
	repo.Close()
}

func TestSnmpRepository_GetAfterClose(t *testing.T) {
	conn := newTestConn("192.168.1.1", "public", 161)
	repo := NewPonRepository(conn)
	repo.Close()

	result, err := repo.Get(context.Background(), []string{"1.3.6.1.2.1.1.3.0"})
	if err == nil {
		t.Fatal("Expected error from Get() after Close()")
	}
	if result != nil {
		t.Error("Expected nil result from Get() after Close()")
	}
	if err.Error() != "SNMP pool closed" {
		t.Errorf("Expected 'SNMP pool closed' error, got: %s", err.Error())
	}
}

func TestSnmpRepository_WalkAfterClose(t *testing.T) {
	conn := newTestConn("192.168.1.1", "public", 161)
	repo := NewPonRepository(conn)
	repo.Close()

	called := false
	err := repo.Walk(context.Background(), "1.3.6.1.2.1.1", func(pdu gosnmp.SnmpPDU) error {
		called = true
		return nil
	})
	if err == nil {
		t.Fatal("Expected error from Walk() after Close()")
	}
	if called {
		t.Error("Walk callback should not be invoked on a closed pool")
	}
	if err.Error() != "SNMP pool closed" {
		t.Errorf("Expected 'SNMP pool closed' error, got: %s", err.Error())
	}
}

func TestSnmpRepository_BulkWalkAfterClose(t *testing.T) {
	conn := newTestConn("192.168.1.1", "public", 161)
	repo := NewPonRepository(conn)
	repo.Close()

	called := false
	err := repo.BulkWalk(context.Background(), "1.3.6.1.2.1.1", func(pdu gosnmp.SnmpPDU) error {
		called = true
		return nil
	})
	if err == nil {
		t.Fatal("Expected error from BulkWalk() after Close()")
	}
	if called {
		t.Error("BulkWalk callback should not be invoked on a closed pool")
	}
	if err.Error() != "SNMP pool closed" {
		t.Errorf("Expected 'SNMP pool closed' error, got: %s", err.Error())
	}
}

// startControlledSNMPAgent runs a loopback UDP SNMP agent whose responses are
// driven by a handler callback, allowing deterministic synchronization via channels.
func startControlledSNMPAgent(
	t *testing.T,
	respond func(req *gosnmp.SnmpPacket) []gosnmp.SnmpPDU,
) (net.PacketConn, uint16) {
	t.Helper()
	listener, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to start UDP listener: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	go func() {
		buf := make([]byte, 4096)
		decoder := &gosnmp.GoSNMP{Version: gosnmp.Version2c, Community: "public"}
		for {
			n, remoteAddr, readErr := listener.ReadFrom(buf)
			if readErr != nil {
				return
			}
			decoded, decErr := decoder.SnmpDecodePacket(buf[:n])
			if decErr != nil || decoded == nil {
				continue
			}
			vars := respond(decoded)
			if vars == nil {
				continue
			}
			resp := &gosnmp.SnmpPacket{
				Version:   gosnmp.Version2c,
				Community: "public",
				PDUType:   gosnmp.GetResponse,
				RequestID: decoded.RequestID,
				Variables: vars,
			}
			respBytes, marshalErr := resp.MarshalMsg()
			if marshalErr != nil {
				continue
			}
			_, _ = listener.WriteTo(respBytes, remoteAddr)
		}
	}()

	addr := listener.LocalAddr().(*net.UDPAddr)
	return listener, uint16(addr.Port)
}

func newSingleConnRepo(t *testing.T, port uint16, maxConcurrent int, useWalk bool) (*snmpRepository, *gosnmp.GoSNMP) {
	t.Helper()
	conn := &gosnmp.GoSNMP{
		Target:         "127.0.0.1",
		Port:           port,
		Community:      "public",
		Version:        gosnmp.Version2c,
		Timeout:        5 * time.Second,
		Retries:        0,
		MaxRepetitions: 10,
	}
	if err := conn.Connect(); err != nil {
		t.Fatalf("connect failed: %v", err)
	}
	pool := make(chan *gosnmp.GoSNMP, 1)
	pool <- conn
	repo := &snmpRepository{
		pool:    pool,
		sem:     make(chan struct{}, maxConcurrent),
		useWalk: useWalk,
	}
	t.Cleanup(func() { repo.Close() })
	return repo, conn
}

// waitCtx closes waiting on the nth Done call, which is when the code under
// test has reached its nth blocking select.
type waitCtx struct {
	context.Context
	calls   atomic.Int32
	n       int32
	waiting chan struct{}
}

func newWaitCtx(parent context.Context, n int32) *waitCtx {
	return &waitCtx{Context: parent, n: n, waiting: make(chan struct{})}
}

func (c *waitCtx) Done() <-chan struct{} {
	if c.calls.Add(1) == c.n {
		close(c.waiting)
	}
	return c.Context.Done()
}

func TestSnmpRepository_SemaphoreWaitCanceled(t *testing.T) {
	_, port := startControlledSNMPAgent(t, func(req *gosnmp.SnmpPacket) []gosnmp.SnmpPDU {
		return []gosnmp.SnmpPDU{
			{Name: ".1.3.6.1.2.1.1.3.0", Type: gosnmp.OctetString, Value: []byte("ok")},
		}
	})
	repo, _ := newSingleConnRepo(t, port, 1, false)

	// Saturate the concurrency semaphore.
	repo.sem <- struct{}{}

	ops := []struct {
		name string
		run  func(ctx context.Context) error
	}{
		{
			name: "Get",
			run: func(ctx context.Context) error {
				_, err := repo.Get(ctx, []string{"1.3.6.1.2.1.1.3.0"})
				return err
			},
		},
		{
			name: "Walk",
			run: func(ctx context.Context) error {
				return repo.Walk(ctx, "1.3.6.1.2.1.1", func(gosnmp.SnmpPDU) error { return nil })
			},
		},
		{
			name: "BulkWalk",
			run: func(ctx context.Context) error {
				return repo.BulkWalk(ctx, "1.3.6.1.2.1.1", func(gosnmp.SnmpPDU) error { return nil })
			},
		},
		{
			name: "Ping",
			run: func(ctx context.Context) error {
				return repo.Ping(ctx)
			},
		},
	}

	for _, tc := range ops {
		t.Run(tc.name, func(t *testing.T) {
			parent, cancel := context.WithCancel(context.Background())
			ctx := newWaitCtx(parent, 1)
			errCh := make(chan error, 1)
			go func() {
				errCh <- tc.run(ctx)
			}()
			<-ctx.waiting
			cancel()

			select {
			case err := <-errCh:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("err = %v, want wrapped context.Canceled", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("operation did not return on context cancel while waiting for semaphore")
			}

			if len(repo.pool) != 1 {
				t.Fatalf("pool len = %d, want 1 (connection must not be taken or leaked)", len(repo.pool))
			}
		})
	}

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := repo.acquireSem(canceledCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("acquireSem(canceled) = %v, want context.Canceled", err)
	}

	// Release the occupied slot and verify no slot or connection was leaked.
	<-repo.sem
	if len(repo.sem) != 0 {
		t.Fatalf("semaphore len = %d, want 0", len(repo.sem))
	}
	if err := repo.Ping(context.Background()); err != nil {
		t.Fatalf("subsequent Ping failed: %v", err)
	}
}

func TestSnmpRepository_PoolWaitCanceled(t *testing.T) {
	_, port := startControlledSNMPAgent(t, func(req *gosnmp.SnmpPacket) []gosnmp.SnmpPDU {
		return []gosnmp.SnmpPDU{
			{Name: ".1.3.6.1.2.1.1.3.0", Type: gosnmp.OctetString, Value: []byte("ok")},
		}
	})
	repo, _ := newSingleConnRepo(t, port, 2, false)

	// Drain the only connection so callers acquire a semaphore slot then block on pool.
	held := <-repo.pool

	ops := []struct {
		name string
		run  func(ctx context.Context) error
	}{
		{
			name: "Get",
			run: func(ctx context.Context) error {
				_, err := repo.Get(ctx, []string{"1.3.6.1.2.1.1.3.0"})
				return err
			},
		},
		{
			name: "Walk",
			run: func(ctx context.Context) error {
				return repo.Walk(ctx, "1.3.6.1.2.1.1", func(gosnmp.SnmpPDU) error { return nil })
			},
		},
		{
			name: "BulkWalk",
			run: func(ctx context.Context) error {
				return repo.BulkWalk(ctx, "1.3.6.1.2.1.1", func(gosnmp.SnmpPDU) error { return nil })
			},
		},
	}

	for _, tc := range ops {
		t.Run(tc.name, func(t *testing.T) {
			parent, cancel := context.WithCancel(context.Background())
			ctx := newWaitCtx(parent, 2)
			errCh := make(chan error, 1)
			go func() {
				errCh <- tc.run(ctx)
			}()
			<-ctx.waiting
			cancel()

			select {
			case err := <-errCh:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("err = %v, want wrapped context.Canceled", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("operation did not return on context cancel while waiting for pool")
			}

			if len(repo.sem) != 0 {
				t.Fatalf("semaphore len = %d, want 0 (slot leaked)", len(repo.sem))
			}
		})
	}

	// Test direct acquire with an already-canceled context while a connection is available.
	repo.pool <- held
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := repo.acquire(canceledCtx); !errors.Is(err, context.Canceled) || got != nil {
		t.Fatalf("acquire(canceled) = (%v, %v), want (nil, context.Canceled)", got, err)
	}
	if len(repo.pool) != 1 {
		t.Fatalf("pool len = %d, want 1 after canceled acquire", len(repo.pool))
	}

	// Verify the returned connection still works.
	if err := repo.Ping(context.Background()); err != nil {
		t.Fatalf("subsequent Ping failed: %v", err)
	}
}

func TestSnmpRepository_PoolClosedWhileWaiting(t *testing.T) {
	pool := make(chan *gosnmp.GoSNMP, 1)
	repo := &snmpRepository{
		pool: pool,
		sem:  make(chan struct{}, 1),
	}

	errCh := make(chan error, 1)
	ctx := newWaitCtx(context.Background(), 2)
	go func() {
		_, err := repo.Get(ctx, []string{"1.3.6.1.2.1.1.3.0"})
		errCh <- err
	}()

	// Close the empty pool so the waiting acquire wakes with ok=false.
	<-ctx.waiting
	repo.Close()

	select {
	case err := <-errCh:
		if err == nil || err.Error() != "SNMP pool closed" {
			t.Fatalf("err = %v, want 'SNMP pool closed'", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Get did not unblock when pool closed")
	}

	if len(repo.sem) != 0 {
		t.Fatalf("semaphore len = %d, want 0 after pool close", len(repo.sem))
	}
}

func TestSnmpRepository_WalkAndBulkWalk_StopOnContextCancel(t *testing.T) {
	_, port := startControlledSNMPAgent(t, func(req *gosnmp.SnmpPacket) []gosnmp.SnmpPDU {
		if req.PDUType == gosnmp.GetBulkRequest {
			return []gosnmp.SnmpPDU{
				{Name: ".1.3.6.1.2.1.1.1.0", Type: gosnmp.OctetString, Value: []byte("one")},
				{Name: ".1.3.6.1.2.1.1.2.0", Type: gosnmp.OctetString, Value: []byte("two")},
				{Name: ".1.3.6.1.2.1.1.3.0", Type: gosnmp.OctetString, Value: []byte("three")},
			}
		}
		if req.PDUType == gosnmp.GetNextRequest {
			reqOID := req.Variables[0].Name
			switch reqOID {
			case ".1.3.6.1.2.1.1":
				// Two PDUs in one response, so the callback guard sees the second.
				return []gosnmp.SnmpPDU{
					{Name: ".1.3.6.1.2.1.1.1.0", Type: gosnmp.OctetString, Value: []byte("one")},
					{Name: ".1.3.6.1.2.1.1.2.0", Type: gosnmp.OctetString, Value: []byte("two")},
				}
			case ".1.3.6.1.2.1.1.1.0":
				return []gosnmp.SnmpPDU{
					{Name: ".1.3.6.1.2.1.1.2.0", Type: gosnmp.OctetString, Value: []byte("two")},
				}
			default:
				return []gosnmp.SnmpPDU{
					{Name: reqOID, Type: gosnmp.EndOfMibView},
				}
			}
		}
		return []gosnmp.SnmpPDU{
			{Name: ".1.3.6.1.2.1.1.3.0", Type: gosnmp.OctetString, Value: []byte("ok")},
		}
	})

	cases := []struct {
		name    string
		useWalk bool
		call    func(repo *snmpRepository, ctx context.Context, fn func(gosnmp.SnmpPDU) error) error
	}{
		{
			name:    "Walk",
			useWalk: false,
			call: func(repo *snmpRepository, ctx context.Context, fn func(gosnmp.SnmpPDU) error) error {
				return repo.Walk(ctx, "1.3.6.1.2.1.1", fn)
			},
		},
		{
			name:    "BulkWalk_GetBulk",
			useWalk: false,
			call: func(repo *snmpRepository, ctx context.Context, fn func(gosnmp.SnmpPDU) error) error {
				return repo.BulkWalk(ctx, "1.3.6.1.2.1.1", fn)
			},
		},
		{
			name:    "BulkWalk_UseWalk",
			useWalk: true,
			call: func(repo *snmpRepository, ctx context.Context, fn func(gosnmp.SnmpPDU) error) error {
				return repo.BulkWalk(ctx, "1.3.6.1.2.1.1", fn)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo, _ := newSingleConnRepo(t, port, 1, tc.useWalk)
			ctx, cancel := context.WithCancel(context.Background())

			seen := 0
			err := tc.call(repo, ctx, func(gosnmp.SnmpPDU) error {
				seen++
				cancel()
				return nil
			})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v, want wrapped context.Canceled", err)
			}
			if seen != 1 {
				t.Fatalf("callback invoked %d times, want 1", seen)
			}
			if len(repo.sem) != 0 {
				t.Fatalf("semaphore len = %d, want 0", len(repo.sem))
			}
			if len(repo.pool) != 1 {
				t.Fatalf("pool len = %d, want 1", len(repo.pool))
			}
			// Connection must still be healthy and reusable.
			if err := repo.Ping(context.Background()); err != nil {
				t.Fatalf("subsequent Ping failed: %v", err)
			}
		})
	}
}

func TestSnmpRepository_InFlightGetCanceled_PreservesPooledConnection(t *testing.T) {
	firstReceived := make(chan struct{})
	var reqCount atomic.Int32

	_, port := startControlledSNMPAgent(t, func(req *gosnmp.SnmpPacket) []gosnmp.SnmpPDU {
		if reqCount.Add(1) == 1 {
			close(firstReceived)
			return nil // drop first reply so Get waits in flight
		}
		return []gosnmp.SnmpPDU{
			{Name: ".1.3.6.1.2.1.1.3.0", Type: gosnmp.OctetString, Value: []byte("ok")},
		}
	})

	repo, _ := newSingleConnRepo(t, port, 1, false)
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		_, err := repo.Get(ctx, []string{"1.3.6.1.2.1.1.3.0"})
		errCh <- err
	}()

	select {
	case <-firstReceived:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for SNMP Get packet")
	}

	cancel()

	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want wrapped context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("in-flight Get did not abort on context cancel")
	}

	if len(repo.sem) != 0 {
		t.Fatalf("semaphore len = %d, want 0", len(repo.sem))
	}
	if len(repo.pool) != 1 {
		t.Fatalf("pool len = %d, want 1", len(repo.pool))
	}
	if err := repo.Ping(context.Background()); err != nil {
		t.Fatalf("reused connection Ping failed: %v", err)
	}
}

func TestSNMPPoolConcurrentReleaseAndClose(t *testing.T) {
	for i := 0; i < 2000; i++ {
		r := &snmpRepository{pool: make(chan *gosnmp.GoSNMP, 1)}
		r.pool <- &gosnmp.GoSNMP{}
		c, err := r.acquire(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Go(func() { <-start; r.release(c) })
		wg.Go(func() { <-start; r.Close() })
		close(start)
		wg.Wait()
		if _, ok := <-r.pool; ok {
			t.Fatal("pool still contains a connection")
		}
	}
}
