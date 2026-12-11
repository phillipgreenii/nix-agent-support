# pg-desk focus - a selected item's bead is held

## What it means

At least one item in the current focus plan has a held focus bead (deferred, marker struck or unassigned) although its source is not terminal, for over 30 minutes (`pg-desk-focus-divergence-selected-held`, warning). The plan and the bead disagree.

## Where to check

- `pg-desk focus show` lists the plan rows and their bead state.
- `pg-desk doctor` prints the divergence counts by kind.

## Possible causes

- The operator held the bead by hand while the item stayed selected.
- The decider released the item's bead but the plan row was not updated.

## Resolution

Re-select the item with `pg-desk focus select`, or release the bead. The alert resolves once no selected item has a held bead.
