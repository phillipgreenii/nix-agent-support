# pg-desk focus - a finished item's bead is still open

## What it means

At least one plan row whose source is terminal (a merged or closed PR, a done issue) still has an open, unclaimed focus bead for over an hour (`pg-desk-focus-terminal-source-bead-open`, warning). Nothing closed the bead when its source finished.

## Where to check

- `pg-desk doctor` prints the divergence counts by kind.
- The router's closed-listener binding and the mode of the role that closes focus beads.

## Possible causes

- The issue-closed listener is missing.
- The decider role is still in plan mode.

## Resolution

Bind the closed listener or switch the role to apply mode, or close the bead by hand. The alert resolves once no finished item has an open bead.
