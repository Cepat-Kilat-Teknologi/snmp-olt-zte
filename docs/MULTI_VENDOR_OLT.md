# Multi-Vendor OLT Architecture (ZTE, HSGQ, HiOSO, C-Data)

`snmp-olt-zte` supports multiple OLT vendors behind one REST API contract (`v1`), Redis cache, Prometheus metrics, and SNMP trap pipeline.

Per-vendor OID tables, hardware quirks, and setup notes live in dedicated guides:

- [ZTE Guide (`zte`, `zte_c600`, `zte_epon`)](vendors/ZTE.md)
- [HSGQ Guide (`hsgq_epon`, `hsgq_gpon`)](vendors/HSGQ.md)
- [HiOSO / HISFOCUS / Joelink Guide (`hioso`)](vendors/HIOSO.md)
- [C-Data Guide (`cdata_epon`, `cdata_gpon`)](vendors/CDATA.md)

## 1. Supported Vendor Matrix

| Vendor | `vendor` (Aliases) | Enterprise / Primary OID | PON Config (`boards`) | Default `max_onu_per_pon` | Live-Verified | Guide |
|---|---|---|---|---|---|---|
| **ZTE C320 / C300 GPON** | `zte` *(default)* | `.3902.1012` / `.1082` | Chassis slots e.g. `"1:16,2:16"`, `"3:16,5:8"` | `128` | Yes | [ZTE.md](vendors/ZTE.md) |
| **ZTE C600 / C620 Titan GPON** | `zte_c600` (`c600`, `c620`, `zte_titan`) | `.3902.1082.500` | Chassis slots e.g. `"3:16,4:16"` | `128` | Unit + E2E | [ZTE.md](vendors/ZTE.md) |
| **ZTE C300 / C320 EPON** | `zte_epon` | `.3902.1015.1010` | ETGO slots e.g. `"8:8,17:8"` | `64` | Unit + E2E | [ZTE.md](vendors/ZTE.md) |
| **HSGQ EPON** | `hsgq_epon` (`hsgq`) | `.50224.3.3` / `.17409` | `"1:4"`, `"1:8"`, `"1:16"` | `64` | Yes (`XE08ID`, `XE04ID`) | [HSGQ.md](vendors/HSGQ.md) |
| **HSGQ GPON** | `hsgq_gpon` | `.50224.3.12` | `"1:4"`, `"1:8"`, `"1:16"` | `128` | Unit + E2E | [HSGQ.md](vendors/HSGQ.md) |
| **HiOSO / HISFOCUS / Joelink EPON** | `hioso` (`hisfocus`, `joelink`) | `.25355` *(or Net-SNMP `.8072`)* | `"1:2"`, `"1:4"`, `"1:8"`, `"1:16"` | `64` *(`128` flat-LLID)* | Yes (`HA7302CST`, `HISFOCUS 2P1G`) | [HIOSO.md](vendors/HIOSO.md) |
| **C-Data EPON** | `cdata_epon` (`cdata`) | `.17409.2.3.4` | `"1:4"`, `"1:8"`, `"1:16"` | `64` | Unit + E2E | [CDATA.md](vendors/CDATA.md) |
| **C-Data GPON** | `cdata_gpon` | `.17409.2.8.4` / `.34592` | `"1:1"`, `"1:2"`, `"1:4"`, `"1:8"`, `"1:16"` | `128` | Yes (`FD1602S-B1`) | [CDATA.md](vendors/CDATA.md) |
| **Auto-Detect** | `auto` | Probes `sysObjectID.0` + `sysDescr.0` + `.17409.2.3.1.2.1.1.3.1` + `.25355.3.1.8.1.1.2.1` | Per-OLT `"boards"` | Auto (`64` EPON / `128` GPON) | Yes (HSGQ, HiOSO, C-Data) | `POST /api/v1/test` |

## 2. Architecture Overview

```text
HTTP / Trap Request
   │
   ▼
OLTRegistry (app/registry.go)
   ├─ vendor == "zte"     ──▶ internal/usecase/onu.go (ZTE C300/C320 GPON native usecase)
   └─ all other vendors   ──▶ internal/usecase/driver_usecase.go
                                 └─ driver.OLTDriver (internal/driver/{zte,hsgq,hioso,cdata}/)
                                       ├─ SNMP (vendor MIB / NSCRTV .17409)
                                       └─ Optional HTTP enricher (HSGQ EPON/GPON)
```

Key packages:

- `internal/driver/driver.go`: `OLTDriver` interface, optional `PonCacheInvalidator`, registry (`Register`/`Build`), and normalizers (`FormatMAC`, `FormatGPONSerial`, `FormatOpticalPower`, `FormatTxPower`, `NormalizeStatus`, `FormatIPAddress`, `DefaultClassifyUplinkPort`).
- `internal/driver/detect.go`: Vendor detection from `sysObjectID.0`, `sysDescr.0`, and live model/firmware probes (`DetectVendorLive`), plus enterprise prefix stubs for `huawei` and `vsol`.
- `internal/driver/nscrtv/nscrtv.go`: Shared `NSCRTV-EPON-ONU-MIB` (`.17409.2.3.4`) OIDs and index codec `0x01000000 | (PON << 8) | ONU`.
- `internal/driver/zte/`: ZTE C600/C620 Titan GPON (`c600.go`) and ZTE C300/C320 EPON (`epon.go`).
- `internal/driver/hsgq/`: HSGQ EPON (`epon.go`), HSGQ GPON (`gpon.go`), and optional HTTP enricher (`http_enricher.go`).
- `internal/driver/hioso/epon.go`: HiOSO / HISFOCUS / Joelink EPON driver (`.25355`).
- `internal/driver/cdata/`: C-Data EPON (`epon.go`) and C-Data GPON (`gpon.go`).
- `internal/usecase/driver_usecase.go`: Generic `OnuUseCaseInterface` adapter (Redis cache, `singleflight`, pagination, pre-warm, uplinks, cache invalidation).

## 3. Board, PON, and ONU Validation

In `snmp-olt-zte`, `board_id` is always 1-based (`1..30`):

- Chassis OLTs (ZTE C300/C320/C600/C620) map `board_id` to the physical slot (`"1:16,2:16"`, `"3:16,5:8"`).
- 1U pizza-box OLTs (HSGQ, HiOSO/HISFOCUS/Joelink, C-Data) always use `board/1` (matching `UplinkCard.Slot: 1`). Omitted board settings resolve to board 1 for these drivers, including after auto-detection. Other explicit slots prevent registration.
- Requests to `board/0`, an unconfigured slot, or a `pon_id` beyond the card's configured count return HTTP `400 Bad Request`.
- Per-OLT `onu_id` limits are enforced from `max_onu_per_pon`: `1..128` for GPON and HiOSO flat-LLID, `1..64` for EPON.

## 4. Shared JSON Contract

All endpoints return the same JSON envelope and field names as ZTE (`internal/model/` and `internal/handler/` are unchanged). List and detail responses use placeholders for missing values. The serial lookup endpoint keeps `serial_number: ""` with `serial_error: true` for failed reads.

| Endpoint | JSON Keys (`data`) | Notes |
|---|---|---|
| `GET .../board/{b}/pon/{p}/` | `board`, `pon`, `onu_id`, `name`, `onu_type`, `serial_number`, `rx_power`, `status` | Sorted by `onu_id` |
| `GET .../paginate/board/{b}/pon/{p}/?page=1&limit=10` | Same 8 keys + `meta` (`page`, `limit`, `page_count`, `total_rows`) | Cached per OLT in Redis |
| `GET .../board/{b}/pon/{p}/onu/{id}/` | 17 keys (`board`, `pon`, `onu_id`, `name`, `description`, `onu_type`, `serial_number`, `rx_power`, `tx_power`, `status`, `ip_address`, `last_online`, `last_offline`, `uptime`, `last_down_time_duration`, `offline_reason`, `gpon_optical_distance`) | Unpopulated MIB fields use `"N/A"`, `"Unknown"`, `"0.0.0.0"`, or `"0 days 0 hours 0 minutes 0 seconds"` |
| `GET .../board/{b}/pon/{p}/onu_id/empty` | `board`, `pon`, `onu_id` | Range `1..max_onu_per_pon` |
| `GET .../board/{b}/pon/{p}/onu_id_sn` | `board`, `pon`, `onu_id`, `serial_number` | MAC `AA:BB:CC:DD:EE:FF` (EPON) or GPON SN |
| `GET .../uplinks` | `cards` (`ent_index`, `slot`, `type`, `role`), `ports` (`name`, `shelf`, `slot`, `port`, `kind`, `admin_status`, `oper_status`, `speed_mbps`) | Falls back to `sysDescr.0` when `ENTITY-MIB` is absent |
| `POST .../board/{b}/pon/{p}/onu_id/update` | String confirmation | Refreshes empty ONU ID cache |
| `DELETE .../board/{b}/pon/{p}/onu/{id}/cache/clear` | `message`, `board_id`, `pon_id`, `onu_id` | Clears Redis + driver PON cache |
| `DELETE .../board/{b}/pon/{p}/cache/clear` | `message`, `board_id`, `pon_id` | Clears Redis + driver PON cache |
| `POST /api/v1/test` | `ok`, `sysUpTime`, `sysObjectID`, `sysDescr`, `detected_vendor`, `vendor_supported` | Reachability + live vendor detection |

**Offline optical power:** When an ONU is offline or reports a sentinel value (`65535`, `-1`, `0`, `-4000`, `"na"`), `rx_power` and `tx_power` return `"N/A"`. `internal/trap/power_monitor.go` parses numeric `rx_power` with `strconv.ParseFloat`, so returning `"N/A"` matches ZTE and prevents false `HighRxPower` / `LowRxPower` alerts.

### 4.1 Field Availability & `"N/A"` Reference

List and detail responses use `"N/A"` for offline optical readings, unavailable metrics and partial SNMP reads.

| Vendor (`vendor`) | Online: Fields That May Be `"N/A"` | Offline: Fields That May Be `"N/A"` | Reason |
|---|---|---|---|
| **ZTE C300/C320 GPON** (`zte`) | None (0 `"N/A"`) | `rx_power`, `tx_power` | Laser off when offline |
| **ZTE C600/C620 Titan** (`zte_c600`) | `tx_power`, `last_online`, `last_offline`, `uptime`, `last_down_time_duration` | Same + `rx_power` (sentinel `65535`) | Not exposed in `.3902.1082.500` SNMP |
| **ZTE C300/C320 EPON** (`zte_epon`) | `rx_power`, `tx_power`, `last_online`, `last_offline`, `uptime`, `last_down_time_duration` | Same | Not exposed in `.3902.1015.1010` SNMP |
| **HSGQ EPON** (`hsgq_epon`, with HTTP) | None (17/17 live fields, 0 `"N/A"`) | `rx_power`, `tx_power` (and timestamps only if never registered/dropped) | Laser off when offline |
| **HSGQ EPON** (`hsgq_epon`, SNMP only) | `last_online`, `last_offline`, `uptime`, `last_down_time_duration` | Same + `rx_power`, `tx_power` | Timestamps absent from `.50224.3.3` SNMP; enable `http_url` for all 17 fields |
| **HSGQ GPON** (`hsgq_gpon`, with HTTP) | None (17/17 live fields, 0 `"N/A"`) | `rx_power`, `tx_power` | Laser off when offline |
| **HSGQ GPON** (`hsgq_gpon`, SNMP only) | `last_offline`, `last_down_time_duration` (`last_online` & `uptime` real from `.20`/`.23`) | Same + `rx_power`, `tx_power` | `last_offline` only in HTTP `/ontinfo_table` |
| **HiOSO / HISFOCUS / Joelink** (`hioso`) | `last_online`, `last_offline`, `uptime`, `last_down_time_duration` (and `rx_power`/`tx_power` if ONU reports `"na"`) | `rx_power`, `tx_power`, `last_online`, `last_offline`, `last_down_time_duration` (`uptime` is `"0 days..."`) | Confirmed absent across all 42 `.25355` SNMP columns and GoAhead-Webs UI |
| **C-Data EPON** (`cdata_epon`) | `last_online`, `last_offline`, `last_down_time_duration` (`uptime` real from `.1.1.18`) | Same + `rx_power`, `tx_power` | Not exposed in `NSCRTV-EPON-ONU-MIB` |
| **C-Data GPON** (`cdata_gpon`) | None (17/17 live fields, 0 `"N/A"`) | `rx_power`, `tx_power` (sentinel `-4000`/`-1`/`0`), `last_offline` only if never dropped | Laser off / `-40.00 dBm` floor sentinel when offline |

## 5. Multi-Vendor `OLTS` Configuration Example

Leave `walk: false` (default) for fast SNMP `GetBulk` (`~1-3s` per PON). Only set `walk: true` on lossy links that drop fragmented UDP packets.

```json
[
  {
    "id": "zte-c320",
    "vendor": "zte",
    "host": "192.0.2.10",
    "port": 161,
    "community": "monitoring_ro",
    "boards": "1:16,2:16"
  },
  {
    "id": "zte-c600",
    "vendor": "zte_c600",
    "host": "192.0.2.11",
    "port": 161,
    "community": "monitoring_ro",
    "boards": "3:16,4:16"
  },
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
    "id": "hsgq-epon-4p",
    "vendor": "hsgq_epon",
    "mib_profile": "auto",
    "host": "192.0.2.21",
    "port": 16102,
    "community": "monitoring_ro",
    "boards": "1:4",
    "max_onu_per_pon": 64,
    "rx_scale": 100,
    "http_url": "http://192.0.2.21:8080",
    "http_user": "admin",
    "http_pass": "change-me",
    "http_timeout_seconds": 15
  },
  {
    "id": "hioso-ha7304",
    "vendor": "hioso",
    "host": "192.0.2.30",
    "port": 161,
    "community": "monitoring_ro",
    "boards": "1:4",
    "max_onu_per_pon": 64
  },
  {
    "id": "cdata-fd1602s",
    "vendor": "auto",
    "host": "192.0.2.40",
    "port": 16101,
    "community": "monitoring_ro",
    "boards": "1:2"
  }
]
```

## 6. Adding Future OLT Vendors (Huawei, VSOL)

1. Add the vendor constant and defaults in `config/olts.go` (`NormalizeVendor`, `applyVendorDefaults`).
2. Update `DetectVendorFromSysObjectID` in `internal/driver/detect.go` (`supported = true`).
3. Implement `driver.OLTDriver` in `internal/driver/<vendor>/` and register it in `init()`.
4. Blank-import the package in `app/registry.go`.
5. Add unit and E2E tests covering all 17 detail keys and non-empty fallback behavior.
