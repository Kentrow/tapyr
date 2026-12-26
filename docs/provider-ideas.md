# Provider ideas

Candidate provider packages, with the rate-limit pattern each one would exercise. Networks are the first use case of Tapyr, not its boundary ([ADR 0011](adr/0011-provider-ecosystem.md)): any metric-oriented API whose quota is worth planning can become a package.

This is a pool of ideas, not a commitment, and contributions are welcome: read [Provider packages](providers.md) first. The limits below were gathered from public documentation in November 2026: **verify them before writing a package**, and cite their sources in the package. A provider that needs one of the [engine gaps](#engine-gaps) starts with an issue, since the engine changes first.

## Network and SD-WAN (first use case)

Juniper Mist and Cisco ThousandEyes, ideas of this page, are built-in packages since v0.3.0: [`juniper-mist`](../providers/juniper-mist/README.md) and [`cisco-thousandeyes`](../providers/cisco-thousandeyes/README.md). UniFi Site Manager is one too: [`unifi-site-manager`](../providers/unifi-site-manager/README.md).

| Provider | Metrics of interest | Limit pattern | Notes |
|---|---|---|---|
| VeloCloud Orchestrator | SD-WAN links, QoE, failovers | Verify | |
| Peplink InControl2, Cradlepoint NetCloud | 4G/5G routers, signal, data usage | Verify | Same family as Teltonika |
| EfficientIP SOLIDserver, Infoblox | DHCP scope usage, subnet saturation, DNS health | Verify (often on-prem, per-appliance) | High-value, rarely exposed metrics |
| Aruba Central (new, GreenLake) | Same as classic | Verify | Planned separately from `aruba-central-classic` |

## Security and reputation

| Provider | Metrics of interest | Limit pattern | Notes |
|---|---|---|---|
| VirusTotal | Reputation of own IPs/domains | Three simultaneous quotas: per minute, per day (reset 00:00 UTC), per month (reset 00:00 UTC on the 1st); v2 signals exhaustion with 204, v3 with 429 | Fits as it is; v2 declares `statuses: [204, 429]` |
| Shodan | Exposure of own IP ranges | Monthly query credits, spent by search pages; host lookups are free | A quota limited to the search endpoint by `appliesTo` counts the credits ([ADR 0017](adr/0017-request-cost.md)) |
| AbuseIPDB | Reports on own IPs | Daily checks quota | |

## Internet measurement

| Provider | Metrics of interest | Limit pattern | Notes |
|---|---|---|---|
| RIPE Atlas | Latency, traceroutes, DNS from probes | Credits spent by scheduling measurements, daily spending cap | Reading results only: scheduling a measurement is a write, which Tapyr never sends |
| RIPEstat, PeeringDB, Cloudflare Radar | Prefix visibility, routing, Internet health | Fair-use or per-minute limits, verify | |

## Cloud, costs and AI

| Provider | Metrics of interest | Limit pattern | Notes |
|---|---|---|---|
| AWS Cost Explorer | Spend by service, account, tag | Each request is billed, at the same price | A quota in requests is enough; SigV4 signing is not a declared auth |
| Microsoft Graph, Azure Resource Graph | Intune compliance, Entra sign-ins, resources | Throttling with `Retry-After`, per-tenant and per-app limits | |
| OVHcloud, Scaleway | Consumption, invoices, quotas | Verify | |
| LLM usage APIs (OpenAI, Anthropic admin APIs, LiteLLM) | Tokens, spend per key or team | Verify | Very topical |

## Developer and SaaS

| Provider | Metrics of interest | Limit pattern | Notes |
|---|---|---|---|
| GitHub (more than the [`github`](../providers/github/README.md) package) | Pull requests, security alerts, self-hosted runners | REST hourly budget; GraphQL points budget with variable cost per query (returned in the response) | GraphQL needs a cost settled from the response, not supported ([ADR 0017](adr/0017-request-cost.md)) |
| GitLab | Pipeline durations, runner queues | Per-user and per-IP limits, verify | |
| Okta, Entra ID | Failed sign-ins, MFA | Per-endpoint limits with `X-Rate-Limit-*` headers | |

## Energy, home, sport (homelab showcase)

| Provider | Metrics of interest | Limit pattern | Notes |
|---|---|---|---|
| Enphase | Solar production, consumption | Free plan: 10 hits/min and 1000 hits/month | Tight monthly quota |
| SolarEdge | Solar production | 300 requests/day | Tight daily quota |
| Netatmo | Weather, indoor air quality | Per-user and per-app limits, verify | |
| OpenWeatherMap | Weather | Per-minute and monthly limits depending on plan, verify | |
| Strava | Activities, training load | Read: 100 per 15 min (reset at :00, :15, :30, :45) and 1000 per day (reset at midnight UTC); both values packed in one header (`X-ReadRateLimit-Usage: 15min,daily`) | Not a fit, checked 2026-11-27: API access needs a paid Strava subscription since June 2026, and the [API Policy](https://www.strava.com/legal/api_policy) caps caching at seven days and forbids accumulating Strava data, which a metrics store does. A package was written and withdrawn before release. |

## Engine gaps

Most of the APIs above fit the configuration model as it is: rate, concurrency, calendar and rolling quota windows, scopes, header sync and `Retry-After` ([`04-budget-engine.md`](spec/04-budget-engine.md)). Two mechanisms are missing. Their shape is decided, and each one is added with the first package that needs it:

| Gap | Today | Needed by |
|---|---|---|
| Request cost | A quota counts one unit per request; [ADR 0017](adr/0017-request-cost.md) decides a fixed cost per endpoint, added with the first package that needs it, and leaves out a cost settled from the response | Quotas in units per method (YouTube Data API); a variable cost: GitHub GraphQL (points per query, returned in the response) |
| Quota sync from expressions | The limit, the remaining and the reset come from one header each, as a number; [ADR 0018](adr/0018-engine-gaps.md) decides CEL expressions in their place | Several values packed in one header (Cloudflare, the IETF `RateLimit` draft), resets as a duration or a timestamp (OpenAI, Claude), APIs that report their quota in the body |

Three patterns look like gaps and are not:

- **Windows of any duration** (5 or 15 minutes): a rolling window of that duration never exceeds a fixed one ([`04-budget-engine.md`](spec/04-budget-engine.md#quota---rolling-window)).
- **Rate limiting signaled by another status, a header or the body** (GitHub answers 403, Cato Networks 200 with an error): `errors.rateLimited.statuses` and `errors.rateLimited.when` ([`04-budget-engine.md`](spec/04-budget-engine.md#429-handling)).
- **Windows that start at the first request** (ThousandEyes), when the API sends a reset header: every response sets the end of the window to the provider's ([`04-budget-engine.md`](spec/04-budget-engine.md#header-sync), Header sync). They would be one for an API that sends none.

## Sources

- Strava rate limits: https://developers.strava.com/docs/rate-limits/
- VirusTotal consumption quotas: https://docs.virustotal.com/docs/consumption-quotas-handled
- Enphase developer plans: https://developer-v4.enphase.com/developer-plans
- SolarEdge daily limit (as documented by Home Assistant): https://www.home-assistant.io/integrations/solaredge
