# Security Policy

## Supported Versions

| Version | Supported |
| --- | --- |
| `0.3.x` | Yes |
| `0.2.x` | Security fixes only |
| `< 0.2` | No |

## Reporting a Vulnerability

Please **do not** open a public GitHub issue for suspected security vulnerabilities.

Report vulnerabilities privately using GitHub Security Advisories:
- https://github.com/tonypoch/gondolier-operator/security/advisories/new

Please include:
- Affected version (`gondolier-operator --version` / Helm chart version)
- Reproduction steps or proof-of-concept manifest
- Potential impact and any suggested remediation

We aim to acknowledge reports within **48 hours** and provide an initial triage and remediation timeline within **5 business days**.

## Supply-Chain & Security Controls

- **Zero external Go runtime dependencies** (Go standard library only).
- **Signed releases:** All container images (`ghcr.io/tonypoch/gondolier-operator`) and release checksums are signed keyless with Sigstore Cosign OIDC and accompanied by SPDX SBOMs.
- **Automated CI security gates:** Trivy container & IaC scanning (`HIGH,CRITICAL`), CodeQL (Go), `gosec`, Gitleaks, `zizmor`, and OpenSSF Scorecard with all GitHub Actions pinned to 40-char commit SHAs.
- **Hardened reconciled workloads:** Managed Gondolier pods run with `runAsNonRoot: true`, `readOnlyRootFilesystem: true`, `RuntimeDefault` seccomp, `capabilities.drop: ["ALL"]`, `cert-manager` strict mTLS, and CloudNativePG external Secret support.
