# ADR 0019 - Configuration format tapyr/v1beta1: eight breaking changes, templates listed in the account, a migration that keeps the comments

- Status: accepted
- Date: 2026-12-27

## Context

The [roadmap](../roadmap.md) freezes the configuration format at v1.0, after a review that turns `tapyr/v1alpha1` into `tapyr/v1beta1`. What the review leaves in place stays for the whole 1.x series, so it is the last cheap moment to break something. The missing engine features are optional fields ([ADR 0017](0017-request-cost.md), [ADR 0018](0018-engine-gaps.md)) and can come later; this ADR is about what cannot.

The review went through every kind, the ten built-in packages and the examples. It found three sorts of problems:

- **The same thing written in several ways.** `type: remote_write` opens a block named `remoteWrite`; `kind` is the kind of a document, of a limit and of the source of a limit; a part of a quota is `share: 0.7` in the account and `retryReserve: 10%` in the settings; the page size parameter has three names.
- **Fields that can contradict the rest of the document.** `role` repeats what `extract` says: the seven templates that set it all say `both`. With `role: inventory` and metrics in `extract`, the document is valid, but the metrics never count as a reason to collect the job. `outputs: []` reads as "no output" and sends to all of them.
- **Repetition for users.** 84 of the 87 jobs of the packages and examples only join an account and a template. In the Compose example, 17 jobs take 85 of the 144 lines.

## Decision

### 1. Eight breaking changes

| | `v1alpha1` | `v1beta1` |
|---|---|---|
| 1 | `type: remote_write`, `link_header`, `session_login`, `oauth2_client_credentials`, `oauth2_authorization_code` | `type: remoteWrite`, `linkHeader`, `sessionLogin`, `oauth2ClientCredentials`, `oauth2AuthorizationCode`: a type is spelled like its block |
| 2 | `limits[].kind`, `limits[].source.kind` | `limits[].type`, `limits[].source.type`: `kind` is only the kind of a document |
| 3 | `role: inventory \| metrics \| both` | Removed: a job with `extract.inventory` provides items, a job with metrics sends them |
| 4 | `'{{ .params.baseURL \| default "https://api.example.com" \| trimSuffix "/" }}'` | `"{baseURL}"`, and `default: https://api.example.com` on the param |
| 5 | `budget.share: 0.7`, `debug.maxBodyBytes: 1048576`; in scenarios `errors.ratio: 0.05`, `externalConsumption.ratePerHour: 300` | `budget.share: 70%`, `debug.maxBodySize: 1MiB`, `errors.ratio: 5%`, `externalConsumption.rate: 300/h`: one notation per quantity |
| 6 | `offset.limitParam`, `page.sizeParam` | `pageSizeParam`, as in the other pagination types |
| 7 | `extract.post`, `metrics[].windowField` | `extract.runMetrics`, `metrics[].window` |
| 8 | `outputs: []` on a job sends to all outputs | An error: leave `outputs` out to send to all of them |

Go templates leave the configuration (change 4); the fixtures of the simulator keep theirs. The [specification](../spec/03-configuration.md#format-tapyrv1beta1) has the rules of the `{param}` placeholders and of the derived role.

### 2. An account lists its templates

```yaml
apiVersion: tapyr/v1beta1
kind: Account
metadata:
  name: rms
spec:
  provider: teltonika-rms
  secrets:
    token: { env: TAPYR_RMS_TOKEN }
  templates: [rms-devices, rms-device-data-usage]
```

- Each entry is a job named `<account>.<template>`, the name implicit parent jobs already have, with the default interval and priority of the template.
- A `Job` of the same account and template replaces the entry: it is how an interval, a priority, outputs or labels are set.
- There is no `templates: all`. A new version of a package can add templates, and an upgrade must not start to spend quota on its own.

### 3. The migration

- **v0.10 reads both formats**, document by document. A `v1alpha1` document is checked against its own schema, frozen, then converted in memory, with a warning that gives the command to run.
- **`tapyr migrate <paths>`** shows the changes as a diff, and applies them with `--write`. It edits the text in place, so comments, order and layout stay.
- **The two share one converter**, so that a file loads the same before and after its migration.
- **What has no equivalent is an error with its line, never a guess**, at loading and in the command: a Go template with a condition or a function other than `default` and `trimSuffix "/"`, and `role: inventory` on a job that also declares metrics.
- **v1.0 no longer reads `v1alpha1`**: the error points to `tapyr migrate`. `tapyr/v1` takes over `tapyr/v1beta1`, which stays readable.

Editing in place was the least certain part, so it was tried before this ADR, with a prototype that edits the text at the positions the YAML parser gives. On the 126 valid configuration files of the repository (241 documents) and the 30 documents shown in its documentation, the edited text gives the same document as the conversion in memory, and every comment is kept.

## Alternatives considered

- **Keep `v1alpha1` as it is and rename it `v1`.** No migration for anyone, but the inconsistencies above would stay for the whole 1.x series. Rejected.
- **Accept the old and the new names in the same format.** No migration either, but two ways to write each field, in the documentation and the schemas, with no end date. Rejected.
- **Read `v1alpha1` through 1.x.** Kinder to users who skip versions, but the converter, the old schemas and their tests would stay for years, for a format announced as unstable. Rejected.
- **Drop `v1alpha1` in v0.10.** Less code, but an upgrade would stop every instance until its files are edited. Rejected.
- **Write the migrated files from the parsed document.** Simpler than editing the text, but it reorders and reformats files that people maintain by hand. Rejected.
- **`kind` for limits, with another name for documents.** `kind` is the name of the Kubernetes-like envelope. Rejected.
- **A shorter form for `skipIf`**, which most often says "absent or null" (34 of 85 uses). It is an addition, possible at any time. Deferred.
- **Convert the jobs that only join an account and a template into `templates` lists.** Shorter files, but the jobs would change names, and with them their history, their accumulated counters and the `job` label of the self-metrics. Left to the user.

## Consequences

- Every configuration file changes once, before v1.0, with a command. A migrated file is not readable by v0.9: upgrade first, migrate next, and go back with Git if needed.
- The first configuration of a new user is shorter: an account and an output are enough.
- Go keeps the `v1beta1` types only. `schemas/v1alpha1/` stays in the repository, frozen, until v1.0, and `schemas/v1beta1/` is generated.
- The built-in packages as they are today become test data: converted, they must give the same jobs, limits and samples as the migrated ones. The canary instance runs the release candidate of v0.10 with its `v1alpha1` files first, then migrated.
- After a conversion in memory, errors must still point to the line the user wrote, including for a renamed field.
- Documents inside another file, such as the `config` value of the Helm chart or a ConfigMap, are read in both formats but not found by `tapyr migrate`: their text is migrated in a file of its own, or through standard input.
- The Helm chart writes its `Settings` document in `v1beta1`: a `settings.server.debug.maxBodyBytes` in the values has to be renamed by hand.
- The work is split in two pull requests: the format with its migration, then the `templates` list.
