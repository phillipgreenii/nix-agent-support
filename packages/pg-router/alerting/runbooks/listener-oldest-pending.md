# pg-router listener has had work pending a long time (by role)

## What it means

a pg-router listener has had an item pending for over 4 hours.

pg_router_listener_oldest_pending_age_seconds, the age of the oldest item still pending for a role's listener, stayed above 4 hours (14400 s) for 30 minutes for at least one role (the role label is on the alert).

## Where to check

- Check `pg-router status` for the role's queue and busy declines, and the role's handler pool, for what the item is waiting on.

## Possible causes

- The threshold is 1.8 times the highest oldest-pending age of any healthy role over about three days of local data (7994 s) and below the one real backlog seen in that window (21737 s).

## Resolution

Remove the cause found above. The alert resolves on its own once the condition stops holding.
