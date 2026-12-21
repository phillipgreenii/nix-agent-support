# pg-desk focus rows have waited too long for their bead

## What it means

The oldest focus row that is selected, live and has no bead (`reason=unminted`) has waited over 1800 seconds for 10 minutes while the PR lane is in apply mode (`pg-desk-focus-pending-beads-age`, warning). The decider role that mints focus beads is unbound, still in plan mode, or failing. A held `issue-decider` level requirement in the last 30 minutes exempts the rule: no poll ran, so no change event reached the decider.

## Where to check

- `pg-desk doctor` prints the focus block with the pending rows.
- The router's focus role binding and mode in the pg-router configuration.
- The pg-router role alerts for the decider role.

## Possible causes

- The focus role is not bound to the change feed.
- The role is still in plan mode, so it plans but mints nothing.
- The decider fails on the row (see the role's run record).

## Resolution

Bind the role, switch it to apply mode, or fix the decider failure. The alert resolves once no selected row has waited longer than the bound.
