#!/usr/bin/env bash
set -euo pipefail

E2E_NS="${E2E_NS:-gondolier-op-e2e}"
CR_NAME="${CR_NAME:-e2e-cd}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"

cleanup() {
  kubectl delete namespace "${E2E_NS}" --ignore-not-found --wait=false >/dev/null 2>&1 || true
}
trap cleanup EXIT

echo "[e2e] 1. Installing CRD, RBAC, and gondolier-operator..."
kubectl apply -f "${ROOT_DIR}/config/crd/gondolier.io_gondolierplatforms.yaml"
kubectl apply -f "${ROOT_DIR}/config/manager/deployment.yaml"
kubectl apply -f "${ROOT_DIR}/config/rbac/rbac.yaml"
kubectl rollout restart deployment/gondolier-operator -n gondolier-system >/dev/null 2>&1 || true
kubectl rollout status deployment/gondolier-operator -n gondolier-system --timeout=90s

echo "[e2e] 2. Creating isolated test namespace '${E2E_NS}' and applying GondolierPlatform '${CR_NAME}'..."
kubectl delete namespace "${E2E_NS}" --ignore-not-found --wait=true >/dev/null 2>&1 || true
kubectl create namespace "${E2E_NS}"

cat <<EOF | kubectl apply -f -
apiVersion: gondolier.io/v1alpha1
kind: GondolierPlatform
metadata:
  name: ${CR_NAME}
  namespace: ${E2E_NS}
spec:
  mode: distributed
  image: gondolier:1.0.0
  imagePullPolicy: IfNotPresent
  logFormat: json
  logLevel: info
  shutdownTimeoutSec: 10
  security:
    consiglioEnabled: true
    authEnabled: true
    internalHmacAuth: true
    encryptionAtRest: true
    auditRetentionDays: 7
  ingress:
    enabled: true
    className: traefik
    uiHost: e2e-ui.127.0.0.1.sslip.io
    apiHost: e2e-api.127.0.0.1.sslip.io
  postgresql:
    enabled: true
    database: gondolier
    username: gondolier
  prometheus:
    enabled: true
    port: 9090
    scrapeInterval: 5s
  backup:
    enabled: true
    schedule: "0 2 * * *"
    retentionDays: 7
EOF

echo "[e2e] 3. Waiting for GondolierPlatform '${CR_NAME}' to reach Phase=Ready (11/11 services)..."
DEADLINE=$((SECONDS + 180))
PHASE=""
READY="0"
TOTAL="0"
while (( SECONDS < DEADLINE )); do
  PHASE="$(kubectl get gp "${CR_NAME}" -n "${E2E_NS}" -o jsonpath='{.status.phase}' 2>/dev/null || true)"
  READY="$(kubectl get gp "${CR_NAME}" -n "${E2E_NS}" -o jsonpath='{.status.readyServices}' 2>/dev/null || echo 0)"
  TOTAL="$(kubectl get gp "${CR_NAME}" -n "${E2E_NS}" -o jsonpath='{.status.totalServices}' 2>/dev/null || echo 0)"
  if [[ "${PHASE}" == "Ready" && "${READY}" == "11" && "${TOTAL}" == "11" ]]; then
    break
  fi
  sleep 3
done
kubectl get gp "${CR_NAME}" -n "${E2E_NS}"
if [[ "${PHASE}" != "Ready" || "${READY}" != "11" ]]; then
  echo "[e2e] ERROR: GondolierPlatform did not become Ready (phase=${PHASE}, ready=${READY}/${TOTAL})"
  kubectl get pods -n "${E2E_NS}"
  kubectl logs -n gondolier-system deployment/gondolier-operator --tail=50 || true
  exit 1
fi

echo "[e2e] 4. Verifying auto-generated secrets and ownerReferences..."
ENC_KEY_1="$(kubectl get secret "${CR_NAME}-secrets" -n "${E2E_NS}" -o jsonpath='{.data.GONDOLIER_ENCRYPTION_KEY}' | base64 -d)"
HMAC_SEC="$(kubectl get secret "${CR_NAME}-secrets" -n "${E2E_NS}" -o jsonpath='{.data.GONDOLIER_INTERNAL_AUTH_SECRET}' | base64 -d)"
SESS_SEC="$(kubectl get secret "${CR_NAME}-secrets" -n "${E2E_NS}" -o jsonpath='{.data.GONDOLIER_SESSION_SECRET}' | base64 -d)"
[[ -n "${ENC_KEY_1}" && -n "${HMAC_SEC}" && -n "${SESS_SEC}" ]] || { echo "[e2e] ERROR: missing auto-generated secrets"; exit 1; }
OWNER_KIND="$(kubectl get deployment "${CR_NAME}-doge" -n "${E2E_NS}" -o jsonpath='{.metadata.ownerReferences[0].kind}')"
[[ "${OWNER_KIND}" == "GondolierPlatform" ]] || { echo "[e2e] ERROR: expected ownerReference GondolierPlatform, got ${OWNER_KIND}"; exit 1; }

echo "[e2e] 4b. Verifying operator-managed addons (Ingress, PostgreSQL, Prometheus, Backup CronJob)..."
kubectl get ingress "${CR_NAME}-ingress" -n "${E2E_NS}" >/dev/null
kubectl get cronjob "${CR_NAME}-backup" -n "${E2E_NS}" >/dev/null
kubectl rollout status deployment/"${CR_NAME}-postgres" -n "${E2E_NS}" --timeout=90s
kubectl rollout status deployment/"${CR_NAME}-prometheus" -n "${E2E_NS}" --timeout=90s
PG_URL="$(kubectl get secret "${CR_NAME}-secrets" -n "${E2E_NS}" -o jsonpath='{.data.GONDOLIER_POSTGRES_URL}' | base64 -d)"
PROM_URL="$(kubectl get configmap "${CR_NAME}-env" -n "${E2E_NS}" -o jsonpath='{.data.GONDOLIER_PROMETHEUS_URL}')"
[[ "${PG_URL}" == *"@${CR_NAME}-postgres:5432/"* && "${PROM_URL}" == "http://${CR_NAME}-prometheus:9090" ]] || {
  echo "[e2e] ERROR: addon URLs not wired (PG_URL=${PG_URL}, PROM_URL=${PROM_URL})"
  exit 1
}

echo "[e2e] 5. Verifying live platform API via gdl CLI inside dogana pod + Bearer auth + internal HMAC..."
DOGANA_POD="$(kubectl get pods -n "${E2E_NS}" -l app.kubernetes.io/component=dogana -o jsonpath='{.items[0].metadata.name}')"
kubectl exec -n "${E2E_NS}" "${DOGANA_POD}" -- sh -ec '
  export GONDOLIER_DOGANA_URL="http://127.0.0.1:7101"
  export GONDOLIER_USER="admin"
  # GONDOLIER_AUTH_TOKEN is already injected from the operator-managed Secret
  gdl health -o table
  gdl app create e2e-payments ops@example.com >/dev/null
  gdl app list -o table | grep -q e2e-payments
  gdl audit verify | grep -q "\"valid\": true"
  CODE=$(curl -s -o /dev/null -w "%{http_code}" http://'"${CR_NAME}"'-archivio:7104/pipelines)
  echo "[e2e] Unsigned direct call to archivio returned HTTP ${CODE}"
  test "${CODE}" = "401"
'

echo "[e2e] 6. Testing zero-downtime encryption key rotation via annotation..."
OLD_HASH="$(kubectl get gp "${CR_NAME}" -n "${E2E_NS}" -o jsonpath='{.status.secretHash}')"
kubectl annotate gp "${CR_NAME}" -n "${E2E_NS}" gondolier.io/rotate-encryption-key="e2e-rot-1" --overwrite
DEADLINE=$((SECONDS + 90))
NEW_HASH="${OLD_HASH}"
while (( SECONDS < DEADLINE )); do
  NEW_HASH="$(kubectl get gp "${CR_NAME}" -n "${E2E_NS}" -o jsonpath='{.status.secretHash}' 2>/dev/null || true)"
  if [[ -n "${NEW_HASH}" && "${NEW_HASH}" != "${OLD_HASH}" ]]; then
    break
  fi
  sleep 2
done
[[ "${NEW_HASH}" != "${OLD_HASH}" ]] || { echo "[e2e] ERROR: secretHash did not update after key rotation"; exit 1; }
ENC_KEY_2="$(kubectl get secret "${CR_NAME}-secrets" -n "${E2E_NS}" -o jsonpath='{.data.GONDOLIER_ENCRYPTION_KEY}' | base64 -d)"
OLD_KEYS="$(kubectl get secret "${CR_NAME}-secrets" -n "${E2E_NS}" -o jsonpath='{.data.GONDOLIER_ENCRYPTION_OLD_KEYS}' | base64 -d)"
[[ "${ENC_KEY_2}" != "${ENC_KEY_1}" && "${OLD_KEYS}" == "${ENC_KEY_1}" ]] || {
  echo "[e2e] ERROR: key rotation mismatch (oldKeys preserved?)"
  exit 1
}
echo "[e2e] Encryption key rotated cleanly (old key preserved in GONDOLIER_ENCRYPTION_OLD_KEYS)."

echo "[e2e] 7. Testing ownerReferences garbage collection on CR deletion..."
kubectl delete gp "${CR_NAME}" -n "${E2E_NS}" --wait=true
DEADLINE=$((SECONDS + 60))
while (( SECONDS < DEADLINE )); do
  DEP_COUNT="$(kubectl get deployments -n "${E2E_NS}" --no-headers 2>/dev/null | wc -l | tr -d ' ')"
  if [[ "${DEP_COUNT}" == "0" ]]; then
    break
  fi
  sleep 2
done
[[ "${DEP_COUNT}" == "0" ]] || { echo "[e2e] ERROR: expected 0 deployments after CR deletion, got ${DEP_COUNT}"; exit 1; }

echo "[e2e] SUCCESS: Gondolier Kubernetes Operator live k3d E2E passed!"
