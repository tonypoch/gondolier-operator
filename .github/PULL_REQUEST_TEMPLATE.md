## Summary
<!-- Describe what this PR changes and why. -->

## Verification Checklist
- [ ] `go.mod` has **zero** external Go dependencies
- [ ] `gofmt -l .` returns no unformatted files
- [ ] `go vet ./...` passes
- [ ] `go test -race -count=1 ./...` passes
- [ ] `helm lint charts/gondolier-operator` passes
- [ ] CRD synced between `config/crd/` and `charts/gondolier-operator/crds/` (if CRD changed)
