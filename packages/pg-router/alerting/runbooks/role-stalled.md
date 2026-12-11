# pg-router role is stalled (by role)

## What it means

pg-router role <role> has made no progress for over 30 minutes and its last offers keep failing.

pg_router_role_last_progress_age_seconds for role <role> stayed above 30 minutes (1800 s, max over 15 minutes so an in-flight 0 does not reset it) while pg_router_role_unsuccessful_since_progress is 5 or more, and the role had a failing offer in the last hour (pg_router_failures_total, class declined or handler-error, rose, not counting the neutral reasons origin-unavailable and skipped-\*, which are no fault and do not keep this alert alive).

## Where to check

- Progress is an accepted offer with no handler error, or with a budget-stop, usage-limit or triager error (the role did run); the unsuccessful count is handler errors and exit-9 declines of kind fault (a ccpool session that failed before it was ready, launch-failed).
- Check `pg-router status` for the role, the handler's error text in events.jsonl, and `ccpool list`.

## Possible causes

- A role with nothing to do never fires this.

## Resolution

Remove the cause found above. The alert resolves on its own once the condition stops holding.
