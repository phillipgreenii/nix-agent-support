# pg-desk focus rank is running on degraded inputs

## What it means

For over 30 minutes the focus rank has been silently degraded by a tracker format change (`pg-desk-focus-rank-degraded`, warning): due values that do not parse (`unparseable_due`) or Jira issues with no status category (`status_category_absent`). The other inputs of `pg_desk_focus_rank_degraded_inputs` (`age_fallback`, `unblocks_unavailable`, `unmapped_priority`) are standing conditions and are not alerted.

## Where to check

- The `input` label of `pg_desk_focus_rank_degraded_inputs` names which input degrades.
- `pg-desk focus explain` on an affected item shows how its rank was computed.

## Possible causes

- The tracker changed its due-date format.
- A Jira workflow change left issues without a status category.

## Resolution

Update the parsing or the status mapping for the new format. The alert resolves once the two inputs read 0.
