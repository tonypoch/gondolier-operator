<img src="./docs/assets/gondolier-icon.jpg" width="96" align="right" alt="Gondolier logo" />

# Gondolier Kubernetes Operator

[![CI](https://github.com/tonypoch/gondolier-operator/actions/workflows/ci.yml/badge.svg)](https://github.com/tonypoch/gondolier-operator/actions/workflows/ci.yml)
[![Security](https://github.com/tonypoch/gondolier-operator/actions/workflows/security.yml/badge.svg)](https://github.com/tonypoch/gondolier-operator/actions/workflows/security.yml)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/tonypoch/gondolier-operator/badge)](https://scorecard.dev/viewer/?uri=github.com/tonypoch/gondolier-operator)
[![Release](https://img.shields.io/github/v/release/tonypoch/gondolier-operator)](https://github.com/tonypoch/gondolier-operator/releases/latest)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](./LICENSE)

## 1. Description
`gondolier-operator` manages the Day-2 lifecycle of the [Gondolier Continuous Delivery Platform](https://github.com/tonypoch/gondolier) on Kubernetes through the `GondolierPlatform` (`gondolier.io/v1alpha1`) Custom Resource. It uses only the Go standard library (zero external dependencies).

### Key Capabilities
- **Single-CR Lifecycle:** Reconciles all 11 microservices (`distributed` mode) or a single `monolith` Deployment, plus ConfigMaps, Services, and hardened Pod `securityContext` (`runAsNonRoot`, `readOnlyRootFilesystem`, `RuntimeDefault`, `capabilities.drop: ALL`).
- **Full Platform Addons:** Declaratively manages optional `Ingress` (UI + API + TLS), in-cluster `PostgreSQL` (PVC + auto-generated password + `GONDOLIER_POSTGRES_URL`), `Prometheus` (`prometheus.yml` + `GONDOLIER_PROMETHEUS_URL` for Vedetta canary analysis), and scheduled `Backup CronJob` (`gdl backup export` with retention pruning).
- **Managed Secrets & Key Rotation:** Automatically generates persistent random `GONDOLIER_SESSION_SECRET`, `GONDOLIER_AUTH_TOKEN`, `GONDOLIER_INTERNAL_AUTH_SECRET`, and `GONDOLIER_ENCRYPTION_KEY` once without overwriting them on upgrades. Annotate the CR with `gondolier.io/rotate-encryption-key: "<token>"` to rotate the AES-256-GCM key while preserving previous keys in `GONDOLIER_ENCRYPTION_OLD_KEYS` and rolling pods automatically via hash annotations.
- **Health-Gated Status:** Continuously tracks pod readiness across all services and reports `status.phase` (`Ready`, `Progressing`, `Degraded`), `readyServices/totalServices`, and `conditions` on `kubectl get gp`.
- **OwnerReferences GC:** Deleting a `GondolierPlatform` CR cleanly garbage-collects all owned Deployments, Services, ConfigMaps, Secrets, PVCs, Ingresses, and CronJobs.

## 2. Procedures

### 2.1 Install with Helm (Recommended)
```bash
helm upgrade --install gondolier-operator oci://ghcr.io/tonypoch/charts/gondolier-operator \
  --version 0.3.0 -n gondolier-system --create-namespace
```
Or from a local checkout:
```bash
helm upgrade --install gondolier-operator ./charts/gondolier-operator \
  -n gondolier-system --create-namespace
```

### 2.2 Install with Raw Manifests
```bash
kubectl apply -f config/crd/gondolier.io_gondolierplatforms.yaml
kubectl apply -f config/manager/deployment.yaml
kubectl apply -f config/rbac/rbac.yaml
```

### 2.3 Deploy a Full-Featured `GondolierPlatform` CR
```yaml
apiVersion: gondolier.io/v1alpha1
kind: GondolierPlatform
metadata:
  name: prod-cd
  namespace: gondolier
spec:
  mode: distributed
  image: ghcr.io/tonypoch/gondolier:1.0.0
  security:
    consiglioEnabled: true
    authEnabled: true
    internalHmacAuth: true
    encryptionAtRest: true
  ingress:
    enabled: true
    className: traefik
    uiHost: gondolier.example.com
    apiHost: api.gondolier.example.com
  postgresql:
    enabled: true
    storageSize: 5Gi
  prometheus:
    enabled: true
    scrapeInterval: 10s
  backup:
    enabled: true
    schedule: "0 2 * * *"
    retentionDays: 30
    storageSize: 5Gi
```
```bash
kubectl create namespace gondolier
kubectl apply -f config/samples/gondolier_v1alpha1_platform.yaml
kubectl get gp -n gondolier
```

### 2.4 Rotate Encryption Key (Zero-Downtime)
```bash
kubectl annotate gp prod-cd -n gondolier \
  gondolier.io/rotate-encryption-key="$(date +%Y%m%d%H%M%S)" --overwrite
```

### 2.5 Build, Unit Test & Live k3d E2E
```bash
make vet
make test
make build
./scripts/e2e-k3d.sh
```

## 3. License
MIT — see [LICENSE](./LICENSE).
