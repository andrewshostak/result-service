# Future work: reconciling match result status across multiple providers

## Where

`internal/app/match/result_checker.go` (`ResultCheckerService.CheckProviderMatchResult`),
`internal/app/match/match.go` (`MatchService.scheduleProviderMatches`), and `models.Match.ResultStatus`
(`NotScheduled`, `Scheduled`, `APIError`, `SchedulingError`, `Cancelled`, `Received`).

## The issue

`Match.ResultStatus` was designed when a match had exactly one provider checking it, so "the
provider had an API error" and "the match had an API error" were the same event. Now that a match
can have several independent providers (`MatchProvider`s, each with its own `ProviderMatch` row and
its own Cloud Task retry chain), that assumption is wrong in two ways:

1. **Conflated concerns.** The enum mixes three different things that should live at different
   levels:
   - *Domain fact* - did the match happen, and what's the score (or was it genuinely cancelled, per
     the provider's own data)?
   - *System admission* - have we given up trying to determine the result?
   - *Operational noise* - is *this one provider's* check currently failing (API error, scheduling
     error, exhausted retries)? This is inherently per-provider, not per-match.

   Today, operational noise from any single provider (`APIError`, `SchedulingError`, `Cancelled` on
   a not-found/unexpected-status provider match) is written straight onto the shared `Match` row.

2. **Unguarded concurrent writes.** Every provider's check runs independently and can finish in any
   order. If provider A successfully resolves the match (writes `Received`) and provider B's check
   fails moments later, B's handler unconditionally overwrites `Match.ResultStatus` back to
   `APIError`, clobbering A's final result. `canCheckResult` guards against *re-entering* a
   finished match on the next scheduled check, but it reads the status once at the start of the
   request - it doesn't protect the write at the end against another provider's write that landed
   in between.

There's a second, distinct problem worth keeping separate: two providers could legitimately
*disagree* (different score, different status) for the same match. That's not a concurrency bug to
fix with locking - it's a trust/precedence question (which provider's data do we believe) that
needs an explicit policy, not just a race fix.

## Why it's not fixed yet

`cmd/server/main.go` currently wires only one active `MatchProvider`
(`fotmobscrapingmatch.NewService(...)`) - the old `fotmob` API provider is broken and intentionally
left out of `matchProviders` for now. With a single provider there is no second writer, so the race
described above cannot happen in practice. Fixing the underlying model is a bigger change (new
`Match` states, a reconciliation step, a DB migration) that isn't worth doing until the old provider
(or a new one) is reinstated and this becomes reachable again. **Don't add a second entry to
`matchProviders` in `main.go` before this is addressed.**

## How to fix it

Split `Match`'s state into just the domain fact + system admission (e.g. `pending`, `resolved`
with a score, `cancelled` per provider data, `gave_up` once every provider has exhausted its
retries). Drop `APIError`/`SchedulingError` from `Match` entirely - that bookkeeping already exists
at the right granularity on `ProviderMatch`/`check_result_tasks`, it just shouldn't bubble up.

No provider's check handler writes `Match` directly anymore. Each handler only ever updates its own
`ProviderMatch` row (no contention there - each row has exactly one writer, its own retry chain).
After saving that row, it calls a new `reconcileMatch(ctx, matchID)`:

1. Load every `ProviderMatch` for `matchID`.
2. Any of them `Finished`? -> `Match` becomes `resolved` with that provider's score (first to
   resolve wins, or apply a priority order between providers if they can disagree - that's the
   trust-policy question from above, decided separately from this mechanism).
3. Every one of them exhausted/given up? -> `Match` becomes `gave_up`.
4. Otherwise -> leave `Match` as `pending`, nothing to write.

The write in step 2/3 is a conditional update (`WHERE result_status NOT IN ('resolved',
'cancelled', 'gave_up')`, reporting whether a row actually changed - same `RowsAffected` pattern
already used in `Delete` and the subscription update in `internal/adapters/repository`). That
makes `reconcileMatch` safe to call concurrently from multiple providers' handlers: whoever's write
lands first wins, the rest no-op instead of overwriting it.

This needs no scheduled job of its own - it's just an extra call inline in the same request that
already updated a `ProviderMatch`. The one gap: if a provider's task chain dies silently without
ever reaching a terminal state (stuck queue, unhandled panic), nothing triggers `reconcileMatch`
for that match again, and it can stay `pending` forever even though every other provider already
gave up. A periodic sweep (find `pending` matches past a reasonable deadline and re-run
`reconcileMatch` for them) is the suggested safety net for that case - the only piece of this that
actually needs a schedule.
