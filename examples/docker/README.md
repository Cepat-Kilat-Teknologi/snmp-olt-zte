# Docker Deployment Examples

Docker deployment patterns for `cepatkilatteknologi/snmp-olt-zte:3.6.2`.

The application listens on **TCP 8081** (HTTP API) and **UDP 1620** (SNMP Trap).

## Quick Start

```bash
cp .env.example .env
# Edit .env with your SNMP host, community, and credentials
docker compose up -d
```

---

## 1. Standalone container

Run the app container by itself. Redis is required, so point `REDIS_HOST` at an
existing instance. `API_KEY` is required because `APP_ENV` defaults to
`production`.

```bash
docker run -d \
  --name snmp-olt \
  -p 8081:8081 \
  -p 1620:1620/udp \
  -e SNMP_HOST=192.0.2.1 \
  -e SNMP_COMMUNITY=your-snmp-community \
  -e API_KEY=your-api-key \
  -e REDIS_HOST=your-redis-host \
  -e REDIS_PASSWORD=your-redis-password \
  -e TRAP_ENABLED=true \
  -e TZ=Asia/Jakarta \
  cepatkilatteknologi/snmp-olt-zte:3.6.2
```

## 2. With Redis (recommended)

Use the provided `docker-compose.yaml` for a setup with Redis caching, health checks, and restart policies. `SNMP_HOST`, `SNMP_COMMUNITY`, `API_KEY` and `REDIS_PASSWORD` must be set in `.env`; compose stops with an error when one is missing.

```bash
cp .env.example .env
# Edit .env
docker compose up -d
```

This starts:
- **app** -- the SNMP OLT service, connected to Redis
- **redis** -- Redis 7.2 with password authentication and persistent storage

## 3. With TLS

Enable HTTPS by setting TLS environment variables and mounting your certificate files.

```bash
# In .env
USE_TLS=true
TLS_CERT_FILE=/certs/cert.pem
TLS_KEY_FILE=/certs/key.pem
```

Uncomment the TLS volumes section in `docker-compose.yaml`, then place your `cert.pem` and `key.pem` in a local `./certs/` directory:

```bash
mkdir -p certs
cp /path/to/cert.pem certs/
cp /path/to/key.pem certs/
docker compose up -d
```

The app will serve HTTPS on port 8081. The updated healthcheck uses HTTPS when `USE_TLS=true` and trusts the leaf certificate in `TLS_CERT_FILE`. Supply a PEM file with the server certificate first and a DNS or IP subject alternative name. Restart after replacing certificates. Rebuild the image to include this change before enabling TLS.

---

## Health Check

The compose file runs the `/healthcheck` binary shipped in the image every 30 seconds; it queries the local `/healthz` endpoint. `/readyz` also reports Redis and SNMP reachability.

## Stopping

```bash
docker compose down
# To also remove volumes:
docker compose down -v
```
