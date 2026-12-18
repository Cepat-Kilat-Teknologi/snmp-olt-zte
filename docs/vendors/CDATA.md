# C-Data OLT Guide (`cdata_epon`, `cdata_gpon`)

`snmp-olt-zte` supports both **C-Data EPON** and **C-Data GPON** (FlashV2.x & FlashV3.x, verified live on **FD1602S-B1**) across all PON counts (1 / 2 / 4 / 8 / 16 PON via `"boards": "1:<N>"`).

| Family | `vendor` Value (Aliases) | Supported Models | Primary MIB | Default `max_onu_per_pon` |
|---|---|---|---|---|
| **C-Data EPON** | `cdata_epon` (`cdata`, `cdata-epon`) | `FD1104S`, `FD1108S`, `FD1204S`, `FD1208S`, `FD1304E`, `FD1504` | `NSCRTV-EPON-ONU-MIB` (`.17409.2.3.4.*`) | `64` |
| **C-Data GPON** | `cdata_gpon` (`cdata-gpon`) | `FD1601S`, `FD1602S`, `FD1604S`, `FD1608S`, `FD1616GS`, `FD1216S` | `NSCRTV-FTTX-GPON-MIB` (`.17409.2.8.4.*`) | `128` |

## 1. C-Data EPON (`cdata_epon`): `.1.3.6.1.4.1.17409.2.3.4.*`

- Index: 32-bit `deviceIndex` (`0x01000000 | PON<<8 | ONU`); `(pon, onuID, label)` is parsed from `onuName` (`"epon 0/S/P onu N <label>"`) with bitwise fallback.
- **OIDs**:
  - `.1.1.2` (`onuName` → `name`/`description`), `.1.1.3`/`.25`/`.26` (`onu_type`), `.1.1.4` (`ip_address`), `.1.1.7` (`MAC` → `serial_number`), `.1.1.8` (`status`: `1=Online`, `2=Offline`), `.1.1.15` (`distance`), `.1.1.18` (`onuTimeSinceLastRegister` → `uptime`).
  - `.2.1.4` (`rx_power` ÷ 100), `.2.1.5` (`tx_power` ÷ 100); `0` → `"N/A"`.
- **Security**: Never reads `.22`, `.23`, `.24` (trap host / SNMP read & write communities).

## 2. C-Data GPON (`cdata_gpon`): `.1.3.6.1.4.1.17409.2.8.4.*`

Uses `NSCRTV-FTTX-GPON-MIB` as the primary path (works across FD1608S-B1, FD1602S-B1, and FD1601S-B1 without Telnet, avoiding the unreliable `.34592.1.5.1.1.2.21` table).

### 2.1 Live-Verified OID Table (FD1602S-B1)

| JSON Field | OID (`.17409.2.8.4.*`) | Notes |
|---|---|---|
| `name` & `description` | `.1.1.2.<onuIndex>` | `"gpon F/S/P onu N <label>"` (decodes NUL-padded Hex-STRING) |
| `serial_number` | `.1.1.3.<onuIndex>` | 8-byte GPON SN → e.g. `"CDTC01020304"` |
| `onu_type` | `.1.1.5` + `.1.1.6` | Vendor + Model e.g. `"CDTC/FD512XW-R460"` |
| `status` | `.1.1.7.<onuIndex>` | `1 = Online`, `2 = Offline` |
| `gpon_optical_distance` | `.1.1.9.<onuIndex>` | Distance in meters |
| `uptime`, `last_online`, `last_down_time_duration` | `.1.1.12` (`regSec`) & `.1.1.13` (`onlineDurSec`) | See section 2.2 below |
| `last_offline` | `.1.1.102.<onuIndex>` | Timestamp string from OLT clock |
| `offline_reason` | `.1.1.103.<onuIndex>` | `"LOS"`, `"dying-gasp"` → `"DyingGasp"`, `"--"` → `"Unknown"` |
| `rx_power` | `.4.1.4.<onuIndex>.<card>.<port>` | Centi-dBm ÷ 100; `-1`, `0`, or `≤ -4000` (`-40.00 dBm` floor sentinel) → `"N/A"` |
| `tx_power` | `.4.1.5.<onuIndex>.<card>.<port>` | Centi-dBm ÷ 100; `-1`, `0`, or `≤ -4000` → `"N/A"` |

**Security:** Never reads `.1.3.6.1.4.1.17409.2.8.4.3.1.13` or `.14` (ONU WAN credentials).

### 2.2 Timestamp & Duration Derivation (`.12` / `.13` / `.102`)
- **Online ONU**:
  - `uptime` = `col 13` (fallback `col 12`) formatted as `"X days Y hours Z minutes S seconds"`.
  - `last_online` = `now - uptime`.
  - `last_down_time_duration` = `last_online - last_offline` when the OLT clock is NTP-synced (`0 < diff < 365 days`); otherwise `"0 days 0 hours 0 minutes 0 seconds"` (prevents bogus durations when an OLT clock is unsynced).
- **Offline ONU**:
  - `uptime` = `"0 days 0 hours 0 minutes 0 seconds"`.
  - `last_down_time_duration` = `col 12 - col 13` (exact downtime in seconds, independent of OLT NTP).
  - `last_online` = `last_offline - col 13` (fallback `now - col 12`).

**NTP note:** Enable NTP on the C-Data OLT so `last_offline` (`.102`) matches wall-clock time and online `last_down_time_duration` reports exact prior outage durations.

## 3. Auto-Detection & Uplinks

- **Shared `.17409` auto-detection**: C-Data V3 GPON OLTs (like `FD1602S-B1` and `FD1601S-B1`) report `sysObjectID.0 = .1.3.6.1.4.1.17409` and generic `sysDescr.0 = "olt"`. `vendor: "auto"` and `POST /api/v1/test` probe model OID `.1.3.6.1.4.1.17409.2.3.1.2.1.1.3.1` (`FD16*` → `cdata_gpon`, `FD11*`–`FD15*` → `cdata_epon`). Enterprise `.34592` maps directly to `cdata_gpon`.
- **Uplinks**: `ge 0/0/N` (`1G`) and `xge 0/0/N` (`10G`) are classified and parsed with exact `port: N`; `gpon 0/0/N` and `epon 0/0/N` are excluded.

### 3.1 Monitoring vs. Provisioning Inventory Validation

C-Data EPON and GPON drivers handle monitoring and provisioning endpoints differently:

- **Monitoring (`GET .../board/{b}/pon/{p}`, `GET .../onu/{id}`)**: skips unparseable rows so identified ONUs stay visible.
- **Provisioning (`GET .../onu_id/empty`, `GET .../onu_id_sn`)**: fails with an error if any index is missing between `onuName` and `MAC/Serial` or `status`, has an unparseable identity, or produces a duplicate `onu_id`. This avoids allocating an already-occupied ONU ID.

## 4. Configuration Example (`OLTS`)

```json
[
  {
    "id": "cdata-fd1602s",
    "vendor": "auto",
    "host": "192.0.2.40",
    "port": 16101,
    "community": "monitoring_ro",
    "boards": "1:2"
  },
  {
    "id": "cdata-fd1608s",
    "vendor": "cdata_gpon",
    "host": "192.0.2.41",
    "port": 161,
    "community": "monitoring_ro",
    "boards": "1:8",
    "max_onu_per_pon": 128
  },
  {
    "id": "cdata-fd1108s",
    "vendor": "cdata_epon",
    "host": "192.0.2.42",
    "port": 161,
    "community": "monitoring_ro",
    "boards": "1:8",
    "max_onu_per_pon": 64
  }
]
```
