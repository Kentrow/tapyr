# Compatibility

What you can rely on when you upgrade Tapyr, how long a deprecated name keeps working, and how to go back to the version before.

**This policy applies from version 1.0.** Until then, a minor version (0.10.0) may still break something, and the [changelog](../CHANGELOG.md) marks it **Breaking**. [ADR 0020](adr/0020-compatibility-policy.md) explains the choices made here.

## In short

- What is [guaranteed](#guaranteed-in-1x) stays, with the same meaning, in every 1.x version. Only 2.0 can remove it.
- The metrics collected from a vendor [follow the vendor's API](#collected-metrics): Tapyr cannot keep what an API stops providing.
- An upgrade never spends more of your quota on its own. A new template is not collected until you ask for it, and a default interval does not get shorter.

## Guaranteed in 1.x

| | What stays | What a 1.x version may still do |
|---|---|---|
| **Configuration** | Every field of every kind in `tapyr/v1` ([reference](reference/README.md)), and the variables and functions of the CEL expressions. A file that is valid stays valid, your own provider packages included. No default changes in a way that spends more quota. `tapyr/v1beta1` stays readable | Add an optional field, a kind or a function; explain an error better |
| **Commands** | The commands, their options, their exit codes, the fields of their `--output json`, and the signals of `tapyr run` ([reference](reference/cli.md)) | Add a command, an option or a JSON field; change the text printed for humans |
| **Status API** | The routes under `/api/v1` and their fields, with their types and units, except the [routes made for the web UI](#not-guaranteed). `/healthz` and `/readyz` | Add a route, a field, or a value in a list |
| **Self-metrics** | The name, type, unit and labels of every `tapyr_*` metric ([list](spec/07-self-observability.md#metrics)) | Add a metric, a value of a label, or a label that does not multiply the series |
| **Helm chart** | The values, and the volume of the state store through `helm upgrade` | Add a value, or a resource that is off by default |
| **Installation** | `TAPYR_CONFIG`, `TAPYR_STATE_KEY`, `TAPYR_LOG_LEVEL` and `TAPYR_LOG_FORMAT`; the addresses of the image and of the chart; the paths, the user and the service name of the image and of the deb and rpm packages | Add a variable or a file |
| **State store** | Every 1.x version starts from the state store and the disk buffers of any earlier 1.x version: quotas already spent, tokens, inventories, counters | Add data to it |

[`compatibility/`](../compatibility/) lists the names of the configuration, the commands, the status API, the self-metrics, the Helm chart and the packages checked against a real platform. The CI fails when one of them disappears or changes type.

In return, a script that reads JSON should ignore the fields it does not know, and accept a new value in a list.

## Collected metrics

The packages checked against a real platform are guaranteed too, with one reservation: when the vendor changes its API, a minor version of Tapyr may follow. This covers the names, types, units and labels of their metrics, and the names of their templates, params and secrets.

Such a change is announced in the changelog. It also bumps the major version of the package, which `tapyr provider list` shows. What a vendor does never changes how an output names and labels what it sends: that part is guaranteed without reservation.

The `VALIDATION` column of that command, and the [table of the packages](providers.md), say which ones were checked: `real platform` with a date, or `simulator`. The packages checked with a simulator only are not guaranteed yet, since no real response has confirmed their names. A package enters the guarantee in the first release that shows it as validated on a real platform.

## Not guaranteed

Any version may change these:

- the provider packages checked with a simulator only, and the two `example-*` packages;
- the web UI, and the routes made for it: `/api/v1/graph`, `/api/v1/events` and `/api/v1/debug/...`;
- the logs, and the text of messages, errors and warnings, in the status API too;
- the Grafana dashboards and the alert rules shipped with Tapyr: copy them if you depend on their details;
- the simulators of the built-in packages, their data and their scenarios;
- the checks of `tapyr provider lint`, which can become stricter;
- the `go_*` and `process_*` metrics of `/metrics/self`, which come from the Go runtime;
- the Go code: Tapyr is a program, not a library;
- what only a release candidate contains.

## Exceptions

Three reasons can change something guaranteed in a 1.x version:

1. a security issue that cannot be fixed otherwise;
2. a value that was wrong, such as a metric in the wrong unit;
3. a limit that a vendor lowers: Tapyr then collects less often, to stay within it.

The changelog says so at the top of the release.

## How something is removed

1. **Deprecated in a 1.x version.** The old name still works, and the `Deprecated` section of the changelog gives the new one. Tapyr warns when your configuration, your command line or your Helm values use the old name. It cannot know who reads a metric or a field of the status API: for those, the help text of the metric and `/api/v1/openapi.yaml` say it.
2. **Both work until the end of 1.x**, and for at least 6 months. A renamed metric is exposed under its two names.
3. **Removed in 2.0.** An error names the replacement, and `tapyr migrate` converts the configuration files.

## Going back to the previous version

Within 1.x, you can go back to the previous minor version (from 1.4 to 1.3) with the same state store. The quotas already spent, the tokens and the counters are kept.

One condition: the configuration must not use anything added since, because the older version refuses a field it does not know. Check it with the older version before you go back:

```sh
tapyr validate --config /etc/tapyr
```

Then put the older binary, package or image tag back, keep the state store, and restart. To go back further, go through the changelog first: only one minor version is promised.

## Supported versions

Fixes, security included, go into the latest minor version. Upgrading within 1.x is how you get them. [Operations](operations.md#upgrading) has the steps of an upgrade, and the [security policy](../SECURITY.md) how to report a vulnerability.
