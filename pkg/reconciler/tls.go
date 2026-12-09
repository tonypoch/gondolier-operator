package reconciler

import (
	"context"
	"fmt"
	"strings"

	"gondolier-operator/api/v1alpha1"
)

// effectiveTLSSecret resolves the Kubernetes Secret name containing tls.crt/tls.key/ca.crt.
// Supports both new `spec.tls` (existingSecret or cert-manager) and legacy `spec.security.tlsExistingSecret`.
func effectiveTLSSecret(gp v1alpha1.GondolierPlatform) string {
	if gp.Spec.TLS.Enabled {
		if s := strings.TrimSpace(gp.Spec.TLS.ExistingSecret); s != "" {
			return s
		}
		if gp.Spec.TLS.CertManager.Enabled {
			return gp.Metadata.Name + "-tls"
		}
	}
	return strings.TrimSpace(gp.Spec.Security.TLSExistingSecret)
}

func effectiveTLSClientAuth(gp v1alpha1.GondolierPlatform) string {
	if gp.Spec.TLS.Enabled && strings.TrimSpace(gp.Spec.TLS.ClientAuth) != "" {
		return strings.TrimSpace(gp.Spec.TLS.ClientAuth)
	}
	if s := strings.TrimSpace(gp.Spec.Security.TLSClientAuth); s != "" {
		return s
	}
	return "require"
}

// reconcileCertManagerTLS reconciles cert-manager.io/v1 Issuers and Certificate for internal mTLS.
func (r *Reconciler) reconcileCertManagerTLS(ctx context.Context, ns, platformName, mode string, gp v1alpha1.GondolierPlatform, baseLabels map[string]string, owners []map[string]any) error {
	if !gp.Spec.TLS.Enabled || !gp.Spec.TLS.CertManager.Enabled || strings.TrimSpace(gp.Spec.TLS.ExistingSecret) != "" {
		return nil
	}

	labels := copyLabels(baseLabels, map[string]string{"app.kubernetes.io/component": "tls"})
	issuerCol := fmt.Sprintf("/apis/cert-manager.io/v1/namespaces/%s/issuers", ns)
	certCol := fmt.Sprintf("/apis/cert-manager.io/v1/namespaces/%s/certificates", ns)

	issuerName := strings.TrimSpace(gp.Spec.TLS.CertManager.IssuerName)
	issuerKind := strings.TrimSpace(gp.Spec.TLS.CertManager.IssuerKind)
	if issuerKind == "" {
		issuerKind = "Issuer"
	}

	// If no external issuer is supplied, bootstrap a self-signed internal CA chain in the namespace.
	if issuerName == "" {
		selfSignedName := platformName + "-selfsigned-issuer"
		caCertName := platformName + "-ca"
		caSecretName := platformName + "-ca-secret"
		issuerName = platformName + "-ca-issuer"

		selfSignedObj := map[string]any{
			"apiVersion": "cert-manager.io/v1",
			"kind":       "Issuer",
			"metadata": map[string]any{
				"name":            selfSignedName,
				"namespace":       ns,
				"labels":          labels,
				"ownerReferences": owners,
			},
			"spec": map[string]any{
				"selfSigned": map[string]any{},
			},
		}
		if _, err := r.Client.ApplyResource(ctx, issuerCol, selfSignedName, selfSignedObj); err != nil {
			return fmt.Errorf("apply selfsigned issuer: %w", err)
		}

		caCertObj := map[string]any{
			"apiVersion": "cert-manager.io/v1",
			"kind":       "Certificate",
			"metadata": map[string]any{
				"name":            caCertName,
				"namespace":       ns,
				"labels":          labels,
				"ownerReferences": owners,
			},
			"spec": map[string]any{
				"isCA":       true,
				"commonName": caCertName,
				"secretName": caSecretName,
				"privateKey": map[string]any{
					"algorithm": "ECDSA",
					"size":      256,
				},
				"issuerRef": map[string]any{
					"name": selfSignedName,
					"kind": "Issuer",
				},
			},
		}
		if _, err := r.Client.ApplyResource(ctx, certCol, caCertName, caCertObj); err != nil {
			return fmt.Errorf("apply CA certificate: %w", err)
		}

		caIssuerObj := map[string]any{
			"apiVersion": "cert-manager.io/v1",
			"kind":       "Issuer",
			"metadata": map[string]any{
				"name":            issuerName,
				"namespace":       ns,
				"labels":          labels,
				"ownerReferences": owners,
			},
			"spec": map[string]any{
				"ca": map[string]any{
					"secretName": caSecretName,
				},
			},
		}
		if _, err := r.Client.ApplyResource(ctx, issuerCol, issuerName, caIssuerObj); err != nil {
			return fmt.Errorf("apply CA issuer: %w", err)
		}
	}

	duration := strings.TrimSpace(gp.Spec.TLS.CertManager.Duration)
	if duration == "" {
		duration = "2160h"
	}
	renewBefore := strings.TrimSpace(gp.Spec.TLS.CertManager.RenewBefore)
	if renewBefore == "" {
		renewBefore = "360h"
	}

	dnsNames := []string{"localhost"}
	if mode == "monolith" {
		mName := platformName + "-monolith"
		dnsNames = append(dnsNames, mName, fmt.Sprintf("%s.%s.svc.cluster.local", mName, ns))
	} else {
		for _, svc := range v1alpha1.DefaultServices {
			sc := gp.Spec.Services[svc.Name]
			if sc.Enabled != nil && !*sc.Enabled {
				continue
			}
			sName := platformName + "-" + svc.Name
			dnsNames = append(dnsNames, sName, fmt.Sprintf("%s.%s.svc.cluster.local", sName, ns))
		}
	}
	for _, extra := range gp.Spec.TLS.CertManager.DNSNames {
		if d := strings.TrimSpace(extra); d != "" {
			dnsNames = append(dnsNames, d)
		}
	}

	certName := platformName + "-tls"
	certObj := map[string]any{
		"apiVersion": "cert-manager.io/v1",
		"kind":       "Certificate",
		"metadata": map[string]any{
			"name":            certName,
			"namespace":       ns,
			"labels":          labels,
			"ownerReferences": owners,
		},
		"spec": map[string]any{
			"secretName":  certName,
			"duration":    duration,
			"renewBefore": renewBefore,
			"privateKey": map[string]any{
				"algorithm": "ECDSA",
				"size":      256,
			},
			"usages":   []string{"server auth", "client auth"},
			"dnsNames": dnsNames,
			"issuerRef": map[string]any{
				"name": issuerName,
				"kind": issuerKind,
			},
		},
	}
	if _, err := r.Client.ApplyResource(ctx, certCol, certName, certObj); err != nil {
		return fmt.Errorf("apply internal mTLS certificate: %w", err)
	}
	return nil
}
