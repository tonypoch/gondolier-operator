---
name: Bug report
about: Report a bug in Gondolier Operator, CRD, or Helm chart
title: "[Bug]: "
labels: bug
---

## Description
A clear description of the bug.

## Reproduction Steps
1. ...
2. ...

## Environment
- Operator version / image tag:
- Kubernetes version:
- Output of `kubectl describe gondolierplatform -n <ns>`:

## Operator Logs
```text
kubectl logs -n gondolier-system deploy/gondolier-operator --tail=100
```
