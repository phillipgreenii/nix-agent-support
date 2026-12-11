# pg-desk focus - a removed item's bead is still claimable

## What it means

At least one item removed from the plan (annotation none or absent) still has an open, unclaimed focus bead for over an hour (`pg-desk-focus-divergence-rm-claimable`, warning), so a worker can claim work the operator dropped. The decider's hold did not run.

## Where to check

- `pg-desk doctor` prints the divergence counts by kind.
- The router's focus role binding and mode.

## Possible causes

- The focus role is unbound or in plan mode, so it never holds the bead of a removed item.
- The decider failed on the row.

## Resolution

Fix the focus role binding or mode, then let the decider run; hold the bead by hand if a worker is about to claim it. The alert resolves once every removed item's bead is held.
