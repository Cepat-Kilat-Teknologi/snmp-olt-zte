# CLAUDE.md - snmp-olt-zte

## Release checklist

1. `CHANGELOG.md`: move Unreleased to `[X.Y.Z] — DATE`
2. Git tag + push: `git tag -a vX.Y.Z && git push origin vX.Y.Z`
3. Verify the release workflow succeeds (multi-arch Docker image + helm chart)

## Project Overview

Read-oriented HTTP adapter for monitoring ZTE C320 and C300 OLT devices via SNMP
(both V2.1.0 share an identical MIB tree / ifIndex encoding; the populated GPON
slots are configured via `OLT_BOARDS`).
Exposes ONU status, optical power, uptime, and serial numbers through a
REST API backed by a Redis cache and an SNMP connection pool. The write
counterpart (SSH provisioning) is
[write-olt-zte](https://github.com/Cepat-Kilat-Teknologi/write-olt-zte), which
also consumes this service for its pre-write ONU existence checks.

- **Module path:** `github.com/Cepat-Kilat-Teknologi/snmp-olt-zte`
- **Go version:** 1.26
- **Entrypoint:** `cmd/api/main.go` → `app.New().Start(ctx)`
- **HTTP framework:** chi v5: shared with genieacs-relay v2.0.0. Fiber v2 is used by freeradius-api and write-olt-zte. See the Framework notes section below.
- **Reference implementations:** freeradius-api v1.2.0 (`pkg/httputil`, `pkg/logger`, `pkg/middleware/audit.go`, `pkg/metrics`), adapted to chi conventions. genieacs-relay v2.0.0 uses the same chi + leaf-package-reqctx pattern from this repo as its template.

## Module Boundaries & Import Rules

- `internal/reqctx` is a **leaf package**. It must not import any other internal/pkg code. Both `pkg/logger` and `internal/utils` depend on it.
- `pkg/logger` imports `reqctx` (for WithRequestID) and `go.uber.org/zap`. Nothing from `internal/` should live here.
- `internal/utils` re-exports `reqctx.RequestIDKey` as `utils.RequestIDKey` for backwards compatibility with handlers that used the old key, prefer `reqctx` directly in new code.
- `internal/middleware` may import `pkg/logger`, `pkg/metrics`, `internal/reqctx`, `internal/utils`. It must NOT be imported by utils/logger/reqctx.
- `internal/health` must not depend on anything in `internal/` except stdlib types.

## Development Commands

```bash
# Run
task run                  # Run the application (Task runner is preferred over make here)
task air                  # Run with hot reload via Air

# Test
go test ./...             # Full unit test suite (no Docker required)
task test-coverage        # HTML coverage report

# Quality
task lint                 # golangci-lint v2
task vulncheck            # govulncheck
task fmt                  # gofmt
```

Infrastructure requirements (local dev): Redis + a reachable SNMP target (real OLT or simulator).

## Related docs

- `CHANGELOG.md`: version history
- `api/openapi.yaml`: OpenAPI 3.1 spec
- `docs/SNMP_TRAP_WEBHOOK.md`: trap listener + webhook notifier
- `GUIDES.md`: operational guides
- `TODO.md`: historical record of the v3.0.0 standardization work

## Reference docs

- `ARCHITECTURE.md` - full architecture
- `docs/AGENT_REFERENCE.md` - Architecture, Framework notes, Key Patterns, Testing Patterns, Environment Configuration, Cross-cutting
- `docs/INDEX.md` - index of all docs
