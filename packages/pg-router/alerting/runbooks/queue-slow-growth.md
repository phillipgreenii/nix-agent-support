# pg-router queue is slowly growing (arrivals outpace completions, by type)

## What it means

pg-router type <type> receives events faster than it completes them.

Over the last 6 hours more than 1.5 times as many events of type <type> arrived (increase of pg_router_enqueued_total, less the events the queue retired unconsumed, increase of pg_router_unconsumed_expired_total, so an event the queue retired and its source re-emitted counts once) as were completed (increase of pg_router_throughput_total), at least 6 arrived, and a backlog of 5 or more has not drained once in the last hour -- the consumer is working but is not keeping up, so the queue keeps lengthening.

## Where to check

- Check `pg-router status` for the role that binds this type, compare the arrival and completion rates on the pg-router dashboard, and decide whether the lane needs more capacity, fewer arrivals or a smaller backlog.

## Possible causes

- This is the rate-based signal for a queue that is processing correctly yet falling behind (the lane's single consumer or its pool is too slow for the arrival rate); it is not an idle-consumer alert (that is pg-router-queue-stalled) and not a rise that is large against a small backlog (that is pg-router-queue-depth-growing).
- The two are complementary, by operator ruling: pg-router-queue-depth-growing compares the rise with the backlog and so does not fire on a large standing backlog (about 200 or more events at 113 events an hour), while this rule has no ratio against the backlog and does fire there, so both can fire for the same lane.
- A laptop sleep needs an hour of fresh scrapes before this can fire again.

## Resolution

Remove the cause found above. The alert resolves on its own once the condition stops holding and `keep_firing_for` (1h) has passed.
