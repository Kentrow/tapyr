<!-- Generated from the commands by TestCLIReference (go test ./cmd/tapyr -run TestCLIReference -update). Do not edit. -->

# Command line

Tapyr polls metric-oriented vendor APIs within their rate limits and exposes or pushes the collected data as Prometheus or OTLP metrics.

Every command reads the configuration from `--config` (files or directories, repeatable) or `TAPYR_CONFIG`.

## Global flags

| Flag | Default | Description |
|---|---|---|
| `--config string` |  | configuration file or directory, repeatable (env TAPYR_CONFIG) |
| `--log-format string` |  | log format: json, text (env TAPYR_LOG_FORMAT) |
| `--log-level string` |  | log level: debug, info, warn, error (env TAPYR_LOG_LEVEL) |

## tapyr auth login

Run the OAuth 2.0 authorization code flow of an account once, and write the refresh token it yields to --secret-file (mode 0600), for the refreshToken secret of the account (ADR 0016). It prints the URL to open in a browser, on any machine, then reads the URL the browser was redirected to (or the code) from the standard input. --listen serves the redirect itself, for a redirectURL on the loopback interface of this machine; --device uses the device authorization grant of a package that declares it. It never prints a token and never opens the state store: run it anywhere, then reload tapyr run.

```text
tapyr auth login <account> [flags]
```

| Flag | Default | Description |
|---|---|---|
| `--device` |  | use the device authorization grant (RFC 8628) |
| `--force` |  | overwrite an existing --secret-file |
| `--listen` |  | serve the redirect URL on this machine instead of reading a pasted URL |
| `--provider-path string` |  | directory of provider packages, repeatable, after the providerPaths of the configuration |
| `--secret-file string` |  | file receiving the refresh token (created with mode 0600) |

## tapyr migrate

Convert files of a previous version of the format to tapyr/v1beta1, configuration files and provider packages alike. Paths are files, or directories scanned recursively for *.yaml and *.yml files. The text is edited in place: comments, order and layout stay. The changes are printed as a diff and nothing is written, unless --write is given. With - the file is read from standard input and the result is written to standard output. A file that cannot be converted is left as it is and reported, and the others are still converted. Exit code 2 when there is such a file.

```text
tapyr migrate <path>... [flags]
```

| Flag | Default | Description |
|---|---|---|
| `--write` |  | write the converted files instead of printing the changes |

## tapyr plan

Compute, offline, the effective interval of every job and the projected consumption of every quota scope over a full window. Estimates use the run history of the state store when it exists, else estimate.pagesPerRun. Exit code 3 when the plan is infeasible.

```text
tapyr plan [flags]
```

| Flag | Default | Description |
|---|---|---|
| `--fanout string` |  | fan-out hint: &lt;parent&gt;=&lt;instances&gt;, the parent as named in forEach (its template, or its job with forEach.job), repeatable |
| `--output string` | `table` | output format: table or json |
| `--provider-path string` |  | directory of provider packages, repeatable, after the providerPaths of the configuration |

## tapyr provider lint

Validate a provider package (or every package of a directory): schema, CEL compilation, dashboards, and the contract test of tests/contract.yaml, run once against the package simulator at a fixed simulated time. The samples must equal tests/expected.prom; --update rewrites it instead. --catalog also requires the catalog metadata: display name, categories, maintainers, tier, validation and the source of every limit.

```text
tapyr provider lint <dir> [flags]
```

| Flag | Default | Description |
|---|---|---|
| `--catalog` |  | also require the catalog metadata (ADR 0011) |
| `--update` |  | write tests/expected.prom instead of comparing |

## tapyr provider list

List the built-in provider packages and, when a configuration is given, the packages of its providerPaths, in precedence order. --output json adds the catalog metadata, the templates and the limits of every package, and the catalog categories (the input of the provider catalog).

```text
tapyr provider list [flags]
```

| Flag | Default | Description |
|---|---|---|
| `--output string` | `table` | output format: table or json |
| `--provider-path string` |  | directory of provider packages, repeatable, after the providerPaths of the configuration |

## tapyr provider new

Write a minimal provider package in &lt;dir&gt;/&lt;name&gt;: provider.yaml with a rate limit and a daily quota, one job template, a simulator with the default, quota-tight and bad-day scenarios, a contract test and its expected samples, an example, a dashboard and a README. It passes tapyr provider lint --catalog as written; the TODO comments mark what to replace with what the vendor documentation says.

```text
tapyr provider new <name> [flags]
```

| Flag | Default | Description |
|---|---|---|
| `--dir string` | `.` | parent directory of the package, created when missing |

## tapyr provider show

Describe a provider package: what it is and how it was validated, the secrets and params an account gives it, its templates (interval, role, metrics) and its limits with their sources. --example prints the example configuration of the package, to copy and adapt; --output json its entry of the provider catalog (see tapyr provider list --output json).

```text
tapyr provider show <name> [flags]
```

| Flag | Default | Description |
|---|---|---|
| `--example` |  | print the example configuration of the package |
| `--output string` | `text` | output format: text or json |
| `--provider-path string` |  | directory of provider packages, repeatable, after the providerPaths of the configuration |

## tapyr record

Run every instance of the selected jobs once, through the budget engine, and write the responses, anonymized, into --out: one JSON file per page, index.yaml and report.txt (the replaced paths, never the values). Parents of the selected fan-out jobs run too. Review report.txt before committing anything.

```text
tapyr record --job J [--job ...] --out DIR [--anonymize FILE] [flags]
```

| Flag | Default | Description |
|---|---|---|
| `--anonymize string` |  | file of additional anonymization rules (replace, keep) |
| `--job string` |  | job to record, repeatable |
| `--out string` |  | directory receiving the recording |
| `--provider-path string` |  | directory of provider packages, repeatable, after the providerPaths of the configuration |

## tapyr run

Load and compile the configuration, then collect: run every job at its interval through the budget engine and expose the samples on /metrics. SIGHUP reloads the configuration; SIGINT and SIGTERM shut down gracefully.

```text
tapyr run
```

## tapyr schema

Print the JSON Schema accepting any document kind (tapyr.json), or the schema of one kind with --kind. With --out, write the schemas to a directory.

```text
tapyr schema [flags]
```

| Flag | Default | Description |
|---|---|---|
| `--kind string` |  | kind to print or write (Provider, JobTemplate, Account, Job, Output, Settings, Simulation, Scenario) |
| `--out string` |  | directory to write the schemas to |

## tapyr sim

Serve the simulator of a provider package: its fixtures, with the auth, pagination and limits declared by the provider (429 with Retry-After and quota headers). --scenario overlays faults; --time-scale accelerates the simulated clock. --all serves every simulator from --listen-base, at the portOffset of its package (the next free offsets, in provider name order, for packages without one).

```text
tapyr sim [flags]
```

| Flag | Default | Description |
|---|---|---|
| `--all` |  | serve every simulator, at its port offset from --listen-base |
| `--listen string` | `127.0.0.1:8081` | listen address |
| `--listen-base string` | `127.0.0.1:8081` | address of the first simulator with --all |
| `--provider string` |  | provider package to simulate |
| `--provider-path string` |  | directory of user provider packages, repeatable |
| `--scenario string` |  | scenario of the package (sim/scenarios), for example quota-tight; with --all, applied to the simulators that have it |
| `--seed uint64` | `42` | seed of the simulated randomness |
| `--time-scale float64` | `1` | simulated time runs this many times faster than real time |

## tapyr validate

Load the configuration, validate every document against its JSON Schema, check references and semantic rules, and report every error as file:line:column. Exit code 2 when the configuration is invalid. --output json prints the result as one JSON object instead of text.

```text
tapyr validate [flags]
```

| Flag | Default | Description |
|---|---|---|
| `--check-secrets` |  | also check that every referenced secret (environment variable or file) is set and not empty |
| `--output string` | `text` | output format: text or json |
| `--provider-path string` |  | directory of provider packages, repeatable, after the providerPaths of the configuration |

## tapyr version

Print the version, revision and Go version

```text
tapyr version [flags]
```

| Flag | Default | Description |
|---|---|---|
| `--output string` | `text` | output format: text or json |

## Shell completion

`tapyr completion bash|zsh|fish|powershell` prints the completion script of a shell; `tapyr completion <shell> --help` explains how to load it.
