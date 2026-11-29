# Known issue: race condition in `SubscriptionService.Delete`

## Where

`internal/app/subscription/subscription.go`, `Delete` method - the `subscriptionRepository.List`
call followed by the `hasOtherSubscriptions` branch.

## The issue

To make the "last subscriber" cleanup path resumable after a partial failure (so a retry can
still find the subscription if deleting the Cloud Task or the match fails), `Delete` lists all
subscriptions for the match *before* deleting the current one, then branches:

- other subscriptions exist -> delete just this one row
- none exist -> clean up the Cloud Task(s) and delete the match (which cascades the subscription
  away too)

This "list, then decide" sequence is not atomic. If two subscriptions of the *same* match are
deleted concurrently, both requests can list before either delete commits, so both see each
other's row and both take the "other subscriptions exist" branch - each deletes only its own row
and returns. The match ends up with zero subscriptions, but neither request ever reached the
cleanup branch: the match row, its `check_result_task` row, and the real Cloud Tasks task are
left orphaned with nothing left to retry against.

The old code (which deleted the subscription first, then listed) didn't have this failure mode,
but it had a different race (both requests could decide they're "last" and both attempt cleanup).
That race was lower-impact: the second cleanup attempt just found nothing to clean up.

## Why it's not fixed yet

This only matters if the same match can have multiple subscriptions deleted concurrently. The
current application is the only caller and doesn't do that, so the race is not currently
reachable. Documented here instead of fixed so it isn't forgotten before the application (or a
second caller) grows into something where this can actually happen.

## How to fix it

Wrap the decision in a short, DB-only transaction using `SELECT ... FOR UPDATE` to lock all of the
match's subscription rows before deciding - there's already a precedent for this pattern in
`AliasRepository.SaveInTrx` (`internal/adapters/repository/alias.go`):

1. Begin a transaction.
2. `SELECT ... FOR UPDATE` all subscriptions for the match - this blocks any other concurrent
   delete for the *same* match until this transaction commits.
3. Decide whether other subscriptions exist (excluding this one).
4. If others exist: delete this subscription inside the same transaction, then commit. Done.
5. If this is the last one: delete nothing here, just commit (releasing the lock). Then, outside
   the transaction, run the existing Cloud Task cleanup + `matchRepository.Delete` exactly as
   today, unchanged - the subscription still only disappears via cascade at the end.

This keeps the transaction limited to DB statements only (never spanning the Cloud Tasks call),
fixes the race, and preserves resumability - the two concurrent requests from the earlier example
now serialize on the lock, so whichever runs second correctly observes that the other's row is
already gone.

A `pg_advisory_lock` keyed on the match ID was also considered, but rejected: advisory locks are
session-scoped, not transaction-scoped, so acquiring and releasing one safely requires manually
pinning a single connection from the pool for the whole critical section. A GORM transaction
already does that automatically and releases the lock on commit or rollback, even on panic.
