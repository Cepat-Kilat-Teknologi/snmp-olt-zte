# ZTE OLT Guide (`zte`, `zte_c600`, `zte_epon`)

`snmp-olt-zte` supports three ZTE OLT families behind the `/api/v1/...` JSON contract:

| Family | `vendor` Value (Aliases) | Enterprise / Subtree | Default `max_onu_per_pon` | Implementation |
|---|---|---|---|---|
| **ZTE C300 / C320 GPON** | `zte` *(default)* | `.1.3.6.1.4.1.3902.1012` + `.1082` | `128` | Native `internal/usecase/onu.go` |
| **ZTE C600 / C620 / C650 / C680 Titan GPON** | `zte_c600` (`c600`, `c620`, `zte-c600`, `zte_c620`, `zte-c620`, `zte_titan`) | `.1.3.6.1.4.1.3902.1082.500.*` | `128` | `internal/driver/zte/c600.go` |
| **ZTE C300 / C320 EPON (ETGO)** | `zte_epon` (`zte-epon`) | `.1.3.6.1.4.1.3902.1015.1010.*` | `64` | `internal/driver/zte/epon.go` |

## 1. Board & PON Topology (`boards`)

- **`board_id` is the physical slot** (`1..30`, never `0`).
- Mixed line cards are supported per slot using `"slot:pons"`:
  - **ZTE C320 GPON** (2 slots × 16 PON GTGH): `"boards": "1:16,2:16"`
  - **ZTE C300 GPON** (slot 3 GTGH 16-PON + slot 5 GTGO 8-PON): `"boards": "3:16,5:8"`
  - **ZTE C600 / C620 Titan GPON**: `"boards": "3:16,4:16"`
  - **ZTE C300 / C320 EPON** (ETGO 8-port cards in slots 8 & 17): `"boards": "8:8,17:8"`

## 2. ZTE C600 / C620 Titan GPON (`zte_c600`)

### 2.1 ifIndex Encoding (4-Component Titan)
```text
ifIndex = (1 << 28) | (1 << 24) | (1 << 16) | (slot << 8) | port
```
Example: `gpon_olt-1/3/1` → `0x11010301` = `285278977`.
All ONU walks are scoped per PON (`{oid}.{ifIndex}`) to avoid slow full-chassis walks.

### 2.2 SNMP OID Table (`.1.3.6.1.4.1.3902.1082.500.*`)

| JSON Field | OID | Notes |
|---|---|---|
| `onu_type` | `.20.2.1.2.1.8.{ifIndex}.{onuId}` | e.g. `"F620IBV9.3.11"` |
| `serial_number` | `.20.2.1.2.1.3.{ifIndex}.{onuId}` | 8-byte GPON SN → e.g. `"ZTEG00000001"` |
| `name` | `.10.2.3.3.1.2.{ifIndex}.{onuId}` | Customer name (fallback `"Unknown"`) |
| `description` | `.10.2.3.3.1.3.{ifIndex}.{onuId}` | Raw description (fallback to `name`) |
| `status` & `offline_reason` | `.10.2.3.8.1.4.{ifIndex}.{onuId}` | `4` = `"Online"`, `2` = `"LOS"`, `5` = `"Dying Gasp"` (`"DyingGasp"`), `7` = `"Offline"` (`"OffLine"`) |
| `rx_power` | `.20.2.2.2.1.10.{ifIndex}.{onuId}.{onuPort}` | `raw * 0.002 - 30.0` dBm; sentinel `65535` → `"N/A"` |
| `gpon_optical_distance` | `.10.2.3.10.1.2.{ifIndex}.{onuId}` | Distance in meters (best-effort) |

### 2.3 Uplink Ports
C600 uses hyphenated 3-tier interface names (`xgei-1/10/1` = `10G`, `gei-1/10/2` = `1G`). PON and virtual ports (`gpon_olt-*`, `gpon_onu-*`, `vport-*`) are excluded from `GET /uplinks`.

## 3. ZTE C300 / C320 EPON (`zte_epon`)

### 3.1 Index Encoding (ETGO 8-Port)
```text
index = (3 << 28) | (slot << 19) | ((port - 1) << 16) | (onuID << 8)
```
The 3-bit port field supports ports `1..8` per ETGO card. Set the port count explicitly, for example `"boards": "8:8,17:8"`. Registration rejects slots with more than eight ports, including after auto-detection. Columns are walked individually (never walk the entire `.1015.1010` subtree, which returns `genError` after `.1.1.1.18`).

### 3.2 SNMP OID Table (`.1.3.6.1.4.1.3902.1015.1010.*`)

| JSON Field | OID | Notes |
|---|---|---|
| `onu_type` | `.1.1.1.1.1.3.{idx}` | Model string e.g. `"F663"` |
| `serial_number` | `.1.1.1.1.1.4.{idx}` | 6-byte MAC → `AA:BB:CC:DD:EE:FF` |
| `status` | `.1.2.1.1.1.{idx}` | `1 = Online`, `2 = Offline` |

**Note:** ZTE `.1015.1010` SNMP does not expose ONU customer names or ONU-side RX power; those fields fall back to `"Unknown"` / `"N/A"`.

## 4. Auto-Detection (`vendor: "auto"` & `POST /api/v1/test`)

- `sysObjectID` matching `.1.3.6.1.4.1.3902.1082.1001.{600,620,650,680}` or `.3902` with `sysDescr` matching `C600|C620|C650|C680` maps to `zte_c600`.
- `.3902` with `sysDescr` matching `ETGO|ETGH|\bEPON\b` maps to `zte_epon`.
- All other `.3902` devices map to `zte` (C300/C320 GPON).

## 5. Configuration Example (`OLTS`)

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
    "id": "zte-c300-epon",
    "vendor": "zte_epon",
    "host": "192.0.2.12",
    "port": 161,
    "community": "monitoring_ro",
    "boards": "8:8,17:8"
  }
]
```
