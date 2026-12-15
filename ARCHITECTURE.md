# Architecture - snmp-olt-zte

## Project Overview

Read-oriented HTTP adapter for monitoring ZTE C320 and C300 OLT devices via SNMP
(both V2.1.0 share an identical MIB tree / ifIndex encoding; the populated GPON
slots are configured via `OLT_BOARDS`).
Exposes ONU status, optical power, uptime, and serial numbers through a
REST API backed by a Redis cache and an SNMP connection pool. Provisioning clients
can also use it for pre-write ONU existence checks.

- **Module path:** `github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3`
- **Go version:** 1.26
- **Entrypoint:** `cmd/api/main.go` → `app.New().Start(ctx)`
- **HTTP framework:** chi v5. See the Framework notes section below.

## Architecture

```
cmd/api/main.go          Entry point (init logger, load .env, start app)
cmd/healthcheck/         Static binary used by the container HEALTHCHECK
config/                  Env-var configuration, OLT registry, OID generation, API users
app/                     HTTP server wiring
  ├── app.go             Dependency initialization (Redis, SNMP, usecase, handler, health checker)
  ├── registry.go        Dynamic OLT registry and registry poller
  ├── webhook.go         Webhook notifier wiring and test/notify endpoints
  └── routes.go          chi router: middleware chain, health, metrics, /api/v1 group
internal/
  ├── handler/           Chi HTTP handlers
  ├── usecase/           Business logic (SNMP calls + Redis cache)
  ├── repository/        SNMP connection pool + Redis storage
  ├── trap/              Async SNMP trap listener + RX Power cron monitor
  ├── middleware/        chi middleware (auth, cors, logger, audit, validation, etc.)
  ├── utils/             Shared HTTP response helpers + context key re-exports
  ├── errors/            Typed AppError (VALIDATION_ERROR, NOT_FOUND, SNMP_ERROR, …)
  ├── health/            Cached dependency probes for /readyz
  ├── reqctx/            Leaf package: request ID context key (avoids import cycle)
  ├── buildinfo/         Version, commit and build time injected at link time
  └── model/             Domain types
pkg/
  ├── logger/            Zap wrapper (WithRequestID, WithModule, SetForTest)
  ├── metrics/           Prometheus collectors + chi middleware
  ├── snmp/              SNMP connection factory
  ├── redis/             Redis client factory
  ├── sentry/            Sentry init and release/environment resolution
  ├── tracing/           OpenTelemetry OTLP/gRPC tracer
  ├── pagination/        Offset pagination helpers
  └── graceful/          Graceful shutdown helper
```

## Framework notes

**chi v5**. `internal/reqctx` is a **leaf package** that avoids the
utils, middleware and logger import cycle. The client IP comes from
`middleware/client_ip.go`.

## Module Boundaries & Import Rules

- `internal/reqctx` is a **leaf package**. It must not import any other internal/pkg code. Both `pkg/logger` and `internal/utils` depend on it.
- `pkg/logger` imports `reqctx` (for WithRequestID) and `go.uber.org/zap`. Nothing from `internal/` should live here.
- `internal/utils` re-exports `reqctx.RequestIDKey` as `utils.RequestIDKey` for backwards compatibility with handlers that used the old key, prefer `reqctx` directly in new code.
- `internal/middleware` may import `pkg/logger`, `pkg/metrics`, `internal/reqctx`, `internal/utils`. It must NOT be imported by utils/logger/reqctx.
- `internal/health` must not depend on anything in `internal/` except stdlib types.

## Key Patterns

### Response Format

- **Success**: `{"code":200, "status":"success", "data":..., "meta":{...}}`
- **Error**: `{"code":400, "status":"Bad Request", "error_code":"VALIDATION_ERROR", "data":..., "request_id":"..."}`
- Error codes: `VALIDATION_ERROR`, `NOT_FOUND`, `UNAUTHORIZED`, `FORBIDDEN`, `SNMP_ERROR`, `REDIS_ERROR`, `CONFIG_ERROR`, `INTERNAL_ERROR`, `SERVICE_UNAVAILABLE`

`utils.HandleError(w, r, err)` is the single entry point. It inspects the error (via `errors.As` on `*apperrors.AppError`) and writes the appropriate status code, error code, and data payload, with `request_id` auto-extracted from the request context.

### Logging

- **Library**: `go.uber.org/zap` via `pkg/logger` (zerolog removed in v2.2.0)
- **Base fields**: `service`, `version` (always attached)
- **Per-request**: `logger.WithRequestID(r.Context())` at the top of each handler adds `request_id` automatically
- **Naming**: snake_case keys, `_ms` suffix for durations (`duration_ms`)
- **Skipped**: `/health`, `/healthz`, `/ready`, `/readyz`, `/metrics` do NOT emit request logs
- **Audit log**: write operations emit a second entry via the `"audit"` sub-logger for compliance (method, path, status, masked api_key, duration_ms, body_size)
- **Test capture**: `logger.SetForTest(customZap)` returns a restore function

### Health Endpoints

| Endpoint  | Purpose                           | Response                                    |
|-----------|-----------------------------------|---------------------------------------------|
| `/health` | Backwards-compat liveness         | `{"status":"healthy"}` (always 200)         |
| `/healthz`| Kubernetes liveness probe         | `{"status":"healthy"}` (always 200)         |
| `/readyz` | Kubernetes readiness probe        | 200 or 503 + `{"dependencies":{...}}`       |
| `/metrics`| Prometheus scrape endpoint        | OpenMetrics exposition                      |

`/readyz` runs cached probes registered in `app.go`:
- **redis** (5s TTL): `redisClient.Ping`
- **snmp_default** (30s TTL): `snmpRepo.Ping()`: sysUpTime SNMP Get against the default OLT
- **snmp_olts** (30s TTL, optional): `reg.HealthCheck` across the registered OLTs

Successful results are cached per-probe TTL; failures are cached for at most
5s (`failureTTL`) so a down dependency never triggers a re-probe storm while
recovery is still detected within a typical k8s probe interval. The SNMP probe
itself is bounded by the checker's 2s context (a synchronous gosnmp Ping runs
in a goroutine and is abandoned on timeout).

### Request ID Propagation

1. `middleware.RequestID` extracts `X-Request-ID` header (or generates an xid)
2. It stores the ID in `context.Context` via `reqctx.RequestIDKey`
3. Handlers read it via `logger.WithRequestID(r.Context())` or `reqctx.RequestIDFromContext(ctx)`
4. `utils.HandleError` extracts it from the request for the error body
5. Response always echoes `X-Request-ID` header (set in the middleware)

### Metrics

Prometheus collectors registered in `pkg/metrics`:
- `http_requests_total{method,path,status}`: path is normalized (`/board/1/pon/8` → `/board/:id/pon/:id`)
- `http_request_duration_seconds{method,path}`
- `http_requests_in_flight` (gauge)
- `snmp_operations_total{operation,status}`: use via `defer metrics.RecordSNMPOperation("get", time.Now(), &err)`
- `snmp_operation_duration_seconds{operation}`
- `snmp_cache_hits_total{type}` / `snmp_cache_misses_total{type}`
- `snmp_webhook_rejected_total{status}`: webhook deliveries rejected with a non-retryable 4xx status

The `/metrics` endpoint is unauthenticated: Prometheus scrapers typically run on the same private network.

## Testing Patterns

- **Mocks**: interface mocks in `usecase/onu_test.go` (`mockSnmpRepository`, `mockRedisRepository`), functional fields (e.g. `GetFunc func(...)`)
- **Log capture**: `pkg/logger.SetForTest(newTestLogger(buf))` + restore closure
- **Health checker**: tests can pass `nil` to `loadRoutes` to skip dependency gating (`/readyz` then always returns 200)
- **Coverage**: aim for >95%
- **Timing**: wait for readiness by polling against a deadline (see
  `waitHealthy` in `cmd/api/main_test.go`), never a fixed `time.Sleep`
- **Integration**: `examples/` contains Docker Compose + Helm for end-to-end smoke tests

## Environment Configuration

Loaded from `.env` via godotenv. `APP_ENV` is read from the real environment before `.env` loads (default `production`). Key variables:

- `APP_ENV`: `development` / `production` / `staging` (controls zap encoder)
- `SERVER_PORT`: HTTP listen port (default 8081)
- `SHUTDOWN_TIMEOUT`: Go duration for graceful HTTP server shutdown (default `90s`, matching the 90s request timeout in `app/routes.go`; invalid or non-positive values fall back to `90s` with a warning)
- `API_KEY`: optional single key; when set, all `/api/v1/*` endpoints require `X-API-Key` header. Required in production (`APP_ENV=production`) when `API_USERS` is not set
- `API_USERS`, optional **per-tenant** access control (JSON array of `{user_id, api_key, role}`), keyed by `api_key`. Overrides the single `API_KEY`. Each `X-API-Key` resolves to a `user_id`+role; an OLT (which carries its own `user_id` in `OLTS`) is visible only to its owner, a cross-tenant request returns **404** (not 403, to avoid enumeration). `role:"admin"` sees all OLTs; an OLT with `user_id` 0/unset is admin-only. Registry in `config/users.go` (`buildUserRegistry`); enforced by `middleware.Authenticator` (key→`reqctx.Principal`) + `middleware.RequireOLTOwner` (per-OLT 404). JSON-only for now (no file variant yet).
- `RATE_LIMIT_TRUSTED_PROXIES` (default empty): comma-separated CIDRs or IPs whose `X-Forwarded-For` / `X-Real-IP` are honored for the audit log `ip` field and IP-keyed rate-limit buckets. Empty = TCP peer only, so a caller cannot spoof its audit IP or bypass IP rate limiting. The XFF chain is walked right to left to the first untrusted hop; `X-Real-IP` only when XFF is absent. A malformed value fails startup. Production: cluster pod CIDR.
- `SNMP_HOST`, `SNMP_PORT` (default `161`), `SNMP_COMMUNITY`: single-OLT connection (`config/config.go`, `pkg/snmp/snmp.go`). Tuning: `SNMP_MAX_CONCURRENT` (default `5`), `SNMP_TIMEOUT_SECONDS` (default `5`), `SNMP_RETRIES` (default `2`), `SNMP_MAX_REPETITIONS` (default `20`; values `<= 0` or non-numeric fall back to `20`).
- `SNMP_TEST_ALLOWED_CIDRS` (default empty): optional comma-separated CIDRs restricting targets accepted by `POST /api/v1/test`. Built-in SSRF checks always reject loopback, unspecified, link-local (including `169.254.169.254`), multicast, broadcast, `fd00:ec2::254`, and IPv4-mapped IPv6 equivalents while keeping private RFC1918 and ULA unicast allowed. Invalid CIDRs fail startup.
- `OLT_BOARDS`: physical GPON slots, optionally `slot:pons` (default `1,2`; a C300 e.g. `3:16,5:8` for a GTGH in slot 3 + GTGO in slot 5). Drives OID generation, validation, pre-warm, power-monitor, and trap decoding. `OLT_PONS_PER_BOARD` (default 16) is the default PON count for bare slots. C320 and C300 V2.1.0 are OID-identical; only the slots/cards differ.
- `OLT_TIMEZONE`: IANA timezone of the OLT clock (default `Asia/Jakarta`, `config/config.go`), used by `internal/usecase/onu.go` to parse `last_online` wall-clock timestamps when computing ONU `uptime` (falls back to fixed WIB `+07:00` if invalid).
- `OLTS`: **multi-OLT in one instance**: JSON array of `{id,host,port,community,boards}` (boards supports `slot:pons`). When set, overrides `SNMP_*`/`OLT_BOARDS`; each OLT is served at `/api/v1/olt/{id}/...` with a per-OLT SNMP pool + namespaced Redis cache (`olt_<id>_...`). `DEFAULT_OLT` picks which OLT also answers the bare `/board/...` paths. Registry built in `config/olts.go` (`OLTRuntimeConfig`, `BuildOLTRegistry`); wired dynamically in `app/app.go` via `NewOLTRegistry` and `loadRoutesWithRegistry`.
- `OLTS_FILE`: path to a file holding the same JSON array as `OLTS`; preferred for many OLTs and for mounting community strings as a k8s Secret. Inline `OLTS` wins over `OLTS_FILE`. Resolution (`resolveOLTSJSON` in `config/olts.go`) is **fail-fast**: a set-but-unreadable/empty file aborts startup rather than silently falling back to `SNMP_*`. The Helm chart (`olt.oltsFile`) renders it into a Secret mounted at `/etc/olt/olts.json`.
- `REGISTRY_URL`, `REGISTRY_API_KEY`: live OLT registry source (`config/registry.go`, `app/app.go`), used at startup when `OLTS` and `OLTS_FILE` are unset. `REGISTRY_STARTUP_TIMEOUT` (Go duration, default `60s`; `"0"` disables retry) bounds startup retry backoff. `REGISTRY_POLL_INTERVAL` (Go duration, default `30s`; `"0"` disables polling) controls the background reconciliation poller in `app/app.go`.
- `REDIS_HOST`, `REDIS_PORT`, `REDIS_PASSWORD`, `REDIS_DB`: cache (plus pool/TTL settings `REDIS_MIN_IDLE_CONNECTIONS`, `REDIS_POOL_SIZE`, `REDIS_POOL_TIMEOUT`, `REDIS_ONU_INFO_TTL`, `REDIS_ONU_DETAIL_TTL`, `REDIS_EMPTY_ONU_ID_TTL`, `CACHE_PREWARM`)
- `TRAP_*`: SNMP trap listener configuration (optional)
- Power monitor knobs: `POWER_MONITOR_ENABLED`, `POWER_MONITOR_INTERVAL`, `POWER_MONITOR_CRON`, `POWER_MONITOR_TIMEZONE`, `RX_POWER_HIGH_THRESHOLD`, `RX_POWER_LOW_THRESHOLD`
- `OTEL_ENABLED` (default `false`), `OTEL_EXPORTER_OTLP_ENDPOINT` (default `localhost:4317`): OpenTelemetry OTLP/gRPC tracing (`cmd/api/main.go`, `pkg/tracing/tracing.go`). Service name is fixed to `snmp-olt-zte`.
- `SENTRY_DSN`: empty disables Sentry. `SENTRY_ENVIRONMENT` overrides the Sentry environment (default: `APP_ENV`). `SENTRY_RELEASE` overrides the release (default: `snmp-olt-zte@<version>`, where CI injects the tag on tag builds and the 7-char SHA on main builds; local builds report `dev`). Resolution: `sentry.Resolve` in `pkg/sentry/resolve.go`

Metrics and audit logging are always on; there is no `METRICS_ENABLED` flag (the overhead is negligible and the `/metrics` endpoint is harmless when nothing scrapes it).

## Cross-cutting

| Feature | Status | Details |
|---------|:------:|---------|
| OTel tracing | Yes | `OTEL_ENABLED`, `OTEL_EXPORTER_OTLP_ENDPOINT` (service name fixed to `snmp-olt-zte`) |
| Sentry | Yes | `SENTRY_DSN` (empty = disabled), `SENTRY_ENVIRONMENT`, `SENTRY_RELEASE` |
| Rate limiting | Yes | Per-client token bucket (100 rps, burst 200; keyed by valid API key or client IP, idle eviction; `/health*`, `/readyz`, `/metrics` exempt) |
| Security headers | Yes | `middleware.SecurityHeaders` (always active) |
| Body size limit | Yes | Request body limit middleware |

## Related docs

- `CHANGELOG.md`: version history
- `api/openapi.yaml`: OpenAPI 3.1 spec
- `docs/SNMP_TRAP_WEBHOOK.md`: trap listener + webhook notifier
- `GUIDES.md`: operational guides
- `docs/INDEX.md`: index of all docs
