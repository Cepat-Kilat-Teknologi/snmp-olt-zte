package usecase

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/config"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/model"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/repository"
	"github.com/alicebob/miniredis/v2"
	"github.com/gosnmp/gosnmp"
	"github.com/redis/go-redis/v9"
)

type stubDriver struct {
	vendor        string
	maxOnu        int
	onus          []model.ONUInfoPerBoard
	detail        model.ONUCustomerInfo
	occupiedIDs   []int
	serials       []model.OnuSerialNumber
	fetchListErr  error
	fetchDetailEr error
	fetchOccErr   error
	fetchSerErr   error
	fetchListCnt  int
	invalidateCnt int
	panicSignal   chan struct{}
}

func (s *stubDriver) Vendor() string    { return s.vendor }
func (s *stubDriver) MaxOnuPerPon() int { return s.maxOnu }
func (s *stubDriver) FetchBoardPonONUs(context.Context, int, int) ([]model.ONUInfoPerBoard, error) {
	if s.panicSignal != nil {
		close(s.panicSignal)
		panic("driver parser blew up")
	}
	s.fetchListCnt++
	if s.fetchListErr != nil {
		return nil, s.fetchListErr
	}
	return s.onus, nil
}
func (s *stubDriver) FetchONUDetail(context.Context, int, int, int) (model.ONUCustomerInfo, error) {
	if s.fetchDetailEr != nil {
		return model.ONUCustomerInfo{}, s.fetchDetailEr
	}
	return s.detail, nil
}
func (s *stubDriver) FetchOccupiedOnuIDs(context.Context, int, int) ([]int, error) {
	if s.fetchOccErr != nil {
		return nil, s.fetchOccErr
	}
	return s.occupiedIDs, nil
}
func (s *stubDriver) FetchOnuSerials(context.Context, int, int) ([]model.OnuSerialNumber, error) {
	if s.fetchSerErr != nil {
		return nil, s.fetchSerErr
	}
	return s.serials, nil
}
func (s *stubDriver) ClassifyUplinkPort(ifName string) (string, bool) {
	return driver.DefaultClassifyUplinkPort(ifName)
}
func (s *stubDriver) InvalidatePonCache(int, int) {
	s.invalidateCnt++
}

type stubSNMPRepo struct {
	getFn  func(ctx context.Context, oids []string) (*gosnmp.SnmpPacket, error)
	walkFn func(ctx context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error
}

func (s *stubSNMPRepo) Get(ctx context.Context, oids []string) (*gosnmp.SnmpPacket, error) {
	if s.getFn != nil {
		return s.getFn(ctx, oids)
	}
	return &gosnmp.SnmpPacket{}, nil
}
func (s *stubSNMPRepo) Walk(ctx context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
	return s.walkFn(ctx, oid, fn)
}
func (s *stubSNMPRepo) BulkWalk(ctx context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
	return s.walkFn(ctx, oid, fn)
}
func (s *stubSNMPRepo) Ping(context.Context) error { return nil }
func (s *stubSNMPRepo) Close()                     {}

func TestDriverUsecase_CachePaginationAndEmptyIDs(t *testing.T) {
	mr := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer func() { _ = rc.Close() }()

	bpMap, err := config.InitializeBoardPonMapFromSpecs(map[int]int{1: 4})
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		BoardPonMap: bpMap,
		CacheCfg: config.CacheConfig{
			ONUInfoTTL:    600,
			ONUDetailTTL:  300,
			EmptyOnuIDTTL: 60,
		},
	}

	drv := &stubDriver{
		vendor: config.VendorHSGQEPON,
		maxOnu: 64,
		onus: []model.ONUInfoPerBoard{
			{Board: 1, PON: 1, ID: 1, Name: "A", SerialNumber: "AA:BB:CC:DD:EE:01", RXPower: "-18.50", Status: "Online"},
			{Board: 1, PON: 1, ID: 2, Name: "B", SerialNumber: "AA:BB:CC:DD:EE:02", RXPower: "-20.00", Status: "Online"},
			{Board: 1, PON: 1, ID: 3, Name: "C", SerialNumber: "AA:BB:CC:DD:EE:03", RXPower: "", Status: "Offline"},
		},
		occupiedIDs: []int{1, 2, 3},
		serials: []model.OnuSerialNumber{
			{Board: 1, PON: 1, ID: 1, SerialNumber: "AA:BB:CC:DD:EE:01"},
		},
		detail: model.ONUCustomerInfo{Board: 1, PON: 1, ID: 1, Name: "A", Status: "Online"},
	}

	uc := NewDriverUsecaseForOLT(drv, &stubSNMPRepo{walkFn: func(context.Context, string, func(gosnmp.SnmpPDU) error) error { return nil }}, repository.NewOnuRedisRepo(rc), cfg, "hsgq-epon-8p")
	ctx := context.Background()

	// 1st call hits driver, 2nd call hits Redis cache
	got, err := uc.GetByBoardIDAndPonID(ctx, 1, 1)
	if err != nil || len(got) != 3 {
		t.Fatalf("GetByBoardIDAndPonID = %d, err = %v", len(got), err)
	}
	_, err = uc.GetByBoardIDAndPonID(ctx, 1, 1)
	if err != nil || drv.fetchListCnt != 1 {
		t.Fatalf("expected cache hit (fetchListCnt=%d, err=%v)", drv.fetchListCnt, err)
	}

	// Pagination
	page, total, err := uc.GetByBoardIDAndPonIDWithPagination(ctx, 1, 1, 2, 2)
	if err != nil || total != 3 || len(page) != 1 || page[0].ID != 3 {
		t.Fatalf("pagination got len=%d total=%d page=%+v err=%v", len(page), total, page, err)
	}

	// Empty ONU IDs bounded by maxOnu=64 (64 - 3 = 61)
	empty, err := uc.GetEmptyOnuID(ctx, 1, 1)
	if err != nil || len(empty) != 61 || empty[0].ID != 4 || empty[len(empty)-1].ID != 64 {
		t.Fatalf("empty ids len=%d err=%v", len(empty), err)
	}

	// DeleteCache invalidates and forces fresh driver fetch
	if err := uc.DeleteCache(ctx, 1, 1); err != nil {
		t.Fatal(err)
	}
	if drv.invalidateCnt != 1 {
		t.Fatalf("expected invalidateCnt=1 after DeleteCache, got %d", drv.invalidateCnt)
	}
	if err := uc.InvalidateONUCache(ctx, 1, 1, 1); err != nil {
		t.Fatal(err)
	}
	if drv.invalidateCnt != 2 {
		t.Fatalf("expected invalidateCnt=2 after InvalidateONUCache, got %d", drv.invalidateCnt)
	}
	_, _ = uc.GetByBoardIDAndPonID(ctx, 1, 1)
	if drv.fetchListCnt != 2 {
		t.Fatalf("expected fetchListCnt=2 after DeleteCache, got %d", drv.fetchListCnt)
	}
}

func TestDriverUsecase_GetUplinkTopology_BestEffortEntityMIB(t *testing.T) {
	mr := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer func() { _ = rc.Close() }()

	snmp := &stubSNMPRepo{
		getFn: func(_ context.Context, oids []string) (*gosnmp.SnmpPacket, error) {
			if len(oids) == 1 && oids[0] == driver.OIDSysDescr {
				return &gosnmp.SnmpPacket{
					Variables: []gosnmp.SnmpPDU{{Name: driver.OIDSysDescr, Value: []byte("HSGQ-XE08ID")}},
				}, nil
			}
			return &gosnmp.SnmpPacket{}, nil
		},
		walkFn: func(_ context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
			switch oid {
			case config.OidIfName:
				_ = fn(gosnmp.SnmpPDU{Name: config.OidIfName + ".10", Value: []byte("GE01")})
				_ = fn(gosnmp.SnmpPDU{Name: config.OidIfName + ".11", Value: []byte("XGE04")})
				_ = fn(gosnmp.SnmpPDU{Name: config.OidIfName + ".12", Value: []byte("PON01")})
			case config.OidIfAdminStatus, config.OidIfOperStatus:
				_ = fn(gosnmp.SnmpPDU{Name: oid + ".10", Value: 1})
				_ = fn(gosnmp.SnmpPDU{Name: oid + ".11", Value: 1})
			case config.OidIfHighSpeed:
				_ = fn(gosnmp.SnmpPDU{Name: oid + ".10", Value: 1000})
				_ = fn(gosnmp.SnmpPDU{Name: oid + ".11", Value: 10000})
			}
			return nil
		},
	}

	uc := NewDriverUsecaseForOLT(&stubDriver{vendor: config.VendorHSGQEPON, maxOnu: 64}, snmp, repository.NewOnuRedisRepo(rc), &config.Config{}, "hsgq1")
	topo, err := uc.GetUplinkTopology(context.Background())
	if err != nil {
		t.Fatalf("GetUplinkTopology: %v", err)
	}
	if len(topo.Ports) != 2 {
		t.Fatalf("ports len = %d, want 2: %+v", len(topo.Ports), topo.Ports)
	}
	if topo.Ports[0].Name != "GE01" || topo.Ports[0].Port != 1 || topo.Ports[1].Name != "XGE04" || topo.Ports[1].Port != 4 {
		t.Fatalf("unexpected uplink port parsing: %+v", topo.Ports)
	}
	if len(topo.Cards) != 1 || topo.Cards[0].EntIndex != 1 || topo.Cards[0].Slot != 1 || topo.Cards[0].Type != "HSGQ-XE08ID" || topo.Cards[0].Role != "epon" {
		t.Fatalf("unexpected sysDescr fallback cards: %+v", topo.Cards)
	}
}

func TestDriverUsecase_ParseUplinkLocationAndHelpers(t *testing.T) {
	cases := []struct {
		name              string
		shelf, slot, port int
	}{
		{"xgei_1/19/1", 1, 19, 1},
		{"ge 0/0/2", 0, 0, 2},
		{"ge1/4", 1, 1, 4},
		{"XGE04", 1, 1, 4},
		{"unknown-if", 0, 0, 0},
	}
	for _, tc := range cases {
		sh, sl, pt := parseUplinkLocation(tc.name)
		if sh != tc.shelf || sl != tc.slot || pt != tc.port {
			t.Errorf("parseUplinkLocation(%q) = (%d,%d,%d), want (%d,%d,%d)", tc.name, sh, sl, pt, tc.shelf, tc.slot, tc.port)
		}
	}

	u := &driverUsecase{drv: &stubDriver{maxOnu: 0}}
	if got := u.cacheKey("k"); got != "k" {
		t.Fatalf("cacheKey empty oltID = %q, want k", got)
	}
	if got := u.maxOnuPerPon(); got != MaxOnuIDPerPon {
		t.Fatalf("maxOnuPerPon fallback = %d, want %d", got, MaxOnuIDPerPon)
	}
}

func TestDriverUsecase_DoSharedCancelAndPanic(t *testing.T) {
	u := &driverUsecase{drv: &stubDriver{maxOnu: 64}}

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := u.doShared(canceledCtx, "k1", func(context.Context) (interface{}, error) {
		return nil, nil
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	// Context expires while shared work is blocked
	shortCtx, shortCancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer shortCancel()
	if _, err := u.doShared(shortCtx, "k2", func(context.Context) (interface{}, error) {
		time.Sleep(150 * time.Millisecond)
		return "late", nil
	}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded, got %v", err)
	}

	// Panic recovery
	if _, err := u.doShared(context.Background(), "k3", func(context.Context) (interface{}, error) {
		panic("boom")
	}); err == nil {
		t.Fatal("expected error from recovered panic")
	}
}

func TestDriverUsecase_AllMethodsAndErrorPaths(t *testing.T) {
	mr := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer func() { _ = rc.Close() }()

	bpMap, _ := config.InitializeBoardPonMapFromSpecs(map[int]int{1: 2})
	cfg := &config.Config{
		BoardPonMap: bpMap,
		CacheCfg:    config.CacheConfig{ONUInfoTTL: 100, ONUDetailTTL: 60, EmptyOnuIDTTL: 60},
	}
	drv := &stubDriver{
		vendor: config.VendorHSGQEPON,
		maxOnu: 64,
		onus: []model.ONUInfoPerBoard{
			{Board: 1, PON: 1, ID: 1, Name: "A", Status: "Online"},
			{Board: 1, PON: 1, ID: 2, Name: "B", Status: "Online"},
			{Board: 1, PON: 1, ID: 3, Name: "C", Status: "Offline"},
			{Board: 1, PON: 1, ID: 4, Name: "D", Status: "Online"},
		},
		detail:      model.ONUCustomerInfo{Board: 1, PON: 1, ID: 1, Name: "A", Status: "Online"},
		occupiedIDs: []int{1, 2},
		serials:     []model.OnuSerialNumber{{Board: 1, PON: 1, ID: 1, SerialNumber: "AA:BB:CC:DD:EE:01"}},
	}
	uc := NewDriverUsecaseForOLT(drv, &stubSNMPRepo{walkFn: func(context.Context, string, func(gosnmp.SnmpPDU) error) error { return nil }}, repository.NewOnuRedisRepo(rc), cfg, "olt1")
	ctx := context.Background()

	// Invalid board/pon errors
	if _, err := uc.GetByBoardIDAndPonID(ctx, 9, 1); err == nil {
		t.Error("expected error for invalid board/pon on list")
	}
	if _, err := uc.GetByBoardIDPonIDAndOnuID(ctx, 9, 1, 1); err == nil {
		t.Error("expected error for invalid board/pon on detail")
	}
	if _, err := uc.GetEmptyOnuID(ctx, 9, 1); err == nil {
		t.Error("expected error for invalid board/pon on empty")
	}
	if _, err := uc.GetOnuIDAndSerialNumber(ctx, 9, 1); err == nil {
		t.Error("expected error for invalid board/pon on serials")
	}
	if err := uc.UpdateEmptyOnuID(ctx, 9, 1); err == nil {
		t.Error("expected error for invalid board/pon on update empty")
	}
	if err := uc.DeleteCache(ctx, 9, 1); err == nil {
		t.Error("expected validation error for invalid board/pon on delete cache")
	}

	// Detail happy + error
	if d, err := uc.GetByBoardIDPonIDAndOnuID(ctx, 1, 1, 1); err != nil || d.Name != "A" {
		t.Fatalf("detail = %+v, err = %v", d, err)
	}
	drv.fetchDetailEr = errors.New("detail err")
	if _, err := uc.GetByBoardIDPonIDAndOnuID(ctx, 1, 1, 1); err == nil {
		t.Error("expected detail error")
	}
	drv.fetchDetailEr = nil

	// Empty ONU IDs: miss -> cache hit -> nocache -> error
	if _, err := uc.GetEmptyOnuID(ctx, 1, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := uc.GetEmptyOnuID(ctx, 1, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := uc.GetEmptyOnuID(WithNoCache(ctx), 1, 1); err != nil {
		t.Fatal(err)
	}
	drv.fetchOccErr = errors.New("occ err")
	if _, err := uc.GetEmptyOnuID(WithNoCache(ctx), 1, 1); err == nil {
		t.Error("expected empty error")
	}
	if err := uc.UpdateEmptyOnuID(ctx, 1, 1); err == nil {
		t.Error("expected update empty error")
	}
	drv.fetchOccErr = nil
	if err := uc.UpdateEmptyOnuID(ctx, 1, 1); err != nil {
		t.Fatalf("UpdateEmptyOnuID: %v", err)
	}

	// Serials: miss -> hit -> nocache -> partial (not cached) -> error
	if list, err := uc.GetOnuIDAndSerialNumber(ctx, 1, 1); err != nil || len(list) != 1 {
		t.Fatalf("serials = %+v, err = %v", list, err)
	}
	if list, err := uc.GetOnuIDAndSerialNumber(ctx, 1, 1); err != nil || len(list) != 1 {
		t.Fatalf("serials cached = %+v, err = %v", list, err)
	}
	drv.serials = []model.OnuSerialNumber{{Board: 1, PON: 1, ID: 1, SerialError: true}}
	if list, err := uc.GetOnuIDAndSerialNumber(WithNoCache(ctx), 1, 1); err != nil || !list[0].SerialError {
		t.Fatalf("serials partial = %+v, err = %v", list, err)
	}
	drv.fetchSerErr = errors.New("ser err")
	if _, err := uc.GetOnuIDAndSerialNumber(WithNoCache(ctx), 1, 1); err == nil {
		t.Error("expected serials error")
	}
	drv.fetchSerErr = nil
	drv.serials = []model.OnuSerialNumber{{Board: 1, PON: 1, ID: 1, SerialNumber: "AA:BB:CC:DD:EE:01"}}

	// Pagination branches: page 1 (full), page 3 (startIndex >= count), page 99 (out of range), error
	if p, total, err := uc.GetByBoardIDAndPonIDWithPagination(ctx, 1, 1, 1, 2); err != nil || total != 4 || len(p) != 2 {
		t.Fatalf("page 1 = len %d total %d err %v", len(p), total, err)
	}
	if p, total, err := uc.GetByBoardIDAndPonIDWithPagination(ctx, 1, 1, 3, 2); err != nil || total != 4 || len(p) != 0 {
		t.Fatalf("page 3 = len %d total %d err %v", len(p), total, err)
	}
	if p, total, err := uc.GetByBoardIDAndPonIDWithPagination(ctx, 1, 1, 99, 2); err != nil || total != 4 || len(p) != 0 {
		t.Fatalf("page 99 = len %d total %d err %v", len(p), total, err)
	}
	if _, _, err := uc.GetByBoardIDAndPonIDWithPagination(ctx, 9, 1, 1, 2); err == nil {
		t.Error("expected pagination error on invalid board/pon")
	}

	// Background refresh when TTL < ONUInfoTTL/5 (100/5 = 20s)
	redisKey := "olt_olt1_" + GenerateRedisKey(RedisKeyTypeONUInfo, 1, 1)
	mr.SetTTL(redisKey, 5*time.Second)
	if _, err := uc.GetByBoardIDAndPonID(ctx, 1, 1); err != nil {
		t.Fatal(err)
	}
	// The refresh rewrites the key with the full TTL; wait for it before mutating drv.
	deadline := time.Now().Add(5 * time.Second)
	for mr.TTL(redisKey) <= 5*time.Second {
		if time.Now().After(deadline) {
			t.Fatal("background refresh did not renew the cache TTL")
		}
		time.Sleep(5 * time.Millisecond)
	}

	// PreWarmCache: success + error + canceled
	uc.PreWarmCache(ctx)
	drv.fetchListErr = errors.New("warm err")
	_ = uc.DeleteCache(ctx, 1, 1)
	_ = uc.DeleteCache(ctx, 1, 2)
	uc.PreWarmCache(ctx)
	drv.fetchListErr = nil

	cctx, ccancel := context.WithCancel(context.Background())
	ccancel()
	uc.PreWarmCache(cctx)

	// Redis failure paths (close miniredis)
	mr.Close()
	if _, err := uc.GetByBoardIDAndPonID(ctx, 1, 1); err != nil {
		t.Fatalf("list should still succeed on redis save err: %v", err)
	}
	if _, err := uc.GetEmptyOnuID(WithNoCache(ctx), 1, 1); err != nil {
		t.Fatalf("empty should still succeed on redis save err: %v", err)
	}
	if _, err := uc.GetOnuIDAndSerialNumber(WithNoCache(ctx), 1, 1); err != nil {
		t.Fatalf("serials should still succeed on redis save err: %v", err)
	}
	if err := uc.UpdateEmptyOnuID(ctx, 1, 1); err == nil {
		t.Error("expected redis error from UpdateEmptyOnuID when redis closed")
	}
	if err := uc.DeleteCache(ctx, 1, 1); err == nil {
		t.Error("expected redis error from DeleteCache when redis closed")
	}
}

func TestDriverUsecase_GetUplinkTopology_EntityMIBSortingAndErrors(t *testing.T) {
	mr := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer func() { _ = rc.Close() }()

	// Error on ifName walk
	errSNMP := &stubSNMPRepo{walkFn: func(context.Context, string, func(gosnmp.SnmpPDU) error) error {
		return errors.New("walk failed")
	}}
	ucErr := NewDriverUsecaseForOLT(&stubDriver{vendor: config.VendorZTEC600, maxOnu: 128}, errSNMP, repository.NewOnuRedisRepo(rc), &config.Config{}, "c600")
	if _, err := ucErr.GetUplinkTopology(context.Background()); err == nil {
		t.Fatal("expected error on ifName walk failure")
	}

	// ENTITY-MIB cards + multi-slot port sorting + bad trailingIndex ignored
	fullSNMP := &stubSNMPRepo{
		walkFn: func(_ context.Context, oid string, fn func(gosnmp.SnmpPDU) error) error {
			switch oid {
			case config.OidIfName:
				_ = fn(gosnmp.SnmpPDU{Name: "bad", Value: []byte("gei_1/1/1")})
				_ = fn(gosnmp.SnmpPDU{Name: config.OidIfName + ".1", Value: []byte("xgei_1/19/2")})
				_ = fn(gosnmp.SnmpPDU{Name: config.OidIfName + ".2", Value: []byte("gei_1/10/1")})
				_ = fn(gosnmp.SnmpPDU{Name: config.OidIfName + ".3", Value: []byte("xgei_1/19/1")})
				_ = fn(gosnmp.SnmpPDU{Name: config.OidIfName + ".4", Value: []byte("gei_1/19/1")})
			case config.OidIfAdminStatus, config.OidIfOperStatus:
				for i := 1; i <= 4; i++ {
					_ = fn(gosnmp.SnmpPDU{Name: oid + "." + string(rune('0'+i)), Value: 1})
				}
			case config.OidIfHighSpeed:
				for i := 1; i <= 4; i++ {
					_ = fn(gosnmp.SnmpPDU{Name: oid + "." + string(rune('0'+i)), Value: 10000})
				}
			case config.OidEntPhysicalClass:
				_ = fn(gosnmp.SnmpPDU{Name: oid + ".30", Value: entPhysicalClassModule})
				_ = fn(gosnmp.SnmpPDU{Name: oid + ".20", Value: entPhysicalClassModule})
				_ = fn(gosnmp.SnmpPDU{Name: oid + ".10", Value: 10}) // port (skipped)
			case config.OidEntPhysicalDescr:
				_ = fn(gosnmp.SnmpPDU{Name: oid + ".30", Value: []byte("HUVQ")})
				_ = fn(gosnmp.SnmpPDU{Name: oid + ".20", Value: []byte("GTGH")})
			}
			return nil
		},
	}
	ucFull := NewDriverUsecaseForOLT(&stubDriver{vendor: config.VendorZTEC600, maxOnu: 128}, fullSNMP, repository.NewOnuRedisRepo(rc), &config.Config{}, "c600")
	topo, err := ucFull.GetUplinkTopology(context.Background())
	if err != nil {
		t.Fatalf("GetUplinkTopology: %v", err)
	}
	if len(topo.Cards) != 2 || topo.Cards[0].Slot != 1 || topo.Cards[1].Slot != 2 {
		t.Fatalf("unexpected cards: %+v", topo.Cards)
	}
	if len(topo.Ports) != 4 || topo.Ports[0].Name != "gei_1/10/1" || topo.Ports[1].Name != "gei_1/19/1" {
		t.Fatalf("unexpected sorted ports: %+v", topo.Ports)
	}

	// GPON sysDescr fallback when ENTITY-MIB empty
	gponSNMP := &stubSNMPRepo{
		getFn: func(context.Context, []string) (*gosnmp.SnmpPacket, error) {
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{{Name: driver.OIDSysDescr, Value: []byte("FD1602S-B1")}},
			}, nil
		},
		walkFn: func(context.Context, string, func(gosnmp.SnmpPDU) error) error { return nil },
	}
	ucGpon := NewDriverUsecaseForOLT(&stubDriver{vendor: config.VendorCDataGPON, maxOnu: 128}, gponSNMP, repository.NewOnuRedisRepo(rc), &config.Config{}, "cdata1")
	gTopo, err := ucGpon.GetUplinkTopology(context.Background())
	if err != nil || len(gTopo.Cards) != 1 || gTopo.Cards[0].Role != "gpon" {
		t.Fatalf("gpon fallback cards = %+v, err = %v", gTopo, err)
	}
}

func TestDriverUsecase_BackgroundRefreshPanicIsRecovered(t *testing.T) {
	mr := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer func() { _ = rc.Close() }()

	bpMap, err := config.InitializeBoardPonMapFromSpecs(map[int]int{1: 2})
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		BoardPonMap: bpMap,
		CacheCfg:    config.CacheConfig{ONUInfoTTL: 100, ONUDetailTTL: 60, EmptyOnuIDTTL: 60},
	}
	drv := &stubDriver{
		vendor: config.VendorHSGQEPON,
		maxOnu: 64,
		onus:   []model.ONUInfoPerBoard{{Board: 1, PON: 1, ID: 1, Name: "A", Status: "Online"}},
	}
	uc := NewDriverUsecaseForOLT(drv, &stubSNMPRepo{}, repository.NewOnuRedisRepo(rc), cfg, "olt1")
	ctx := context.Background()

	if _, err = uc.GetByBoardIDAndPonID(ctx, 1, 1); err != nil {
		t.Fatal(err)
	}

	redisKey := "olt_olt1_" + GenerateRedisKey(RedisKeyTypeONUInfo, 1, 1)
	mr.SetTTL(redisKey, 5*time.Second)
	drv.panicSignal = make(chan struct{})

	got, err := uc.GetByBoardIDAndPonID(ctx, 1, 1)
	if err != nil || len(got) != 1 {
		t.Fatalf("want cached 1 ONU, got %v err=%v", got, err)
	}

	select {
	case <-drv.panicSignal:
	case <-time.After(2 * time.Second):
		t.Fatal("background refresh never ran")
	}
	// An unrecovered panic in the singleflight goroutine kills the test binary.
	for i := 0; i < 100; i++ {
		runtime.Gosched()
	}
}

func TestCacheRevisionAcrossReplicas(t *testing.T) {
	mr := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer func() { _ = rc.Close() }()
	repo := repository.NewOnuRedisRepo(rc)
	drv := &stubDriver{}
	bp, err := config.InitializeBoardPonMap([]int{1}, 1)
	if err != nil {
		t.Fatal(err)
	}
	uc := &driverUsecase{drv: drv, redisRepository: repo, cfg: &config.Config{BoardPonMap: bp}}
	ctx := context.Background()
	otherClient := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer otherClient.Close()
	other := &driverUsecase{drv: &stubDriver{}, redisRepository: repository.NewOnuRedisRepo(otherClient), cfg: uc.cfg}
	old, _ := beginPonRead(ctx, other.redisRepository, other.cacheKey, 1, 1)
	if err := uc.InvalidateONUCache(ctx, 1, 1, 1); err != nil {
		t.Fatal(err)
	}
	current, _ := beginPonRead(ctx, uc.redisRepository, uc.cacheKey, 1, 1)
	key := GenerateRedisKey(RedisKeyTypeONUInfo, 1, 1)
	if err := repo.SaveONUInfoList(current, key, 60, []model.ONUInfoPerBoard{{ID: 2}}); err != nil {
		t.Fatal(err)
	}
	if err := other.redisRepository.SaveONUInfoList(old, key, 60, []model.ONUInfoPerBoard{{ID: 1}}); !errors.Is(err, repository.ErrCacheSuperseded) {
		t.Fatalf("stale write: %v", err)
	}
	got, err := repo.GetONUInfoList(ctx, key)
	if err != nil || len(got) != 1 || got[0].ID != 2 {
		t.Fatalf("stale write: %v %v", got, err)
	}
	_ = rc.Close()
	if uc.InvalidateONUCache(ctx, 1, 1, 1) == nil || drv.invalidateCnt != 2 {
		t.Fatal("expected Redis error and local invalidation")
	}
}

type blockedInventory struct {
	*stubDriver
	started, resume chan struct{}
}

func (d *blockedInventory) FetchOccupiedOnuIDs(ctx context.Context, _, _ int) ([]int, error) {
	close(d.started)
	select {
	case <-d.resume:
		return []int{1}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestUpdateSupersededByClear(t *testing.T) {
	mr := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer rc.Close()
	d := &blockedInventory{&stubDriver{maxOnu: 64}, make(chan struct{}), make(chan struct{})}
	uc := &driverUsecase{drv: d, redisRepository: repository.NewOnuRedisRepo(rc), cfg: createTestConfig()}
	done := make(chan error, 1)
	go func() { done <- uc.UpdateEmptyOnuID(t.Context(), 1, 1) }()
	select {
	case <-d.started:
	case err := <-done:
		t.Fatalf("early return %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("update blocked")
	}
	err := uc.DeleteCache(t.Context(), 1, 1)
	close(d.resume)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, repository.ErrCacheSuperseded) {
		t.Fatalf("unexpected update result %v", err)
	}
}

func TestOfflineSnapshot(t *testing.T) {
	rows := []model.ONUInfoPerBoard{{Status: "Offline", RXPower: "-5.00"}}
	if normalizeONUList(rows)[0].RXPower != "N/A" || rows[0].RXPower != "-5.00" {
		t.Fatal("list normalization")
	}
	detail := normalizeONUDetail(model.ONUCustomerInfo{ID: 1, Status: "Offline", RXPower: "-20", TXPower: "2"})
	if detail.RXPower != "N/A" || detail.TXPower != "N/A" {
		t.Fatal("detail normalization")
	}
}
