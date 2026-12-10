# Changelog

## [0.3.0](https://github.com/tonypoch/gondolier-operator/compare/v0.2.1...v0.3.0) (2026-12-10)


### Features

* **postgres:** support external/HA PostgreSQL Secret (CloudNativePG) and clear stale TLS env keys ([#10](https://github.com/tonypoch/gondolier-operator/issues/10)) ([5982ae5](https://github.com/tonypoch/gondolier-operator/commit/5982ae572a09b4771830c16c458d94abfcaefe16))


### Documentation

* **security:** add SECURITY.md, OpenSSF Scorecard workflow, and README badges ([#12](https://github.com/tonypoch/gondolier-operator/issues/12)) ([ac9a3c2](https://github.com/tonypoch/gondolier-operator/commit/ac9a3c22df0f9b9d73eb0746bbce2b226776dda5))

## [0.2.1](https://github.com/tonypoch/gondolier-operator/compare/v0.2.0...v0.2.1) (2026-12-10)


### Bug Fixes

* **tls:** use tcpSocket probes for strict mTLS and configure HTTPS scrape on bundled Prometheus ([#2](https://github.com/tonypoch/gondolier-operator/issues/2)) ([4727603](https://github.com/tonypoch/gondolier-operator/commit/47276031453b59abc2da9820e7edc6a1fd97febe))

## [0.2.0](https://github.com/tonypoch/gondolier-operator/compare/gondolier-operator-v0.1.2...gondolier-operator-v0.2.0) (2026-12-09)


### Features

* **chart:** add gondolier-operator Helm chart, MIT LICENSE, SECURITY.md and updated README ([221d0a0](https://github.com/tonypoch/gondolier-operator/commit/221d0a0d8b16d636707609c9fb68c1fc6b5d69a1))
* **crd:** add declarative spec.oidc and spec.security.anonymousRole to GondolierPlatform ([b0f744a](https://github.com/tonypoch/gondolier-operator/commit/b0f744a7a8125c3bddd0fef3ab850221c8d48ece))
* **operator:** add Ingress, PostgreSQL, Prometheus, Backup CronJob parity and Trivy release gate ([876309c](https://github.com/tonypoch/gondolier-operator/commit/876309c9f09b2141d7338bc1666c255b2fc33f79))
* **tls:** add declarative spec.tls with cert-manager mTLS bootstrap and rotation ([c41540e](https://github.com/tonypoch/gondolier-operator/commit/c41540e4d78fdb06e1e2489152004495e453e6a9))


### Bug Fixes

* **docker:** run apk upgrade in Alpine runtime stage to patch OpenSSL CVEs ([b7a1e02](https://github.com/tonypoch/gondolier-operator/commit/b7a1e027e4998ea88e228eb24b67b3899f29ac40))


### Documentation

* **dx:** add CONTRIBUTING.md and GitHub Issue/PR templates ([e7502b7](https://github.com/tonypoch/gondolier-operator/commit/e7502b7d121b0f6f63e19a95d5d72472d0827113))
