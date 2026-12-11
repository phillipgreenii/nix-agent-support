# pg-router role has been busy a long time (by role)

## What it means

pg-router role <role> has made no progress for over 4 hours and has been declined busy.

pg_router_role_last_progress_age_seconds for role <role> stayed above 4 hours (14400 s, max over 15 minutes so an in-flight 0 does not reset it) while pg_router_role_busy_since_progress stayed at 1 or more throughout the same 4 hours (min over 4 hours), and the role had a failing offer in the last hour (pg_router_failures_total, class declined or handler-error, rose, not counting the neutral reasons origin-unavailable and skipped-\*, which are no fault and do not keep this alert alive).

## Where to check

- Check `pg-router status` and the handler's pool for what the role is waiting on.

## Possible causes

- Busy is an exit-9 decline of kind busy, no kind, or a kind core does not know (a full pool, a session already in flight); neutral declines and shutdown hand-backs do not count.
- A role with nothing to do never fires this.

## Resolution

Lower severity than pg-router-role-stalled, which covers a role whose offers fail outright.
