# pg-router failure rate is non-zero (by class)

## What it means

pg-router failure rate for class <class> role <role> has been non-zero.

sum by (class, role) (rate(pg_router_failures_total{reason!~"at-capacity|budget-exceeded|command-busy|dispatch-retry|flox-unavailable|origin-unavailable|triager-failure|upstream-killed|upstream-unavailable|usage-limit|launch-failed|session-in-flight|skipped-.+"}[10m])) has stayed above 0 for over 10 minutes for class <class> role <role> (role is set for every class as of DEC-OBS-5) -- deliveries are failing.

## Where to check

- This is the RESIDUAL rule: it keeps every failure EXCEPT the eleven causes handled elsewhere (origin-unavailable has its own rule, pg-router-origin-unavailable, so an origin outage pages once) -- class=declined,reason=at-capacity (routine review-pool backpressure, the intentional max_sessions=1 cap), reason=budget-exceeded (its own rule, pg-router-budget-stops), reason=origin-unavailable (its own rule, pg-router-origin-unavailable), reason=flox-unavailable (its own rule, pg-router-flox-unavailable: a failed flox activation pages critical on its own, so it must not also page here), reason=triager-failure (escalation-triage roles, bulkheaded so they cannot fire this alert; their own rule, pg-router-triager-failures) and reason=upstream-killed (a gh call killed by the pg-connector 30s scriptout timeout, transient GitHub slowness healed by the 30-minute pr-sweep; pages only on a sustained burst via pg-router-upstream-killed) and reason=usage-limit (a session that ended without claiming its bead because it died on an account usage or spend limit or an API outage, an external limit and not a defect of this system, operator ruling 2026-10-14; it has no page of its own and stays visible as pg_router_failures_total{reason="usage-limit"}) and reason=upstream-unavailable (a handler error the router classifies as class unavailable, the same test that decides its bounded re-run, so a retried-and-recovered failure does not page; a sustained failure of the PR lane pages through pg-desk-pr-lane-failure-rate, which has its own threshold, and this reason has no rule of its own; a failure whose text reads killed or deadline keeps counting here) and reason=dispatch-retry (the class=declined hand-back the router makes to re-run such a failed attempt, DEC-RETRY-2: the failed attempt is already counted once as class=handler-error, and when it is excluded as upstream-unavailable the hand-back must not page in its stead, so a retried-and-recovered failure stays quiet; a sustained failure still pages through pg-desk-pr-lane-failure-rate) and reason=launch-failed (a ccpool session that failed before it was ready, declined with kind fault; a role that keeps failing this way is paged by the progress rule pg-router-role-stalled instead, which counts the decline as unsuccessful, so this rule need not page it a second time; its count stays visible as pg_router_failures_total{class="declined",reason="launch-failed"}).

## Possible causes

- Routine backpressure declines are excluded as well: reason=session-in-flight (pg-router-handler-ccpool declining while an earlier attempt of the same bead and role is in flight), reason=command-busy (pg-repo-runner exits 9 "not now" when the 1-minute load average is at or above its threshold, so under host load every repo-verify and repo-sync tick declines; a busy decline is backpressure, not a failure, operator ruling 2026-10-29, same shape as at-capacity; a runner that never runs is still paged by pg-router-queue-stalled on non-moot declines) and the review precheck's skipped-\* reasons.

## Resolution

Remove the cause found above. The alert resolves on its own once the condition stops holding.
