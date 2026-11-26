package k8s

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"gondolier-operator/api/v1alpha1"
)

const (
	inClusterTokenPath = "/var/run/secrets/kubernetes.io/serviceaccount/token"
	inClusterCAPath    = "/var/run/secrets/kubernetes.io/serviceaccount/ca.crt"
)

// Client is a minimal, zero-dependency Kubernetes REST API client.
type Client struct {
	baseURL    string
	token      string
	tokenFile  string
	httpClient *http.Client
}

// Config configures the Kubernetes API connection.
type Config struct {
	BaseURL            string
	BearerToken        string
	CAFile             string
	InsecureSkipVerify bool
}

// NewClient constructs a Client from explicit Config or in-cluster ServiceAccount defaults.
func NewClient(cfg Config) (*Client, error) {
	baseURL := strings.TrimRight(cfg.BaseURL, "/")
	token := cfg.BearerToken
	tokenFile := ""
	caFile := cfg.CAFile

	if baseURL == "" {
		baseURL = strings.TrimRight(os.Getenv("KUBE_API_SERVER"), "/")
	}
	if baseURL == "" {
		host := os.Getenv("KUBERNETES_SERVICE_HOST")
		port := os.Getenv("KUBERNETES_SERVICE_PORT")
		if host == "" {
			return nil, fmt.Errorf("Kubernetes API URL not set (set KUBE_API_SERVER or run in-cluster)")
		}
		if port == "" {
			port = "443"
		}
		if strings.Contains(host, ":") {
			baseURL = fmt.Sprintf("https://[%s]:%s", host, port)
		} else {
			baseURL = fmt.Sprintf("https://%s:%s", host, port)
		}
		if token == "" {
			tokenFile = inClusterTokenPath
		}
		if caFile == "" {
			caFile = inClusterCAPath
		}
	}

	tlsCfg := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: cfg.InsecureSkipVerify,
	}
	if caFile != "" {
		if pemBytes, err := os.ReadFile(caFile); err == nil && len(pemBytes) > 0 {
			pool := x509.NewCertPool()
			if pool.AppendCertsFromPEM(pemBytes) {
				tlsCfg.RootCAs = pool
			}
		}
	}

	return &Client{
		baseURL:   baseURL,
		token:     token,
		tokenFile: tokenFile,
		httpClient: &http.Client{
			Timeout:   20 * time.Second,
			Transport: &http.Transport{TLSClientConfig: tlsCfg},
		},
	}, nil
}

func (c *Client) bearerToken() string {
	if c.token != "" {
		return c.token
	}
	if c.tokenFile != "" {
		if b, err := os.ReadFile(c.tokenFile); err == nil {
			return strings.TrimSpace(string(b))
		}
	}
	return strings.TrimSpace(os.Getenv("KUBE_BEARER_TOKEN"))
}

func (c *Client) do(ctx context.Context, method, path string, body any, contentType string) (int, []byte, error) {
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, rdr)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		if contentType == "" {
			contentType = "application/json"
		}
		req.Header.Set("Content-Type", contentType)
	}
	if tok := c.bearerToken(); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	return resp.StatusCode, raw, err
}

// ListPlatforms lists GondolierPlatform CRs in namespace (or cluster-wide when namespace == "").
func (c *Client) ListPlatforms(ctx context.Context, namespace string) ([]v1alpha1.GondolierPlatform, error) {
	path := fmt.Sprintf("/apis/%s/%s/%s", v1alpha1.Group, v1alpha1.Version, v1alpha1.Plural)
	if namespace != "" {
		path = fmt.Sprintf("/apis/%s/%s/namespaces/%s/%s", v1alpha1.Group, v1alpha1.Version, namespace, v1alpha1.Plural)
	}
	code, raw, err := c.do(ctx, http.MethodGet, path, nil, "")
	if err != nil {
		return nil, err
	}
	if code >= 400 {
		return nil, fmt.Errorf("GET %s returned %d: %s", path, code, strings.TrimSpace(string(raw)))
	}
	var list v1alpha1.GondolierPlatformList
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	return list.Items, nil
}

// UpdatePlatformStatus patches the /status subresource of a GondolierPlatform CR.
func (c *Client) UpdatePlatformStatus(ctx context.Context, ns, name string, status v1alpha1.PlatformStatus) error {
	path := fmt.Sprintf("/apis/%s/%s/namespaces/%s/%s/%s/status", v1alpha1.Group, v1alpha1.Version, ns, v1alpha1.Plural, name)
	payload := map[string]any{"status": status}
	code, raw, err := c.do(ctx, http.MethodPatch, path, payload, "application/merge-patch+json")
	if err != nil {
		return err
	}
	if code >= 400 {
		return fmt.Errorf("PATCH %s returned %d: %s", path, code, strings.TrimSpace(string(raw)))
	}
	return nil
}

// GetResource fetches an arbitrary Kubernetes resource by API path. Returns (nil, false, nil) on 404.
func (c *Client) GetResource(ctx context.Context, path string) (map[string]any, bool, error) {
	code, raw, err := c.do(ctx, http.MethodGet, path, nil, "")
	if err != nil {
		return nil, false, err
	}
	if code == http.StatusNotFound {
		return nil, false, nil
	}
	if code >= 400 {
		return nil, false, fmt.Errorf("GET %s returned %d: %s", path, code, strings.TrimSpace(string(raw)))
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, false, err
	}
	return obj, true, nil
}

// ApplyResource creates a resource if absent or merge-patches it if it already exists.
func (c *Client) ApplyResource(ctx context.Context, collectionPath, name string, obj map[string]any) (map[string]any, error) {
	itemPath := collectionPath + "/" + name
	_, exists, err := c.GetResource(ctx, itemPath)
	if err != nil {
		return nil, err
	}
	var (
		code int
		raw  []byte
	)
	if !exists {
		code, raw, err = c.do(ctx, http.MethodPost, collectionPath, obj, "application/json")
	} else {
		code, raw, err = c.do(ctx, http.MethodPatch, itemPath, obj, "application/merge-patch+json")
	}
	if err != nil {
		return nil, err
	}
	if code >= 400 {
		return nil, fmt.Errorf("apply %s returned %d: %s", itemPath, code, strings.TrimSpace(string(raw)))
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out, nil
}
