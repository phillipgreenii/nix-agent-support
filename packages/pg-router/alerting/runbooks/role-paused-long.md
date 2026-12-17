# pg-router role has been paused for 4 hours (by role)

## What it means

a pg-router role has been paused for over 4 hours.

pg_router_role_paused has been 1 for over 4 hours for the role in this alert's role label: its requirements fail, or the operator paused the router.

A pause held only by the claude*5h pace clause is designed usage gating (the Claude usage window is 5 hours, so the pace level can stay below OK for more than 4 hours). The rule does not fire for it until it has lasted 10 hours, so a stuck claude sensor still pages. A pause on any other resource (disk, git_auth*\*, network), or an operator pause, fires after 4 hours even while claude_5h is also below OK.

To tell a usage-gate pause from another one, run `pg-router explain <role>` and `pg-router level list`: if claude_5h is the only unmet resource it is usage gating, so wait for the window to pass. In Prometheus, `sum by (resource)(increase(pg_router_requirement_blocked_seconds_total{role="<role>"}[10m]))` lists the resources that blocked the role; any resource other than claude_5h is the one to fix.

## Where to check

- Inspect it with pg-router explain <role> and pg-router level list; resume an operator pause with pg-router resume.

## Possible causes

- The condition above held for the rule's `for` window; the first check names the usual cause.

## Resolution

Remove the cause found above. The alert resolves on its own once the condition stops holding and `keep_firing_for` (15m) has passed.
