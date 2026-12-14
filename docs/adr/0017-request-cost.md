# ADR 0017 - Request cost: a fixed cost per endpoint on quota limits, added when a package needs it

- Status: accepted
- Date: 2026-12-09

## Context

A `quota` limit counts one unit per granted request ([04](../spec/04-budget-engine.md)). Some APIs count something else: points that depend on the query, units that depend on the method, credits. The [engine gaps](../provider-ideas.md#engine-gaps) list "request cost" as one of four missing mechanisms, and the [roadmap](../roadmap.md) asked for a decision before the configuration format is frozen.

The APIs that motivated it, checked against their documentation in December 2026:

| API | What is counted | Cost known before sending | What Tapyr needs |
|---|---|---|---|
| GitHub GraphQL | 5000 points per hour per user; the cost of a query grows with the connections it asks for | No: returned in the response (`rateLimit.cost`), and the `x-ratelimit-*` headers are in points | A variable cost |
| YouTube Data API | 10,000 units per day; 1 per list call, 100 per search | Yes: fixed per method | A fixed cost per endpoint |
| Shodan | Query credits for search pages; host lookups are free | Yes: fixed per endpoint | Nothing: a quota limited to the search endpoint with `appliesTo` counts one credit per page |
| RIPE Atlas | Credits spent by scheduling measurements | Yes | Nothing: scheduling a measurement is a write, and Tapyr is read-only |
| AWS Cost Explorer | Every request billed at the same price | Yes: uniform | Nothing: a quota in requests is enough (and SigV4 signing is not a declared auth) |

Only GitHub GraphQL needs a variable cost; only quotas in "units" in the Google style need a fixed cost per endpoint. None of these APIs is a built-in package or the subject of an open issue, and the next packages ([#172](https://github.com/Kentrow/tapyr/issues/172), [#173](https://github.com/Kentrow/tapyr/issues/173), [#174](https://github.com/Kentrow/tapyr/issues/174)) count requests.

An API that counts points can be declared today, with a known flaw: `max` in points and `sync.remainingHeader` on the provider's header, which is in points. Tapyr counts one unit per request, the provider subtracts the real cost, and header sync files the difference under external consumption. The remaining budget is right after every response (`min(U - c, r_obs)`), but `tapyr_budget_external_usage` shows Tapyr's own spending, the planner projects it as another client's to the reset and stretches the wrong way, and a burst between two responses can overshoot by the cost it did not count, the 429 then counting as unexpected.

## Decision

1. **The cost of a request belongs to the quota limit, not to the job or the template.** The same request can cost 100 units of a daily quota and one token of a rate limit. A limit without a cost keeps counting one unit per request.

2. **Its shape, when it is implemented, is a list of `appliesTo` filters with a number of units:**

   ```yaml
   - name: daily-units
     kind: quota
     max: 10000
     window: { period: day, timezone: America/Los_Angeles }
     costs:                       # optional; any other request costs 1
       - endpoints: ["/search"]   # the filters of appliesTo: endpoints, methods, requestsWithVar
         units: 100
   ```

   The first matching entry gives the cost. `max`, the used count, the remaining budget, the share (`budget.share`) and the retry reserve are all in units of the limit; header sync already reads them in the provider's unit. The engine reserves `units` instead of 1, the planner multiplies calls by their cost, and the enforcer of the simulator charges the same units, so one definition still drives both consumers. The ledger needs no change: it already stores counts.

3. **It is implemented with the first package that needs it**, not before: the field is optional and defaults to the current behavior, so adding it to `tapyr/v1beta1` or to a later minor version of the format breaks no file. It is not a blocker of the format review before 1.0.

4. **A cost settled from the response (a variable cost) is not supported.** It is reconsidered only with an accepted package that needs it, such as GitHub GraphQL, and together with the quota sync from expressions of the [engine gaps](../provider-ideas.md#engine-gaps); it would extend an entry of `costs` (an estimate in `units`, an expression for the actual cost), without changing decision 1 or 2.

5. **The workaround above is documented** in [04](../spec/04-budget-engine.md#request-cost), with its flaws, for APIs tried before a cost exists.

## Alternatives considered

- **Do nothing and keep the workaround.** No code, and the remaining budget is right after each response. Rejected as the answer for catalog packages: the external usage metric is wrong, the planner mistakes Tapyr for another client, and bursts can overshoot. Kept as a documented workaround.
- **Implement the fixed cost now, for v0.9.** Small (an S or M change), but nothing in the catalog or the open issues would use it, and an optional field can be added later without a break. Rejected to keep the engine and the format as small as their users need.
- **A cost on the job or the template.** Simpler to write for one request, but a request contributes to several limits with different units, and the same endpoint is called by several jobs. Rejected.
- **A cost settled from the response.** Reserve an estimate, then correct the count with the cost read from the body (`data.rateLimit.cost`) or a header. It covers GitHub GraphQL exactly, but the engine would receive a cost computed by the executor from the body (its `Outcome` carries the headers only), the planner would learn a median cost per job, the simulator would compute costs, and an estimate below the real cost spends beyond Tapyr's share until it is corrected. Deferred (decision 4).
- **A cost computed before sending, by a CEL expression on the request.** Exact when the vendor's formula is known, but GitHub's depends on the `first` and `last` arguments of every nested connection, is not a stable contract, and no other API publishes one. Rejected.

## Consequences

- No engine change before the format review; the roadmap no longer lists the request cost among its blockers.
- A package that needs a fixed cost per endpoint starts with an issue that implements decision 2: the engine and the enforcer, the planner, the property tests with costs, a `tapyr provider lint` rule (a cost above `max` makes the quota unusable), the schema and the spec.
- APIs with a variable cost stay out of the catalog until decision 4 is revisited.
- Sources: [GitHub GraphQL rate limits](https://docs.github.com/en/graphql/overview/rate-limits-and-query-limits-for-the-graphql-api), [YouTube Data API quota costs](https://developers.google.com/youtube/v3/determine_quota_cost), [Shodan credit types](https://help.shodan.io/the-basics/credit-types-explained), [RIPE Atlas credits](https://atlas.ripe.net/docs/getting-started/credits/).
