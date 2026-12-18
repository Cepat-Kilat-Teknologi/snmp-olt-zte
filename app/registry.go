package app

import (
	"context"
	"crypto/sha256"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/config"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver"
	_ "github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver/cdata"
	_ "github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver/hioso"
	_ "github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver/hsgq"
	_ "github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver/zte"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/handler"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/repository"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/trap"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/usecase"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/pkg/logger"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/pkg/snmp"
	"go.uber.org/zap"
)

// defaultPollInterval is the default OLT registry poll interval. Override
// with REGISTRY_POLL_INTERVAL (Go duration); "0" disables polling entirely.
const defaultPollInterval = 30 * time.Second

// OLTEntry holds the full runtime stack for a single OLT: SNMP connection pool,
// repository, usecase, handler, and the topology metadata the router needs for
// board/pon validation and per-tenant auth. Exported so routes.go can read its
// fields through the registry.
type OLTEntry struct {
	OLT          config.OLTRuntimeConfig
	Vendor       string
	MaxOnuPerPon int
	Repo         repository.SnmpRepositoryInterface
	UC           usecase.OnuUseCaseInterface
	Handler      *handler.OnuHandler
	BoardPons    map[int]int // physical slot -> PON count (used by ValidateBoardPonParams)
	UserID       int         // owner tenant id (used by RequireOLTOwner)

	// Lifecycle of background work bound to this entry (see GoForEach). It is
	// shared by the copies Reconcile makes on a metadata-only update, and it
	// is retired when Reconcile removes or rebuilds the OLT.
	lcOnce sync.Once
	lc     *entryLifecycle
}

// entryLifecycle tracks the background workers bound to one OLT stack. The
// context is canceled when the stack is retired, and the SNMP pool is closed
// only after every worker has returned, so a long-running job such as the
// cache pre-warm never runs against a closed pool.
type entryLifecycle struct {
	ctx     context.Context
	cancel  context.CancelFunc
	workers sync.WaitGroup
	active  atomic.Int32
}

// lifecycle returns the entry's lifecycle, creating it on first use. Safe for
// concurrent callers.
func (e *OLTEntry) lifecycle() *entryLifecycle {
	e.lcOnce.Do(func() {
		if e.lc == nil {
			ctx, cancel := context.WithCancel(context.Background())
			e.lc = &entryLifecycle{ctx: ctx, cancel: cancel}
		}
	})
	return e.lc
}

// OLTRegistry is a thread-safe, dynamically-updatable registry of OLT runtime
// stacks. It replaces the static []oltRoute built at startup: new OLTs appear,
// changed OLTs reconnect, and removed OLTs clean up — all without a restart.
type OLTRegistry struct {
	// reconcileMu serializes Reconcile calls so the unlocked build phase
	// cannot interleave with another reconcile.
	reconcileMu sync.Mutex
	closed      bool               // guarded by mu
	stopBuild   context.CancelFunc // guarded by mu
	mu          sync.RWMutex
	entries     map[string]*OLTEntry
	defaultOLT  string
	cfg         *config.Config
	redisRepo   repository.OnuRedisRepositoryInterface
}

// NewOLTRegistry creates an empty registry. Call Reconcile to populate it with
// the initial OLT set, then StartPoller to keep it in sync with the OLT registry.
func NewOLTRegistry(cfg *config.Config, redisRepo repository.OnuRedisRepositoryInterface, defaultOLT string) *OLTRegistry {
	return &OLTRegistry{
		entries:    make(map[string]*OLTEntry),
		defaultOLT: defaultOLT,
		cfg:        cfg,
		redisRepo:  redisRepo,
	}
}

// Get returns the OLTEntry for the given OLT ID (read-locked). This is the hot
// path — every inbound request calls it via the resolveOLT middleware.
func (reg *OLTRegistry) Get(oltID string) (*OLTEntry, bool) {
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	e, ok := reg.entries[oltID]
	return e, ok
}

// GetDefault returns the default OLT entry. Only an unspecified default permits fallback.
func (reg *OLTRegistry) GetDefault() (*OLTEntry, bool) {
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	if e, ok := reg.entries[reg.defaultOLT]; ok {
		return e, true
	}
	if reg.defaultOLT != "" {
		return nil, false
	}
	// Fallback: lowest ID, so the choice is stable across calls.
	var first string
	for id := range reg.entries {
		if first == "" || id < first {
			first = id
		}
	}
	if e, ok := reg.entries[first]; ok {
		return e, true
	}
	return nil, false
}

// DefaultOLTID returns the configured default OLT identifier.
func (reg *OLTRegistry) DefaultOLTID() string {
	return reg.defaultOLT
}

// List returns the IDs of all registered OLTs (sorted, for deterministic output
// in health probes and logs).
func (reg *OLTRegistry) List() []string {
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	ids := make([]string, 0, len(reg.entries))
	for id := range reg.entries {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Len returns the number of registered OLTs.
func (reg *OLTRegistry) Len() int {
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	return len(reg.entries)
}

// Hosts returns the sorted, deduplicated host strings of all currently
// registered OLTs.
func (reg *OLTRegistry) Hosts() []string {
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	seen := make(map[string]struct{}, len(reg.entries))
	hosts := make([]string, 0, len(reg.entries))
	for _, e := range reg.entries {
		h := strings.TrimSpace(e.OLT.Host)
		if h == "" {
			continue
		}
		if _, ok := seen[h]; ok {
			continue
		}
		seen[h] = struct{}{}
		hosts = append(hosts, h)
	}
	sort.Strings(hosts)
	return hosts
}

// GetByHost returns the unique OLTEntry whose Host matches host. If multiple
// OLTs share one NAT/gateway IP, it returns (nil, false) so callers fall back
// cleanly without routing to the wrong device.
func (reg *OLTRegistry) GetByHost(host string) (*OLTEntry, bool) {
	target := strings.TrimSpace(host)
	if target == "" {
		return nil, false
	}
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	var matched *OLTEntry
	for _, e := range reg.entries {
		if strings.TrimSpace(e.OLT.Host) == target {
			if matched != nil {
				return nil, false
			}
			matched = e
		}
	}
	return matched, matched != nil
}

// PowerMonitorTargets returns a snapshot of all registered OLTs for multi-OLT
// RX power monitoring, sorted deterministically by OLT ID.
func (reg *OLTRegistry) PowerMonitorTargets() []trap.PowerMonitorTarget {
	ids := reg.List()
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	targets := make([]trap.PowerMonitorTarget, 0, len(ids))
	for _, id := range ids {
		e, ok := reg.entries[id]
		if !ok || e.UC == nil {
			continue
		}
		targets = append(targets, trap.PowerMonitorTarget{
			ID:        id,
			Source:    e.OLT.Host,
			BoardPons: e.BoardPons,
			Fetcher:   e.UC,
		})
	}
	return targets
}

// Reconcile compares the current registry against newOLTs and performs the
// minimum set of add/remove/update operations to converge. It is the core diff
// engine called both at startup (from the initial config) and on every poll tick.
//
// Change detection: an OLT is "updated" when its connection-relevant fields
// (host, port, community, walk, boards) change — requiring a full SNMP
// reconnection. Organization/user ID changes are applied in-place without
// reconnection.
func (reg *OLTRegistry) Reconcile(newOLTs []config.OLTRuntimeConfig) {
	reg.reconcile(context.Background(), newOLTs)
}

func (reg *OLTRegistry) reconcile(parent context.Context, newOLTs []config.OLTRuntimeConfig) {
	// Build lookup of incoming OLTs.
	incoming := make(map[string]config.OLTRuntimeConfig, len(newOLTs))
	for _, o := range newOLTs {
		incoming[o.ID] = o
	}

	reg.reconcileMu.Lock()
	defer reg.reconcileMu.Unlock()
	reg.mu.Lock()
	if reg.closed || parent.Err() != nil {
		reg.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(parent)
	reg.stopBuild = cancel
	reg.mu.Unlock()
	defer func() { cancel(); reg.mu.Lock(); reg.stopBuild = nil; reg.mu.Unlock() }()

	// Build phase: SNMP setup and auto-detection can take seconds, so new
	// stacks are built without holding reg.mu. Readers keep using the old
	// entries meanwhile.
	reg.mu.RLock()
	current := make(map[string]*OLTEntry, len(reg.entries))
	for id, e := range reg.entries {
		current[id] = e
	}
	reg.mu.RUnlock()

	built := make(map[string]*OLTEntry)
	for _, o := range newOLTs {
		if ctx.Err() != nil {
			break
		}
		existing, exists := current[o.ID]
		if exists && oltChangeKey(existing.OLT) == oltChangeKey(o) {
			continue
		}
		if exists {
			logger.Info("olt_updated",
				zap.String("olt_id", o.ID),
				zap.String("old_host", existing.OLT.Host),
				zap.String("new_host", o.Host))
		}
		entry, err := reg.buildEntry(ctx, o)
		if err != nil {
			event := "olt_add_failed"
			if exists {
				event = "olt_update_failed"
			}
			logger.Error(event,
				zap.String("olt_id", o.ID),
				zap.String("host", o.Host),
				zap.Error(err))
			continue
		}
		built[o.ID] = entry
	}

	// Swap phase: short critical section. A failed rebuild leaves the old
	// entry in place.
	reg.mu.Lock()
	if ctx.Err() != nil || reg.closed {
		reg.mu.Unlock()
		for _, e := range built {
			retireEntry(e)
		}
		return
	}
	defer reg.mu.Unlock()

	for id, entry := range reg.entries {
		if _, exists := incoming[id]; !exists {
			reg.removeOLTLocked(id, entry)
		}
	}

	for _, o := range newOLTs {
		existing, exists := reg.entries[o.ID]
		if fresh, ok := built[o.ID]; ok {
			if exists {
				retireEntry(existing)
			}
			reg.entries[o.ID] = fresh
			continue
		}
		if !exists {
			continue
		}

		// Connection params unchanged: apply metadata (user/org ID may have
		// changed in the OLT registry) without reconnecting. The entry is
		// replaced by an updated copy rather than mutated, because request
		// handlers read entries without holding reg.mu. The copy keeps the
		// same SNMP stack and lifecycle. A failed rebuild also lands here and
		// keeps the old stack.
		if oltChangeKey(existing.OLT) != oltChangeKey(o) {
			continue
		}
		reg.entries[o.ID] = &OLTEntry{
			OLT:          o,
			Vendor:       existing.Vendor,
			MaxOnuPerPon: existing.MaxOnuPerPon,
			Repo:         existing.Repo,
			UC:           existing.UC,
			Handler:      existing.Handler,
			BoardPons:    existing.BoardPons,
			UserID:       o.UserID,
			lc:           existing.lifecycle(),
		}
	}
}

// detectVendorLive is a variable so tests can fake SNMP auto-detection.
var detectVendorLive = driver.DetectVendorLive

// buildEntry creates the full per-OLT stack (SNMP conn → repo → usecase →
// handler) without touching the registry, so it can run outside reg.mu.
func (reg *OLTRegistry) buildEntry(ctx context.Context, olt config.OLTRuntimeConfig) (*OLTEntry, error) {
	// configured is what the registry source returned. Auto-detection may fill
	// olt.MIBProfile below, but the entry keeps the configured value so that
	// oltChangeKey compares like with like on the next Reconcile.
	configured := olt
	snmpConn, err := snmp.SetupSnmpConnectionContext(ctx, olt.Host, olt.Port, olt.Community)
	if err != nil {
		return nil, fmt.Errorf("snmp connect %s:%d: %w", olt.Host, olt.Port, err)
	}

	snmpRepo := repository.NewPonRepositoryContext(ctx, snmpConn, olt.MaxConcurrent, olt.UseWalk)

	resolvedVendor := olt.Vendor
	if resolvedVendor == "" {
		resolvedVendor = config.VendorZTE
	}
	if resolvedVendor == config.VendorAuto {
		detectCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		detected, mibProf, sysOID, detErr := detectVendorLive(detectCtx, snmpRepo)
		cancel()
		if detErr != nil {
			snmpRepo.Close()
			return nil, fmt.Errorf("auto-detect vendor %s:%d: %w", olt.Host, olt.Port, detErr)
		}
		resolvedVendor = detected
		if olt.MIBProfile == "" && mibProf != "" {
			olt.MIBProfile = mibProf
		}
		logger.Info("olt_vendor_autodetected",
			zap.String("olt_id", olt.ID),
			zap.String("sys_object_id", sysOID),
			zap.String("vendor", resolvedVendor),
			zap.String("mib_profile", olt.MIBProfile))
	}

	if len(reg.cfg.EnabledVendors) > 0 && !reg.cfg.EnabledVendors[resolvedVendor] {
		snmpRepo.Close()
		return nil, fmt.Errorf("vendor %q is disabled by ENABLED_VENDORS (olt=%s)", resolvedVendor, olt.ID)
	}

	if resolvedVendor == config.VendorZTEEPON {
		for slot, ports := range olt.BoardPons {
			if ports > config.MaxETGOPorts {
				snmpRepo.Close()
				return nil, fmt.Errorf("ETGO slot %d configured with %d ports, maximum is %d", slot, ports, config.MaxETGOPorts)
			}
		}
	}
	switch resolvedVendor {
	case config.VendorHSGQEPON, config.VendorHSGQGPON, config.VendorHiOSO, config.VendorCDataEPON, config.VendorCDataGPON:
		if !olt.BoardsImplicit && len(olt.BoardPons) > 0 && (len(olt.BoardPons) != 1 || olt.BoardPons[1] < 1) {
			snmpRepo.Close()
			return nil, fmt.Errorf("%s supports only board 1", resolvedVendor)
		}
		ports := olt.BoardPons[1]
		if ports == 0 {
			ports = olt.PonsPerBoard
		}
		if ports == 0 {
			ports = config.MaxPonID
		}
		olt.Boards = []int{1}
		olt.BoardPons = map[int]int{1: ports}
		olt.BoardPonMap, err = config.InitializeBoardPonMapFromSpecs(olt.BoardPons)
		if err != nil {
			snmpRepo.Close()
			return nil, err
		}
	}
	cachePrefix := deviceCacheNamespace(olt, resolvedVendor)

	var (
		uc           usecase.OnuUseCaseInterface
		maxOnuPerPon int
	)
	if resolvedVendor == config.VendorZTE {
		uc = usecase.NewOnuUsecaseForOLT(snmpRepo, reg.redisRepo, reg.cfg.ForOLT(olt), cachePrefix)
		maxOnuPerPon = olt.MaxOnuPerPon
		if maxOnuPerPon <= 0 {
			maxOnuPerPon = usecase.MaxOnuIDPerPon
		}
	} else {
		oltForDriver := olt
		oltForDriver.Vendor = resolvedVendor
		switch resolvedVendor {
		case config.VendorHSGQEPON:
			if oltForDriver.MaxOnuPerPon <= 0 {
				oltForDriver.MaxOnuPerPon = config.DefaultHSGQMaxOnuPerPon
			}
			if oltForDriver.RxScale <= 0 {
				oltForDriver.RxScale = config.DefaultHSGQRxScale
			}
		case config.VendorHSGQGPON:
			if oltForDriver.MaxOnuPerPon <= 0 {
				oltForDriver.MaxOnuPerPon = config.DefaultHSGQGPONMaxOnuPerPon
			}
			if oltForDriver.RxScale <= 0 {
				oltForDriver.RxScale = config.DefaultHSGQRxScale
			}
		case config.VendorHiOSO:
			if oltForDriver.MaxOnuPerPon <= 0 {
				oltForDriver.MaxOnuPerPon = config.DefaultHiOSOMaxOnuPerPon
			}
		case config.VendorCDataEPON:
			if oltForDriver.MaxOnuPerPon <= 0 {
				oltForDriver.MaxOnuPerPon = config.DefaultCDataEPONMaxOnuPerPon
			}
			if oltForDriver.RxScale <= 0 {
				oltForDriver.RxScale = config.DefaultCDataRxScale
			}
		case config.VendorCDataGPON:
			if oltForDriver.MaxOnuPerPon <= 0 {
				oltForDriver.MaxOnuPerPon = config.DefaultCDataGPONMaxOnuPerPon
			}
			if oltForDriver.RxScale <= 0 {
				oltForDriver.RxScale = config.DefaultCDataRxScale
			}
		case config.VendorZTEC600:
			if oltForDriver.MaxOnuPerPon <= 0 {
				oltForDriver.MaxOnuPerPon = config.DefaultZTEC600MaxOnuPerPon
			}
		case config.VendorZTEEPON:
			if oltForDriver.MaxOnuPerPon <= 0 {
				oltForDriver.MaxOnuPerPon = config.DefaultZTEEPONMaxOnuPerPon
			}
		}
		drv, drvErr := driver.Build(resolvedVendor, snmpRepo, reg.cfg.ForOLT(oltForDriver), oltForDriver)
		if drvErr != nil {
			snmpRepo.Close()
			return nil, fmt.Errorf("build driver %q (olt=%s): %w", resolvedVendor, olt.ID, drvErr)
		}
		uc = usecase.NewDriverUsecaseForOLT(drv, snmpRepo, reg.redisRepo, reg.cfg.ForOLT(oltForDriver), cachePrefix)
		maxOnuPerPon = drv.MaxOnuPerPon()
	}

	h := handler.NewOnuHandler(uc)

	entry := &OLTEntry{
		OLT:          configured,
		Vendor:       resolvedVendor,
		MaxOnuPerPon: maxOnuPerPon,
		Repo:         snmpRepo,
		UC:           uc,
		Handler:      h,
		BoardPons:    olt.BoardPons,
		UserID:       olt.UserID,
	}

	logger.Info("olt_added",
		zap.String("olt_id", olt.ID),
		zap.String("vendor", resolvedVendor),
		zap.String("host", olt.Host),
		zap.Uint16("port", olt.Port),
		zap.Ints("boards", olt.Boards),
		zap.Bool("default", olt.ID == reg.defaultOLT))

	return entry, nil
}

// removeOLTLocked deletes the entry from the registry and retires it: workers
// bound to the entry are canceled and its SNMP pool is closed once they have
// returned. Caller must hold reg.mu write lock.
func (reg *OLTRegistry) removeOLTLocked(id string, entry *OLTEntry) {
	retireEntry(entry)
	delete(reg.entries, id)

	logger.Info("olt_removed",
		zap.String("olt_id", id),
		zap.String("host", entry.OLT.Host))
}

// retireEntry cancels the entry's workers and closes its SNMP pool. When no
// worker is running the pool is closed immediately; otherwise it is closed in
// the background after the last worker returns, so an in-flight job never sees
// "SNMP pool closed". No new worker can be added once the entry has left the
// registry map, because GoForEach only starts workers for mapped entries under
// the read lock.
func retireEntry(entry *OLTEntry) {
	lc := entry.lifecycle()
	lc.cancel()
	if lc.active.Load() == 0 {
		entry.Repo.Close()
		return
	}
	go func() {
		lc.workers.Wait()
		entry.Repo.Close()
	}()
}

// GoForEach starts fn in its own goroutine for every registered OLT. Each run
// is bound to that entry's lifetime: the ctx passed to fn is canceled when
// parent is done or when Reconcile removes or rebuilds the entry, and the
// entry's SNMP pool is not closed until fn has returned. Use it for
// long-running per-OLT background work such as the cache pre-warm.
func (reg *OLTRegistry) GoForEach(parent context.Context, fn func(ctx context.Context, e *OLTEntry)) {
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	for _, e := range reg.entries {
		lc := e.lifecycle()
		ctx, cancel := context.WithCancel(parent)
		stop := context.AfterFunc(lc.ctx, cancel)
		lc.active.Add(1)
		lc.workers.Add(1)
		go func(e *OLTEntry) {
			defer lc.workers.Done()
			defer lc.active.Add(-1)
			defer stop()
			defer cancel()
			fn(ctx, e)
		}(e)
	}
}

// StartPreWarm pre-warms the Redis cache of every registered OLT in the
// background. Each pre-warm stops early when ctx is done or when its OLT is
// removed or rebuilt by Reconcile, and never runs against a closed SNMP pool.
func (reg *OLTRegistry) StartPreWarm(ctx context.Context) {
	reg.GoForEach(ctx, func(ctx context.Context, e *OLTEntry) {
		e.UC.PreWarmCache(ctx)
	})
}

// StartPoller runs a background goroutine that fetches the OLT list from
// the OLT registry at the given interval and reconciles the registry. It blocks
// until ctx is canceled. Poll failures are logged but never wipe the registry
// — the current OLTs keep serving.
func (reg *OLTRegistry) StartPoller(ctx context.Context, registryURL, apiKey string, interval time.Duration) {
	if interval <= 0 {
		logger.Info("registry_poll_disabled")
		return
	}

	logger.Info("registry_poll_started",
		zap.String("url", registryURL),
		zap.Duration("interval", interval))

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			logger.Info("registry_poll_stopped")
			return
		case <-ticker.C:
			olts, err := config.FetchRegistryOLTConfigsContext(ctx, registryURL, apiKey)
			if err != nil {
				logger.Warn("registry_poll_failed, keeping current OLTs",
					zap.Error(err))
				continue
			}
			if olts == nil {
				logger.Warn("registry_poll_empty, keeping current OLTs")
				continue
			}
			reg.reconcile(ctx, olts)
		}
	}
}

// Close tears down all OLT stacks. Each stack is retired like a removal:
// background workers are canceled and the SNMP pool is closed immediately when
// none is running, otherwise as soon as the last one returns, so shutdown is
// never delayed by an in-flight SNMP walk. Safe to call multiple times
// (subsequent calls are no-ops on an empty map).
func (reg *OLTRegistry) Close() {
	reg.mu.Lock()
	reg.closed = true
	if reg.stopBuild != nil {
		reg.stopBuild()
	}
	reg.mu.Unlock()
	reg.reconcileMu.Lock()
	defer reg.reconcileMu.Unlock()
	reg.mu.Lock()
	defer reg.mu.Unlock()
	for id, entry := range reg.entries {
		retireEntry(entry)
		logger.Info("olt_closed", zap.String("olt_id", id))
		delete(reg.entries, id)
	}
}

// HealthCheck pings every registered OLT's SNMP connection. Returns the first
// error encountered (with the OLT ID in the message) or nil if all are healthy.
func (reg *OLTRegistry) HealthCheck(ctx context.Context) error {
	type target struct {
		id   string
		repo repository.SnmpRepositoryInterface
	}

	reg.mu.RLock()
	targets := make([]target, 0, len(reg.entries))
	for id, entry := range reg.entries {
		targets = append(targets, target{id: id, repo: entry.Repo})
	}
	reg.mu.RUnlock()

	for _, t := range targets {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if err := t.repo.Ping(ctx); err != nil {
			return fmt.Errorf("olt %s: %w", t.id, err)
		}
	}
	return nil
}

// Replicas must agree on cache identity even when their default OLT differs.
// Credentials are deliberately excluded. Rotate CacheGeneration on hardware
// replacement that reuses the same endpoint and configuration.
func deviceCacheNamespace(o config.OLTRuntimeConfig, vendor string) string {
	identity := fmt.Sprintf("%q/%d/%q/%q/%d/%g/%v/%q", o.Host, o.Port, vendor, o.MIBProfile, o.MaxOnuPerPon, o.RxScale, o.BoardPons, o.CacheGeneration)
	sum := sha256.Sum256([]byte(identity))
	return fmt.Sprintf("%s_%x", o.ID, sum[:16])
}

// oltChangeKey builds a string that uniquely identifies the connection-relevant
// configuration of an OLT. When this key changes between the current and
// incoming config, the SNMP connection must be rebuilt.
func oltChangeKey(o config.OLTRuntimeConfig) string {
	// Sort board specs for deterministic comparison.
	boards := make([]string, 0, len(o.BoardPons))
	for slot, pons := range o.BoardPons {
		boards = append(boards, fmt.Sprintf("%d:%d", slot, pons))
	}
	sort.Strings(boards)

	return fmt.Sprintf("%s|%d|%s|%t|%s|%s|%s|%d|%g|%s|%s|%s|%s|%t|%d|%d|%q|%t",
		o.Host, o.Port, o.Community, o.UseWalk, strings.Join(boards, ","),
		o.Vendor, o.MIBProfile, o.MaxOnuPerPon, o.RxScale,
		o.HTTPURL, o.HTTPUser, o.HTTPPass, o.HTTPKey, o.HTTPInsecure, o.HTTPTimeoutSec, o.MaxConcurrent, o.CacheGeneration, o.BoardsImplicit)
}
