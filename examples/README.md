# Deployment Examples

Example deployment configurations for the `snmp-olt-zte` multi-vendor OLT monitoring service (ZTE, HSGQ, HiOSO/HISFOCUS/Joelink, and C-Data; see [`docs/MULTI_VENDOR_OLT.md`](../docs/MULTI_VENDOR_OLT.md)).

## Options

| Method | Best For | Directory |
|--------|----------|-----------|
| [Docker Compose](docker/) | Single server, quick setup | `examples/docker/` |
| [Helm Chart](helm/snmp-olt-zte/) | Kubernetes with package management | `examples/helm/` |
| [Kustomize](kustomize/) | Kubernetes with overlay-based config | `examples/kustomize/` |

## Quick Start

### Docker Compose
```bash
cd examples/docker
cp .env.example .env
# Edit .env: OLT IP, SNMP community, API_KEY and REDIS_PASSWORD are required
docker compose up -d
```

### Helm (from Repository)
```bash
helm repo add snmp-olt https://cepat-kilat-teknologi.github.io/snmp-olt-zte/
helm repo update
helm install olt-monitor snmp-olt/snmp-olt-zte \
  --set snmp.host=192.168.1.1 \
  --set snmp.community=your-community \
  --set auth.apiKey=your-api-key
```

### Helm (from Source)
```bash
helm install olt-monitor examples/helm/snmp-olt-zte \
  --set snmp.host=192.168.1.1 \
  --set snmp.community=your-community \
  --set auth.apiKey=your-api-key
```

### Kustomize
```bash
# Edit base config
vi examples/kustomize/base/configmap.yaml
vi examples/kustomize/base/secret.yaml

# Deploy production
kubectl apply -k examples/kustomize/overlays/production/

# Deploy development
kubectl apply -k examples/kustomize/overlays/development/
```

## Multi-OLT & per-tenant access

The examples below show the single-OLT setup (`snmp.host` / `SNMP_HOST`). To run
many OLTs from one instance and scope each to a tenant, use the `OLTS` /
`OLTS_FILE` registry (each OLT carries a `user_id`) plus `API_USERS`, see the
root `README.md` and `examples/helm/snmp-olt-zte/README.md`.

## Image

Examples pin the image to the current release (`3.5.0`). Tags published for
`cepatkilatteknologi/snmp-olt-zte` and `ghcr.io/cepat-kilat-teknologi/snmp-olt-zte`:
`latest` (main), `X.Y.Z`, `X.Y` and `sha-<short>`. Pin a version tag for
reproducible deploys.

## Authentication

`APP_ENV` defaults to `production`, and in production the service refuses to
start without `API_KEY` or `API_USERS`. Every example sets one. Redis is
required in every deployment.
