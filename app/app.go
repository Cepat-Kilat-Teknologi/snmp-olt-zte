package app

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/config"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/health"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/middleware"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/repository"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/reqctx"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/trap"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/pkg/graceful"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/pkg/logger"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/pkg/redis"
	rds "github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

const trapStartTimeout = 5 * time.Second

const (
	// requestTimeout bounds handler work; cold-cache SNMP queries need most of it.
	requestTimeout = 90 * time.Second
	// serverWriteTimeout must exceed requestTimeout, otherwise the connection is
	// closed before a slow handler can write its response.
	serverWriteTimeout = requestTimeout + 5*time.Second
)

// waitTrapListener waits until the trap listener signals readiness, exits early,
// the context is canceled, or the startup timeout elapses.
func waitTrapListener(ctx context.Context, listening <-chan bool, startErr <-chan error, timeout time.Duration) error {
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case <-listening:
		return nil
	case err := <-startErr:
		if err != nil {
			return fmt.Errorf("trap listener exited before ready: %w", err)
		}
		return fmt.Errorf("trap listener exited before ready")
	case <-ctx.Done():
		return fmt.Errorf("trap listener startup canceled: %w", ctx.Err())
	case <-timer.C:
		return fmt.Errorf("trap listener not ready after %s", timeout)
	}
}

// App represents the main application structure that holds the HTTP router
// and manages the application lifecycle, including dependency initialization
// and server startup.
type App struct {
	router http.Handler
}

// New creates and returns a new instance of the App with initialized dependencies.
// It prepares the application for startup but does not start the server.
func New() *App {
	return &App{}
}

// Start initializes the application components, sets up connections to external
// services (Redis and SNMP), and starts the HTTP server. It handles graceful
// shutdown on context cancellation and ensures proper cleanup of resources.
func (a *App) Start(ctx context.Context) error {
	// Load configuration from environment variables (no config file needed).
	cfg, err := config.LoadConfig()
	if err != nil {
		logger.Error("failed to load config", zap.Error(err))
		return err
	}

	trustedProxies, err := middleware.ParseTrustedProxies(cfg.TrustedProxies)
	if err != nil {
		err = fmt.Errorf("RATE_LIMIT_TRUSTED_PROXIES: %w", err)
		logger.Error("failed to load config", zap.Error(err))
		return err
	}
	middleware.SetTrustedProxies(trustedProxies)

	// Initialize Redis client.
	redisClient := redis.NewRedisClient(cfg)

	// Check Redis connection.
	if err := redisClient.Ping(ctx).Err(); err != nil {
		logger.Error("failed to ping redis server", zap.Error(err))
	} else {
		logger.Info("redis server successfully connected")
	}

	// Close Redis client on shutdown.
	defer func(redisClient *rds.Client) {
		if err := redisClient.Close(); err != nil {
			logger.Error("failed to close redis client", zap.Error(err))
		}
	}(redisClient)

	redisRepo := repository.NewOnuRedisRepo(redisClient)

	// Build the dynamic OLT registry. Each OLT gets its own SNMP pool, repo,
	// usecase and handler. Each device gets its own Redis namespace.
	reg := NewOLTRegistry(cfg, redisRepo, cfg.DefaultOLT)
	reg.reconcile(ctx, cfg.OLTs)
	defer reg.Close()

	if reg.Len() == 0 {
		return fmt.Errorf("no OLT could be initialized")
	}

	// Start the OLT registry poller when REGISTRY_URL is set and the OLT list
	// did not come from OLTS / OLTS_FILE. A static list wins over the registry,
	// so polling would overwrite it.
	if registryURL := os.Getenv("REGISTRY_URL"); registryURL != "" && !staticOLTsConfigured() {
		apiKey := os.Getenv("REGISTRY_API_KEY")
		pollInterval := defaultPollInterval
		if v := os.Getenv("REGISTRY_POLL_INTERVAL"); v != "" {
			if d, err := time.ParseDuration(v); err == nil {
				pollInterval = d
			}
		}
		pollerCtx, pollerCancel := context.WithCancel(ctx)
		done := make(chan struct{})
		defer func() { pollerCancel(); <-done }()
		go func() { defer close(done); reg.StartPoller(pollerCtx, registryURL, apiKey, pollInterval) }()
	}

	// Pre-warm cache for every registered OLT in the background. Each pre-warm
	// is bound to its OLT entry, so a Reconcile that rebuilds or removes the
	// OLT cancels it and closes the old SNMP pool only after it has stopped.
	if cfg.CacheCfg.PreWarm {
		reg.StartPreWarm(ctx)
	}

	// Default OLT usecase, used by the trap listener/batcher/power monitor. It
	// resolves the current default entry on every call, so these long-lived
	// consumers follow a Reconcile rebuild instead of keeping a closed pool.
	allowedSources := trap.NewSourceAllowlist(cfg.TrapCfg.AllowedSourcePrefixes, reg.Hosts)
	defaultUsecase := defaultOLTFetcher{reg: reg, sources: allowedSources}

	// Start SNMP Trap listener if enabled.
	if cfg.TrapCfg.Enabled {
		trap.SetActionMessages(
			cfg.TrapCfg.ActionCritical,
			cfg.TrapCfg.ActionHigh,
			cfg.TrapCfg.ActionMedium,
			cfg.TrapCfg.ActionLow,
		)

		// Webhook is configured either from env (TRAP_WEBHOOK_*) or live from
		// the OLT registry (REGISTRY_URL). initWebhook installs the active client
		// and, when REGISTRY_URL is set, refreshes it without a restart.
		stopWebhook := initWebhook(trap.WebhookSettings{
			URL:     cfg.TrapCfg.WebhookURL,
			Type:    cfg.TrapCfg.WebhookType,
			ChatID:  cfg.TrapCfg.WebhookChatID,
			Enabled: cfg.TrapCfg.WebhookURL != "",
			Retries: cfg.TrapCfg.WebhookRetries,
			Timeout: cfg.TrapCfg.WebhookTimeout,
		})
		defer stopWebhook()
		// The pipeline (batcher / power monitor) is created when a webhook is
		// possible now or later — env URL set, or a registry that can enable it.
		webhookPossible := cfg.TrapCfg.WebhookURL != "" || os.Getenv("REGISTRY_URL") != ""

		var batcher *trap.Batcher
		if webhookPossible {
			intervals := trap.BuildIntervals(
				cfg.TrapCfg.CriticalInterval,
				cfg.TrapCfg.HighInterval,
				cfg.TrapCfg.MediumInterval,
				cfg.TrapCfg.LowInterval,
			)
			if len(intervals) > 0 {
				batcher = trap.NewBatcher(trap.ActiveWebhook(), defaultUsecase, intervals)
				batcher.HighThreshold = cfg.TrapCfg.RxPowerHighThreshold
				batcher.LowThreshold = cfg.TrapCfg.RxPowerLowThreshold
				batcher.RepeatIntervals = trap.BuildRepeatIntervals(
					cfg.TrapCfg.CriticalRepeat,
					cfg.TrapCfg.HighRepeat,
					cfg.TrapCfg.MediumRepeat,
					cfg.TrapCfg.LowRepeat,
				)
				go batcher.Start()
				defer func() {
					drain, cancel := context.WithTimeout(context.Background(), 15*time.Second)
					defer cancel()
					if err := batcher.Shutdown(drain); err != nil {
						logger.Warn("batcher_shutdown_timeout", zap.Error(err))
					}
				}()
			}
		}

		trapHandler := trap.NewHandler(trap.ActiveWebhook(), batcher, defaultUsecase)
		trapListener := trap.NewListener(trap.ListenerConfig{
			Port:           cfg.TrapCfg.Port,
			Community:      cfg.TrapCfg.Community,
			AllowedSources: allowedSources,
			OnEvent:        trapHandler.HandleEvent,
		})

		trapErrCh := make(chan error, 1)
		go func() {
			err := trapListener.Start()
			trapErrCh <- err
			if err != nil {
				logger.Error("snmp trap listener failed", zap.Error(err))
			}
		}()
		if err := waitTrapListener(ctx, trapListener.Listening(), trapErrCh, trapStartTimeout); err != nil {
			logger.Error("snmp trap listener failed to start",
				zap.Uint16("port", cfg.TrapCfg.Port),
				zap.Error(err))
			_ = trapListener.Close()
		} else {
			logger.Info("snmp trap listener started", zap.Uint16("port", cfg.TrapCfg.Port))
			defer func() { _ = trapListener.Close() }()
		}

		// Start RX Power monitor if enabled.
		if cfg.TrapCfg.PowerMonitor && webhookPossible {
			powerMonitor := trap.NewPowerMonitor(trap.PowerMonitorConfig{
				Interval:      time.Duration(cfg.TrapCfg.PowerMonitorInterval) * time.Second,
				Cron:          cfg.TrapCfg.PowerMonitorCron,
				Timezone:      cfg.TrapCfg.PowerMonitorTimezone,
				HighThreshold: cfg.TrapCfg.RxPowerHighThreshold,
				LowThreshold:  cfg.TrapCfg.RxPowerLowThreshold,
				Source:        cfg.SnmpCfg.IP,
				Boards:        cfg.Boards,
				PonsPerBoard:  cfg.PonsPerBoard,
				Targets:       reg.PowerMonitorTargets,
			}, defaultUsecase, trap.ActiveWebhook())
			if batcher != nil {
				powerMonitor.SetBatcher(batcher)
			}
			go powerMonitor.Start()
			defer func() { _ = powerMonitor.Close() }()
			logger.Info("rx power monitor started",
				zap.Float64("high_threshold", cfg.TrapCfg.RxPowerHighThreshold),
				zap.Float64("low_threshold", cfg.TrapCfg.RxPowerLowThreshold),
				zap.Int("interval_sec", cfg.TrapCfg.PowerMonitorInterval),
				zap.String("cron", cfg.TrapCfg.PowerMonitorCron),
				zap.String("timezone", cfg.TrapCfg.PowerMonitorTimezone),
			)
		}
	}

	// Register dependency probes for /readyz. Redis is critical (5s cache).
	// The default OLT SNMP probe is critical (pod not-ready if it's down);
	// an aggregate registry probe is optional so a single secondary OLT
	// going down surfaces as degraded rather than taking the pod down.
	checker := health.NewChecker(2 * time.Second)
	checker.Register("redis", 5*time.Second, func(ctx context.Context) error {
		return redisClient.Ping(ctx).Err()
	})
	checker.Register("snmp_default", 30*time.Second, func(ctx context.Context) error {
		entry, ok := reg.GetDefault()
		if !ok {
			return fmt.Errorf("no default OLT registered")
		}
		return entry.Repo.Ping(ctx)
	})
	checker.RegisterOptional("snmp_olts", 30*time.Second, reg.HealthCheck)

	// Build the api_key -> Principal registry for per-tenant auth (nil when
	// API_USERS is unset; the legacy single API_KEY then applies).
	var principals map[string]reqctx.Principal
	if len(cfg.APIUsers) > 0 {
		principals = make(map[string]reqctx.Principal, len(cfg.APIUsers))
		for key, u := range cfg.APIUsers {
			principals[key] = reqctx.Principal{UserID: u.UserID, Admin: u.IsAdmin()}
		}
	}

	// Initialize router with the dynamic OLT registry and health checker.
	a.router = loadRoutesWithRegistry(reg, checker, principals, cfg.APIKey, cfg.SNMPTestAllowedCIDRs...)

	// Start server.
	addr := os.Getenv("SERVER_PORT")
	if addr == "" {
		addr = "8081"
	}
	server := newHTTPServer(":"+addr, a.router)

	logger.Info("application started", zap.String("addr", addr))

	// Graceful shutdown.
	return graceful.Shutdown(ctx, server)
}

func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:         addr,
		Handler:      handler,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: serverWriteTimeout,
		IdleTimeout:  60 * time.Second,
	}
}

// staticOLTsConfigured reports whether the OLT list comes from OLTS or
// OLTS_FILE, which take precedence over REGISTRY_URL.
func staticOLTsConfigured() bool {
	return strings.TrimSpace(os.Getenv("OLTS")) != "" || strings.TrimSpace(os.Getenv("OLTS_FILE")) != ""
}
