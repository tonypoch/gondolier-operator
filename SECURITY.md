# Security Policy

## Supported Versions

| Version | Supported |
| ------- | --------- |
| 0.1.x   | Yes       |

## Reporting a Vulnerability

Please report security vulnerabilities privately via [GitHub Security Advisories](https://github.com/tonypoch/gondolier-operator/security/advisories/new).

Do not open public issues for undisclosed security vulnerabilities. Include:
- Affected CRD field, controller component, or RBAC rule.
- Steps to reproduce and potential impact.

You will receive an acknowledgment within 72 hours.

## Built-in Security Controls

- Zero external Go runtime dependencies (Go standard library only).
- Non-root, read-only root filesystem, `RuntimeDefault` seccomp, and `ALL` capabilities dropped for both the operator and all managed Gondolier pods.
- Container images scanned with Trivy (`HIGH`/`CRITICAL` gate) and signed with Cosign + SPDX SBOM.
