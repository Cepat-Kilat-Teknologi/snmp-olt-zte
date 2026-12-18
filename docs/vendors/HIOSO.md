# HiOSO / HISFOCUS / Joelink OLT Guide (`hioso`)

`snmp-olt-zte` supports **HiOSO EPON** and its compatible OEM rebrands **HISFOCUS** and **Joelink** (enterprise `.1.3.6.1.4.1.25355`, `internal/driver/hioso/epon.go`, vendor aliases: `hioso`, `hioso_epon`, `hioso-epon`, `hisfocus`, `hisfocus_epon`, `hisfocus-epon`, `joelink`, `joelink_epon`, `joelink-epon`), verified live on **HA7302CST (`v7.83/HA7302C`)** and **HISFOCUS (`v7.80/2P1G_Turbo_Cooler_Full_DC`)** across 2 / 4 / 8 / 16 PON models.

## 1. Supported Models & `"boards"` Scaling

All HiOSO 1U pizza-box OLTs use **`board/1`** (`board/0` returns HTTP `400`).

| Model | `"boards"` | Valid PON Range | `max_onu_per_pon` |
|---|---|---|---|
| **HA7302 / HA7302CST** (2 PON) | `"1:2"` | `pon/1..2` (`pon/3` → `400`) | `64` *(or `128` for flat-LLID builds)* |
| **HA7304** (4 PON) | `"1:4"` | `pon/1..4` (`pon/5` → `400`) | `64` (default) |
| **HA7308** (8 PON) | `"1:8"` | `pon/1..8` (`pon/9` → `400`) | `64` (default) |
| **16-PON EPON** | `"1:16"` | `pon/1..16` (`pon/17` → `400`) | `64` (default) |

**HiOSO GPON (`HA7304G` / `HA7308G` / `HA7316G`):** Hardware exists under `.1.3.6.1.4.1.25355`, but no public GPON ONT MIB/OID table is published yet. Once a verified `snmpwalk .1.3.6.1.4.1.25355` from a live HiOSO GPON unit is available, add `internal/driver/hioso/gpon.go`.

## 2. SNMP OID Table (`.1.3.6.1.4.1.25355.*`)

Index layout: `{baseOID}.{PON}.{ONU}` (two trailing dotted segments; walks are scoped per PON `{baseOID}.{PON}`).

| JSON Field | HiOSO OID | Notes |
|---|---|---|
| `name` | `.25355.3.2.6.3.2.1.37.1.{PON}.{ONU}` | Customer label (fallback `"Unknown"`) |
| `description` | Fallback to `name` | `.36.1` / `.38.1` are empty on HA7302C |
| `onu_type` | `.25355.3.2.6.3.2.1.14.1` + `.15.1` | Chipset vendor/model e.g. `"524c"`/`"9602"` → `"RL/9602"` |
| `serial_number` | `.25355.3.2.6.3.2.1.11.1.{PON}.{ONU}` | 12-char hex / 6-byte MAC → `AA:BB:CC:DD:EE:FF` |
| `status` | `.25355.3.2.6.3.2.1.39.1.{PON}.{ONU}` | **`1 = Online`, `2 = Offline`** (sole source of truth) |
| `rx_power` | `.25355.3.2.6.14.2.1.8.1.{PON}.{ONU}` | ASCII dBm e.g. `"-15.04"`, `"na"` → `"N/A"` |
| `tx_power` | `.25355.3.2.6.14.2.1.4.1.{PON}.{ONU}` | ASCII dBm e.g. `"2.04"`, `"na"` → `"N/A"` |
| `gpon_optical_distance` | `.25355.3.2.6.3.2.1.25.1.{PON}.{ONU}` | Distance value (fallback `"Unknown"`) |
| Firmware Signature | `.25355.3.1.8.1.1.2.1` | Used for Net-SNMP `.8072` auto-detection |

## 3. Hardware Quirks & Live Audit Findings

- **Rx `"na"` ≠ Offline**: Online ONUs without CTC DDM report `"na"` for Rx/Tx while `.39.1 == 1` (`Online`). Status always follows `.39.1`.
- **Ghost zero-MAC slots ignored**: Entries with a missing, invalid or zero MAC (`00:00:00:00:00:00`) are skipped in list, detail (`404`), occupied IDs, and serials.
- **Uplink port filtering**: `G1..G4` (`1G`), `XG1..XG4` (`10G`), `GE*`/`XGE*`, and `eth0` are accepted; HA7304 internal `Pon-Nni*` and Linux VLAN sub-interfaces `eth0.1..eth0.9` are excluded.
- **Net-SNMP `.8072` auto-detection**: HA7302CST runs Linux 2.6.32 + Net-SNMP and reports `sysObjectID.0 = .1.3.6.1.4.1.8072.3.2.10`. `vendor: "auto"` and `POST /api/v1/test` detect HiOSO automatically via `sysDescr.0` (`HIOSO`/`HA730`) and a live fallback probe to `.25355.3.1.8.1.1.2.1`.
- **Never walk `.25355.3.2.6.2.1.*`**: Massive MAC table, very slow.
- **SNMP + Web UI (`GoAhead-Webs`) Audit**: Exhaustive dump of all 42 SNMP ONU columns (`.3.2.1.1..42`), all 8 DDM columns (`.14.2.1.1..8`), and the embedded Web UI (`onuConfigOnuList.asp` & `onuConfig.asp`) confirmed that HiOSO firmware does **not** store `last_online`, `last_offline`, per-ONU `uptime`, `last_down_time_duration`, `offline_reason`, or customer `ip_address`. Those fields safely return ZTE-compatible non-empty defaults (`"N/A"`, `"Unknown"`, `"0 days 0 hours 0 minutes 0 seconds"` when offline, `"0.0.0.0"`).

## 4. HiOSO CLI SNMP Setup (HA7302CST / HA7304)

- SNMP agent (`snmpd`, UDP 161) is **always enabled by default** (no `enable snmp` toggle exists in Web UI or CLI).
- Linux 2.6.32 HA7302CST builds do not include an SSH daemon (Telnet/Console only; CLI password is separate from Web password, factory default `admin`).
- To configure the read-only community (max 15 characters):
  ```text
  EPON> enable
  EPON# configure terminal
  EPON(config)# system community ro <community>
  EPON(config)# exit
  EPON# write
  EPON# reboot
  ```
  *(On HA7302CST, `snmpd` reloads the new community after `reboot`.)*

## 5. Configuration Example (`OLTS`)

```json
[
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
    "id": "hioso-ha7302",
    "vendor": "auto",
    "host": "192.0.2.31",
    "port": 161,
    "community": "monitoring_ro",
    "boards": "1:2"
  }
]
```
