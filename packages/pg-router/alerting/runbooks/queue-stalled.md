# pg-router queue is stalled (by type)

## What it means

pg-router queue for type <type> has a backlog but nothing is processing it.

pg_router_queue_depth for type <type> stayed above 0 on every scrape of a 10 minute window while the role bound to that type had no dispatch running in it (pg_router_listener_in_flight on 6 consecutive scrapes; a declined attempt is in flight for a second or two and does not count) and completed none, and the role's pg_router_listener_pending was above 0 on every scrape of the window (a depth made only of settled, retained events is not a backlog), and that held for another 5 minutes -- events are waiting and the consumer is idle.

## Where to check

- Check `pg-router status` for the role that binds this type: a decline backoff (a ccpool pool at capacity, an unavailable handler), a handler that fails at launch, or a role that is disabled or excluded.
- A daemon restart is covered only by the 10 minute window: the new daemon holds no offer until its first dispatch pass re-offers a session the restart left running, so check whether the daemon restarted shortly before this fired.

## Possible causes

- A dispatch that is running, however long, is not stalled and does not fire this.
- A paused role (a requirement it declares failing, or an operator pause of that role) suppresses it for that role only (pg-router-gate-held covers a long hold), and so does a role whose dispatches the ccpool handler declined under reason usage-limit within the window (the account's Claude usage window is exhausted, an external limit and not a defect, operator ruling 2026-10-14; the handler reports it under its own reason instead of at-capacity, pg_router_failures_total with class=declined and reason=usage-limit, and the page returns once those declines have been absent for the 10 minute window while the backlog is still unprocessed, so a stall that outlasts the window reset still pages), and so does a laptop sleep, which needs 10 minutes of fresh scrapes before the condition can hold.

## Resolution

Remove the cause found above. The alert resolves on its own once the condition stops holding and `keep_firing_for` (10m) has passed.
