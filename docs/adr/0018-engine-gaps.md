# ADR 0018 - Remaining engine gaps: rate limiting recognized by an expression, quota sync from expressions later, no new window

- Status: accepted
- Date: 2026-12-26

## Context

The [engine gaps](../provider-ideas.md#engine-gaps) listed three mechanisms next to the request cost ([ADR 0017](0017-request-cost.md)): quota windows aligned on any duration, quota sync from expressions, and rate limiting signaled other than by a status. The [roadmap](../roadmap.md) asked for a decision on each before the configuration format is frozen. They were checked against the engine and the documentation of the APIs in December 2026.

**Windows of any duration.** A fixed window is a calendar period, but a rolling window takes any duration from one minute. A client that never exceeds 100 requests over any 15 minutes does not exceed them between :00 and :15 either. Against a simulated API with windows aligned on :00, :15, :30 and :45, 328,872 requests of `critical` jobs over 40 random days got no refusal. The cost shows after a burst that empties the quota just before a reset: the rolling window waits for the burst to age, up to one window more than the API asks.

**Quota sync.** The engine reads one number per header. Cloudflare sends `Ratelimit: "default";r=50;t=30` (the IETF draft), OpenAI a reset such as `6m0s`, Claude a reset as a timestamp. These are ignored like a missing header: Tapyr still counts its own requests, and only misses the other clients of the same quota.

**Rate limiting.** `errors.rateLimited.statuses` takes any status, a 204 included, so an API with a dedicated status is not a gap. An API that reuses a status is one:

| API | Response over the limit | What Tapyr does without this ADR |
|---|---|---|
| Cato Networks (GraphQL) | 200 with an `errors` list ("rate limit for operation: ...") | Counts a success: no penalty, no retry, and a job that fails on its mapping or returns no item without an error |
| GitHub REST | 403 or 429; a 403 is also a missing permission | A client error: the run fails without a penalty. With `statuses: [403, 429]`, a missing permission is retried and its cause hidden |

## Decision

1. **`errors.rateLimited.when` is added now**, a CEL expression returning a bool, with the variables `response` and `now`:

   ```yaml
   errors:
     rateLimited:
       when: >-
         response.body.?errors.orValue([])
         .exists(e, e.message.contains("rate limit"))
       defaultPenalty: 5s
   ```

   - A response is rate limited when its status is in `statuses` (429 by default) **or** `when` is true. As before, this comes before `authFailed` and `retryable`.
   - An expression that fails (a field absent from the body, for example) counts as false: the response follows its status. `response.body` is null when the body is empty or not JSON.
   - Penalties, retries and metrics do not change.
   - The budget engine evaluates no CEL: the executor passes it the verdict with the outcome of the request.
   - Token and login requests are recognized by `statuses` only: their body belongs to the authenticator.
   - The simulator answers over the limit the way the API does, declared in `sim/sim.yaml` (`rateLimited`: status, body, with or without `Retry-After`).

   Its first user is a `github` package.

2. **Quota sync from expressions keeps this shape, implemented with the first package that needs it:** three optional expressions in `sync`, each in place of the header of the same name.

   ```yaml
   sync:
     remaining: int(response.headers.ratelimit[0].split("r=")[1].split(";")[0])
     reset: duration(response.headers.ratelimit[0].split("t=")[1] + "s")
   ```

   `limit` and `remaining` return a number, `reset` a duration or a timestamp. An expression that fails counts as a missing header.

3. **No window is added.** `window: { rolling: 15m }` is the documented answer for a window of any duration ([04](../spec/04-budget-engine.md#quota---rolling-window)). If a package ever needs to resume exactly at the reset, the shape is `window: { every: 15m }`.

4. All three are optional fields: adding one to `tapyr/v1beta1` or later breaks no file, so none blocks the format review.

## Alternatives considered

- **Stop at the decision for `when`, as for the request cost.** A cost counted wrong shows in a metric; a rate-limited response taken for a success loses data without a sign. Rejected.
- **Declare a list of matchers (status, header, body path) instead of an expression.** No CEL to write, but a second small language to design for each case (equal, contains, exists in a list), next to one the packages already use everywhere. Rejected.
- **`when` replaces `statuses`.** One rule instead of two, but every package with an expression would have to repeat the 429. Rejected.
- **`when` for `authFailed` and `retryable` too.** Symmetric, without a user today. The same shape can be added later. Deferred.
- **Native support of the IETF `RateLimit` headers.** Shorter to declare for Cloudflare, but the text is still a draft whose syntax changed between versions, and the other formats would remain. Rejected.
- **`period: hour` with a reset header for a 15-minute window.** The engine follows the resets of the API exactly, but `tapyr plan`, offline, believes in a window of an hour and stretches the jobs four times too much. Not recommended.

## Consequences

- APIs that answer 200 or 403 over a limit can be declared, and a missing permission keeps its real error.
- The status of a request in the self-metrics stays the HTTP one: a rate-limited 200 shows as status 200 with the class `rate_limited`.
- A `when` that never matches is silent by nature. A package that declares one covers it with a scenario of its simulator.
- The engine gaps are all decided: the roadmap moves on to the format review.
