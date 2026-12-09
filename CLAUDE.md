# CLAUDE.md - snmp-olt-zte

Read-oriented HTTP adapter for monitoring ZTE C320 and C300 OLTs over SNMP,
with a Redis cache and an SNMP connection pool. Go 1.26, chi v5, module
`github.com/Cepat-Kilat-Teknologi/snmp-olt-zte`, entry point `cmd/api/main.go`.

Architecture, import rules, patterns and environment variables:
[ARCHITECTURE.md](ARCHITECTURE.md). Other docs: [docs/INDEX.md](docs/INDEX.md).

## Commands

```bash
task dev                  # Redis in Docker + app with hot reload (air)
make run                  # run locally
make build                # static binary at bin/snmp-olt-zte
go test ./...             # unit tests, no Docker required
task test-coverage        # coverage report
make vet                  # go vet
make fmt                  # gofmt
make vulncheck            # govulncheck
golangci-lint run ./...   # lint
```

Local development needs Redis and a reachable SNMP target (a real OLT or a
simulator).

## Release checklist

1. `CHANGELOG.md`: move Unreleased to `[X.Y.Z] - DATE`
2. Tag and push: `git tag -a vX.Y.Z && git push origin vX.Y.Z`
3. Verify the release workflow succeeds (multi-arch image and Helm chart)
