# github

GitHub REST API: the last run of every GitHub Actions workflow (result, duration, date), the repositories, and the rate limits of the user.

**Validation status**: simulator only. The package is built from the [REST API documentation](https://docs.github.com/en/rest), version `2026-03-10`, and tested against a simulator in CI; it has not been run against GitHub yet. Reports are welcome.

## Coverage

| Template | Endpoint | Default interval | Requests | Metrics |
|---|---|---|---|---|
| `github-repositories` | `GET /user/repos` | 1h | 1 per 100 repositories | `github_repository_info` (visibility, default branch, language, fork), `github_repository_stars`, `github_repository_forks`, `github_repository_open_issues`, `github_repository_size_bytes`, `github_repository_pushed_timestamp_seconds` |
| `github-workflow-runs` | `GET /repos/{owner}/{repo}/actions/runs`, one instance per repository that is not a fork | 5m | 1 per repository | `github_workflow_last_run_success`, `github_workflow_last_run_duration_seconds`, `github_workflow_last_run_timestamp_seconds`, `github_workflow_info` (name) |
| `github-rate-limits` | `GET /rate_limit` | 5m | 1, free | `github_rate_limit_max`, `github_rate_limit_used`, `github_rate_limit_remaining`, `github_rate_limit_reset_timestamp_seconds`, per `resource` (`core`, `search`, `graphql`...) |

- `github-repositories` is also the inventory of the workflow runs: a job using `github-workflow-runs` alone is enough, the repositories are listed implicitly. Archived and disabled repositories are left out.
- `github-workflow-runs` reads the last 100 runs of the default branch and keeps, for every workflow, the last one that ran to its end. Cancelled and skipped runs are ignored, and a run in progress does not change the metrics until it ends. `github_workflow_last_run_success` is 1 for the conclusions `success` and `neutral`, 0 otherwise (`failure`, `timed_out`, `startup_failure`...).
- The label `workflow` is the file of the workflow (`ci.yml`), unique in a repository; its name is in `github_workflow_info`.
- `github_repository_open_issues` counts issues and pull requests together, as the API does.
- `github-rate-limits` shows every client of the user, on every resource. The quota Tapyr plans with is in its self-metrics (`tapyr_budget_*`, limit `hourly`).
- Not collected: jobs and steps, billed minutes, self-hosted runners, pull requests, security alerts. The GraphQL API counts points that depend on the query, which Tapyr does not support ([ADR 0017](../../docs/adr/0017-request-cost.md)).

## Auth setup

[Configure your accounts](../../docs/configure-accounts.md) walks through a configuration of your own: the account, its jobs, an output and the checks before the first request.

1. In GitHub, open Settings > Developer settings > Personal access tokens > Fine-grained tokens, and generate a token.
2. Choose the resource owner (your user or an organization, which may have to approve the token) and the repositories.
3. Give it the repository permissions **Metadata: read** and **Actions: read**, nothing else.
4. Give Tapyr the token as the `token` secret (see `examples/github.yaml`). A token has an expiry date: replace it before.

A fine-grained token covers one resource owner: use one account per owner. A classic token covers them all, but needs the `repo` scope for private repositories, which also grants writes. The optional `owner` param keeps the repositories of one user or organization.

## Limits

| Limit | Value | Source |
|---|---|---|
| `hourly` (quota) | 5,000 requests an hour per user; `max: auto` synced from `X-RateLimit-Limit`, `-Remaining` and `-Reset` (5,000 until learned) | [Primary rate limit](https://docs.github.com/en/rest/using-the-rest-api/rate-limits-for-the-rest-api#about-primary-rate-limits) |
| `endpoint-points` (rate) | 900 points a minute per endpoint, 1 point per GET request | [Secondary rate limits](https://docs.github.com/en/rest/using-the-rest-api/rate-limits-for-the-rest-api#about-secondary-rate-limits) |
| `concurrency` | 100 concurrent requests | [Secondary rate limits](https://docs.github.com/en/rest/using-the-rest-api/rate-limits-for-the-rest-api#about-secondary-rate-limits) |

- The hourly quota belongs to the user: all their tokens, OAuth applications and tools (`gh`, for example) share it. The others show in `tapyr_budget_external_usage`; give Tapyr a share (`budget.share`) when they need room. Two accounts with tokens of the same user are two scopes for Tapyr: each one sees the other as an external client.
- `GET /rate_limit` does not count against the hourly quota.
- Over a limit, GitHub answers 403 or 429. A 403 is also a missing permission, so the package recognizes rate limiting by the content (`errors.rateLimited.when`): no request remains, or the message speaks of a rate limit. A missing permission stays an error of its own, without retries.
- When the hourly quota is exhausted, Tapyr waits for the reset. Over a secondary limit without a `Retry-After` header, it waits for one minute, then longer and longer, as GitHub asks.
- GitHub also limits the CPU time of the requests (90 seconds a minute) and may apply undisclosed limits, which cannot be declared.

With the defaults, 20 repositories spend about 250 requests an hour: one per repository every 5 minutes, one for the list, and a few retries. The quota, less the 10% kept for retries, is enough for about 350 repositories at 5 minutes; beyond, Tapyr stretches the intervals to fit.

## Simulator

```sh
tapyr sim --provider github --listen 127.0.0.1:8090
```

8090 is the port of the simulator under `tapyr sim --all --listen-base 127.0.0.1:8081` (`portOffset: 9`). A synthetic user with 6 repositories: 4 of the organization `example-org` (one without workflows, one archived) and 2 of their own (one fork). Three workflows run in turn, one every 20 minutes. It accepts the token `sim-github-token`, enforces the limits, sends the quota headers and answers 403 over a limit, as GitHub does.

Known gaps of the simulator: its hourly window is aligned on the clock, it sends the reset header as seconds until the reset (the API sends an epoch, Tapyr reads both), and the values of `GET /rate_limit` are not those of the enforced quota.

| Scenario | Effect |
|---|---|
| `default` | No fault |
| `quota-tight` | A quota of 60 requests an hour, another client spending 20 of them |
| `hour-burst` | At 1h30, another client spends the whole quota: 403 until the reset at 2h |
| `bad-day` | From 1h, slow responses (p50 800 ms, p99 5 s) for an hour; from 2h, 30% of the workflow runs requests answer 403 with requests left (a missing permission) for 30 minutes; from 3h, 30% of 502 for 30 minutes; at 4h, a 10-minute outage |

## Dashboard

`dashboards/github.json` (Grafana, Prometheus data source, repository variable): workflows failing, the last run of every workflow and its duration, open issues, stars, the time since the last push, the hourly quota (limit, used by Tapyr and by others) and every rate limit of the user.

## Known caveats

- Simulator-validated only (see above).
- A workflow without a run among the last 100 of the default branch has no metrics until its next run: a monthly workflow in a busy repository, for example. Its series are withdrawn, not set to 0.
- Runs triggered by a tag or a pull request have another branch and are not collected.
- The duration goes from the start of the last attempt to the last update of the run. It includes the time jobs wait for a runner.
- Private repositories appear by name in the `repository` label.
- GitHub Enterprise Server should work with `baseURL: https://<host>/api/v3`, not tested: its rate limits are off by default, and an old version may refuse the API version the package asks for.
