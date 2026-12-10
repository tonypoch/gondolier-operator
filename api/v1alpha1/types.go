package v1alpha1

const (
	Group   = "gondolier.io"
	Version = "v1alpha1"
	Kind    = "GondolierPlatform"
	Plural  = "gondolierplatforms"
)

// GondolierPlatform is the top-level Custom Resource managing a Gondolier CD installation.
type GondolierPlatform struct {
	APIVersion string         `json:"apiVersion"`
	Kind       string         `json:"kind"`
	Metadata   ObjectMeta     `json:"metadata"`
	Spec       PlatformSpec   `json:"spec"`
	Status     PlatformStatus `json:"status,omitempty"`
}

// GondolierPlatformList is a list of GondolierPlatform resources.
type GondolierPlatformList struct {
	APIVersion string              `json:"apiVersion"`
	Kind       string              `json:"kind"`
	Items      []GondolierPlatform `json:"items"`
}

// ObjectMeta holds standard Kubernetes object metadata.
type ObjectMeta struct {
	Name        string            `json:"name"`
	Namespace   string            `json:"namespace,omitempty"`
	UID         string            `json:"uid,omitempty"`
	Generation  int64             `json:"generation,omitempty"`
	Labels      map[string]string `json:"labels,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

// PlatformSpec defines the desired state of a Gondolier deployment.
type PlatformSpec struct {
	Mode               string                   `json:"mode,omitempty"` // "distributed" (default) or "monolith"
	Image              string                   `json:"image,omitempty"`
	ImagePullPolicy    string                   `json:"imagePullPolicy,omitempty"`
	LogFormat          string                   `json:"logFormat,omitempty"`
	LogLevel           string                   `json:"logLevel,omitempty"`
	ShutdownTimeoutSec int                      `json:"shutdownTimeoutSec,omitempty"`
	PostgresURL        string                   `json:"postgresUrl,omitempty"`
	Security           SecuritySpec             `json:"security,omitempty"`
	TLS                TLSSpec                  `json:"tls,omitempty"`
	OIDC               OIDCSpec                 `json:"oidc,omitempty"`
	Ingress            IngressSpec              `json:"ingress,omitempty"`
	PostgreSQL         PostgreSQLSpec           `json:"postgresql,omitempty"`
	Prometheus         PrometheusSpec           `json:"prometheus,omitempty"`
	Backup             BackupSpec               `json:"backup,omitempty"`
	Services           map[string]ServiceConfig `json:"services,omitempty"`
}

// IngressSpec configures an optional Kubernetes Ingress for Piazza UI and Dogana API.
type IngressSpec struct {
	Enabled       bool              `json:"enabled,omitempty"`
	ClassName     string            `json:"className,omitempty"`
	UIHost        string            `json:"uiHost,omitempty"`
	APIHost       string            `json:"apiHost,omitempty"`
	TLSSecretName string            `json:"tlsSecretName,omitempty"`
	Annotations   map[string]string `json:"annotations,omitempty"`
}

// PostgreSQLSpec configures either an operator-managed PostgreSQL instance or an external/HA
// PostgreSQL Secret (e.g., CloudNativePG "<cluster>-app" Secret with key "uri").
type PostgreSQLSpec struct {
	Enabled           bool   `json:"enabled,omitempty"`
	Image             string `json:"image,omitempty"`
	Database          string `json:"database,omitempty"`
	Username          string `json:"username,omitempty"`
	Password          string `json:"password,omitempty"`
	StorageSize       string `json:"storageSize,omitempty"`
	ExistingSecret    string `json:"existingSecret,omitempty"`
	ExistingSecretKey string `json:"existingSecretKey,omitempty"`
}

// PrometheusSpec configures an optional in-cluster Prometheus server for Vedetta canary analysis.
type PrometheusSpec struct {
	Enabled        bool   `json:"enabled,omitempty"`
	Image          string `json:"image,omitempty"`
	Port           int32  `json:"port,omitempty"`
	ScrapeInterval string `json:"scrapeInterval,omitempty"`
}

// BackupSpec configures a scheduled CronJob exporting signed Archivio backups.
type BackupSpec struct {
	Enabled       bool   `json:"enabled,omitempty"`
	Schedule      string `json:"schedule,omitempty"`
	RetentionDays int    `json:"retentionDays,omitempty"`
	StorageSize   string `json:"storageSize,omitempty"`
}

// SecuritySpec configures security controls managed by the operator.
type SecuritySpec struct {
	ConsiglioEnabled   *bool  `json:"consiglioEnabled,omitempty"`
	AuthEnabled        bool   `json:"authEnabled,omitempty"`
	AnonymousRole      string `json:"anonymousRole,omitempty"`
	InternalHMACAuth   bool   `json:"internalHmacAuth,omitempty"`
	EncryptionAtRest   bool   `json:"encryptionAtRest,omitempty"`
	CORSAllowedOrigins string `json:"corsAllowedOrigins,omitempty"`
	EgressAllowCIDRs   string `json:"egressAllowCidrs,omitempty"`
	EgressAllowHosts   string `json:"egressAllowHosts,omitempty"`
	AuditRetentionDays int    `json:"auditRetentionDays,omitempty"`
	TLSExistingSecret  string `json:"tlsExistingSecret,omitempty"`
	TLSClientAuth      string `json:"tlsClientAuth,omitempty"`
}

// TLSSpec configures service-to-service TLS and mTLS (existing Secret or cert-manager).
type TLSSpec struct {
	Enabled        bool            `json:"enabled,omitempty"`
	ClientAuth     string          `json:"clientAuth,omitempty"` // "none", "request", or "require" (default)
	ExistingSecret string          `json:"existingSecret,omitempty"`
	CertManager    CertManagerSpec `json:"certManager,omitempty"`
}

// CertManagerSpec configures automated internal mTLS certificate issuance & rotation via cert-manager.
type CertManagerSpec struct {
	Enabled     bool     `json:"enabled,omitempty"`
	IssuerName  string   `json:"issuerName,omitempty"`
	IssuerKind  string   `json:"issuerKind,omitempty"`  // "Issuer" (default) or "ClusterIssuer"
	Duration    string   `json:"duration,omitempty"`    // default "2160h" (90d)
	RenewBefore string   `json:"renewBefore,omitempty"` // default "360h" (15d)
	DNSNames    []string `json:"dnsNames,omitempty"`
}

// OIDCSpec configures OIDC/OAuth2 SSO (e.g., Dex, Keycloak, Okta, GitHub) for Dogana.
type OIDCSpec struct {
	Enabled      bool   `json:"enabled,omitempty"`
	ProviderType string `json:"providerType,omitempty"`
	IssuerURL    string `json:"issuerUrl,omitempty"`
	ClientID     string `json:"clientId,omitempty"`
	ClientSecret string `json:"clientSecret,omitempty"`
	RedirectURL  string `json:"redirectUrl,omitempty"`
	Scopes       string `json:"scopes,omitempty"`
	GroupsClaim  string `json:"groupsClaim,omitempty"`
	AdminGroup   string `json:"adminGroup,omitempty"`
}

// ServiceConfig overrides replica count or enabled flag for an individual Gondolier microservice.
type ServiceConfig struct {
	Enabled  *bool  `json:"enabled,omitempty"`
	Replicas *int32 `json:"replicas,omitempty"`
}

// Condition reports a Kubernetes-style status condition.
type Condition struct {
	Type               string `json:"type"`
	Status             string `json:"status"` // True, False, Unknown
	Reason             string `json:"reason,omitempty"`
	Message            string `json:"message,omitempty"`
	LastTransitionTime string `json:"lastTransitionTime,omitempty"`
}

// PlatformStatus reflects the observed state of a GondolierPlatform.
type PlatformStatus struct {
	Phase              string      `json:"phase,omitempty"` // Progressing, Ready, Degraded
	ObservedGeneration int64       `json:"observedGeneration,omitempty"`
	ReadyServices      int         `json:"readyServices"`
	TotalServices      int         `json:"totalServices"`
	SecretHash         string      `json:"secretHash,omitempty"`
	ConfigHash         string      `json:"configHash,omitempty"`
	LastReconcileTime  string      `json:"lastReconcileTime,omitempty"`
	Conditions         []Condition `json:"conditions,omitempty"`
}

// ServiceDef describes one of the 11 Gondolier microservices.
type ServiceDef struct {
	Name string
	Port int32
}

// DefaultServices lists all 11 Gondolier microservices and their canonical ports.
var DefaultServices = []ServiceDef{
	{Name: "piazza", Port: 7100},
	{Name: "dogana", Port: 7101},
	{Name: "doge", Port: 7102},
	{Name: "vaporetto", Port: 7103},
	{Name: "archivio", Port: 7104},
	{Name: "campanile", Port: 7105},
	{Name: "arsenale", Port: 7106},
	{Name: "murano", Port: 7107},
	{Name: "consiglio", Port: 7108},
	{Name: "vedetta", Port: 7109},
	{Name: "ancora", Port: 7110},
}
