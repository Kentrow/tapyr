# Roadmap

Where Tapyr stands and where it goes until 1.0. The releases are described in the [changelog](../CHANGELOG.md); this page says what comes next and why. Items listed as out of scope in [`01-vision-and-scope.md`](spec/01-vision-and-scope.md) need an issue and an agreement on their design (an ADR when they change the architecture) before any code.

## Where Tapyr stands

From v0.1.0 to v0.10, Tapyr grew from the first pipeline to a complete gateway:

- **Budget engine and planner**: rate, concurrency and quota limits with scopes, quota headers, 429 penalties, retries and circuit breakers; a planner that stretches intervals to fit, offline (`tapyr plan`) and while running; series per output and a series limit ([ADR 0014](adr/0014-output-series.md)); jobs whose metrics no output keeps make no API call ([ADR 0013](adr/0013-unconsumed-jobs.md)).
- **Collection**: declarative auth (header, bearer, basic, OAuth 2.0 client credentials and authorization code, session login) and an auth plugin for rotating refresh tokens, every common pagination, discovery fan-out with an inventory cache, multi-target accounts, hot reload, rate limiting recognized by an expression on the response. The other [engine gaps](provider-ideas.md#engine-gaps) are decided ([ADR 0017](adr/0017-request-cost.md), [ADR 0018](adr/0018-engine-gaps.md)): optional fields, added with the first package that needs them.
- **Configuration**: the format `tapyr/v1beta1`, reviewed as a whole ([ADR 0019](adr/0019-config-v1beta1.md)), with `tapyr migrate` for the `v1alpha1` files, and accounts that list the templates to collect.
- **Outputs**: Prometheus exposition, remote write and OTLP, processing rules per output ([ADR 0012](adr/0012-output-processing.md)), and a disk buffer for the push outputs ([ADR 0015](adr/0015-persistent-output-buffer.md)).
- **Providers**: eight vendor packages and two examples, five of them validated against real platforms (Cisco Meraki, Aruba Central, Teltonika RMS and RutOS, UniFi Site Manager); a simulator for every package; `tapyr provider new`, `show`, `lint` and the catalog metadata ([ADR 0011](adr/0011-provider-ecosystem.md)).
- **Operations**: read-only web UI, status API, self-metrics, Grafana dashboards, example alerts, a glossary, and a public demo on simulated data.
- **Distribution**: static binaries, multi-arch image, Helm chart, deb and rpm packages, Homebrew, cosign signatures and SLSA provenance, documentation on docs.tapyr.eu.

Every release candidate runs for a few days on a canary instance against real platforms before its release ([Releasing](releasing.md)). Tapyr was announced in November 2026, after v0.7.

## Next

### Provider packages

New packages do not wait for a release. The next ones are network packages that contributors can write and validate on their own hardware: MikroTik RouterOS ([#172](https://github.com/Kentrow/tapyr/issues/172)), OPNsense ([#173](https://github.com/Kentrow/tapyr/issues/173)) and the local API of UniFi Network ([#174](https://github.com/Kentrow/tapyr/issues/174)).

Packages stay simple to maintain: an API with public documentation and an auth Tapyr already declares. An API that needs a license negotiation or an approval from its vendor is not taken on. [Provider ideas](provider-ideas.md) keeps the other candidates.

### v1.0: stable

- The configuration format `tapyr/v1`, which takes over `v1beta1`. `v1alpha1` is no longer read.
- The [compatibility policy](compatibility.md) takes effect ([ADR 0020](adr/0020-compatibility-policy.md)), after a review of the names it freezes: options, JSON fields, metrics, chart values. The CI checks that none disappears, and that the previous version still runs on the state store of the new one.
- Upgrade tests from one version to the next, the state store included.
- A soak of 30 days on the canary instance.
- Complete documentation: guides, reference, provider packages.

## Later

Candidates, not committed, in no particular order; the feedback after the announcement decides which come first.

- Events and alarms as log records (OTLP logs, Loki): out of scope today ("metrics only"), the largest change of scope considered.
- History backfill at first start, paced by the budget engine, for APIs that keep days or weeks of history.
- Label enrichment from an inventory (a CSV file, NetBox).
- Secrets from a secret store (Vault or OpenBao, SOPS); the external patterns work today.
- Output options: an interval per output, aggregation before sending, sending a series only when it changes ([#58](https://github.com/Kentrow/tapyr/issues/58), [#59](https://github.com/Kentrow/tapyr/issues/59), [#60](https://github.com/Kentrow/tapyr/issues/60)); processing the self-metrics pushed through an output ([#92](https://github.com/Kentrow/tapyr/issues/92)).
- Webhook and streaming sources, next to polling.
- UI helpers: a budget impact simulation, a mapping authoring assistant (the UI stays read-only).
- Provider skeletons generated from OpenAPI descriptions; provider distribution as OCI artifacts and a community registry (phase 2 of [ADR 0011](adr/0011-provider-ecosystem.md)).
- The Aruba Central provider based on HPE GreenLake.
- Distributed mode (workers, a shared state backend, leader election) and Prometheus remote write 2.0.
