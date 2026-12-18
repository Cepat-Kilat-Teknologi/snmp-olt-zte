package repository

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gosnmp/gosnmp"
)

// SnmpRepositoryInterface is an interface that represents the SNMP repository contract
type SnmpRepositoryInterface interface {
	Get(ctx context.Context, oids []string) (result *gosnmp.SnmpPacket, err error)
	Walk(ctx context.Context, oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error
	BulkWalk(ctx context.Context, oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error
	// Ping performs a lightweight reachability check against the OLT by
	// issuing a single SNMP Get for sysUpTime (1.3.6.1.2.1.1.3.0). It is
	// used by the readiness probe; callers should treat the result as a
	// best-effort signal and not rely on it for correctness.
	Ping(ctx context.Context) error
	Close()
}

// snmpConfig holds connection parameters for creating new SNMP connections
type snmpConfig struct {
	target         string
	port           uint16
	community      string
	version        gosnmp.SnmpVersion
	timeout        time.Duration
	retries        int
	maxOids        int
	maxRepetitions uint32
}

// snmpRepository uses a connection pool for concurrent SNMP access
type snmpRepository struct {
	pool    chan *gosnmp.GoSNMP
	cfg     snmpConfig
	sem     chan struct{} // limits concurrent SNMP operations to prevent OLT saturation
	useWalk bool          // use GetNext walk instead of GetBulk (robust over slow/public links)
	poolMu  sync.Mutex    // serializes returning a borrowed connection with closing the pool
	closed  atomic.Bool   // set to true when Close() is called; guards release()
	once    sync.Once     // ensures Close() is idempotent
}

// DefaultPoolSize is the default number of SNMP connections in the pool
const DefaultPoolSize = 4

// DefaultMaxConcurrent is the default limit for concurrent SNMP operations
const DefaultMaxConcurrent = 5

// DefaultMaxRepetitions is the GETBULK max-repetitions applied to pool
// connections when the seed connection carries no explicit value. It is
// intentionally never 0: GetBulk with max-repetitions=0 hangs on some ZTE
// OLTs (e.g. C300 V2.1.0), so the per-OLT walk=true (GetNext) workaround was
// needed to read them. Setting a sane default makes GetBulk usable again.
const DefaultMaxRepetitions uint32 = 20

// NewPonRepository creates a repository with a connection pool and default concurrency limit.
// The seed connection is used to extract config, then poolSize connections are created.
func NewPonRepository(seed *gosnmp.GoSNMP) SnmpRepositoryInterface {
	return NewPonRepositoryWithConcurrency(seed, DefaultMaxConcurrent, false)
}

// NewPonRepositoryWithConcurrency creates a repository with a connection pool and
// custom concurrency limit. useWalk forces GetNext instead of GetBulk for OLTs on
// lossy/high-latency links (set per-OLT in the registry).
func NewPonRepositoryWithConcurrency(seed *gosnmp.GoSNMP, maxConcurrent int, useWalk bool) SnmpRepositoryInterface {
	return NewPonRepositoryContext(context.Background(), seed, maxConcurrent, useWalk)
}

// NewPonRepositoryContext stops filling the pool when ctx is canceled.
func NewPonRepositoryContext(ctx context.Context, seed *gosnmp.GoSNMP, maxConcurrent int, useWalk bool) SnmpRepositoryInterface {
	cfg := snmpConfig{
		target:         seed.Target,
		port:           seed.Port,
		community:      seed.Community,
		version:        seed.Version,
		timeout:        seed.Timeout,
		retries:        seed.Retries,
		maxOids:        seed.MaxOids,
		maxRepetitions: seed.MaxRepetitions,
	}
	// Never propagate a 0 max-repetitions to the pool: a GetBulk with
	// max-repetitions=0 hangs on some ZTE OLTs. If the seed was built without
	// it (e.g. a hand-rolled connection), fall back to a sane default so every
	// pooled connection can perform GetBulk reliably.
	if cfg.maxRepetitions == 0 {
		cfg.maxRepetitions = DefaultMaxRepetitions
	}

	pool := make(chan *gosnmp.GoSNMP, DefaultPoolSize)

	// Put the seed connection as the first pool member
	pool <- seed

	// Create additional connections to fill the pool
	for i := 1; i < DefaultPoolSize; i++ {
		if ctx.Err() != nil {
			break
		}
		conn, err := createConnection(ctx, cfg)
		if err != nil {
			// If we can't create more connections, proceed with what we have
			break
		}
		pool <- conn
	}

	if maxConcurrent <= 0 {
		maxConcurrent = DefaultMaxConcurrent
	}

	return &snmpRepository{
		pool:    pool,
		cfg:     cfg,
		sem:     make(chan struct{}, maxConcurrent),
		useWalk: useWalk,
	}
}

// createConnection creates a new SNMP connection from config
func createConnection(ctx context.Context, cfg snmpConfig) (*gosnmp.GoSNMP, error) {
	conn := &gosnmp.GoSNMP{
		Context:        ctx,
		Target:         cfg.target,
		Port:           cfg.port,
		Community:      cfg.community,
		Version:        cfg.version,
		Timeout:        cfg.timeout,
		Retries:        cfg.retries,
		MaxOids:        cfg.maxOids,
		MaxRepetitions: cfg.maxRepetitions,
	}
	if err := conn.Connect(); err != nil {
		return nil, fmt.Errorf("SNMP pool connect failed: %w", err)
	}
	conn.Context = context.Background()
	return conn, nil
}

// acquireSem reserves a concurrency slot or returns an error wrapping ctx.Err()
// if ctx is canceled while waiting.
func (r *snmpRepository) acquireSem(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("SNMP semaphore wait canceled: %w", err)
	}
	select {
	case r.sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("SNMP semaphore wait canceled: %w", ctx.Err())
	}
}

// acquire gets a connection from the pool. Returns an error when the pool has
// been closed or ctx is canceled while waiting — callers must release the
// connection only when err is nil.
func (r *snmpRepository) acquire(ctx context.Context) (*gosnmp.GoSNMP, error) {
	if r.closed.Load() {
		return nil, fmt.Errorf("SNMP pool closed")
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("SNMP pool wait canceled: %w", err)
	}
	select {
	case conn, ok := <-r.pool:
		if !ok {
			return nil, fmt.Errorf("SNMP pool closed")
		}
		return conn, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("SNMP pool wait canceled: %w", ctx.Err())
	}
}

// bindContext attaches ctx to an acquired connection for the duration of one
// SNMP operation and interrupts an in-flight socket read via SetDeadline if ctx
// is canceled, without closing the pooled connection. Call the returned cleanup
// before releasing conn back to the pool.
func bindContext(ctx context.Context, conn *gosnmp.GoSNMP) func() {
	prev := conn.Context
	conn.Context = ctx

	var (
		mu       sync.Mutex
		released bool
		stop     func() bool
	)
	if sock := conn.Conn; sock != nil {
		stop = context.AfterFunc(ctx, func() {
			mu.Lock()
			defer mu.Unlock()
			if !released {
				_ = sock.SetDeadline(time.Now())
			}
		})
	}

	return func() {
		if stop != nil {
			stop()
		}
		mu.Lock()
		released = true
		mu.Unlock()
		conn.Context = prev
	}
}

// release returns a connection to the pool. If the pool has already been closed
// (by a concurrent Reconcile removing this OLT), the connection is closed
// directly instead of sending on the closed channel.
func (r *snmpRepository) release(conn *gosnmp.GoSNMP) {
	r.poolMu.Lock()
	if !r.closed.Load() {
		// Each checked-out connection reserves one vacant slot.
		r.pool <- conn
		r.poolMu.Unlock()
		return
	}
	r.poolMu.Unlock()
	if conn.Conn != nil {
		_ = conn.Conn.Close()
	}
}

// Get retrieves SNMP data for the given OIDs
func (r *snmpRepository) Get(ctx context.Context, oids []string) (*gosnmp.SnmpPacket, error) {
	if err := r.acquireSem(ctx); err != nil {
		return nil, err
	}
	defer func() { <-r.sem }()

	conn, err := r.acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer r.release(conn)

	unbind := bindContext(ctx, conn)
	defer unbind()

	result, err := conn.Get(oids)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("SNMP Get failed: %w", ctxErr)
		}
		return nil, fmt.Errorf("SNMP Get failed: %w", err)
	}
	return result, nil
}

// Walk performs SNMP Walk to get all OIDs under the given OID
func (r *snmpRepository) Walk(ctx context.Context, oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
	if err := r.acquireSem(ctx); err != nil {
		return err
	}
	defer func() { <-r.sem }()

	conn, err := r.acquire(ctx)
	if err != nil {
		return err
	}
	defer r.release(conn)

	unbind := bindContext(ctx, conn)
	defer unbind()

	wrapped := func(pdu gosnmp.SnmpPDU) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return walkFunc(pdu)
	}

	err = conn.Walk(oid, wrapped)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("SNMP Walk failed: %w", ctxErr)
		}
		return fmt.Errorf("SNMP Walk failed: %w", err)
	}
	return nil
}

// Close drains the pool and closes all SNMP connections. Safe to call
// multiple times — subsequent calls are no-ops.
func (r *snmpRepository) Close() {
	r.once.Do(func() {
		r.poolMu.Lock()
		r.closed.Store(true)
		close(r.pool)
		r.poolMu.Unlock()
		for conn := range r.pool {
			if conn.Conn != nil {
				_ = conn.Conn.Close()
			}
		}
	})
}

// Ping performs a lightweight reachability check by fetching sysUpTime
// (1.3.6.1.2.1.1.3.0) from the OLT. Any non-nil error is treated as "down"
// by the readiness probe.
func (r *snmpRepository) Ping(ctx context.Context) error {
	_, err := r.Get(ctx, []string{"1.3.6.1.2.1.1.3.0"})
	return err
}

// BulkWalk performs SNMP BulkWalk to get all OIDs under the given OID using GetBulk requests
func (r *snmpRepository) BulkWalk(ctx context.Context, oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
	if err := r.acquireSem(ctx); err != nil {
		return err
	}
	defer func() { <-r.sem }()

	conn, err := r.acquire(ctx)
	if err != nil {
		return err
	}
	defer r.release(conn)

	unbind := bindContext(ctx, conn)
	defer unbind()

	wrapped := func(pdu gosnmp.SnmpPDU) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return walkFunc(pdu)
	}

	// Some OLTs / high-latency public links don't handle GetBulk reliably — large
	// GetBulk responses get dropped/fragmented (timeout) while small GETs work.
	// Per-OLT `useWalk` (registry "walk" flag) forces the slower-but-robust
	// GetNext walk (small per-step packets) so reads complete over such links.
	if r.useWalk {
		err = conn.Walk(oid, wrapped)
	} else {
		err = conn.BulkWalk(oid, wrapped)
	}
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("SNMP walk failed: %w", ctxErr)
		}
		return fmt.Errorf("SNMP walk failed: %w", err)
	}
	return nil
}
