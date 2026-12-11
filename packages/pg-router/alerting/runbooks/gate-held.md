# pg-router resource held below best with a role blocked (by resource)

## What it means

a pg-router resource has been below its best level for over 30 minutes with a registration blocked on it.

pg*router_resource_level has stayed above 0 for over 30 minutes for the resource in this alert's resource label (a git_auth*\* resource whose pg_router_resource_reading is under 7200 s is reported by pg-router-git-auth-expiring instead), and pg_router_requirement_blocked_seconds_total kept increasing for it, so at least one registration is held back by that resource and dispatch is stalled for it.

## Where to check

- Inspect it with pg-router level list (level, source, owner, age) and pg-router explain <role> for a blocked role.
- A sensor reading is cleared by fixing the shortage it reports; an operator override is cleared with pg-router level clear <resource>, and a router pause with pg-router resume.

## Possible causes

- The condition above held for the rule's `for` window; the first check names the usual cause.

## Resolution

Remove the cause found above. The alert resolves on its own once the condition stops holding.
