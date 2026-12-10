package reconciler

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"time"

	"gondolier-operator/api/v1alpha1"
	"gondolier-operator/pkg/k8s"
)

const (
	// AnnotationRotateEncryptionKey triggers an in-place AES-256-GCM key rotation when set to a new non-empty value.
	AnnotationRotateEncryptionKey = "gondolier.io/rotate-encryption-key"
	annotationLastRotationToken   = "gondolier.io/last-rotation-token"
)

// Reconciler reconciles GondolierPlatform Custom Resources into Kubernetes workloads and secrets.
type Reconciler struct {
	Client *k8s.Client
}

// New creates a new GondolierPlatform Reconciler.
func New(cli *k8s.Client) *Reconciler {
	return &Reconciler{Client: cli}
}

// ReconcileAll lists all GondolierPlatform CRs in namespace and reconciles each one.
func (r *Reconciler) ReconcileAll(ctx context.Context, namespace string) error {
	items, err := r.Client.ListPlatforms(ctx, namespace)
	if err != nil {
		return err
	}
	for _, gp := range items {
		if err := r.Reconcile(ctx, gp); err != nil {
			slog.Error("reconcile GondolierPlatform failed", "namespace", gp.Metadata.Namespace, "name", gp.Metadata.Name, "err", err)
		}
	}
	return nil
}

// Reconcile converges Kubernetes Secrets, ConfigMaps, Services, and Deployments to match gp.Spec.
func (r *Reconciler) Reconcile(ctx context.Context, gp v1alpha1.GondolierPlatform) error {
	ns := gp.Metadata.Namespace
	if ns == "" {
		ns = "default"
	}
	name := gp.Metadata.Name
	mode := strings.ToLower(strings.TrimSpace(gp.Spec.Mode))
	if mode == "" {
		mode = "distributed"
	}
	image := gp.Spec.Image
	if image == "" {
		image = "gondolier:1.0.0"
	}
	pullPolicy := gp.Spec.ImagePullPolicy
	if pullPolicy == "" {
		pullPolicy = "IfNotPresent"
	}

	ownerRefs := ownerReferences(gp)
	baseLabels := map[string]string{
		"app.kubernetes.io/name":       "gondolier",
		"app.kubernetes.io/instance":   name,
		"app.kubernetes.io/managed-by": "gondolier-operator",
	}

	// 1. Reconcile managed Secret (auto-generating keys once and supporting key rotation).
	secretName := name + "-secrets"
	secretHash, err := r.reconcileSecret(ctx, ns, secretName, gp, baseLabels, ownerRefs)
	if err != nil {
		return r.updateDegraded(ctx, ns, gp, "SecretReconcileFailed", err)
	}

	// 2. Reconcile shared ConfigMap.
	cmName := name + "-env"
	configHash, err := r.reconcileConfigMap(ctx, ns, cmName, mode, gp, baseLabels, ownerRefs)
	if err != nil {
		return r.updateDegraded(ctx, ns, gp, "ConfigMapReconcileFailed", err)
	}

	// 2b. Reconcile optional platform addons (cert-manager mTLS, PostgreSQL, Prometheus, Ingress, Backup CronJob).
	if err := r.reconcileCertManagerTLS(ctx, ns, name, mode, gp, baseLabels, ownerRefs); err != nil {
		return r.updateDegraded(ctx, ns, gp, "TLSReconcileFailed", err)
	}
	if err := r.reconcilePostgreSQL(ctx, ns, name, secretName, gp, baseLabels, ownerRefs); err != nil {
		return r.updateDegraded(ctx, ns, gp, "PostgreSQLReconcileFailed", err)
	}
	if err := r.reconcilePrometheus(ctx, ns, name, mode, gp, baseLabels, ownerRefs); err != nil {
		return r.updateDegraded(ctx, ns, gp, "PrometheusReconcileFailed", err)
	}
	if err := r.reconcileIngress(ctx, ns, name, mode, gp, baseLabels, ownerRefs); err != nil {
		return r.updateDegraded(ctx, ns, gp, "IngressReconcileFailed", err)
	}
	if err := r.reconcileBackupCronJob(ctx, ns, name, image, pullPolicy, cmName, secretName, gp, baseLabels, ownerRefs); err != nil {
		return r.updateDegraded(ctx, ns, gp, "BackupReconcileFailed", err)
	}

	// 3. Reconcile Services & Deployments.
	var (
		totalServices int
		readyServices int
	)
	if mode == "monolith" {
		totalServices = 1
		ready, err := r.reconcileMonolith(ctx, ns, name, image, pullPolicy, cmName, secretName, configHash, secretHash, gp, baseLabels, ownerRefs)
		if err != nil {
			return r.updateDegraded(ctx, ns, gp, "MonolithReconcileFailed", err)
		}
		if ready {
			readyServices = 1
		}
	} else {
		for _, svc := range v1alpha1.DefaultServices {
			sc := gp.Spec.Services[svc.Name]
			if sc.Enabled != nil && !*sc.Enabled {
				continue
			}
			replicas := int32(1)
			if sc.Replicas != nil && *sc.Replicas >= 0 {
				replicas = *sc.Replicas
			}
			totalServices++
			ready, err := r.reconcileMicroservice(ctx, ns, name, svc, replicas, image, pullPolicy, cmName, secretName, configHash, secretHash, gp, baseLabels, ownerRefs)
			if err != nil {
				return r.updateDegraded(ctx, ns, gp, "ServiceReconcileFailed", err)
			}
			if ready {
				readyServices++
			}
		}
	}

	phase := "Progressing"
	condStatus := "False"
	condReason := "RollingOut"
	condMsg := fmt.Sprintf("%d/%d Gondolier services ready", readyServices, totalServices)
	if totalServices > 0 && readyServices == totalServices {
		phase = "Ready"
		condStatus = "True"
		condReason = "AllServicesReady"
	}

	status := v1alpha1.PlatformStatus{
		Phase:              phase,
		ObservedGeneration: gp.Metadata.Generation,
		ReadyServices:      readyServices,
		TotalServices:      totalServices,
		SecretHash:         secretHash,
		ConfigHash:         configHash,
		LastReconcileTime:  time.Now().UTC().Format(time.RFC3339),
		Conditions: []v1alpha1.Condition{
			{
				Type:               "Ready",
				Status:             condStatus,
				Reason:             condReason,
				Message:            condMsg,
				LastTransitionTime: time.Now().UTC().Format(time.RFC3339),
			},
		},
	}
	return r.Client.UpdatePlatformStatus(ctx, ns, name, status)
}

func (r *Reconciler) updateDegraded(ctx context.Context, ns string, gp v1alpha1.GondolierPlatform, reason string, cause error) error {
	_ = r.Client.UpdatePlatformStatus(ctx, ns, gp.Metadata.Name, v1alpha1.PlatformStatus{
		Phase:              "Degraded",
		ObservedGeneration: gp.Metadata.Generation,
		LastReconcileTime:  time.Now().UTC().Format(time.RFC3339),
		Conditions: []v1alpha1.Condition{
			{
				Type:               "Ready",
				Status:             "False",
				Reason:             reason,
				Message:            cause.Error(),
				LastTransitionTime: time.Now().UTC().Format(time.RFC3339),
			},
		},
	})
	return cause
}

func (r *Reconciler) reconcileSecret(ctx context.Context, ns, secretName string, gp v1alpha1.GondolierPlatform, labels map[string]string, owners []map[string]any) (string, error) {
	colPath := fmt.Sprintf("/api/v1/namespaces/%s/secrets", ns)
	existing, found, err := r.Client.GetResource(ctx, colPath+"/"+secretName)
	if err != nil {
		return "", err
	}

	data := make(map[string]string)
	existingAnn := map[string]string{}
	if found {
		if rawData, ok := existing["data"].(map[string]any); ok {
			for k, v := range rawData {
				if s, ok := v.(string); ok {
					if dec, derr := base64.StdEncoding.DecodeString(s); derr == nil {
						data[k] = string(dec)
					}
				}
			}
		}
		if meta, ok := existing["metadata"].(map[string]any); ok {
			if ann, ok := meta["annotations"].(map[string]any); ok {
				for k, v := range ann {
					if s, ok := v.(string); ok {
						existingAnn[k] = s
					}
				}
			}
		}
	}

	// Ensure persistent random secrets exist (never overwritten unless rotation is requested).
	if data["GONDOLIER_SESSION_SECRET"] == "" {
		data["GONDOLIER_SESSION_SECRET"] = randomSecretHex(32)
	}
	if gp.Spec.Security.AuthEnabled && data["GONDOLIER_AUTH_TOKEN"] == "" {
		data["GONDOLIER_AUTH_TOKEN"] = randomSecretHex(32)
	}
	if gp.Spec.Security.InternalHMACAuth && data["GONDOLIER_INTERNAL_AUTH_SECRET"] == "" {
		data["GONDOLIER_INTERNAL_AUTH_SECRET"] = randomSecretHex(32)
	}
	if gp.Spec.Security.EncryptionAtRest && data["GONDOLIER_ENCRYPTION_KEY"] == "" {
		data["GONDOLIER_ENCRYPTION_KEY"] = randomSecretB64(32)
	}
	if gp.Spec.OIDC.Enabled && gp.Spec.OIDC.ClientSecret != "" {
		data["GONDOLIER_OIDC_CLIENT_SECRET"] = gp.Spec.OIDC.ClientSecret
	}
	if strings.TrimSpace(gp.Spec.PostgreSQL.ExistingSecret) != "" {
		// External / HA PostgreSQL (e.g., CloudNativePG): injected directly via secretKeyRef on Pods.
		delete(data, "GONDOLIER_POSTGRES_URL")
	} else if gp.Spec.PostgresURL != "" {
		data["GONDOLIER_POSTGRES_URL"] = gp.Spec.PostgresURL
	} else if gp.Spec.PostgreSQL.Enabled {
		pgUser := gp.Spec.PostgreSQL.Username
		if pgUser == "" {
			pgUser = "gondolier"
		}
		pgDB := gp.Spec.PostgreSQL.Database
		if pgDB == "" {
			pgDB = "gondolier"
		}
		if gp.Spec.PostgreSQL.Password != "" {
			data["POSTGRES_PASSWORD"] = gp.Spec.PostgreSQL.Password
		} else if data["POSTGRES_PASSWORD"] == "" {
			data["POSTGRES_PASSWORD"] = randomSecretHex(16)
		}
		data["GONDOLIER_POSTGRES_URL"] = fmt.Sprintf("postgres://%s:%s@%s-postgres:5432/%s?sslmode=disable",
			pgUser, data["POSTGRES_PASSWORD"], gp.Metadata.Name, pgDB)
	}

	// Support zero-downtime encryption key rotation via annotation `gondolier.io/rotate-encryption-key`.
	if rotTok := strings.TrimSpace(gp.Metadata.Annotations[AnnotationRotateEncryptionKey]); rotTok != "" && rotTok != existingAnn[annotationLastRotationToken] {
		if cur := data["GONDOLIER_ENCRYPTION_KEY"]; cur != "" {
			if prev := data["GONDOLIER_ENCRYPTION_OLD_KEYS"]; prev != "" {
				data["GONDOLIER_ENCRYPTION_OLD_KEYS"] = cur + "," + prev
			} else {
				data["GONDOLIER_ENCRYPTION_OLD_KEYS"] = cur
			}
		}
		data["GONDOLIER_ENCRYPTION_KEY"] = randomSecretB64(32)
		existingAnn[annotationLastRotationToken] = rotTok
	}

	b64Data := make(map[string]string, len(data))
	for k, v := range data {
		b64Data[k] = base64.StdEncoding.EncodeToString([]byte(v))
	}

	obj := map[string]any{
		"apiVersion": "v1",
		"kind":       "Secret",
		"metadata": map[string]any{
			"name":            secretName,
			"namespace":       ns,
			"labels":          labels,
			"annotations":     existingAnn,
			"ownerReferences": owners,
		},
		"type": "Opaque",
		"data": b64Data,
	}
	if _, err := r.Client.ApplyResource(ctx, colPath, secretName, obj); err != nil {
		return "", err
	}
	return hashStringMap(data), nil
}

func (r *Reconciler) reconcileConfigMap(ctx context.Context, ns, cmName, mode string, gp v1alpha1.GondolierPlatform, labels map[string]string, owners []map[string]any) (string, error) {
	tlsSecret := effectiveTLSSecret(gp)
	scheme := "http"
	if tlsSecret != "" {
		scheme = "https"
	}
	consiglioEnabled := true
	if gp.Spec.Security.ConsiglioEnabled != nil {
		consiglioEnabled = *gp.Spec.Security.ConsiglioEnabled
	}
	logFmt := gp.Spec.LogFormat
	if logFmt == "" {
		logFmt = "json"
	}
	logLvl := gp.Spec.LogLevel
	if logLvl == "" {
		logLvl = "info"
	}
	sdSec := gp.Spec.ShutdownTimeoutSec
	if sdSec <= 0 {
		sdSec = 5
	}
	auditDays := gp.Spec.Security.AuditRetentionDays
	if auditDays <= 0 {
		auditDays = 30
	}

	data := map[string]string{
		"GONDOLIER_HOST":                 "0.0.0.0",
		"GONDOLIER_DATA_DIR":             "/var/lib/gondolier",
		"GONDOLIER_LOG_FORMAT":           logFmt,
		"GONDOLIER_LOG_LEVEL":            logLvl,
		"GONDOLIER_SHUTDOWN_TIMEOUT_SEC": strconv.Itoa(sdSec),
		"GONDOLIER_CONSIGLIO_ENABLED":    strconv.FormatBool(consiglioEnabled),
		"GONDOLIER_AUTH_ENABLED":         strconv.FormatBool(gp.Spec.Security.AuthEnabled),
		"GONDOLIER_AUDIT_RETENTION_DAYS": strconv.Itoa(auditDays),
	}
	if gp.Spec.Security.CORSAllowedOrigins != "" {
		data["GONDOLIER_CORS_ALLOWED_ORIGINS"] = gp.Spec.Security.CORSAllowedOrigins
	}
	if gp.Spec.Security.AnonymousRole != "" {
		data["GONDOLIER_ANONYMOUS_ROLE"] = gp.Spec.Security.AnonymousRole
	}
	if gp.Spec.OIDC.Enabled {
		data["GONDOLIER_OIDC_ENABLED"] = "true"
		pt := gp.Spec.OIDC.ProviderType
		if pt == "" {
			pt = "oidc"
		}
		data["GONDOLIER_OIDC_PROVIDER_TYPE"] = pt
		if gp.Spec.OIDC.IssuerURL != "" {
			data["GONDOLIER_OIDC_ISSUER_URL"] = gp.Spec.OIDC.IssuerURL
		}
		if gp.Spec.OIDC.ClientID != "" {
			data["GONDOLIER_OIDC_CLIENT_ID"] = gp.Spec.OIDC.ClientID
		}
		if gp.Spec.OIDC.RedirectURL != "" {
			data["GONDOLIER_OIDC_REDIRECT_URL"] = gp.Spec.OIDC.RedirectURL
		}
		if gp.Spec.OIDC.Scopes != "" {
			data["GONDOLIER_OIDC_SCOPES"] = gp.Spec.OIDC.Scopes
		}
		if gp.Spec.OIDC.GroupsClaim != "" {
			data["GONDOLIER_OIDC_GROUPS_CLAIM"] = gp.Spec.OIDC.GroupsClaim
		}
		if gp.Spec.OIDC.AdminGroup != "" {
			data["GONDOLIER_OIDC_ADMIN_GROUP"] = gp.Spec.OIDC.AdminGroup
		}
	}
	if gp.Spec.Security.EgressAllowCIDRs != "" {
		data["GONDOLIER_EGRESS_ALLOW_CIDRS"] = gp.Spec.Security.EgressAllowCIDRs
	}
	if gp.Spec.Security.EgressAllowHosts != "" {
		data["GONDOLIER_EGRESS_ALLOW_HOSTS"] = gp.Spec.Security.EgressAllowHosts
	}
	if tlsSecret != "" {
		data["GONDOLIER_TLS_CERT_FILE"] = "/etc/gondolier/tls/tls.crt"
		data["GONDOLIER_TLS_KEY_FILE"] = "/etc/gondolier/tls/tls.key"
		data["GONDOLIER_TLS_CA_FILE"] = "/etc/gondolier/tls/ca.crt"
		data["GONDOLIER_TLS_CLIENT_AUTH"] = effectiveTLSClientAuth(gp)
	} else {
		// Explicitly clear TLS keys so JSON merge-patch removes stale TLS config when disabling TLS.
		data["GONDOLIER_TLS_CERT_FILE"] = ""
		data["GONDOLIER_TLS_KEY_FILE"] = ""
		data["GONDOLIER_TLS_CA_FILE"] = ""
		data["GONDOLIER_TLS_CLIENT_AUTH"] = ""
	}
	if gp.Spec.Prometheus.Enabled {
		promPort := gp.Spec.Prometheus.Port
		if promPort <= 0 {
			promPort = 9090
		}
		data["GONDOLIER_PROMETHEUS_URL"] = fmt.Sprintf("http://%s-prometheus:%d", gp.Metadata.Name, promPort)
	}

	for _, svc := range v1alpha1.DefaultServices {
		envKey := "GONDOLIER_" + strings.ToUpper(svc.Name) + "_URL"
		if mode == "monolith" {
			data[envKey] = fmt.Sprintf("%s://127.0.0.1:%d", scheme, svc.Port)
		} else {
			data[envKey] = fmt.Sprintf("%s://%s-%s:%d", scheme, gp.Metadata.Name, svc.Name, svc.Port)
		}
	}

	colPath := fmt.Sprintf("/api/v1/namespaces/%s/configmaps", ns)
	obj := map[string]any{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata": map[string]any{
			"name":            cmName,
			"namespace":       ns,
			"labels":          labels,
			"ownerReferences": owners,
		},
		"data": data,
	}
	if _, err := r.Client.ApplyResource(ctx, colPath, cmName, obj); err != nil {
		return "", err
	}
	return hashStringMap(data), nil
}

func (r *Reconciler) reconcileMicroservice(ctx context.Context, ns, platformName string, svc v1alpha1.ServiceDef, replicas int32, image, pullPolicy, cmName, secretName, configHash, secretHash string, gp v1alpha1.GondolierPlatform, baseLabels map[string]string, owners []map[string]any) (bool, error) {
	resName := platformName + "-" + svc.Name
	labels := copyLabels(baseLabels, map[string]string{"app.kubernetes.io/component": svc.Name})
	tlsSecret := effectiveTLSSecret(gp)
	probeScheme := "HTTP"
	if tlsSecret != "" {
		if strings.EqualFold(effectiveTLSClientAuth(gp), "require") {
			probeScheme = "TCP"
		} else {
			probeScheme = "HTTPS"
		}
	}

	svcObj := map[string]any{
		"apiVersion": "v1",
		"kind":       "Service",
		"metadata": map[string]any{
			"name":            resName,
			"namespace":       ns,
			"labels":          labels,
			"ownerReferences": owners,
		},
		"spec": map[string]any{
			"type":     "ClusterIP",
			"selector": labels,
			"ports": []map[string]any{
				{"name": "http", "port": svc.Port, "targetPort": "http", "protocol": "TCP"},
			},
		},
	}
	if _, err := r.Client.ApplyResource(ctx, fmt.Sprintf("/api/v1/namespaces/%s/services", ns), resName, svcObj); err != nil {
		return false, err
	}

	pgSecretName, pgSecretKey := externalPGSecret(gp)
	depObj := buildHardenedDeployment(resName, ns, replicas, image, pullPolicy, []string{"service", svc.Name},
		[]map[string]any{{"name": "http", "containerPort": svc.Port, "protocol": "TCP"}},
		probeScheme, cmName, secretName, configHash, secretHash, tlsSecret, pgSecretName, pgSecretKey, labels, owners)

	applied, err := r.Client.ApplyResource(ctx, fmt.Sprintf("/apis/apps/v1/namespaces/%s/deployments", ns), resName, depObj)
	if err != nil {
		return false, err
	}
	return deploymentReady(applied, replicas), nil
}

func (r *Reconciler) reconcileMonolith(ctx context.Context, ns, platformName, image, pullPolicy, cmName, secretName, configHash, secretHash string, gp v1alpha1.GondolierPlatform, baseLabels map[string]string, owners []map[string]any) (bool, error) {
	resName := platformName + "-monolith"
	labels := copyLabels(baseLabels, map[string]string{"app.kubernetes.io/component": "monolith"})
	tlsSecret := effectiveTLSSecret(gp)
	probeScheme := "HTTP"
	if tlsSecret != "" {
		if strings.EqualFold(effectiveTLSClientAuth(gp), "require") {
			probeScheme = "TCP"
		} else {
			probeScheme = "HTTPS"
		}
	}

	ports := make([]map[string]any, 0, len(v1alpha1.DefaultServices))
	svcPorts := make([]map[string]any, 0, len(v1alpha1.DefaultServices))
	for _, s := range v1alpha1.DefaultServices {
		ports = append(ports, map[string]any{"name": s.Name, "containerPort": s.Port, "protocol": "TCP"})
		svcPorts = append(svcPorts, map[string]any{"name": s.Name, "port": s.Port, "targetPort": s.Name, "protocol": "TCP"})
	}
	svcObj := map[string]any{
		"apiVersion": "v1",
		"kind":       "Service",
		"metadata": map[string]any{
			"name":            resName,
			"namespace":       ns,
			"labels":          labels,
			"ownerReferences": owners,
		},
		"spec": map[string]any{
			"type":     "ClusterIP",
			"selector": labels,
			"ports":    svcPorts,
		},
	}
	if _, err := r.Client.ApplyResource(ctx, fmt.Sprintf("/api/v1/namespaces/%s/services", ns), resName, svcObj); err != nil {
		return false, err
	}

	pgSecretName, pgSecretKey := externalPGSecret(gp)
	depObj := buildHardenedDeployment(resName, ns, 1, image, pullPolicy, []string{"serve"},
		ports, probeScheme, cmName, secretName, configHash, secretHash, tlsSecret, pgSecretName, pgSecretKey, labels, owners)

	applied, err := r.Client.ApplyResource(ctx, fmt.Sprintf("/apis/apps/v1/namespaces/%s/deployments", ns), resName, depObj)
	if err != nil {
		return false, err
	}
	return deploymentReady(applied, 1), nil
}

func externalPGSecret(gp v1alpha1.GondolierPlatform) (name, key string) {
	name = strings.TrimSpace(gp.Spec.PostgreSQL.ExistingSecret)
	if name == "" {
		return "", ""
	}
	key = strings.TrimSpace(gp.Spec.PostgreSQL.ExistingSecretKey)
	if key == "" {
		key = "uri" // CloudNativePG "<cluster>-app" Secret standard key
	}
	return name, key
}

func buildHardenedDeployment(name, ns string, replicas int32, image, pullPolicy string, args []string, ports []map[string]any, probeScheme, cmName, secretName, configHash, secretHash, tlsSecret, pgSecretName, pgSecretKey string, labels map[string]string, owners []map[string]any) map[string]any {
	mounts := []map[string]any{
		{"name": "data", "mountPath": "/var/lib/gondolier"},
		{"name": "tmp", "mountPath": "/tmp"},
	}
	volumes := []map[string]any{
		{"name": "data", "emptyDir": map[string]any{}},
		{"name": "tmp", "emptyDir": map[string]any{}},
	}
	if tlsSecret != "" {
		mounts = append(mounts, map[string]any{"name": "tls", "mountPath": "/etc/gondolier/tls", "readOnly": true})
		volumes = append(volumes, map[string]any{"name": "tls", "secret": map[string]any{"secretName": tlsSecret}})
	}

	probePort := any("http")
	if len(ports) > 1 {
		probePort = "dogana"
	}

	var livenessProbe, readinessProbe map[string]any
	if probeScheme == "TCP" {
		// Kubelet cannot present client TLS certificates on httpGet probes; use tcpSocket for strict mTLS.
		livenessProbe = map[string]any{
			"tcpSocket":           map[string]any{"port": probePort},
			"initialDelaySeconds": 5,
			"periodSeconds":       10,
		}
		readinessProbe = map[string]any{
			"tcpSocket":           map[string]any{"port": probePort},
			"initialDelaySeconds": 3,
			"periodSeconds":       5,
		}
	} else {
		livenessProbe = map[string]any{
			"httpGet":             map[string]any{"path": "/health", "port": probePort, "scheme": probeScheme},
			"initialDelaySeconds": 5,
			"periodSeconds":       10,
		}
		readinessProbe = map[string]any{
			"httpGet":             map[string]any{"path": "/health", "port": probePort, "scheme": probeScheme},
			"initialDelaySeconds": 3,
			"periodSeconds":       5,
		}
	}

	container := map[string]any{
		"name":            name,
		"image":           image,
		"imagePullPolicy": pullPolicy,
		"args":            args,
		"ports":           ports,
		"securityContext": map[string]any{
			"allowPrivilegeEscalation": false,
			"readOnlyRootFilesystem":   true,
			"capabilities":             map[string]any{"drop": []string{"ALL"}},
		},
		"envFrom": []map[string]any{
			{"configMapRef": map[string]any{"name": cmName}},
			{"secretRef": map[string]any{"name": secretName}},
		},
		"livenessProbe":  livenessProbe,
		"readinessProbe": readinessProbe,
		"volumeMounts":   mounts,
	}
	if pgSecretName != "" {
		container["env"] = []map[string]any{
			{
				"name": "GONDOLIER_POSTGRES_URL",
				"valueFrom": map[string]any{
					"secretKeyRef": map[string]any{
						"name": pgSecretName,
						"key":  pgSecretKey,
					},
				},
			},
		}
	}

	return map[string]any{
		"apiVersion": "apps/v1",
		"kind":       "Deployment",
		"metadata": map[string]any{
			"name":            name,
			"namespace":       ns,
			"labels":          labels,
			"ownerReferences": owners,
		},
		"spec": map[string]any{
			"replicas": replicas,
			"selector": map[string]any{"matchLabels": labels},
			"template": map[string]any{
				"metadata": map[string]any{
					"labels": labels,
					"annotations": map[string]string{
						"gondolier.io/config-hash": configHash,
						"gondolier.io/secret-hash": secretHash,
					},
				},
				"spec": map[string]any{
					"securityContext": map[string]any{
						"runAsNonRoot":   true,
						"runAsUser":      1000,
						"runAsGroup":     1000,
						"fsGroup":        1000,
						"seccompProfile": map[string]any{"type": "RuntimeDefault"},
					},
					"containers": []map[string]any{container},
					"volumes":    volumes,
				},
			},
		},
	}
}

func deploymentReady(obj map[string]any, desired int32) bool {
	if desired == 0 {
		return true
	}
	st, ok := obj["status"].(map[string]any)
	if !ok {
		return false
	}
	if rr, ok := st["readyReplicas"].(float64); ok && int32(rr) >= desired {
		return true
	}
	return false
}

func ownerReferences(gp v1alpha1.GondolierPlatform) []map[string]any {
	if gp.Metadata.UID == "" {
		return nil
	}
	return []map[string]any{
		{
			"apiVersion":         v1alpha1.Group + "/" + v1alpha1.Version,
			"kind":               v1alpha1.Kind,
			"name":               gp.Metadata.Name,
			"uid":                gp.Metadata.UID,
			"controller":         true,
			"blockOwnerDeletion": true,
		},
	}
}

func copyLabels(base, extra map[string]string) map[string]string {
	out := make(map[string]string, len(base)+len(extra))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

func hashStringMap(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		b, _ := json.Marshal([]string{k, m[k]})
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func randomSecretHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func randomSecretB64(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)
}
