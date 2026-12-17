# HSGQ OLT Guide (`hsgq_epon`, `hsgq_gpon`)

`snmp-olt-zte` supports both **HSGQ EPON** and **HSGQ GPON** 1U pizza-box OLTs (enterprise `.1.3.6.1.4.1.50224` and NSCRTV `.1.3.6.1.4.1.17409`) with optional Hybrid HTTP API enrichment.

| Family | `vendor` Value (Aliases) | Supported Models | Enterprise OID | Default `max_onu_per_pon` |
|---|---|---|---|---|
| **HSGQ EPON** | `hsgq_epon` (`hsgq`, `hsgq-epon`) | `HSGQ-XE04ID` (4 PON), `HSGQ-XE08ID` (8 PON), `E04R`, `E08R`, `E16R` | `.50224.3.3` / `.17409.2.3.4` | `64` |
| **HSGQ GPON** | `hsgq_gpon` (`hsgq-gpon`) | `HSGQ-G01`, `G02`, `G02ID`, `G04ID`, `G04L`, `G08L`, `G16L` | `.50224.3.12` | `128` |

## 1. Board & PON Numbering (`board/1`, Never `board/0`)

- 1U pizza-box HSGQ OLTs always use **`board/1`** (`board/0` and unconfigured slots return HTTP `400`).
- Per-OLT PON validation is enforced from `"boards"`:
  - 4-PON (`HSGQ-XE04ID` / `G04ID`): `"boards": "1:4"` (`pon/5` → `400`)
  - 8-PON (`HSGQ-XE08ID` / `G08L`): `"boards": "1:8"` (`pon/9` → `400`)
  - 16-PON (`G16L`): `"boards": "1:16"` (`pon/17` → `400`)
- Enterprise index formula (shared by EPON and GPON): `0x01000000 | (PON << 8) | ONU`.

## 2. HSGQ EPON (`hsgq_epon`): SNMP + Optional HTTP Enrichment

### 2.1 Field Mapping (17 ZTE Keys)

| JSON Key | SNMP OID (`.50224.3.3` / `.17409`) | HTTP Enrichment (`/onu_allow_list`) | Offline Behavior |
|---|---|---|---|
| `name` | `.50224.3.3.2.1.2` / `.17409...2` | - | Real name (fallback `"Unknown"`) |
| `description` | `.50224.3.3.2.1.28`, `.11` | `onu_desc` | Fallback to `name` |
| `onu_type` | `.50224.3.3.2.1.25` + `.26` | `dev_type` + `onu_type` | Enriched from HTTP cache or `"Unknown"` |
| `serial_number` | `.50224.3.3.2.1.7` / `.17409...3` | - | Canonical `AA:BB:CC:DD:EE:FF` |
| `rx_power` | `.50224.3.3.3.1.4.<idx>.0.0` (÷ `rx_scale`) | - | `"N/A"` *(laser off; prevents false power alerts)* |
| `tx_power` | `.50224.3.3.3.1.5.<idx>.0.0` (÷ `rx_scale`) | - | `"N/A"` |
| `status` | `.50224.3.3.2.1.9` / `.17409...8` | - | `"Online"` / `"Offline"` / `"LOS"` / `"Dying Gasp"` |
| `ip_address` | `.50224.3.3.2.1.4` | - | IP string or `"0.0.0.0"` |
| `last_online` | - | `register_time` | Timestamp or `"N/A"` |
| `last_offline` | - | `last_down_time` | Timestamp or `"N/A"` |
| `uptime` | OLT clock `.50224.3.1.1.2.0` | `clock - register_time` | `"0 days 0 hours 0 minutes 0 seconds"` |
| `last_down_time_duration` | OLT clock `.50224.3.1.1.2.0` | Computed | Duration or `"N/A"` |
| `offline_reason` | - | `last_down_reason` | e.g. `"PowerOff"`, `"LOS"`, `"Unknown"` |
| `gpon_optical_distance` | `.50224.3.3.2.1.15` / `.17409...15` | - | Meters string |

With `http_url`, `http_user`, and `http_pass` configured, online ONUs populate all 17 keys from live device data.

## 3. HSGQ GPON (`hsgq_gpon`): `.50224.3.12.*` + `/ontinfo_table`

- **SNMP `.50224.3.12.2.1.*`**: `.2` (`name`), `.3` (`status`), `.8`/`.9` (`onu_type`), `.15` (8-byte GPON SN → e.g. `"HWTC00000001"`), `.19` (`distance`), `.20` (`last_online`), `.22` (`offline_reason`: `"Power down"` → `"PowerOff"`, `"Laser out"` → `"LOS"`), `.23` (online duration centiseconds → `uptime` even in pure-SNMP mode).
- **Optical `.50224.3.12.3.1.*.<idx>.0.0`**: `.4` (`rx_power` ÷ 100), `.5` (`tx_power` ÷ 100).
- **Optional HTTP Enrichment**: `GET /ontinfo_table` enriches `description`, `last_online`, `last_offline`, `last_down_time_duration`, and `offline_reason`.

## 4. Security & Performance Notes

- **Never walks credential subtrees**: `.50224.3.1.1` and `.50224.3.1.5` are never walked.
- **HTTP Enricher reliability**: caches login token (10m) with auto-relogin on `401`/`403`, caches PON responses (15s, cleared immediately on `DELETE .../cache/clear` via `PonCacheInvalidator`), and applies a 30s per-PON failure cooldown if the web UI is unreachable.
- **Fast SNMP polling**: leave `"walk": false` (default) for fast `GetBulk` (`~1-3s`/PON); set `"walk": true` only on lossy links that drop fragmented UDP packets.
- **Auto-detect (`vendor: "auto"`)**: distinguishes `HSGQ-G*` / `GPON` (`hsgq_gpon`) vs `HSGQ-XE*` / `HSGQ-E*` (`hsgq_epon`) from `sysObjectID.0` + `sysDescr.0`.

## 5. Configuration Example (`OLTS`)

```json
[
  {
    "id": "hsgq-epon-8p",
    "vendor": "hsgq_epon",
    "mib_profile": "auto",
    "host": "192.0.2.20",
    "port": 16101,
    "community": "monitoring_ro",
    "boards": "1:8",
    "max_onu_per_pon": 64,
    "rx_scale": 100,
    "http_url": "http://192.0.2.20:8080",
    "http_user": "admin",
    "http_pass": "change-me",
    "http_timeout_seconds": 15
  },
  {
    "id": "hsgq-gpon-8p",
    "vendor": "hsgq_gpon",
    "host": "192.0.2.22",
    "port": 161,
    "community": "monitoring_ro",
    "boards": "1:8",
    "max_onu_per_pon": 128,
    "rx_scale": 100,
    "http_url": "http://192.0.2.22:80",
    "http_user": "admin",
    "http_pass": "change-me",
    "http_timeout_seconds": 15
  }
]
```
