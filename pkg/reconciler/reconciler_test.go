package reconciler

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"gondolier-operator/api/v1alpha1"
	"gondolier-operator/pkg/k8s"
)

type fakeK8sStore struct {
	mu       sync.Mutex
	objects  map[string]map[string]any
	statuses map[string]v1alpha1.PlatformStatus
}

func newFakeK8sServer(t *testing.T, platforms []v1alpha1.GondolierPlatform) (*httptest.Server, *fakeK8sStore) {
	t.Helper()
	st := &fakeK8sStore{
		objects:  make(map[string]map[string]any),
		statuses: make(map[string]v1alpha1.PlatformStatus),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		st.mu.Lock()
		defer st.mu.Unlock()

		// List GondolierPlatforms
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/gondolierplatforms") {
			_ = json.NewEncoder(w).Encode(v1alpha1.GondolierPlatformList{
				APIVersion: "gondolier.io/v1alpha1",
				Kind:       "GondolierPlatformList",
				Items:      platforms,
			})
			return
		}
		// Status subresource patch
		if r.Method == http.MethodPatch && strings.HasSuffix(r.URL.Path, "/status") {
			var body struct {
				Status v1alpha1.PlatformStatus `json:"status"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			st.statuses[r.URL.Path] = body.Status
			_ = json.NewEncoder(w).Encode(body)
			return
		}
		// Generic GET / POST / PATCH on Secrets, ConfigMaps, Services, Deployments
		switch r.Method {
		case http.MethodGet:
			obj, ok := st.objects[r.URL.Path]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(obj)
		case http.MethodPost:
			var obj map[string]any
			_ = json.NewDecoder(r.Body).Decode(&obj)
			meta := obj["metadata"].(map[string]any)
			name := meta["name"].(string)
			if obj["kind"] == "Deployment" {
				spec := obj["spec"].(map[string]any)
				obj["status"] = map[string]any{"readyReplicas": spec["replicas"]}
			}
			st.objects[r.URL.Path+"/"+name] = obj
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(obj)
		case http.MethodPatch:
			var obj map[string]any
			_ = json.NewDecoder(r.Body).Decode(&obj)
			if obj["kind"] == "Deployment" {
				spec := obj["spec"].(map[string]any)
				obj["status"] = map[string]any{"readyReplicas": spec["replicas"]}
			}
			st.objects[r.URL.Path] = obj
			_ = json.NewEncoder(w).Encode(obj)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))
	return srv, st
}

func TestReconcileDistributedAndKeyRotation(t *testing.T) {
	gp := v1alpha1.GondolierPlatform{
		APIVersion: "gondolier.io/v1alpha1",
		Kind:       "GondolierPlatform",
		Metadata:   v1alpha1.ObjectMeta{Name: "prod", Namespace: "gondolier", UID: "uid-1234", Generation: 1},
		Spec: v1alpha1.PlatformSpec{
			Mode:               "distributed",
			Image:              "gondolier:1.0.0",
			ShutdownTimeoutSec: 15,
			Security: v1alpha1.SecuritySpec{
				AuthEnabled:      true,
				InternalHMACAuth: true,
				EncryptionAtRest: true,
			},
		},
	}

	srv, st := newFakeK8sServer(t, []v1alpha1.GondolierPlatform{gp})
	defer srv.Close()

	cli, err := k8s.NewClient(k8s.Config{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	rec := New(cli)

	if err := rec.ReconcileAll(context.Background(), "gondolier"); err != nil {
		t.Fatalf("ReconcileAll failed: %v", err)
	}

	// Verify 11 Deployments + 11 Services + 1 ConfigMap + 1 Secret = 24 objects
	if len(st.objects) != 24 {
		t.Fatalf("expected 24 managed resources, got %d", len(st.objects))
	}
	status := st.statuses["/apis/gondolier.io/v1alpha1/namespaces/gondolier/gondolierplatforms/prod/status"]
	if status.Phase != "Ready" || status.ReadyServices != 11 || status.TotalServices != 11 {
		t.Fatalf("expected Ready 11/11 status, got %+v", status)
	}

	// Capture initial encryption key.
	secPath := "/api/v1/namespaces/gondolier/secrets/prod-secrets"
	secData := st.objects[secPath]["data"].(map[string]any)
	key1, _ := base64.StdEncoding.DecodeString(secData["GONDOLIER_ENCRYPTION_KEY"].(string))
	if len(key1) == 0 {
		t.Fatal("expected auto-generated GONDOLIER_ENCRYPTION_KEY")
	}

	// Idempotent re-reconcile must keep the exact same key.
	if err := rec.Reconcile(context.Background(), gp); err != nil {
		t.Fatal(err)
	}
	secData2 := st.objects[secPath]["data"].(map[string]any)
	key1Again, _ := base64.StdEncoding.DecodeString(secData2["GONDOLIER_ENCRYPTION_KEY"].(string))
	if string(key1Again) != string(key1) {
		t.Fatalf("idempotent reconcile must not rotate key unexpectedly")
	}

	// Trigger explicit key rotation via annotation -> old key preserved in GONDOLIER_ENCRYPTION_OLD_KEYS.
	gp.Metadata.Annotations = map[string]string{AnnotationRotateEncryptionKey: "rotate-2026-11"}
	if err := rec.Reconcile(context.Background(), gp); err != nil {
		t.Fatal(err)
	}
	secData3 := st.objects[secPath]["data"].(map[string]any)
	key2, _ := base64.StdEncoding.DecodeString(secData3["GONDOLIER_ENCRYPTION_KEY"].(string))
	oldKeys, _ := base64.StdEncoding.DecodeString(secData3["GONDOLIER_ENCRYPTION_OLD_KEYS"].(string))
	if string(key2) == string(key1) {
		t.Fatal("expected new encryption key after rotation")
	}
	if string(oldKeys) != string(key1) {
		t.Fatalf("expected previous key preserved in GONDOLIER_ENCRYPTION_OLD_KEYS, got %q", string(oldKeys))
	}
}

func TestReconcileMonolithMode(t *testing.T) {
	gp := v1alpha1.GondolierPlatform{
		APIVersion: "gondolier.io/v1alpha1",
		Kind:       "GondolierPlatform",
		Metadata:   v1alpha1.ObjectMeta{Name: "dev", Namespace: "default", UID: "uid-mono", Generation: 1},
		Spec:       v1alpha1.PlatformSpec{Mode: "monolith"},
	}
	srv, st := newFakeK8sServer(t, []v1alpha1.GondolierPlatform{gp})
	defer srv.Close()

	cli, err := k8s.NewClient(k8s.Config{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err := New(cli).Reconcile(context.Background(), gp); err != nil {
		t.Fatal(err)
	}
	// 1 Secret + 1 ConfigMap + 1 Service + 1 Deployment = 4 objects
	if len(st.objects) != 4 {
		t.Fatalf("expected 4 objects in monolith mode, got %d", len(st.objects))
	}
	status := st.statuses["/apis/gondolier.io/v1alpha1/namespaces/default/gondolierplatforms/dev/status"]
	if status.Phase != "Ready" || status.ReadyServices != 1 || status.TotalServices != 1 {
		t.Fatalf("unexpected monolith status: %+v", status)
	}
}

func TestReconcileFullParityAddons(t *testing.T) {
	gp := v1alpha1.GondolierPlatform{
		APIVersion: "gondolier.io/v1alpha1",
		Kind:       "GondolierPlatform",
		Metadata:   v1alpha1.ObjectMeta{Name: "full", Namespace: "gondolier", UID: "uid-full", Generation: 1},
		Spec: v1alpha1.PlatformSpec{
			Mode:  "distributed",
			Image: "gondolier:1.0.0",
			Ingress: v1alpha1.IngressSpec{
				Enabled:       true,
				ClassName:     "traefik",
				UIHost:        "ui.gondolier.local",
				APIHost:       "api.gondolier.local",
				TLSSecretName: "gondolier-tls",
			},
			PostgreSQL: v1alpha1.PostgreSQLSpec{
				Enabled:     true,
				Database:    "gondolier",
				Username:    "gondolier",
				StorageSize: "2Gi",
			},
			Prometheus: v1alpha1.PrometheusSpec{
				Enabled:        true,
				Port:           9090,
				ScrapeInterval: "5s",
			},
			Backup: v1alpha1.BackupSpec{
				Enabled:       true,
				Schedule:      "0 3 * * *",
				RetentionDays: 14,
				StorageSize:   "1Gi",
			},
			OIDC: v1alpha1.OIDCSpec{
				Enabled:      true,
				IssuerURL:    "http://dex.gondolier.svc.cluster.local:5556/dex",
				ClientID:     "gondolier-client",
				ClientSecret: "dex-super-secret",
				RedirectURL:  "http://api.gondolier.local/auth/oidc/callback",
				Scopes:       "openid profile email groups",
				GroupsClaim:  "groups",
				AdminGroup:   "admin",
			},
		},
	}

	srv, st := newFakeK8sServer(t, []v1alpha1.GondolierPlatform{gp})
	defer srv.Close()

	cli, err := k8s.NewClient(k8s.Config{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err := New(cli).Reconcile(context.Background(), gp); err != nil {
		t.Fatalf("Reconcile with full addons failed: %v", err)
	}

	expectedPaths := []string{
		"/api/v1/namespaces/gondolier/persistentvolumeclaims/full-postgres-data",
		"/api/v1/namespaces/gondolier/services/full-postgres",
		"/apis/apps/v1/namespaces/gondolier/deployments/full-postgres",
		"/api/v1/namespaces/gondolier/configmaps/full-prometheus-config",
		"/api/v1/namespaces/gondolier/services/full-prometheus",
		"/apis/apps/v1/namespaces/gondolier/deployments/full-prometheus",
		"/apis/networking.k8s.io/v1/namespaces/gondolier/ingresses/full-ingress",
		"/api/v1/namespaces/gondolier/persistentvolumeclaims/full-backup-pvc",
		"/apis/batch/v1/namespaces/gondolier/cronjobs/full-backup",
	}
	for _, p := range expectedPaths {
		if _, ok := st.objects[p]; !ok {
			t.Errorf("expected addon resource %s to be created", p)
		}
	}

	// Verify GONDOLIER_POSTGRES_URL wired in Secret and GONDOLIER_PROMETHEUS_URL wired in ConfigMap.
	secData := st.objects["/api/v1/namespaces/gondolier/secrets/full-secrets"]["data"].(map[string]any)
	pgURL, _ := base64.StdEncoding.DecodeString(secData["GONDOLIER_POSTGRES_URL"].(string))
	if !strings.Contains(string(pgURL), "@full-postgres:5432/gondolier") {
		t.Fatalf("unexpected GONDOLIER_POSTGRES_URL: %q", string(pgURL))
	}
	cmData := st.objects["/api/v1/namespaces/gondolier/configmaps/full-env"]["data"].(map[string]any)
	if cmData["GONDOLIER_PROMETHEUS_URL"] != "http://full-prometheus:9090" {
		t.Fatalf("unexpected GONDOLIER_PROMETHEUS_URL: %v", cmData["GONDOLIER_PROMETHEUS_URL"])
	}
	if cmData["GONDOLIER_OIDC_ENABLED"] != "true" || cmData["GONDOLIER_OIDC_CLIENT_ID"] != "gondolier-client" {
		t.Fatalf("expected OIDC ConfigMap keys, got: %v", cmData)
	}
	if _, leaked := cmData["GONDOLIER_OIDC_CLIENT_SECRET"]; leaked {
		t.Fatalf("GONDOLIER_OIDC_CLIENT_SECRET must never be stored in ConfigMap")
	}
	oidcSec, _ := base64.StdEncoding.DecodeString(secData["GONDOLIER_OIDC_CLIENT_SECRET"].(string))
	if string(oidcSec) != "dex-super-secret" {
		t.Fatalf("expected GONDOLIER_OIDC_CLIENT_SECRET in Secret, got %q", string(oidcSec))
	}
}

func TestReconcileCertManagerMTLS(t *testing.T) {
	gp := v1alpha1.GondolierPlatform{
		Metadata: v1alpha1.ObjectMeta{Name: "sec", Namespace: "gondolier", UID: "uid-mtls", Generation: 1},
		Spec: v1alpha1.PlatformSpec{
			Mode:  "distributed",
			Image: "gondolier:1.0.1",
			TLS: v1alpha1.TLSSpec{
				Enabled:    true,
				ClientAuth: "require",
				CertManager: v1alpha1.CertManagerSpec{
					Enabled:  true,
					DNSNames: []string{"cd.internal"},
				},
			},
		},
	}

	srv, st := newFakeK8sServer(t, []v1alpha1.GondolierPlatform{gp})
	defer srv.Close()

	cli, err := k8s.NewClient(k8s.Config{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err := New(cli).Reconcile(context.Background(), gp); err != nil {
		t.Fatalf("Reconcile with cert-manager mTLS failed: %v", err)
	}

	// Verify self-signed CA chain + internal mTLS Certificate were reconciled.
	expectedCertPaths := []string{
		"/apis/cert-manager.io/v1/namespaces/gondolier/issuers/sec-selfsigned-issuer",
		"/apis/cert-manager.io/v1/namespaces/gondolier/certificates/sec-ca",
		"/apis/cert-manager.io/v1/namespaces/gondolier/issuers/sec-ca-issuer",
		"/apis/cert-manager.io/v1/namespaces/gondolier/certificates/sec-tls",
	}
	for _, p := range expectedCertPaths {
		if _, ok := st.objects[p]; !ok {
			t.Fatalf("expected cert-manager resource %s to be created", p)
		}
	}

	certSpec := st.objects["/apis/cert-manager.io/v1/namespaces/gondolier/certificates/sec-tls"]["spec"].(map[string]any)
	if certSpec["secretName"] != "sec-tls" {
		t.Fatalf("expected secretName=sec-tls, got %v", certSpec["secretName"])
	}
	rawDNS, _ := json.Marshal(certSpec["dnsNames"])
	for _, want := range []string{"localhost", "cd.internal", "sec-dogana.gondolier.svc.cluster.local", "sec-doge.gondolier.svc.cluster.local"} {
		if !strings.Contains(string(rawDNS), want) {
			t.Fatalf("expected SAN %q in Certificate dnsNames: %s", want, string(rawDNS))
		}
	}

	// Verify ConfigMap wired https:// URLs and mTLS env vars.
	cmData := st.objects["/api/v1/namespaces/gondolier/configmaps/sec-env"]["data"].(map[string]any)
	if cmData["GONDOLIER_TLS_CLIENT_AUTH"] != "require" || cmData["GONDOLIER_TLS_CERT_FILE"] != "/etc/gondolier/tls/tls.crt" {
		t.Fatalf("unexpected TLS ConfigMap data: %v", cmData)
	}
	if !strings.HasPrefix(cmData["GONDOLIER_DOGE_URL"].(string), "https://sec-doge:7102") {
		t.Fatalf("expected https service URL, got %v", cmData["GONDOLIER_DOGE_URL"])
	}

	// Verify Deployment mounts sec-tls Secret and uses tcpSocket probes for strict mTLS (clientAuth=require).
	rawDep, _ := json.Marshal(st.objects["/apis/apps/v1/namespaces/gondolier/deployments/sec-dogana"])
	if !strings.Contains(string(rawDep), `"secretName":"sec-tls"`) || !strings.Contains(string(rawDep), `"tcpSocket"`) {
		t.Fatalf("expected Deployment to mount sec-tls and use tcpSocket probes for clientAuth=require: %s", string(rawDep))
	}

	// Verify bundled Prometheus switches to HTTPS + mTLS client certs when TLS is enabled.
	gp.Spec.Prometheus.Enabled = true
	if err := New(cli).Reconcile(context.Background(), gp); err != nil {
		t.Fatalf("Reconcile with Prometheus + mTLS failed: %v", err)
	}
	promCM := st.objects["/api/v1/namespaces/gondolier/configmaps/sec-prometheus-config"]["data"].(map[string]any)
	promYML, _ := promCM["prometheus.yml"].(string)
	if !strings.Contains(promYML, "scheme: https") || !strings.Contains(promYML, "cert_file: /etc/gondolier/tls/tls.crt") {
		t.Fatalf("expected Prometheus config to scrape via https + mTLS certs, got:\n%s", promYML)
	}
	rawPromDep, _ := json.Marshal(st.objects["/apis/apps/v1/namespaces/gondolier/deployments/sec-prometheus"])
	if !strings.Contains(string(rawPromDep), `"secretName":"sec-tls"`) {
		t.Fatalf("expected Prometheus Deployment to mount sec-tls Secret")
	}

	// Verify clientAuth=request uses HTTPS httpGet probes.
	gp.Spec.TLS.ClientAuth = "request"
	if err := New(cli).Reconcile(context.Background(), gp); err != nil {
		t.Fatalf("Reconcile with clientAuth=request failed: %v", err)
	}
	rawDepReq, _ := json.Marshal(st.objects["/apis/apps/v1/namespaces/gondolier/deployments/sec-dogana"])
	if !strings.Contains(string(rawDepReq), `"scheme":"HTTPS"`) {
		t.Fatalf("expected Deployment to use HTTPS httpGet probes for clientAuth=request: %s", string(rawDepReq))
	}
}

func TestReconcileExternalPostgreSQLSecret(t *testing.T) {
	gp := v1alpha1.GondolierPlatform{
		Metadata: v1alpha1.ObjectMeta{Name: "ha", Namespace: "gondolier", UID: "uid-cnpg", Generation: 1},
		Spec: v1alpha1.PlatformSpec{
			Mode:  "distributed",
			Image: "gondolier:1.1.1",
			PostgreSQL: v1alpha1.PostgreSQLSpec{
				Enabled:        true,
				ExistingSecret: "cnpg-gondolier-app",
			},
		},
	}

	srv, st := newFakeK8sServer(t, []v1alpha1.GondolierPlatform{gp})
	defer srv.Close()

	cli, err := k8s.NewClient(k8s.Config{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err := New(cli).Reconcile(context.Background(), gp); err != nil {
		t.Fatalf("Reconcile with external PG Secret failed: %v", err)
	}

	// Must NOT deploy bundled single-pod Postgres when existingSecret is configured.
	if _, exists := st.objects["/apis/apps/v1/namespaces/gondolier/deployments/ha-postgres"]; exists {
		t.Fatalf("expected bundled postgres Deployment to be skipped when existingSecret is set")
	}

	// Must wire GONDOLIER_POSTGRES_URL via secretKeyRef to cnpg-gondolier-app[uri].
	rawDep, _ := json.Marshal(st.objects["/apis/apps/v1/namespaces/gondolier/deployments/ha-dogana"])
	if !strings.Contains(string(rawDep), `"name":"GONDOLIER_POSTGRES_URL"`) ||
		!strings.Contains(string(rawDep), `"name":"cnpg-gondolier-app"`) ||
		!strings.Contains(string(rawDep), `"key":"uri"`) {
		t.Fatalf("expected Deployment to reference cnpg-gondolier-app[uri]: %s", string(rawDep))
	}
}
