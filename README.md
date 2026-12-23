<div align="center">

<h1>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.svg">
  <img src="docs/assets/logo.svg" alt="snmp-olt-zte" width="460">
</picture>
</h1>

**REST API for monitoring ZTE (C300/C320/C600/C620 GPON & EPON), HSGQ, HiOSO, and C-Data OLTs over SNMP**

[![ci](https://github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/actions/workflows/ci.yml/badge.svg)](https://github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/actions/workflows/ci.yml)
[![CodeQL](https://github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/actions/workflows/github-code-scanning/codeql/badge.svg)](https://github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/security/code-scanning)
[![Gitleaks](https://github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/actions/workflows/gitleaks.yml/badge.svg)](https://github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/actions/workflows/gitleaks.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3.svg)](https://pkg.go.dev/github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3)
[![codecov](https://codecov.io/gh/Cepat-Kilat-Teknologi/snmp-olt-zte/graph/badge.svg?token=NB3N7GMUX3)](https://codecov.io/gh/Cepat-Kilat-Teknologi/snmp-olt-zte)

[![Release](https://img.shields.io/github/v/release/Cepat-Kilat-Teknologi/snmp-olt-zte)](https://github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/releases/latest)
[![Go version](https://img.shields.io/github/go-mod/go-version/Cepat-Kilat-Teknologi/snmp-olt-zte)](go.mod)
[![Helm chart](https://img.shields.io/badge/dynamic/yaml?url=https%3A%2F%2Fraw.githubusercontent.com%2FCepat-Kilat-Teknologi%2Fsnmp-olt-zte%2Fmain%2Fexamples%2Fhelm%2Fsnmp-olt-zte%2FChart.yaml&query=%24.version&label=helm&prefix=v&color=0f1689)](examples/helm/snmp-olt-zte)
[![GHCR](https://img.shields.io/badge/ghcr.io-image-2496ed?logo=docker&logoColor=white)](https://github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/pkgs/container/snmp-olt-zte)
[![OpenAPI 3.1](https://img.shields.io/badge/OpenAPI-3.1-6ba539?logo=openapiinitiative&logoColor=white)](api/openapi.yaml)
[![License: MIT](https://img.shields.io/github/license/Cepat-Kilat-Teknologi/snmp-olt-zte)](LICENSE)

<img src="docs/assets/demo.gif" alt="Terminal session calling the API" width="860">

<sub>Sample session; responses are example data</sub>

[What it does](#what-it-does) · [Quick Start](#getting-started) · [API](#api-endpoints) · [Helm](#helm-repository) · [OpenAPI](api/openapi.yaml) · [Changelog](CHANGELOG.md) · [Bahasa Indonesia](docs/README.id.md)

</div>

> [!NOTE]
> **Repository moved (v3.2.0).** This project was previously published as
> `github.com/Cepat-Kilat-Teknologi/go-snmp-olt-zte-c320` (C320 only). It is now
> the multi-OLT adapter for C320 and C300 at
> `github.com/Cepat-Kilat-Teknologi/snmp-olt-zte`. The old URL redirects on GitHub.
> The service ships as a container image and Helm chart, not as an importable Go
> library.

## What it does

Poll your **ZTE** (C300/C320/C600/C620 GPON & EPON), **HSGQ** (EPON & GPON), **HiOSO / HISFOCUS / Joelink** (EPON), and **C-Data** (EPON & GPON) OLTs over SNMP and get clean JSON back: ONU status, optical power, uptime and serial numbers for every board and PON. A Redis cache and a pooled SNMP client keep the OLT from being hammered, and a trap listener pushes alerts to your chat when an ONU drops.

| You want | You get |
|----------|---------|
| ONU status and RX power | `GET /api/v1/board/{b}/pon/{p}` |
| One ONU in detail | `GET /api/v1/board/{b}/pon/{p}/onu/{id}` |
| Free ONU IDs for provisioning | `GET /api/v1/board/{b}/pon/{p}/onu_id/empty` |
| Offline alerts in Discord, Slack, Telegram | SNMP trap listener plus webhook |
| Many OLTs, many tenants | `OLTS`, `REGISTRY_URL`, `API_USERS` |

### Key Features

| | Feature | Detail |
|---|---------|--------|
| :zap: | Fast reads | Redis cache with pre-warming, singleflight dedup, batched SNMP Get and BulkWalk |
| :electric_plug: | Multi-vendor drivers | ZTE, HSGQ, HiOSO / HISFOCUS / Joelink, and C-Data (EPON & GPON) share one REST API contract ([docs/MULTI_VENDOR_OLT.md](docs/MULTI_VENDOR_OLT.md)) |
| :office: | Multi-OLT | `OLTS`, `OLTS_FILE` or a live `REGISTRY_URL`; each OLT has its own pool, topology and cache namespace |
| :lock: | Multi-tenant | `API_USERS` limits each key to its own OLTs (other OLTs answer 404) |
| :bell: | Real-time alerts | Trap listener and RX power monitor (interval or cron) post to Discord, Slack, Telegram or a generic webhook |
| :mag: | Auto-detect | `GET /uplinks` discovers uplink and card topology from ENTITY-MIB and IF-MIB |
| :package: | Ready to deploy | Distroless image on GHCR, Helm chart, Prometheus metrics, OpenAPI 3.1 spec, 99% test coverage |

<details>
<summary>Tech stack</summary>

* [Go 1.26](https://go.dev/) - Programming language
* [Chi](https://github.com/go-chi/chi/) - Lightweight HTTP router
* [GoSNMP](https://github.com/gosnmp/gosnmp) - SNMP library with BulkWalk support
* [Redis](https://github.com/redis/go-redis/v9) - Caching layer with background refresh
* [robfig/cron](https://github.com/robfig/cron) - Cron scheduling for power monitor
* [Zap](https://github.com/uber-go/zap) - Structured JSON logger
* [Prometheus client_golang](https://github.com/prometheus/client_golang) - Metrics collection
* [Godotenv](https://github.com/joho/godotenv) - Environment variable loader
* [Miniredis](https://github.com/alicebob/miniredis) - In-memory Redis for testing
* [Docker](https://www.docker.com/) - Containerization with distroless production image
* [Task](https://github.com/go-task/task) - Task runner
* [Air](https://github.com/air-verse/air) - Hot reload for development
* [k6](https://k6.io/) - Load testing

</details>

### API Documentation
- OpenAPI 3.1 spec: [`api/openapi.yaml`](api/openapi.yaml)
- REST collection (VS Code REST Client / JetBrains HTTP Client):
  [`test.http`](test.http): health, per-tenant isolation (`API_USERS`), multi-OLT
  paths, validation/error contract
- k6 load test: [`k6-load-test.js`](k6-load-test.js) (+ stages variant in
  [`scripts/k6-load-test.js`](scripts/k6-load-test.js))

## Getting Started

### Prerequisites
- Go 1.26+
- Docker & Docker Compose
- Task runner (`go install github.com/go-task/task/v3/cmd/task@latest`)
- Access to a supported OLT device (SNMP v2c)

### Quick Start
```shell
# 1. Clone and configure
cp .env.example .env
# Edit .env with your OLT IP, SNMP community, and Redis settings
# Set API_KEY (or API_USERS): production mode refuses to start without one.
# For local use without a key, set APP_ENV=development.

# 2. Start development (Redis in Docker + App with hot reload)
task dev

# 3. Test
curl http://localhost:8081/health
curl http://localhost:8081/api/v1/board/1/pon/1 | jq
```

### OLT model & slot configuration (C320 / C300)

The OID encoding is identical for ZTE C320 and C300 V2.1.0, only the physical
slots that hold GPON line cards differ. `OLT_BOARDS` lists them, optionally with
each card's PON-port count as `slot:pons` (a C300 has up to 14 service slots,
each a **GTGO** with 8 PONs or a **GTGH** with 16, mixed freely):

| Device | `OLT_BOARDS` | Notes |
|--------|--------------|-------|
| ZTE C320 | `1,2` (default) | Line cards in slots 1-2 (16 PON each) |
| ZTE C300 | `3:16,5:8` | Slot 3 GTGH (16 PON), slot 5 GTGO (8 PON) |

`board_id` in the API path is the **physical slot**, so a C300 with cards in
slots 3 and 5 is queried as `/api/v1/board/3/pon/1` and `/api/v1/board/5/pon/1`.
A slot not in `OLT_BOARDS`, or a `pon_id` beyond that card's count
(e.g. `/board/5/pon/9` on an 8-port GTGO), returns `400`.

> Tip: to find a C300's GPON slots, walk `ifName` and look for `gpon_<shelf>/<slot>/<port>`
> entries: the `<slot>` values are your `OLT_BOARDS`.

**Server, OLT clock & SNMP tuning** (see [`.env.example`](.env.example) for the full list):
- `SHUTDOWN_TIMEOUT` (default `90s`): Go duration to wait for in-flight HTTP requests during graceful shutdown (matches the 90s request timeout; invalid or non-positive values fall back to `90s` with a warning).
- `OLT_TIMEZONE` (default `Asia/Jakarta`): IANA timezone of the OLT device clock, used to parse `last_online` timestamps when computing ONU `uptime` (invalid values fall back to fixed WIB `+07:00`).
- `SNMP_MAX_CONCURRENT` (default `5`), `SNMP_TIMEOUT_SECONDS` (default `5`), `SNMP_RETRIES` (default `2`), `SNMP_MAX_REPETITIONS` (default `20`; values `<= 0` or non-numeric fall back to `20`).

### Multiple OLTs in one instance (`OLTS`)

Set `OLTS` to a JSON array to manage many OLTs, any mix of supported vendors/models, from a
single instance:

```bash
OLTS='[
  {"id":"c320","host":"10.0.0.1","port":161,"community":"public","boards":"1,2"},
  {"id":"c300a","host":"10.0.0.2","port":1161,"community":"public","boards":"3:16,5:8"}
]'
DEFAULT_OLT=c320
```

- Each OLT is reachable at `GET /api/v1/olt/{id}/board/{slot}/pon/{pon}/...`
- The `DEFAULT_OLT` is **also** served on the bare `/api/v1/board/...` paths (back-compat). If that configured OLT is unavailable, these routes do not switch to another OLT.
- Each OLT, including the default, gets its own SNMP pool and Redis namespace (`olt_<id>_<fingerprint>_...`).
- `/readyz` reports the critical `snmp_default` probe and the optional aggregate `snmp_olts` probe.

**Cache migration.** This update starts with a cold cache. Drain old replicas before relying on cache clears across replicas. Budget for extra SNMP reads during pre-warming. Redis must allow the [cache scripts](ARCHITECTURE.md#driver-cache-invalidation). If a replacement chassis reuses its ID, host, port and configuration, change the optional `cache_generation` string on all replicas (`OLT_CACHE_GENERATION` in single-OLT mode).

When `OLTS` is unset, the single-OLT `SNMP_*` / `OLT_BOARDS` settings above apply unchanged.

For many OLTs (or to keep community strings out of env), put the same JSON array in
a file and point `OLTS_FILE` at it, handy for mounting as a Kubernetes Secret:

```bash
OLTS_FILE=/etc/olt/olts.json
```

Inline `OLTS` wins over `OLTS_FILE`. Loading is **fail-fast**: a set-but-unreadable
or empty `OLTS_FILE` aborts startup rather than silently falling back to `SNMP_*`.

### Multi-Vendor OLT Support

All supported OLT families use the same `/api/v1/...` JSON contract with the existing response keys. A failed serial lookup on `onu_id_sn` preserves the legacy pair `serial_error: true` and `serial_number: ""`. Offline or sentinel optical readings (`65535`, `-1`, `0`, `-4000`, `"na"`) return `"N/A"` so `power_monitor.go` does not fire false alerts; see the [Field Availability & `"N/A"` Reference](docs/MULTI_VENDOR_OLT.md#41-field-availability--na-reference) for per-vendor MIB coverage. 1U pizza-box OLTs (HSGQ, HiOSO/HISFOCUS/Joelink, C-Data) always use `board/1` (`board/0` returns `400`).

- **Guides**: [Multi-Vendor Hub](docs/MULTI_VENDOR_OLT.md) · [ZTE](docs/vendors/ZTE.md) · [HSGQ](docs/vendors/HSGQ.md) · [HiOSO / HISFOCUS / Joelink](docs/vendors/HIOSO.md) · [C-Data](docs/vendors/CDATA.md)
- **Per-OLT `OLTS` fields**:
  - `vendor`: `"zte"` (default), `"zte_c600"` (`c600`/`c620`), `"zte_epon"`, `"hsgq_epon"` (`hsgq`), `"hsgq_gpon"`, `"hioso"` (`hisfocus`/`joelink`), `"cdata_epon"` (`cdata`), `"cdata_gpon"`, or `"auto"`
  - `mib_profile`: `"auto"` (default for HSGQ EPON), `"50224"` (HSGQ native), or `"17409"` (NSCRTV)
  - `max_onu_per_pon`: `128` for GPON and HiOSO flat-LLID; `64` for EPON
  - `rx_scale`: optical power divisor for HSGQ / C-Data (default `100`)
  - `http_url`, `http_user`, `http_pass`, `http_key`, `http_insecure`, `http_timeout_seconds`: optional HSGQ web API enrichment (`/onu_allow_list` for EPON, `/ontinfo_table` for GPON)
- **Single-OLT & allowlist env vars**: `OLT_VENDOR`, `OLT_MIB_PROFILE`, `OLT_MAX_ONU_PER_PON`, `OLT_RX_SCALE`, `OLT_HTTP_*`, and `ENABLED_VENDORS` (comma-separated allowlist; empty enables all drivers).

```bash
OLTS='[
  {"id":"zte-c320","vendor":"zte","host":"192.0.2.10","port":161,"community":"monitoring_ro","boards":"1:16,2:16"},
  {"id":"zte-c600","vendor":"zte_c600","host":"192.0.2.11","port":161,"community":"monitoring_ro","boards":"3:16,4:16"},
  {"id":"hsgq-xe08","vendor":"hsgq_epon","host":"192.0.2.20","port":16101,"community":"monitoring_ro","boards":"1:8"},
  {"id":"hioso-01","vendor":"hioso","host":"192.0.2.30","port":161,"community":"monitoring_ro","boards":"1:4"},
  {"id":"cdata-fd1602s","vendor":"auto","host":"192.0.2.40","port":16101,"community":"monitoring_ro","boards":"1:2"}
]'
DEFAULT_OLT=zte-c320
```

### Dynamic OLT registry (`REGISTRY_URL`)

Point `REGISTRY_URL` at an OLT registry
service and the service fetches its OLT list over HTTP on startup, then polls
for changes in the background:

```bash
REGISTRY_URL=http://olt-registry.example.com:3050
REGISTRY_API_KEY=<key>
REGISTRY_POLL_INTERVAL=30s      # Go duration; 0 disables polling
REGISTRY_STARTUP_TIMEOUT=60s    # Go duration; 0 disables startup retry
```

On startup, the initial registry fetch retries with exponential backoff (1s–8s)
for up to `REGISTRY_STARTUP_TIMEOUT` (default `60s`; `"0"` disables retry for a
single fail-fast attempt) so cold-start races resolve without crash-looping.

A background goroutine polls `GET /v1/registry/snmp` every `REGISTRY_POLL_INTERVAL`
(default 30 s). On each tick, the poller diffs the response against the live
registry and applies the minimum set of changes:

- **New OLT in response**: SNMP connection opened, handler created, OLT starts
  serving requests immediately
- **OLT removed from response**: SNMP connection closed, requests return 404
- **Connection params changed** (host, port, community, walk, boards), SNMP
  reconnected; other OLTs unaffected
- **Metadata changed** (user_id only): updated in-place, no reconnection

If a poll fails or returns an empty list, the current OLT set is kept intact.
The service never wipes its registry on a transient upstream error.

`REGISTRY_URL` has lower precedence than `OLTS` and `OLTS_FILE`. When those are
set, the initial OLT list comes from them and the poller is not started.

### Per-tenant access control (`API_USERS`)

Give each OLT a `user_id` and map API keys to users so a caller only sees the
OLTs they own. Requesting another tenant's OLT returns **404** (not 403, so a
tenant can't enumerate others' OLTs). A `role:"admin"` key sees every OLT.

```bash
OLTS='[{"id":"c320","user_id":1,"host":"10.0.0.1","community":"public","boards":"1,2"},
       {"id":"c300a","user_id":2,"host":"10.0.0.2","port":1161,"community":"public","boards":"3:16"}]'
API_USERS='[{"user_id":1,"api_key":"keyA"},
            {"user_id":2,"api_key":"keyB"},
            {"user_id":0,"api_key":"adminKey","role":"admin"}]'
```

| Caller (`X-API-Key`) | `GET /api/v1/olt/c320/...` | `GET /api/v1/olt/c300a/...` |
|---|---|---|
| `keyA` (user 1) | `200` | `404` |
| `keyB` (user 2) | `404` | `200` |
| `adminKey` (admin) | `200` | `200` |
| missing / unknown key | `401` | `401` |

An OLT with no `user_id` (0) is unowned → admin-only. When `API_USERS` is unset,
the single `API_KEY` applies unchanged (no per-tenant scoping).

### Docker Compose (Development)
```shell
task up
```

### Docker Compose (Production)
```shell
cd examples/docker
cp .env.example .env
# Edit .env with production values
docker compose up -d
```

### Standalone Docker
```shell
docker network create local-dev && \
docker run -d --name redis-container \
--network local-dev -p 6379:6379 redis:7.2 && \
docker run -d -p 8081:8081 --name snmp-olt-zte \
--network local-dev -e REDIS_HOST=redis-container \
-e REDIS_PORT=6379 -e REDIS_DB=0 \
-e REDIS_MIN_IDLE_CONNECTIONS=10 -e REDIS_POOL_SIZE=100 \
-e REDIS_POOL_TIMEOUT=30 -e SNMP_HOST=x.x.x.x \
-e SNMP_PORT=161 -e SNMP_COMMUNITY=xxxx \
-e API_KEY=change-me \
ghcr.io/cepat-kilat-teknologi/snmp-olt-zte:3.6.1
```

## API Endpoints

### Health, Readiness and Build Info
No authentication needed.

| Path | Purpose |
|------|---------|
| `/` | Plain-text banner |
| `/health`, `/healthz` | Liveness: `{"status":"healthy"}` |
| `/readyz` | Readiness returns 503 for failures of `redis` or `snmp_default`. The aggregate `snmp_olts` probe is optional. |
| `/version` | Build metadata: version, commit, build time, uptime |
| `/metrics` | Prometheus metrics |

```shell
curl -sS localhost:8081/healthz | jq
curl -sS localhost:8081/readyz | jq
```

### Get All ONUs by Board and PON
```shell
curl -sS localhost:8081/api/v1/board/2/pon/7 | jq
```
```json
{
  "code": 200,
  "status": "success",
  "data": [
    {
      "board": 2,
      "pon": 7,
      "onu_id": 3,
      "name": "Customer-001",
      "onu_type": "F670LV7.1",
      "serial_number": "ZTEGC*******",
      "rx_power": "-22.22",
      "status": "Online"
    }
  ]
}
```

### Get Specific ONU Detail
```shell
curl -sS localhost:8081/api/v1/board/2/pon/7/onu/4 | jq
```
```json
{
  "code": 200,
  "status": "success",
  "data": {
    "board": 2,
    "pon": 7,
    "onu_id": 4,
    "name": "Customer-002",
    "description": "Location Description",
    "onu_type": "F670LV7.1",
    "serial_number": "ZTEGC*******",
    "rx_power": "-20.71",
    "tx_power": "2.57",
    "status": "Online",
    "ip_address": "10.x.x.x",
    "last_online": "2024-08-11 10:09:37",
    "last_offline": "2024-08-11 10:08:35",
    "uptime": "5 days 13 hours 10 minutes 50 seconds",
    "last_down_time_duration": "0 days 0 hours 1 minutes 2 seconds",
    "offline_reason": "PowerOff",
    "gpon_optical_distance": "6701"
  }
}
```

### Get Empty ONU IDs
```shell
curl -sS localhost:8081/api/v1/board/2/pon/5/onu_id/empty | jq

# Force a fresh SNMP walk, bypassing + refreshing the free-ID cache
curl -sS 'localhost:8081/api/v1/board/2/pon/5/onu_id/empty?nocache=true' | jq
```

The free-ID list is cached for `REDIS_EMPTY_ONU_ID_TTL` seconds (default 60).
Pass `?nocache=true` to read live from SNMP and refresh the cache, for example
right before a client offers an ONU ID for provisioning. A failed cache write is
logged and the fresh list is still returned. The flag is also accepted on the
multi-OLT path `/api/v1/olt/{id}/board/{b}/pon/{p}/onu_id/empty`.

### Get ONU IDs with Serial Numbers
```shell
curl -sS localhost:8081/api/v1/board/2/pon/7/onu_id_sn | jq

# Force a fresh SNMP read, bypassing + refreshing the serial-list cache
curl -sS 'localhost:8081/api/v1/board/2/pon/7/onu_id_sn?nocache=true' | jq
```

By default this endpoint is served from the `board_<b>_pon_<p>_serial_list`
Redis cache. Pass `?nocache=true` to skip the cache, read live from SNMP, and
repopulate the cache with the fresh result. This exists for pre-write existence
checks (e.g. a provisioning client verifying an ONU right before a delete/replace), where
a stale cached snapshot right after a provision would otherwise hide the OLT's
real state. The flag is also accepted on the multi-OLT path
`/api/v1/olt/{id}/board/{b}/pon/{p}/onu_id_sn`.

If the serial read for an ONU fails (after one retry), the ONU is still listed
with an empty `serial_number` and `"serial_error": true`, so a client does not
mistake an existing ONU for a missing one. A list with such entries is not cached.

### Update Empty ONU ID Cache
```shell
curl -sS -X POST localhost:8081/api/v1/board/2/pon/5/onu_id/update | jq
```

### Paginated ONU List
```shell
curl -sS 'http://localhost:8081/api/v1/paginate/board/2/pon/8?limit=3&page=2' | jq
```
```json
{
  "code": 200,
  "status": "success",
  "data": [
    {"board": 2, "pon": 8, "onu_id": 4, "name": "Customer-004", "onu_type": "F670LV7.1", "serial_number": "ZTEGC*******", "rx_power": "-19.17", "status": "Online"},
    {"board": 2, "pon": 8, "onu_id": 5, "name": "Customer-005", "onu_type": "F660V6.0", "serial_number": "ZTEGD*******", "rx_power": "-19.54", "status": "Online"}
  ],
  "meta": {
    "page": 2,
    "limit": 3,
    "page_count": 23,
    "total_rows": 69
  }
}
```

### Clear Cache
```shell
curl -sS -X DELETE localhost:8081/api/v1/board/2/pon/7/cache/clear | jq
```

This purges the ONU info, serial-list and empty ONU ID caches for the PON. Call
it after a write so the next read reflects the OLT.

### Clear Cache for One ONU
```shell
curl -sS -X DELETE localhost:8081/api/v1/board/2/pon/7/onu/4/cache/clear | jq
```

This drops the cached detail of that ONU plus the PON's ONU list, serial-list and
empty ONU ID caches, so the next read of the PON is fresh. The multi-OLT path
`/api/v1/olt/{id}/board/{b}/pon/{p}/onu/{onu_id}/cache/clear` is also accepted.

### Uplink / Card Auto-Detect
```shell
curl -sS localhost:8081/api/v1/uplinks | jq

# Multi-OLT variant
curl -sS localhost:8081/api/v1/olt/c300a/uplinks | jq
```
```json
{
  "code": 200,
  "status": "success",
  "data": {
    "cards": [
      {"ent_index": 40, "slot": 3, "type": "GTGH", "role": "gpon"},
      {"ent_index": 200, "slot": 19, "type": "HUVQ", "role": "uplink"}
    ],
    "ports": [
      {"name": "xgei_1/19/1", "shelf": 1, "slot": 19, "port": 1, "kind": "10G",
       "admin_status": "up", "oper_status": "up", "speed_mbps": 10000}
    ]
  }
}
```

SNMP auto-detect of the OLT's **cards** (ENTITY-MIB `entPhysicalDescr` /
`entPhysicalClass`, classified as `gpon` / `control` / `uplink` / `power`) and
**uplink ethernet ports** (IF-MIB `ifName`/admin/oper/speed; `xgei_` = 10G,
`gei_` = 1G). Detection-only: no configuration writes. Field-agnostic across
C320/C300: it works regardless of card layout or port numbering, so an
operator UI can discover which `gei_`/`xgei_` ports exist before configuring
trunks with a provisioning tool.

## Authentication

All `/api/v1` routes require the `X-API-Key` header. Production (`APP_ENV=production`, the default) refuses to start without `API_KEY` or `API_USERS`:
```shell
curl -sS -H "X-API-Key: ${API_KEY}" localhost:8081/api/v1/board/2/pon/7 | jq
```

Without a valid API key, the server returns `401 Unauthorized`. Authentication is disabled only when `APP_ENV=development` and no key is set. The probe endpoints (`/health`, `/healthz`, `/readyz`), `/version` and `/metrics` never require authentication.

## Rate Limiting and Client IP

API endpoints are protected by a per-client token-bucket rate limiter (100 req/s, burst 200 per
client) that runs after the request ID and security headers middleware. Health and readiness (`/health`, `/healthz`,
`/readyz`) and `/metrics` are exempt.

- **Client identity**: requests carrying a configured valid `X-API-Key` (`API_USERS` or legacy
  `API_KEY`) are keyed by that API key; all other requests are keyed by client IP. Unknown or
  rotating `X-API-Key` values fall back to the client IP and do not create new buckets.
- **Bounded memory**: idle buckets are evicted inline after 5 minutes, and total tracked buckets
  are capped so memory stays bounded without background goroutines.

Both IP-keyed rate-limit buckets and the audit log `ip` field resolve the caller address using
`RATE_LIMIT_TRUSTED_PROXIES` (comma-separated IPs or CIDRs, default empty):

- Empty: the TCP peer address (`RemoteAddr`, port stripped) only. `X-Forwarded-For` and
  `X-Real-IP` are ignored, so a caller cannot spoof its IP or bypass rate limiting.
- The TCP peer is in the list: `X-Forwarded-For` is walked right to left and the first hop
  that is not a trusted proxy is the client. `X-Real-IP` is read only when
  `X-Forwarded-For` is absent.

A malformed entry fails startup. In Kubernetes, set it to the cluster pod CIDR.

## Ad-Hoc SNMP Probe (`POST /api/v1/test`)

`POST /api/v1/test` lets an operator UI test SNMP reachability (`sysUpTime.0`) and auto-detect the OLT vendor (`sysObjectID.0` and `sysDescr.0`) before saving an OLT, returning `sysObjectID`, `sysDescr`, `detected_vendor`, and `vendor_supported` in the response.

- **Authorization**: when `API_USERS` is configured, only `role: "admin"` principals are permitted (other principals receive `403 Forbidden`). Legacy single-key (`API_KEY`) and open modes are unchanged.
- **SSRF protection**: the target host is resolved once and every resolved address is validated before dialing the validated IP directly. Loopback, unspecified, link-local unicast/multicast (including `169.254.169.254`), multicast, broadcast, `fd00:ec2::254`, and IPv4-mapped IPv6 equivalents are rejected with `400`. Private RFC1918 and ULA unicast targets remain allowed.
- **CIDR allowlist**: optionally set `SNMP_TEST_ALLOWED_CIDRS` (comma-separated CIDRs, e.g. `192.0.2.0/24,198.51.100.0/24`) to further restrict every resolved target address. An invalid entry fails startup.
- **Errors**: probe failures return `502` with a generic `message` while logging the underlying error server-side (never logging SNMP community strings).

## Response Format

**Success:**
```json
{"code": 200, "status": "success", "data": [...]}
```

**Success with pagination:**
```json
{"code": 200, "status": "success", "data": [...], "meta": {"page": 1, "limit": 10, "page_count": 7, "total_rows": 69}}
```

**Error** (top-level `error_code` + `data` + `request_id`):
```json
{"code": 400, "status": "Bad Request", "error_code": "VALIDATION_ERROR", "data": {"message": "board_id is not a configured GPON slot", "details": {"received": "99"}}, "request_id": "d7dhp4pciod1cuth4i80"}
```

Error codes: `VALIDATION_ERROR`, `NOT_FOUND`, `UNAUTHORIZED`, `FORBIDDEN`, `SNMP_ERROR`, `REDIS_ERROR`, `CONFIG_ERROR`, `SERVICE_UNAVAILABLE`, `INTERNAL_ERROR`.

| Pagination Parameter | Default | Max |
|---------------------|---------|-----|
| `page` | 1 | - |
| `limit` | 10 | 128 |

## SNMP Trap Listener

Real-time ONU event monitoring via SNMP Trap with multi-platform webhook notifications (Discord, Slack, Telegram). Events are classified into a 4-tier severity system with per-severity batch intervals:

| Severity | Events | Default Interval |
|----------|--------|------------------|
| CRITICAL | LOS, LOSi, LOFi, Offline, AuthFailed, PowerOff | 5 minutes |
| HIGH | Logging, Synchronization (stuck) | 1 hour |
| MEDIUM | HighRxPower, LowRxPower | 4 hours |
| LOW | DyingGasp | 8 hours |

Key features:
- **Deduplication**: each ONU appears only once per batch (keyed by Board/PON/ONU)
- **Recovery detection**: ONUs that come back online before flush are automatically removed
- **Double verification**: SNMP GET on trap receive and again at batch flush to eliminate false alarms

```env
TRAP_ENABLED=true
TRAP_PORT=1620
TRAP_WEBHOOK_URL=https://hooks.example.com/snmp-alerts
TRAP_WEBHOOK_TYPE=discord          # discord|slack|telegram|generic (auto-detected from URL if omitted)
TRAP_WEBHOOK_CHAT_ID=              # Required for Telegram only
```

Two authenticated endpoints send a notification through the configured webhook:
`POST /api/v1/webhook/test` (test message) and `POST /api/v1/webhook/notify`
(custom `name`, `description`, `status`).

See [`docs/SNMP_TRAP_WEBHOOK.md`](docs/SNMP_TRAP_WEBHOOK.md) for full architecture documentation.

### RX Power Monitor

Periodic scanning of all ONUs for abnormal optical power levels with webhook alerts.

```env
# Interval only (every 5 minutes)
POWER_MONITOR_ENABLED=true
POWER_MONITOR_INTERVAL=300

# Cron only (specific times)
POWER_MONITOR_INTERVAL=0
POWER_MONITOR_CRON=0 8,12,15,17,0 * * *
POWER_MONITOR_TIMEZONE=Asia/Jakarta

# Both interval + cron
POWER_MONITOR_INTERVAL=300
POWER_MONITOR_CRON=0 8,12,15,17,0 * * *
```

Thresholds: `RX_POWER_HIGH_THRESHOLD=-8.0` (overload), `RX_POWER_LOW_THRESHOLD=-25.0` (weak signal).

### Testing Traps Locally
```shell
# Terminal 1: Start app with trap enabled
# Set in .env: TRAP_ENABLED=true, TRAP_PORT=1620, TRAP_WEBHOOK_URL=http://localhost:9999/test
task dev

# Terminal 2: Run trap tests (sends 6 fake traps + starts webhook receiver)
task test-trap
```

## Deployment Examples

Ready-to-use deployment configurations in [`examples/`](examples/):

| Method | Directory | Install |
|--------|-----------|---------|
| Docker Compose | [`examples/docker/`](examples/docker/) | `docker compose up -d` |
| Helm Chart | [`examples/helm/`](examples/helm/snmp-olt-zte/) | `helm install olt-monitor snmp-olt/snmp-olt-zte` |
| Kustomize | [`examples/kustomize/`](examples/kustomize/) | `kubectl apply -k examples/kustomize/overlays/production/` |

### Helm Repository
```bash
helm repo add snmp-olt https://cepat-kilat-teknologi.github.io/snmp-olt-zte/
helm repo update
helm install olt-monitor snmp-olt/snmp-olt-zte \
  --set auth.apiKey=change-me \
  --set snmp.host=192.0.2.1 \
  --set snmp.community=your-community
```

## Architecture

<div align="center">

<img src="docs/assets/architecture.gif" alt="Request and trap flow animation" width="860">

<sub>Request and trap flow (illustration)</sub>

</div>

```
cmd/api/          Entry point (loads .env, starts server)
app/              HTTP server setup, routing, middleware chain
config/           Environment-based configuration, OID generation
internal/
  handler/        HTTP handlers with request ID correlation
  driver/         Pluggable OLT drivers (ZTE C600/EPON, HSGQ, HiOSO, C-Data) & auto-detect
  middleware/     Auth, CORS, rate limiting, security headers, validation
  usecase/        Business logic, singleflight, caching strategy, cache pre-warming
  repository/     SNMP connection pool, Redis operations
  model/          Data models (ONU info, pagination)
  trap/           SNMP Trap listener, event handler, webhook notifications
  errors/         Typed application errors (validation, SNMP, Redis)
  utils/          OID extractors, power converters, response helpers
pkg/
  graceful/       Graceful shutdown with signal handling
  pagination/     Pagination calculation
  redis/          Redis client factory
  snmp/           SNMP connection setup
api/              OpenAPI 3.1 specification
scripts/          Trap testing tools
examples/         Deployment examples (Docker, Helm, Kustomize)
```

### Performance

Tested with k6 (100 VUs, 1m40s) against a real ZTE C320 OLT:

| Metric | Value |
|--------|-------|
| Throughput | 4,624 req/s |
| p(95) Response Time | 2.06ms |
| p(99) Response Time | 4.88ms |
| Median Response Time | 217µs |
| Iterations (100 VUs) | 51,043 |
| Real Error Rate | 0.07% |
| Test Coverage | 99% |

### Caching Strategy
- **ONU list**: 30 min TTL (configurable via `REDIS_ONU_INFO_TTL`), background refresh at 20% expiry
- **ONU detail**: 15 min TTL (configurable via `REDIS_ONU_DETAIL_TTL`), fallback from cached list
- **ONU serial numbers**: 30 min TTL (follows `REDIS_ONU_INFO_TTL`), cached in Redis (`onu_id_sn`); bypass + refresh with `?nocache=true` for pre-write existence checks that need a live read
- **Empty ONU IDs**: 1 min TTL (configurable via `REDIS_EMPTY_ONU_ID_TTL`)
- **Cache pre-warming**: every board/PON combination of the configured boards (`BoardPonMap`) is scanned at startup (`CACHE_PREWARM=true`)
- **SNMP concurrency limit**: Max 5 concurrent operations (`SNMP_MAX_CONCURRENT=5`)
- **Connection pool**: 4 parallel SNMP connections

## Available Tasks

Run `task --list` or `task help` to see all available tasks.

| Task | Description |
|------|-------------|
| `task dev` | Start development (Redis in Docker + hot reload) |
| `task up` | Start full Docker development environment |
| `task test` | Run all unit tests |
| `task test-coverage` | Run tests with coverage report |
| `task test-html` | Generate HTML coverage report |
| `task load-test` | Run k6 load testing |
| `task prod-up` | Start production containers |
| `task app-build` | Build the app binary |
| `task build-image` | Build Docker image (local) |
| `task push-image` | Build and push multi-arch image to the container registry |
| `task clean` | Clean up containers, volumes, artifacts |
| `task test-trap` | Test SNMP Trap listener with fake traps |
| `task test-trap-webhook` | Start webhook receiver for manual testing |

### Load Testing

`task load-test` runs the scenario-based `k6-load-test.js` (health, ONU list,
ONU detail, pagination, mixed ops, contract conformance). A lighter
stages-based variant lives at `scripts/k6-load-test.js`.

```shell
# Run load test (wait for cache pre-warm before testing)
task load-test

# Run with custom base URL and API key
k6 run -e BASE_URL=http://10.0.0.1:8081 -e API_KEY=your-key k6-load-test.js
```

**Multi-OLT load testing**: pass the *same* `OLTS` JSON the server uses and the
test automatically targets the per-OLT paths `/api/v1/olt/{id}/board/...` with
each OLT's valid board/pon ranges (derived from its `boards` spec), and asserts
the `snmp_default` and `snmp_olts` readiness probes plus an unknown-OLT `404`:

```shell
k6 run -e BASE_URL=http://localhost:8081 \
  -e OLTS='[{"id":"c320","host":"10.0.0.1","community":"public","boards":"1,2"},
            {"id":"c300a","host":"10.0.0.2","port":1161,"community":"public","boards":"3:16,5:8"}]' \
  k6-load-test.js
```

When `OLTS` is omitted the test falls back to the single-OLT bare
`/api/v1/board/...` paths.

When the server runs with per-tenant `API_USERS`, give the load test keys that
can reach the OLTs: either an admin key via `-e API_KEY=<adminKey>` (sees all),
or per-tenant keys via `-e OLT_KEYS='{"c320":"keyA","c300a":"keyB"}'` (each OLT
request is sent with its owner's key).

## Related projects

Other open source tools from Cepat Kilat Teknologi for ISP operations:

- [go-routeros](https://github.com/Cepat-Kilat-Teknologi/go-routeros): Go client for MikroTik RouterOS (REST API and API protocol)
- [genieacs-relay](https://github.com/Cepat-Kilat-Teknologi/genieacs-relay): TR-069/CWMP relay adapter for GenieACS
- [genieacs-stack](https://github.com/Cepat-Kilat-Teknologi/genieacs-stack): GenieACS auto configuration server, ready to deploy
- [freeradius-stack](https://github.com/Cepat-Kilat-Teknologi/freeradius-stack): FreeRADIUS with a MySQL/MariaDB backend

## License
[MIT License](https://github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/blob/main/LICENSE)
