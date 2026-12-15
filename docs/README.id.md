<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/logo-dark.svg">
  <img src="assets/logo.svg" alt="snmp-olt-zte" width="360">
</picture>

# snmp-olt-zte (Bahasa Indonesia)

REST API untuk memantau OLT ZTE C320 dan C300 lewat SNMP.

Dokumentasi lengkap ada di [README bahasa Inggris](../README.md). Halaman ini merangkum yang paling sering dibutuhkan.

## Fungsinya

snmp-olt-zte membaca data OLT ZTE lewat SNMP dan mengembalikannya dalam bentuk JSON: status ONU, daya optik (RX power), uptime, dan nomor seri untuk setiap board dan PON. Cache Redis dan pool koneksi SNMP menjaga supaya OLT tidak dibanjiri permintaan, dan trap listener mengirim notifikasi ke chat saat ada ONU yang mati.

| Kebutuhan | Caranya |
|-----------|---------|
| Status ONU dan RX power | `GET /api/v1/board/{b}/pon/{p}` |
| Detail satu ONU | `GET /api/v1/board/{b}/pon/{p}/onu/{id}` |
| ONU ID kosong untuk provisioning | `GET /api/v1/board/{b}/pon/{p}/onu_id/empty` |
| Notifikasi offline ke Discord, Slack, Telegram | SNMP trap listener dan webhook |
| Banyak OLT, banyak tenant | `OLTS`, `REGISTRY_URL`, `API_USERS` |

## Menjalankan dengan Docker

```shell
cd examples/docker
cp .env.example .env
# Isi .env: IP OLT (SNMP_HOST), SNMP community, dan API_KEY
docker compose up -d
```

Lalu coba (isi `API_KEY` dengan nilai yang sama seperti di `.env`):

```shell
curl http://localhost:8081/health
curl -sS -H "X-API-Key: $API_KEY" localhost:8081/api/v1/board/1/pon/1 | jq
```

Semua endpoint `/api/v1` wajib memakai header `X-API-Key`. Di mode production (default), aplikasi tidak mau jalan kalau `API_KEY` atau `API_USERS` belum diisi.

Untuk Kubernetes, tersedia [Helm chart](../README.md#helm-repository) dan contoh [Kustomize](../examples/kustomize/).

## C320 atau C300

Encoding OID untuk C320 dan C300 sama. Yang berbeda hanya slot fisik tempat kartu GPON, dan itu diatur lewat `OLT_BOARDS`:

| Perangkat | `OLT_BOARDS` | Keterangan |
|-----------|--------------|------------|
| ZTE C320 | `1,2` (default) | Kartu di slot 1-2 (16 PON per kartu) |
| ZTE C300 | `3:16,5:8` | Slot 3 GTGH (16 PON), slot 5 GTGO (8 PON) |

`board_id` di URL adalah nomor slot fisik. Jadi C300 dengan kartu di slot 3 dan 5 dipanggil lewat `/api/v1/board/3/pon/1` dan `/api/v1/board/5/pon/1`.

Untuk mencari slot GPON di C300, lakukan SNMP walk pada `ifName` dan cari entri `gpon_<shelf>/<slot>/<port>`. Nilai `<slot>` itulah yang diisi ke `OLT_BOARDS`.

## Bantuan

- Pertanyaan dan diskusi: [GitHub Discussions](https://github.com/orgs/Cepat-Kilat-Teknologi/discussions)
- Laporan bug: [Issues](https://github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/issues)
- Kalau proyek ini membantu, beri star di GitHub supaya lebih banyak operator ISP yang menemukannya.
