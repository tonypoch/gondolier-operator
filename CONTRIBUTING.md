# Contributing to Gondolier Operator

Thank you for contributing to **Gondolier Operator**!

## Core Engineering Principles

1. **Zero external Go dependencies (`stdlib` only):** `go.mod` must remain free of third-party Go modules (no `controller-runtime` or `client-go` bloat — the operator talks directly to the Kubernetes REST API using `net/http` + in-cluster TLS).
2. **Idempotent reconciliation:** Every `Reconcile` pass must safely converge desired state without unnecessary restarts or drift.
3. **Full Helm parity:** `GondolierPlatform` (`gondolier.io/v1alpha1`) stays aligned with `charts/gondolier`.

## Verification Commands

```bash
gofmt -w .
go vet ./...
go test -race -count=1 ./...
helm lint charts/gondolier-operator
```

For live Kubernetes end-to-end verification on `k3d`:

```bash
./scripts/e2e-k3d.sh
```

## Reporting Security Issues

Please follow [SECURITY.md](SECURITY.md) instead of opening a public issue.
