# pg-desk PR hydrate stage is dead

## What it means

`pg_router_throughput_total{role="pr-change"}` increased in the last hour while `pg_desk_hydrations_total{type="pr"}` did not, held for 15 minutes (`pg-desk-pr-hydrate-dead-man`, warning): the pr-change role is dispatched but its hydrate stage never ran. An own-origin skip (an annotation write by the decider itself coming back through the annotation feed) is a dispatch without a hydration, which is safe only because each skip follows a run that hydrated the PR. The rule is suppressed while a router pause is active, and while the hydrations counter has fewer than 50 samples in the hour (the host was asleep and pg-desk was scraped too sparsely to prove the counter flat); a missing counter still fires.

## Where to check

- Run the composed command by hand in plan mode for one PR.
- The role definition and the lock directory of the pr-change role.

## Possible causes

- The role definition no longer runs the hydrate stage.
- A stale lock prevents the stage from running.

## Resolution

Fix the role definition or clear the stale lock. The alert resolves once the hydrations counter increases again or the role stops being dispatched.
