# ADR 0020 - Compatibility from 1.0: what 1.x guarantees, removals in 2.0 only, a rollback to the previous minor version

- Status: accepted
- Date: 2026-12-29

## Context

Semantic Versioning promises that a minor version breaks nothing, without saying what "nothing" covers. For Tapyr it could be the configuration format, but also the commands and their JSON, the status API, the metric names, the values of the Helm chart, the text of a log line. The [roadmap](../roadmap.md) asks for a written policy before v1.0.

Two facts make the question harder here than for most tools:

- **Tapyr does not control the metrics it collects.** They come from vendor APIs that change on their own. Five of the eight vendor packages were checked against a real platform; the others only against a simulator written from the documentation. In v0.3, the first run of the Aruba package on a real account removed two metrics that the API does not provide.
- **An upgrade can spend quota.** A shorter default interval or one more template consumes the quota of the user, without breaking any file.

v0.10 shows what the absence of a policy costs. Its three breaking changes include a renamed Helm value, whose old name stops the pod from starting.

Other projects draw the line in similar places. [Prometheus](https://prometheus.io/docs/prometheus/latest/stability/) keeps its configuration and its API stable within a major version, and leaves out its own metrics, its web UI and its logs. [Grafana Alloy](https://grafana.com/docs/alloy/latest/introduction/backward-compatibility/) covers its configuration, its command line and the metrics its official dashboards use, with exceptions for security, bugs and upstream changes. [Kubernetes](https://kubernetes.io/docs/reference/using-api/deprecation-policy/) does not remove a stable API within a major version.

## Decision

The policy applies from v1.0.0. [Compatibility](../compatibility.md) states it for users, with the detail of each surface; this ADR says why.

### 1. Three levels

| Level | Rule | Covers |
|---|---|---|
| Guaranteed | No removal and no change of meaning before 2.0 | The configuration format, private packages included; commands, options, exit codes and JSON outputs; the status API and the probes; the `tapyr_*` metrics; the values of the Helm chart; environment variables, image and package paths; the state store |
| Guaranteed unless the vendor changes | A minor version may follow a change of the vendor API, announced in the changelog | The metrics, templates, params and secrets of the packages validated on a real platform |
| Free | Any version may change it | Packages validated with a simulator only, the web UI and the routes made for it, logs and messages, the dashboards and alert rules, the built-in simulators, the Go code |

The `validation.status` of a package decides its level. A package enters the guarantee in the first release that says `real-platform`.

Adding is always allowed: an optional field, an option, a route, a metric, a template, a value in a list.

### 2. An upgrade never spends more quota on its own

A new template is not collected until the configuration asks for it, and a default interval does not get shorter in 1.x. This extends the reason why an account has no `templates: all` ([ADR 0019](0019-config-v1beta1.md)).

### 3. Removals wait for 2.0

- A deprecated name keeps working until the end of 1.x, and for at least 6 months.
- Tapyr warns, naming the replacement, wherever it can see that the old name is used: the configuration, the command line, the values of the chart. It cannot see who reads a metric or a field of the API. There, the help text of the metric and the OpenAPI description say it.
- A renamed metric is exposed under both names.

### 4. Three exceptions

A security issue, a value that was wrong, and a limit that a vendor lowers. The release that uses one says so at the top of its changelog section.

### 5. Going back to the previous minor version works

Within 1.x, the previous minor version runs on the state store and the disk buffers a newer one leaves, as long as the configuration uses nothing added since. It was tried before this ADR with v0.4.0, v0.8.1 and v0.9.1: the old version, the current code, then the old version again on the same state. No run failed and the quotas kept their counts.

### 6. One supported version

Fixes, security included, go into the latest minor version only.

### 7. The CI keeps the promise

- The upgrade test starts every new version on the configuration and the state each released minor version leaves behind.
- A list of the guaranteed names (options, JSON fields, API fields, metrics with their labels, chart values), frozen at v1.0.0, fails the build when one disappears. New names join it at each minor version.
- A test runs the previous minor version again on the state of the current one.

All three are in place before v1.0.0.

## Alternatives considered

- **Guarantee only the `tapyr_*` metrics that the dashboard and the example alerts use** (39 of 58), as Grafana Alloy does. A smaller promise, but watching the quotas is what Tapyr is for, and users write their own alerts. Rejected.
- **Leave out the self-metrics**, as Prometheus does. Rejected for the same reason.
- **Remove a deprecated name in a 1.x version, after 12 months.** Less old code to keep, but a minor upgrade could then break an installation, which is what the version number promises not to do. Rejected.
- **Guarantee every built-in package.** Simpler to explain, but it promises names that no real response has confirmed. Rejected.
- **Promise no rollback.** It already works, and a test is enough to keep it. Rejected.
- **Maintain several minor versions**, or a long-term one. Too much work for the maintainers, and upgrades within 1.x are meant to be safe. Rejected.

## Consequences

- Users can upgrade within 1.x without reading every changelog entry, and write scripts, dashboards and alerts that last.
- An awkward name still there at v1.0.0 stays for years: the review of the names is part of the work before v1.0.
- Old names accumulate until 2.0, with their tests. A renamed metric doubles its series during that time, which counts in the series limit of the outputs ([ADR 0014](0014-output-series.md)).
- The state store can only grow in 1.x: new tables, and new columns with a default. An earlier version refuses a store whose `schema_version` differs from its own, so that number does not change before 2.0.
- The Helm chart cannot rename a value directly any more: it must accept the old one and translate it. The values under `settings` are fields of the configuration, and follow its rules.
- Validating a package on a real platform becomes a commitment, not only a badge.
