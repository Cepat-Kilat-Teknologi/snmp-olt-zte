package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/config"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/handler"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/repository"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/reqctx"
	"github.com/gosnmp/gosnmp"
)

// ---------------------------------------------------------------------------
// Mock SnmpRepositoryInterface — lightweight stub for registry tests.
// ---------------------------------------------------------------------------

type mockSnmpRepo struct {
	pingErr  error
	pingFunc func(ctx context.Context) error
	closed   bool
}

func (m *mockSnmpRepo) Get(context.Context, []string) (*gosnmp.SnmpPacket, error) { return nil, nil }
func (m *mockSnmpRepo) Walk(context.Context, string, func(gosnmp.SnmpPDU) error) error {
	return nil
}
func (m *mockSnmpRepo) BulkWalk(context.Context, string, func(gosnmp.SnmpPDU) error) error {
	return nil
}
func (m *mockSnmpRepo) Ping(ctx context.Context) error {
	if m.pingFunc != nil {
		return m.pingFunc(ctx)
	}
	return m.pingErr
}
func (m *mockSnmpRepo) Close() { m.closed = true }

// ---------------------------------------------------------------------------
// Helper: build a pre-populated OLTRegistry for tests. Each entry gets a mock
// SNMP repo and the shared mockOnuUsecase handler, avoiding real SNMP.
// ---------------------------------------------------------------------------

func testOLTEntry(id string, host string, userID int, boardPons map[int]int) *OLTEntry {
	uc := &mockOnuUsecase{}
	return &OLTEntry{
		OLT: config.OLTRuntimeConfig{
			ID:        id,
			Host:      host,
			Port:      161,
			Community: "public",
			UserID:    userID,
			BoardPons: boardPons,
		},
		Repo:      &mockSnmpRepo{},
		UC:        uc,
		Handler:   handler.NewOnuHandler(uc),
		BoardPons: boardPons,
		UserID:    userID,
	}
}

func testRegistry(defaultOLT string, entries ...*OLTEntry) *OLTRegistry {
	reg := &OLTRegistry{
		entries:    make(map[string]*OLTEntry, len(entries)),
		defaultOLT: defaultOLT,
		cfg:        &config.Config{},
	}
	for _, e := range entries {
		reg.entries[e.OLT.ID] = e
	}
	return reg
}

// ===================================================================
// OLTRegistry data-access methods
// ===================================================================

func TestOLTRegistry_Get(t *testing.T) {
	e := testOLTEntry("c320", "10.0.0.1", 1, map[int]int{1: 16})
	reg := testRegistry("c320", e)

	got, ok := reg.Get("c320")
	if !ok || got != e {
		t.Fatal("Get(c320) should return the registered entry")
	}
	_, ok = reg.Get("nope")
	if ok {
		t.Fatal("Get(nope) should return false for missing OLT")
	}
}

func TestOLTRegistry_GetDefault(t *testing.T) {
	e1 := testOLTEntry("c320", "10.0.0.1", 1, map[int]int{1: 16})
	e2 := testOLTEntry("c300", "10.0.0.2", 2, map[int]int{3: 16})

	t.Run("configured default present", func(t *testing.T) {
		reg := testRegistry("c320", e1, e2)
		got, ok := reg.GetDefault()
		if !ok || got != e1 {
			t.Fatalf("expected c320, got %v ok=%v", got, ok)
		}
	})

	t.Run("fallback when default missing", func(t *testing.T) {
		reg := testRegistry("missing", e1, e2)
		if _, ok := reg.GetDefault(); ok {
			t.Fatal("explicit default silently replaced")
		}
		reg = testRegistry("", e1, e2)
		got, ok := reg.GetDefault()
		if !ok || got != e2 {
			t.Fatal("should fall back to the lowest ID (c300) when default is missing")
		}
	})

	t.Run("empty registry", func(t *testing.T) {
		reg := testRegistry("c320")
		_, ok := reg.GetDefault()
		if ok {
			t.Fatal("empty registry should return false")
		}
	})
}

func TestOLTRegistry_DefaultOLTID(t *testing.T) {
	reg := testRegistry("c320")
	if reg.DefaultOLTID() != "c320" {
		t.Fatalf("expected c320, got %s", reg.DefaultOLTID())
	}
}

func TestOLTRegistry_List(t *testing.T) {
	e1 := testOLTEntry("b", "10.0.0.2", 1, nil)
	e2 := testOLTEntry("a", "10.0.0.1", 1, nil)
	reg := testRegistry("a", e1, e2)

	ids := reg.List()
	if len(ids) != 2 || ids[0] != "a" || ids[1] != "b" {
		t.Fatalf("expected sorted [a, b], got %v", ids)
	}
}

func TestOLTRegistry_Len(t *testing.T) {
	reg := testRegistry("c320",
		testOLTEntry("c320", "10.0.0.1", 1, nil),
		testOLTEntry("c300", "10.0.0.2", 2, nil),
	)
	if reg.Len() != 2 {
		t.Fatalf("expected 2, got %d", reg.Len())
	}
}

// ===================================================================
// Reconcile — remove / no-op / metadata update
// ===================================================================

func TestOLTRegistry_Reconcile_RemovesStaleOLTs(t *testing.T) {
	repo1 := &mockSnmpRepo{}
	repo2 := &mockSnmpRepo{}
	e1 := testOLTEntry("c320", "10.0.0.1", 1, nil)
	e1.Repo = repo1
	e2 := testOLTEntry("c300", "10.0.0.2", 2, nil)
	e2.Repo = repo2
	reg := testRegistry("c320", e1, e2)

	// Reconcile with only c320 — c300 should be removed.
	reg.Reconcile([]config.OLTRuntimeConfig{
		{ID: "c320", Host: "10.0.0.1", Port: 161, Community: "public"},
	})

	if reg.Len() != 1 {
		t.Fatalf("expected 1 OLT after reconcile, got %d", reg.Len())
	}
	if _, ok := reg.Get("c300"); ok {
		t.Fatal("c300 should be removed")
	}
	if !repo2.closed {
		t.Fatal("removed OLT's repo should be closed")
	}
	if repo1.closed {
		t.Fatal("kept OLT's repo should NOT be closed")
	}
}

func TestOLTRegistry_Reconcile_EmptyListRemovesAll(t *testing.T) {
	repo := &mockSnmpRepo{}
	e := testOLTEntry("c320", "10.0.0.1", 1, nil)
	e.Repo = repo
	reg := testRegistry("c320", e)

	reg.Reconcile(nil)

	if reg.Len() != 0 {
		t.Fatalf("expected 0 OLTs after empty reconcile, got %d", reg.Len())
	}
	if !repo.closed {
		t.Fatal("repo should be closed after removal")
	}
}

func TestOLTRegistry_Reconcile_UnchangedOLTNotRebuilt(t *testing.T) {
	repo := &mockSnmpRepo{}
	e := testOLTEntry("c320", "10.0.0.1", 1, map[int]int{1: 16, 2: 16})
	e.Repo = repo
	reg := testRegistry("c320", e)

	// Same connection params → should keep the existing entry.
	reg.Reconcile([]config.OLTRuntimeConfig{
		{ID: "c320", Host: "10.0.0.1", Port: 161, Community: "public", BoardPons: map[int]int{1: 16, 2: 16}},
	})

	if repo.closed {
		t.Fatal("unchanged OLT should NOT have its repo closed")
	}
	got, ok := reg.Get("c320")
	if !ok || got.Repo != repo {
		t.Fatal("unchanged OLT should keep the same repo instance")
	}
}

func TestOLTRegistry_Reconcile_MetadataUpdateInPlace(t *testing.T) {
	e := testOLTEntry("c320", "10.0.0.1", 1, map[int]int{1: 16})
	repo := &mockSnmpRepo{}
	e.Repo = repo
	reg := testRegistry("c320", e)

	// Same host/port/community/walk/boards, but different UserID.
	reg.Reconcile([]config.OLTRuntimeConfig{
		{ID: "c320", Host: "10.0.0.1", Port: 161, Community: "public", UserID: 42, BoardPons: map[int]int{1: 16}},
	})

	got, _ := reg.Get("c320")
	if got.UserID != 42 {
		t.Fatalf("expected UserID=42 after metadata update, got %d", got.UserID)
	}
	if repo.closed {
		t.Fatal("metadata-only change should NOT rebuild the SNMP stack")
	}
}

func TestOLTRegistry_Reconcile_ConnectionChangeTriggersRebuild(t *testing.T) {
	oldRepo := &mockSnmpRepo{}
	e := testOLTEntry("c320", "10.0.0.1", 1, map[int]int{1: 16})
	e.Repo = oldRepo
	reg := testRegistry("c320", e)

	// Change host → old entry removed (repo closed), new entry created with
	// a fresh SNMP stack. SNMP uses UDP so Connect succeeds even when the host
	// is unreachable — the entry IS re-added with a real (but non-functional)
	// SNMP connection.
	reg.Reconcile([]config.OLTRuntimeConfig{
		{ID: "c320", Host: "10.0.0.99", Port: 161, Community: "public", BoardPons: map[int]int{1: 16}},
	})

	if !oldRepo.closed {
		t.Fatal("old repo should be closed on connection-param change")
	}
	// The new entry should exist with the updated host.
	got, ok := reg.Get("c320")
	if !ok {
		t.Fatal("c320 should be re-added after connection-param change")
	}
	if got.OLT.Host != "10.0.0.99" {
		t.Fatalf("expected new host 10.0.0.99, got %s", got.OLT.Host)
	}
	// The new repo should NOT be the old mock — it's a real SNMP repo now.
	if got.Repo == oldRepo {
		t.Fatal("new entry should have a different repo instance")
	}
}

func TestOLTRegistry_Reconcile_UpdateFailureKeepsOldEntry(t *testing.T) {
	oldRepo := &mockSnmpRepo{}
	e := testOLTEntry("c320", "10.0.0.1", 1, map[int]int{1: 16})
	e.Repo = oldRepo
	reg := testRegistry("c320", e)

	// An empty community changes oltChangeKey but SetupSnmpConnectionWith
	// rejects it, so the rebuild fails. The healthy old stack must survive.
	reg.Reconcile([]config.OLTRuntimeConfig{
		{ID: "c320", Host: "10.0.0.1", Port: 161, Community: "", BoardPons: map[int]int{1: 16}},
	})

	if oldRepo.closed {
		t.Fatal("old repo must stay open when the replacement fails to build")
	}
	got, ok := reg.Get("c320")
	if !ok {
		t.Fatal("c320 must remain registered after a failed rebuild")
	}
	if got.Repo != oldRepo {
		t.Fatal("entry must still point at the old repo")
	}
}

// ===================================================================
// oltChangeKey
// ===================================================================

func Test_oltChangeKey(t *testing.T) {
	base := config.OLTRuntimeConfig{
		Host: "10.0.0.1", Port: 161, Community: "public",
		UseWalk: false, BoardPons: map[int]int{1: 16, 2: 16},
	}

	t.Run("same config same key", func(t *testing.T) {
		a := oltChangeKey(base)
		b := oltChangeKey(base)
		if a != b {
			t.Fatalf("same config should produce same key: %q vs %q", a, b)
		}
	})

	t.Run("different host different key", func(t *testing.T) {
		modified := base
		modified.Host = "10.0.0.2"
		if oltChangeKey(base) == oltChangeKey(modified) {
			t.Fatal("different host should produce different key")
		}
	})

	t.Run("different port different key", func(t *testing.T) {
		modified := base
		modified.Port = 162
		if oltChangeKey(base) == oltChangeKey(modified) {
			t.Fatal("different port should produce different key")
		}
	})

	t.Run("different community different key", func(t *testing.T) {
		modified := base
		modified.Community = "private"
		if oltChangeKey(base) == oltChangeKey(modified) {
			t.Fatal("different community should produce different key")
		}
	})

	t.Run("different max concurrent different key", func(t *testing.T) {
		modified := base
		modified.MaxConcurrent = 9
		if oltChangeKey(base) == oltChangeKey(modified) {
			t.Fatal("different MaxConcurrent should produce different key")
		}
	})

	t.Run("different walk different key", func(t *testing.T) {
		modified := base
		modified.UseWalk = true
		if oltChangeKey(base) == oltChangeKey(modified) {
			t.Fatal("different walk should produce different key")
		}
	})

	t.Run("different boards different key", func(t *testing.T) {
		modified := base
		modified.BoardPons = map[int]int{1: 16, 3: 8}
		if oltChangeKey(base) == oltChangeKey(modified) {
			t.Fatal("different board topology should produce different key")
		}
	})

	t.Run("userID change does NOT change key", func(t *testing.T) {
		modified := base
		modified.UserID = 999
		if oltChangeKey(base) != oltChangeKey(modified) {
			t.Fatal("UserID is metadata, should not change key")
		}
	})
}

// ===================================================================
// HealthCheck
// ===================================================================

func TestOLTRegistry_HealthCheck_AllHealthy(t *testing.T) {
	e1 := testOLTEntry("c320", "10.0.0.1", 1, nil)
	e1.Repo = &mockSnmpRepo{pingErr: nil}
	e2 := testOLTEntry("c300", "10.0.0.2", 2, nil)
	e2.Repo = &mockSnmpRepo{pingErr: nil}
	reg := testRegistry("c320", e1, e2)

	if err := reg.HealthCheck(context.Background()); err != nil {
		t.Fatalf("all healthy: expected nil, got %v", err)
	}
}

func TestOLTRegistry_HealthCheck_OneUnhealthy(t *testing.T) {
	e1 := testOLTEntry("c320", "10.0.0.1", 1, nil)
	e1.Repo = &mockSnmpRepo{pingErr: nil}
	e2 := testOLTEntry("c300", "10.0.0.2", 2, nil)
	e2.Repo = &mockSnmpRepo{pingErr: errors.New("timeout")}
	reg := testRegistry("c320", e1, e2)

	err := reg.HealthCheck(context.Background())
	if err == nil {
		t.Fatal("expected error when one OLT is unhealthy")
	}
}

func TestOLTRegistry_HealthCheck_ContextCancelled(t *testing.T) {
	e := testOLTEntry("c320", "10.0.0.1", 1, nil)
	e.Repo = &mockSnmpRepo{pingErr: nil}
	reg := testRegistry("c320", e)

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // immediately cancel
	err := reg.HealthCheck(ctx)
	if err == nil {
		t.Fatal("expected context error")
	}
}

func TestOLTRegistry_HealthCheck_EmptyRegistry(t *testing.T) {
	reg := testRegistry("c320")
	if err := reg.HealthCheck(context.Background()); err != nil {
		t.Fatalf("empty registry should be healthy, got %v", err)
	}
}

func TestOLTRegistry_HealthCheck_ReleasesReadLockBeforePing(t *testing.T) {
	type ctxKey struct{}
	wantVal := "probe-marker"

	pingStarted := make(chan struct{})
	releasePing := make(chan struct{})
	var gotVal any

	e := testOLTEntry("c320", "192.0.2.1", 1, map[int]int{1: 16})
	e.Repo = &mockSnmpRepo{
		pingFunc: func(ctx context.Context) error {
			gotVal = ctx.Value(ctxKey{})
			close(pingStarted)
			<-releasePing
			return nil
		},
	}
	reg := testRegistry("c320", e)

	hcErrCh := make(chan error, 1)
	go func() {
		ctx := context.WithValue(context.Background(), ctxKey{}, wantVal)
		hcErrCh <- reg.HealthCheck(ctx)
	}()

	select {
	case <-pingStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Ping to start")
	}

	// Reconcile acquires the write lock; this blocks if HealthCheck kept the read lock across Ping.
	reconcileDone := make(chan struct{})
	go func() {
		reg.Reconcile([]config.OLTRuntimeConfig{
			{ID: "c320", Host: "192.0.2.1", Port: 161, Community: "public", UserID: 7, BoardPons: map[int]int{1: 16}},
		})
		close(reconcileDone)
	}()

	select {
	case <-reconcileDone:
	case <-time.After(5 * time.Second):
		close(releasePing)
		t.Fatal("Reconcile blocked on write lock while HealthCheck was pinging")
	}

	close(releasePing)
	select {
	case err := <-hcErrCh:
		if err != nil {
			t.Fatalf("HealthCheck returned unexpected error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for HealthCheck to finish")
	}

	if gotVal != wantVal {
		t.Fatalf("Ping received ctx value %v, want %q", gotVal, wantVal)
	}
}

func TestOLTRegistry_HealthCheck_PassesContextToPing(t *testing.T) {
	pingStarted := make(chan struct{})

	e := testOLTEntry("c320", "192.0.2.1", 1, nil)
	e.Repo = &mockSnmpRepo{
		pingFunc: func(ctx context.Context) error {
			close(pingStarted)
			<-ctx.Done()
			return ctx.Err()
		},
	}
	reg := testRegistry("c320", e)

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- reg.HealthCheck(ctx)
	}()

	select {
	case <-pingStarted:
	case <-time.After(5 * time.Second):
		cancel()
		t.Fatal("timed out waiting for Ping to start")
	}

	cancel()

	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("HealthCheck err = %v, want wrapped context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for HealthCheck to return after cancel")
	}
}

// ===================================================================
// Close
// ===================================================================

func TestOLTRegistry_Close(t *testing.T) {
	repo1 := &mockSnmpRepo{}
	repo2 := &mockSnmpRepo{}
	e1 := testOLTEntry("c320", "10.0.0.1", 1, nil)
	e1.Repo = repo1
	e2 := testOLTEntry("c300", "10.0.0.2", 2, nil)
	e2.Repo = repo2
	reg := testRegistry("c320", e1, e2)

	reg.Close()

	if !repo1.closed || !repo2.closed {
		t.Fatal("Close should close all repos")
	}
	if reg.Len() != 0 {
		t.Fatal("Close should empty the entries map")
	}
}

func TestOLTRegistry_Close_Idempotent(t *testing.T) {
	reg := testRegistry("c320", testOLTEntry("c320", "10.0.0.1", 1, nil))
	reg.Close()
	reg.Close() // second call should be a no-op
	if reg.Len() != 0 {
		t.Fatal("double Close should leave entries empty")
	}
}

// ===================================================================
// Dynamic route middleware: resolveOLT, resolveDefaultOLT, dynamicHandler
// ===================================================================

// TestLoadRoutesWithRegistry_PerOLTValidation mirrors
// TestLoadRoutesMulti_PerOLTValidation but exercises the dynamic registry path.
func TestLoadRoutesWithRegistry_PerOLTValidation(t *testing.T) {
	t.Setenv("API_KEY", "")

	e1 := testOLTEntry("c320", "10.0.0.1", 0, map[int]int{1: 16, 2: 16})
	e2 := testOLTEntry("c300a", "10.0.0.2", 0, map[int]int{3: 16, 5: 8})
	reg := testRegistry("c320", e1, e2)

	router := loadRoutesWithRegistry(reg, nil, nil, "")

	cases := []struct {
		path    string
		want400 bool
	}{
		{"/api/v1/olt/c320/board/1/pon/1", false},
		{"/api/v1/olt/c320/board/3/pon/1", true},    // slot 3 not on C320
		{"/api/v1/olt/c300a/board/3/pon/16", false}, // GTGH (16)
		{"/api/v1/olt/c300a/board/5/pon/8", false},  // GTGO (8)
		{"/api/v1/olt/c300a/board/5/pon/9", true},   // only 8 PONs
		{"/api/v1/olt/c300a/board/1/pon/1", true},   // slot 1 not on c300a
		{"/api/v1/board/1/pon/1", false},            // bare → default c320
		{"/api/v1/board/3/pon/1", true},             // bare default c320: slot 3 invalid
	}
	for _, tc := range cases {
		req := httptest.NewRequest("GET", tc.path, nil)
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, req)
		got400 := rr.Code == http.StatusBadRequest
		if got400 != tc.want400 {
			t.Errorf("%s: status=%d want400=%v", tc.path, rr.Code, tc.want400)
		}
	}
}

// TestLoadRoutesWithRegistry_UnknownOLT verifies an unknown OLT ID returns 404.
func TestLoadRoutesWithRegistry_UnknownOLT(t *testing.T) {
	t.Setenv("API_KEY", "")
	reg := testRegistry("c320",
		testOLTEntry("c320", "10.0.0.1", 0, map[int]int{1: 16}),
	)
	router := loadRoutesWithRegistry(reg, nil, nil, "")

	req := httptest.NewRequest("GET", "/api/v1/olt/nope/board/1/pon/1", nil)
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)
	if rr.Code != http.StatusNotFound {
		t.Errorf("unknown OLT: status=%d, want 404", rr.Code)
	}
}

// TestLoadRoutesWithRegistry_TenantIsolation mirrors the static test in
// multi_olt_routes_test.go but exercises the dynamic resolveOLT middleware.
func TestLoadRoutesWithRegistry_TenantIsolation(t *testing.T) {
	uc := okUsecase{&mockOnuUsecase{}}
	h1 := handler.NewOnuHandler(uc)
	h2 := handler.NewOnuHandler(uc)

	e1 := &OLTEntry{
		OLT:       config.OLTRuntimeConfig{ID: "c320", Host: "10.0.0.1", Port: 161, Community: "pub", UserID: 1, BoardPons: map[int]int{1: 16}},
		Repo:      &mockSnmpRepo{},
		UC:        uc,
		Handler:   h1,
		BoardPons: map[int]int{1: 16},
		UserID:    1,
	}
	e2 := &OLTEntry{
		OLT:       config.OLTRuntimeConfig{ID: "c300a", Host: "10.0.0.2", Port: 161, Community: "pub", UserID: 2, BoardPons: map[int]int{3: 16}},
		Repo:      &mockSnmpRepo{},
		UC:        uc,
		Handler:   h2,
		BoardPons: map[int]int{3: 16},
		UserID:    2,
	}
	reg := testRegistry("c320", e1, e2)

	users := map[string]reqctx.Principal{
		"keyA":     {UserID: 1},
		"keyB":     {UserID: 2},
		"adminKey": {Admin: true},
	}
	router := loadRoutesWithRegistry(reg, nil, users, "")

	cases := []struct {
		name string
		key  string
		path string
		want int
	}{
		{"user1 own OLT", "keyA", "/api/v1/olt/c320/board/1/pon/1", http.StatusOK},
		{"user1 other OLT -> 404", "keyA", "/api/v1/olt/c300a/board/3/pon/1", http.StatusNotFound},
		{"user2 own OLT", "keyB", "/api/v1/olt/c300a/board/3/pon/1", http.StatusOK},
		{"user2 other OLT -> 404", "keyB", "/api/v1/olt/c320/board/1/pon/1", http.StatusNotFound},
		{"admin sees c320", "adminKey", "/api/v1/olt/c320/board/1/pon/1", http.StatusOK},
		{"admin sees c300a", "adminKey", "/api/v1/olt/c300a/board/3/pon/1", http.StatusOK},
		{"missing key -> 401", "", "/api/v1/olt/c320/board/1/pon/1", http.StatusUnauthorized},
		{"bad key -> 401", "nope", "/api/v1/olt/c320/board/1/pon/1", http.StatusUnauthorized},
		{"user2 bare default(c320) -> 404", "keyB", "/api/v1/board/1/pon/1", http.StatusNotFound},
		{"user1 bare default(c320) -> 200", "keyA", "/api/v1/board/1/pon/1", http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", tc.path, nil)
			if tc.key != "" {
				req.Header.Set("X-API-Key", tc.key)
			}
			rr := httptest.NewRecorder()
			router.ServeHTTP(rr, req)
			if rr.Code != tc.want {
				t.Errorf("%s %s: status=%d, want %d", tc.key, tc.path, rr.Code, tc.want)
			}
		})
	}
}

// TestLoadRoutesWithRegistry_CommonEndpoints verifies that unauthenticated
// endpoints (root, healthz, readyz, version, metrics) work through the
// registry-backed router just as they do through the static router.
func TestLoadRoutesWithRegistry_CommonEndpoints(t *testing.T) {
	reg := testRegistry("c320",
		testOLTEntry("c320", "10.0.0.1", 0, map[int]int{1: 16}),
	)
	router := loadRoutesWithRegistry(reg, nil, nil, "")

	for _, path := range []string{"/", "/healthz", "/readyz", "/version", "/metrics"} {
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, httptest.NewRequest("GET", path, nil))
		if rr.Code != http.StatusOK {
			t.Errorf("%s: status=%d, want 200", path, rr.Code)
		}
	}
}

// TestOLTEntryFromContext verifies the context round-trip.
func TestOLTEntryFromContext(t *testing.T) {
	e := testOLTEntry("c320", "10.0.0.1", 1, nil)
	ctx := context.WithValue(context.Background(), oltEntryCtxKey, e)
	got := OLTEntryFromContext(ctx)
	if got != e {
		t.Fatal("OLTEntryFromContext should return the stored entry")
	}
}

// TestOLTEntryFromContext_PanicsOnMissing verifies the "must have middleware"
// contract: calling OLTEntryFromContext without resolveOLT panics.
func TestOLTEntryFromContext_PanicsOnMissing(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("expected panic on missing context entry")
		}
	}()
	OLTEntryFromContext(context.Background())
}

// TestDynamicHandler verifies the method-expression wrapper resolves the
// handler from context and dispatches correctly.
func TestDynamicHandler(t *testing.T) {
	e := testOLTEntry("c320", "10.0.0.1", 0, nil)
	ctx := context.WithValue(context.Background(), oltEntryCtxKey, e)

	// Build a request with the OLTEntry already in context (simulating the
	// resolveOLT middleware having run).
	req := httptest.NewRequest("GET", "/test", nil).WithContext(ctx)
	rr := httptest.NewRecorder()

	// Wrap GetUplinkTopology (it returns empty UplinkTopology → 200).
	h := dynamicHandler((*handler.OnuHandler).GetUplinkTopology)
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("dynamicHandler: status=%d, want 200", rr.Code)
	}
}

// ===================================================================
// StartPoller — only the "disabled" and "context cancellation" paths
// are testable without a real OLT registry server.
// ===================================================================

func TestOLTRegistry_StartPoller_DisabledByZeroInterval(t *testing.T) {
	reg := testRegistry("c320")
	// interval <= 0 returns immediately without starting a ticker.
	reg.StartPoller(context.Background(), "http://unused", "", 0)
	// If it blocked, the test would time out. Reaching here = pass.
}

func TestOLTRegistry_StartPoller_StopsOnContextCancel(t *testing.T) {
	reg := testRegistry("c320")
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // already canceled

	done := make(chan struct{})
	go func() {
		reg.StartPoller(ctx, "http://unused", "", 1) // 1ns — tick immediately
		close(done)
	}()

	select {
	case <-done:
		// ok — poller exited
	case <-time.After(2 * time.Second): // 2s safety
		t.Fatal("StartPoller did not exit after context cancel")
	}
}

// ===================================================================
// loadRoutesWithRegistry — additional route coverage
// ===================================================================

// TestLoadRoutesWithRegistry_UplinkRoute verifies the /uplinks endpoint works
// through both per-OLT and bare (default) paths.
func TestLoadRoutesWithRegistry_UplinkRoute(t *testing.T) {
	t.Setenv("API_KEY", "")
	reg := testRegistry("c320",
		testOLTEntry("c320", "10.0.0.1", 0, map[int]int{1: 16}),
	)
	router := loadRoutesWithRegistry(reg, nil, nil, "")

	for _, path := range []string{"/api/v1/olt/c320/uplinks", "/api/v1/uplinks"} {
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, httptest.NewRequest("GET", path, nil))
		if rr.Code != http.StatusOK {
			t.Errorf("%s: status=%d, want 200", path, rr.Code)
		}
	}
}

// TestLoadRoutesWithRegistry_PaginateRoute verifies the /paginate path is
// mounted through the dynamic router.
func TestLoadRoutesWithRegistry_PaginateRoute(t *testing.T) {
	t.Setenv("API_KEY", "")
	reg := testRegistry("c320",
		testOLTEntry("c320", "10.0.0.1", 0, map[int]int{1: 16}),
	)
	router := loadRoutesWithRegistry(reg, nil, nil, "")

	paths := []string{
		"/api/v1/olt/c320/paginate/board/1/pon/1",
		"/api/v1/paginate/board/1/pon/1",
	}
	for _, path := range paths {
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, httptest.NewRequest("GET", path, nil))
		// The mock usecase returns empty data → handler returns a 404 JSON
		// response ("no data found"). That IS a valid handler response — the
		// route is mounted. Chi's unmatched-route 404 returns plain text
		// "404 page not found\n" (19 bytes). Distinguish by body length.
		if rr.Code == http.StatusNotFound && rr.Body.Len() < 30 {
			t.Errorf("%s: got chi 404, route not mounted", path)
		}
	}
}

// TestLoadRoutesWithRegistry_OnuDetailRoute verifies the nested
// /board/{b}/pon/{p}/onu/{o} route is mounted.
func TestLoadRoutesWithRegistry_OnuDetailRoute(t *testing.T) {
	t.Setenv("API_KEY", "")
	reg := testRegistry("c320",
		testOLTEntry("c320", "10.0.0.1", 0, map[int]int{1: 16}),
	)
	router := loadRoutesWithRegistry(reg, nil, nil, "")

	paths := []string{
		"/api/v1/olt/c320/board/1/pon/1/onu/1",
		"/api/v1/board/1/pon/1/onu/1",
	}
	for _, path := range paths {
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, httptest.NewRequest("GET", path, nil))
		// Same as PaginateRoute: handler 404 (JSON, >30 bytes) means mounted;
		// chi 404 ("404 page not found\n", 19 bytes) means not mounted.
		if rr.Code == http.StatusNotFound && rr.Body.Len() < 30 {
			t.Errorf("%s: got chi 404, route not mounted", path)
		}
	}
}

// TestLoadRoutesWithRegistry_MiddlewareHeaders verifies that global middleware
// (RequestID, version headers, security headers, CORS) is applied.
func TestLoadRoutesWithRegistry_MiddlewareHeaders(t *testing.T) {
	reg := testRegistry("c320",
		testOLTEntry("c320", "10.0.0.1", 0, map[int]int{1: 16}),
	)
	router := loadRoutesWithRegistry(reg, nil, nil, "")

	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, httptest.NewRequest("GET", "/", nil))

	if rr.Header().Get("X-Request-ID") == "" {
		t.Error("missing X-Request-ID header")
	}
	if rr.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("missing X-Content-Type-Options header")
	}
	if rr.Header().Get("X-API-Version") == "" {
		t.Error("missing X-API-Version header")
	}
}

// TestDynamicValidateBoardPon verifies the dynamic board/pon validator reads
// the topology from the context-injected OLTEntry, not a static closure.
func TestDynamicValidateBoardPon(t *testing.T) {
	e := testOLTEntry("c320", "10.0.0.1", 0, map[int]int{1: 16})

	t.Run("valid board/pon passes through", func(t *testing.T) {
		// chi URL params are set by chi router context; for unit testing the
		// middleware in isolation we use the full router. This test is already
		// covered by TestLoadRoutesWithRegistry_PerOLTValidation above, so
		// we keep this as a minimal sanity check via the full router path.
		t.Setenv("API_KEY", "")
		reg := testRegistry("c320", e)
		router := loadRoutesWithRegistry(reg, nil, nil, "")
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, httptest.NewRequest("GET", "/api/v1/board/1/pon/1", nil))
		if rr.Code == http.StatusBadRequest {
			t.Error("valid board/pon should not return 400")
		}
	})

	t.Run("invalid board returns 400", func(t *testing.T) {
		t.Setenv("API_KEY", "")
		reg := testRegistry("c320", e)
		router := loadRoutesWithRegistry(reg, nil, nil, "")
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, httptest.NewRequest("GET", "/api/v1/board/99/pon/1", nil))
		if rr.Code != http.StatusBadRequest {
			t.Errorf("invalid board: status=%d, want 400", rr.Code)
		}
	})
}

// ===================================================================
// NewOLTRegistry constructor
// ===================================================================

func TestNewOLTRegistry(t *testing.T) {
	cfg := &config.Config{}
	reg := NewOLTRegistry(cfg, nil, "c320")

	if reg.defaultOLT != "c320" {
		t.Fatalf("expected default c320, got %s", reg.defaultOLT)
	}
	if reg.Len() != 0 {
		t.Fatal("new registry should be empty")
	}
	if reg.cfg != cfg {
		t.Fatal("config reference should be stored")
	}
}

// ===================================================================
// Helpers — verify test helper correctness
// ===================================================================

func Test_testOLTEntry(t *testing.T) {
	e := testOLTEntry("c320", "10.0.0.1", 42, map[int]int{1: 16})
	if e.OLT.ID != "c320" || e.OLT.Host != "10.0.0.1" || e.UserID != 42 {
		t.Fatalf("testOLTEntry fields wrong: %+v", e)
	}
	if e.Handler == nil || e.UC == nil || e.Repo == nil {
		t.Fatal("testOLTEntry should populate Handler, UC, Repo")
	}
	if fmt.Sprintf("%v", e.BoardPons) != "map[1:16]" {
		t.Fatalf("BoardPons wrong: %v", e.BoardPons)
	}
}

// ===================================================================
// StartPoller — HTTP-level integration tests with httptest.Server
// ===================================================================

// registryResponse is the JSON envelope the OLT registry returns.
const registryValidResponse = `{"code":200,"status":"success","data":[
	{"id":"poller-olt","user_id":1,"host":"10.99.0.1","port":161,"community":"public","boards":"1,2"}
]}`

const registryEmptyResponse = `{"code":200,"status":"success","data":[]}`

func TestOLTRegistry_StartPoller_FetchSuccessReconciles(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/registry/snmp" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(registryValidResponse))
	}))
	defer srv.Close()

	reg := NewOLTRegistry(&config.Config{}, nil, "poller-olt")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		reg.StartPoller(ctx, srv.URL, "", 10*time.Millisecond)
		close(done)
	}()

	// Wait for at least one tick to fire and reconcile.
	deadline := time.After(3 * time.Second)
	for reg.Len() == 0 {
		select {
		case <-deadline:
			cancel()
			t.Fatal("poller did not reconcile within deadline")
			return
		default:
			time.Sleep(5 * time.Millisecond)
		}
	}

	entry, ok := reg.Get("poller-olt")
	if !ok {
		cancel()
		t.Fatal("expected poller-olt entry after reconcile")
	}
	if entry.OLT.Host != "10.99.0.1" {
		t.Fatalf("expected host 10.99.0.1, got %s", entry.OLT.Host)
	}

	cancel()
	<-done

	// Clean up SNMP connections opened by reconcile.
	reg.Close()
}

func TestOLTRegistry_StartPoller_FetchFailureKeepsCurrent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()

	// Pre-populate with an existing OLT.
	reg := testRegistry("c320",
		testOLTEntry("c320", "10.0.0.1", 1, map[int]int{1: 16}),
	)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		reg.StartPoller(ctx, srv.URL, "", 10*time.Millisecond)
		close(done)
	}()

	// Let the poller tick a few times (all will fail with 502).
	time.Sleep(80 * time.Millisecond)
	cancel()
	<-done

	// The registry should still have the original OLT — failures never wipe.
	if reg.Len() != 1 {
		t.Fatalf("expected 1 OLT preserved after fetch failure, got %d", reg.Len())
	}
	if _, ok := reg.Get("c320"); !ok {
		t.Fatal("c320 should still be present after fetch failure")
	}
}

func TestOLTRegistry_StartPoller_EmptyResponseKeepsCurrent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/registry/snmp" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(registryEmptyResponse))
	}))
	defer srv.Close()

	// Pre-populate with an existing OLT.
	reg := testRegistry("c320",
		testOLTEntry("c320", "10.0.0.1", 1, map[int]int{1: 16}),
	)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		reg.StartPoller(ctx, srv.URL, "", 10*time.Millisecond)
		close(done)
	}()

	// Let the poller tick a few times (all return empty data → nil olts).
	time.Sleep(80 * time.Millisecond)
	cancel()
	<-done

	// Empty registry response should not wipe existing OLTs.
	if reg.Len() != 1 {
		t.Fatalf("expected 1 OLT preserved after empty response, got %d", reg.Len())
	}
	if _, ok := reg.Get("c320"); !ok {
		t.Fatal("c320 should still be present after empty response")
	}
}

// ===================================================================
// resolveDefaultOLT — missing-default branch
// ===================================================================

// TestResolveDefaultOLT_EmptyRegistry verifies that bare /board routes return
// 404 when the registry has no OLTs (no default to resolve).
func TestResolveDefaultOLT_EmptyRegistry(t *testing.T) {
	t.Setenv("API_KEY", "")
	reg := testRegistry("c320") // no entries
	router := loadRoutesWithRegistry(reg, nil, nil, "")

	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, httptest.NewRequest("GET", "/api/v1/board/1/pon/1", nil))
	if rr.Code != http.StatusNotFound {
		t.Errorf("bare route with empty registry: status=%d, want 404", rr.Code)
	}
}

// TestResolveDefaultOLT_OwnershipDenied verifies that a non-admin, non-owner
// principal hitting the bare /board routes gets 404 (not the default OLT data).
func TestResolveDefaultOLT_OwnershipDenied(t *testing.T) {
	uc := okUsecase{&mockOnuUsecase{}}
	entry := &OLTEntry{
		OLT:       config.OLTRuntimeConfig{ID: "c320", Host: "10.0.0.1", Port: 161, Community: "pub", UserID: 100, BoardPons: map[int]int{1: 16}},
		Repo:      &mockSnmpRepo{},
		UC:        uc,
		Handler:   handler.NewOnuHandler(uc),
		BoardPons: map[int]int{1: 16},
		UserID:    100,
	}
	reg := testRegistry("c320", entry)

	users := map[string]reqctx.Principal{
		"ownerKey":   {UserID: 100},
		"foreignKey": {UserID: 999},
		"adminKey":   {Admin: true},
	}
	router := loadRoutesWithRegistry(reg, nil, users, "")

	cases := []struct {
		name string
		key  string
		want int
	}{
		{"owner sees default", "ownerKey", http.StatusOK},
		{"foreign user denied", "foreignKey", http.StatusNotFound},
		{"admin sees default", "adminKey", http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/api/v1/board/1/pon/1", nil)
			req.Header.Set("X-API-Key", tc.key)
			rr := httptest.NewRecorder()
			router.ServeHTTP(rr, req)
			if rr.Code != tc.want {
				t.Errorf("key=%s: status=%d, want %d", tc.key, rr.Code, tc.want)
			}
		})
	}
}

func TestOLTRegistry_Hosts(t *testing.T) {
	reg := testRegistry("olt1",
		testOLTEntry("olt1", "198.51.100.10", 1, map[int]int{1: 16}),
		testOLTEntry("olt2", "192.0.2.5", 1, map[int]int{1: 16}),
		testOLTEntry("olt3", "192.0.2.5", 2, map[int]int{1: 16}),
		testOLTEntry("olt4", "  ", 2, map[int]int{1: 16}),
	)

	got := reg.Hosts()
	want := []string{"192.0.2.5", "198.51.100.10"}
	if len(got) != len(want) {
		t.Fatalf("Hosts() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("Hosts()[%d] = %q, want %q", i, got[i], want[i])
		}
	}

	reg.Close()
	if got := reg.Hosts(); len(got) != 0 {
		t.Errorf("Hosts() after Close = %v, want empty", got)
	}
}

func TestStaticOLTsConfigured(t *testing.T) {
	tests := []struct {
		name string
		olts string
		file string
		want bool
	}{
		{"none", "", "", false},
		{"whitespace only", "  ", " ", false},
		{"inline list", "a=1", "", true},
		{"file", "", "/etc/olts.json", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("OLTS", tt.olts)
			t.Setenv("OLTS_FILE", tt.file)
			if got := staticOLTsConfigured(); got != tt.want {
				t.Fatalf("staticOLTsConfigured() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestOLTRegistry_Reconcile_AutoDetectedOLTNotRebuilt(t *testing.T) {
	orig := detectVendorLive
	defer func() { detectVendorLive = orig }()
	calls := 0
	detectVendorLive = func(context.Context, repository.SnmpRepositoryInterface) (string, string, string, error) {
		calls++
		return config.VendorHSGQEPON, config.MIBProfileNSCRTV, ".1.3.6.1.4.1.17409", nil
	}

	reg := &OLTRegistry{
		entries:    map[string]*OLTEntry{},
		defaultOLT: "auto-olt",
		cfg:        &config.Config{},
	}
	olts := []config.OLTRuntimeConfig{{
		ID: "auto-olt", Vendor: config.VendorAuto, Host: "127.0.0.1", Port: 16100,
		Community: "public", BoardPons: map[int]int{1: 4}, MaxConcurrent: 2,
	}}

	reg.Reconcile(olts)
	first, ok := reg.Get("auto-olt")
	if !ok {
		t.Fatal("auto-olt not registered")
	}
	reg.Reconcile(olts)
	second, _ := reg.Get("auto-olt")

	if first.Repo != second.Repo {
		t.Fatal("identical auto OLT config must not rebuild the entry")
	}
	if calls != 1 {
		t.Fatalf("detection ran %d times, want 1", calls)
	}
	t.Cleanup(func() { reg.Reconcile(nil) })
}

func TestOLTRegistry_Reconcile_DetectionDoesNotBlockReaders(t *testing.T) {
	orig := detectVendorLive
	defer func() { detectVendorLive = orig }()
	entered := make(chan struct{})
	release := make(chan struct{})
	detectVendorLive = func(context.Context, repository.SnmpRepositoryInterface) (string, string, string, error) {
		close(entered)
		<-release
		return config.VendorHSGQEPON, config.MIBProfileNSCRTV, ".1.3.6.1.4.1.17409", nil
	}

	reg := &OLTRegistry{
		entries:    map[string]*OLTEntry{},
		defaultOLT: "auto-olt",
		cfg:        &config.Config{},
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		reg.Reconcile([]config.OLTRuntimeConfig{{
			ID: "auto-olt", Vendor: config.VendorAuto, Host: "127.0.0.1", Port: 16101,
			Community: "public", BoardPons: map[int]int{1: 4}, MaxConcurrent: 2,
		}})
	}()
	<-entered

	readDone := make(chan struct{})
	go func() {
		reg.Len()
		close(readDone)
	}()
	select {
	case <-readDone:
	case <-time.After(2 * time.Second):
		t.Fatal("registry readers blocked while vendor detection is in flight")
	}

	close(release)
	<-done
	t.Cleanup(func() { reg.Reconcile(nil) })
}

func TestClosedRegistryRejectsReconcile(t *testing.T) {
	reg := testRegistry("")
	reg.Close()
	reg.Reconcile([]config.OLTRuntimeConfig{{ID: "late", Host: "127.0.0.1", Port: 161, Vendor: config.VendorZTE}})
	if reg.Len() != 0 {
		t.Fatal("registry reopened")
	}
}

func TestETGORegistrationLimits(t *testing.T) {
	orig := detectVendorLive
	defer func() { detectVendorLive = orig }()
	detectVendorLive = func(context.Context, repository.SnmpRepositoryInterface) (string, string, string, error) {
		return config.VendorZTEEPON, "", "", nil
	}
	for _, vendor := range []string{config.VendorZTEEPON, config.VendorAuto} {
		reg := testRegistry("etgo")
		olt := config.OLTRuntimeConfig{ID: "etgo", Host: "127.0.0.1", Port: 16100, Community: "public", Vendor: vendor, BoardPons: map[int]int{1: 16}, MaxConcurrent: 1}
		reg.Reconcile([]config.OLTRuntimeConfig{olt})
		if reg.Len() != 0 {
			t.Fatalf("%s accepted 16 ports", vendor)
		}
		olt.BoardPons = map[int]int{1: 8}
		reg.Reconcile([]config.OLTRuntimeConfig{olt})
		if reg.Len() != 1 {
			t.Fatalf("%s rejected 8 ports", vendor)
		}
		reg.Close()
	}
}

func TestDeviceCacheNamespace(t *testing.T) {
	o := config.OLTRuntimeConfig{ID: "a", Host: "192.0.2.1", Port: 161, BoardPons: map[int]int{1: 8, 2: 16}}
	key := deviceCacheNamespace(o, config.VendorZTE)
	copyOLT := o
	copyOLT.Community = "changed"
	copyOLT.BoardPons = map[int]int{2: 16, 1: 8}
	if key != deviceCacheNamespace(copyOLT, config.VendorZTE) {
		t.Fatal("unstable key")
	}
	for _, change := range []func(*config.OLTRuntimeConfig){
		func(v *config.OLTRuntimeConfig) { v.Host = "192.0.2.2" },
		func(v *config.OLTRuntimeConfig) { v.CacheGeneration = "2" },
		func(v *config.OLTRuntimeConfig) { v.Port++ },
	} {
		other := o
		change(&other)
		if key == deviceCacheNamespace(other, config.VendorZTE) || oltChangeKey(o) == oltChangeKey(other) {
			t.Fatal("reused device")
		}
	}
	if key == deviceCacheNamespace(o, config.VendorZTEC600) {
		t.Fatal("shared key across vendors")
	}
}

func TestFixedOLTBoards(t *testing.T) {
	orig := detectVendorLive
	defer func() { detectVendorLive = orig }()
	detectVendorLive = func(context.Context, repository.SnmpRepositoryInterface) (string, string, string, error) {
		return config.VendorHiOSO, "", "", nil
	}
	for _, vendor := range []string{config.VendorHSGQEPON, config.VendorHSGQGPON, config.VendorHiOSO, config.VendorCDataEPON, config.VendorCDataGPON, config.VendorAuto} {
		reg := testRegistry("fixed")
		olt := config.OLTRuntimeConfig{ID: "fixed", Host: "127.0.0.1", Port: 16101, Community: "public", Vendor: vendor, BoardPons: map[int]int{1: 8, 2: 8}, MaxConcurrent: 1}
		reg.Reconcile([]config.OLTRuntimeConfig{olt})
		if reg.Len() != 0 {
			t.Fatalf("%s accepted board 2", vendor)
		}
		olt.BoardsImplicit = true
		reg.Reconcile([]config.OLTRuntimeConfig{olt})
		targets := reg.PowerMonitorTargets()
		if len(targets) != 1 || len(targets[0].BoardPons) != 1 || targets[0].BoardPons[1] != 8 {
			t.Fatalf("%s: %+v", vendor, targets)
		}
		reg.Close()
	}
}

func TestCloseCancelsAutoDetection(t *testing.T) {
	orig := detectVendorLive
	defer func() { detectVendorLive = orig }()
	started := make(chan struct{})
	detectVendorLive = func(ctx context.Context, _ repository.SnmpRepositoryInterface) (string, string, string, error) {
		close(started)
		<-ctx.Done()
		return "", "", "", ctx.Err()
	}
	reg := testRegistry("a")
	done := make(chan struct{})
	go func() {
		defer close(done)
		reg.Reconcile([]config.OLTRuntimeConfig{
			{ID: "a", Host: "127.0.0.1", Port: 16101, Community: "public", Vendor: config.VendorZTE},
			{ID: "b", Host: "127.0.0.1", Port: 16102, Community: "public", Vendor: config.VendorAuto},
		})
	}()
	select {
	case <-started:
	case <-done:
		t.Fatal("missing detection")
	}
	start := time.Now()
	reg.Close()
	<-done
	if time.Since(start) > 2*time.Second || reg.Len() != 0 {
		t.Fatal("shutdown did not interrupt discovery")
	}
}

func TestPollerCancelsPendingRequest(t *testing.T) {
	started := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reg := testRegistry("a")
	defer reg.Close()
	done := make(chan struct{})
	go func() { defer close(done); reg.StartPoller(ctx, srv.URL, "", time.Millisecond) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("no poll")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("registry request not canceled")
	}
}
