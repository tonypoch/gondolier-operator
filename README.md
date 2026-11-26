# Gondolier Kubernetes Operator

## 1. Description
`gondolier-operator` manages the Day-2 lifecycle of the Gondolier Continuous Delivery Platform on Kubernetes through the `GondolierPlatform` (`gondolier.io/v1alpha1`) Custom Resource. It uses only the Go standard library (zero external dependencies).

### Key Capabilities
- **Single-CR Lifecycle:** Reconciles all 11 microservices (`distributed` mode) or a single `monolith` Deployment, plus ConfigMaps, Services, and hardened Pod `securityContext` (`runAsNonRoot`, `readOnlyRootFilesystem`, `RuntimeDefault`, `capabilities.drop: ALL`).
- **Managed Secrets & Key Rotation:** Automatically generates persistent random `GONDOLIER_SESSION_SECRET`, `GONDOLIER_INTERNAL_AUTH_SECRET`, and `GONDOLIER_ENCRYPTION_KEY` once without overwriting them on upgrades. Annotate the CR with `gondolier.io/rotate-encryption-key: "<token>"` to rotate the AES-256-GCM key while preserving previous keys in `GONDOLIER_ENCRYPTION_OLD_KEYS` and rolling pods automatically via hash annotations.
- **Health-Gated Status:** Continuously tracks pod readiness across all services and reports `status.phase` (`Ready`, `Progressing`, `Degraded`), `readyServices/totalServices`, and `conditions` on `kubectl get gp`.
- **OwnerReferences GC:** Deleting a `GondolierPlatform` CR cleanly garbage-collects all owned Deployments, Services, ConfigMaps, and Secrets.

## 2. Procedures

### 2.1 Build and Test
```bash
make vet
make test
make build
./bin/gondolier-operator --version
```

### 2.2 Install into Kubernetes
```bash
kubectl apply -f config/crd/gondolier.io_gondolierplatforms.yaml
kubectl apply -f config/manager/deployment.yaml
kubectl apply -f config/rbac/rbac.yaml
```

### 2.3 Deploy a GondolierPlatform CR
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
