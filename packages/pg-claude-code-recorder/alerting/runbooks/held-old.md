# pg-claude-code-recorder a Conversation is held too long

## What it means

`oldest_held_age_seconds` is above 3 days (the `held.alertAfter` default): a Conversation has been held back from the index for over 3 days (`pg-ccrec-held-old`, warning).

## Where to check

- `pg-claude-code-recorder status` lists the held Conversations.
- The recorder log: `launchd-stderr.log` in the launch agent log directory (in Loki: `{service_name="pg-claude-code-recorder"} | json`).

## Possible causes

- A Conversation whose end was never observed (a crashed Claude Code process) and that the settle step still holds.
- The settle loop is slow or stalled (see the settle-tick-slow and loop-stalled runbooks).

## Resolution

Inspect the held Conversation with `pg-claude-code-recorder status`; the settle step releases it once its evidence is complete. If it never will, follow the operator-run removal path of the removal-due runbook.
