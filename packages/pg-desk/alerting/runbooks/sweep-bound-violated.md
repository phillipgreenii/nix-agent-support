# pg-desk sweep sizing bound is violated

## What it means

`pg_desk_sweep_bound_violated` has read 1 for a type and tier for over 15 minutes (`pg-desk-sweep-bound-violated`, warning): `active_count / sweep.max_per_poll x poll_interval` exceeds the tier's age (`sweep.max_age` for the remote tier, `sweep.reconcile_age` for the local tier), so the sweep falls behind and some active entities go longer than that age between refreshes. Only types with an age sweep carry the series; the issue type has none for the remote tier.

## Where to check

- `pg-desk doctor --router-config <path>` prints the sweep inputs and the verdict per type and tier.
- The `type` and `tier` labels of the alert name which sweep is undersized.

## Possible causes

- The number of active entities grew past what `sweep.max_per_poll` covers in one age.
- The poll interval was lengthened.
- The configured age was shortened.

## Resolution

Raise `sweep.max_per_poll`, lengthen the age, or shorten the poll interval so the bound holds again. The alert resolves once the verdict reads 0 for the type and tier.
