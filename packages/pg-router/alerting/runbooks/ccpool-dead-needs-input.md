# ccpool session waiting on a human has no live session

## What it means

a ccpool session is waiting on a human decision but its tmux session is gone.

ccpool_session_states{live="false",state="needs_input"} has stayed above 0 for over 2 days: a ccpool session stopped on a question and its tmux session has since died, so nothing is attending it.

## Where to check

- Find it with `ccpool --pool <pool> list --json` (the `pool` label of this alert; the default pool needs no --pool), read its question, then resume it with `ccpool attach <external_id>` or close it with `ccpool close <external_id>`.

## Possible causes

- The condition above held for the rule's `for` window; the first check names the usual cause.

## Resolution

A closed row leaves the count on the next reap sweep. If it is left alone, reap closes it (reason dead_needs_input_ttl, no purge) after pool.dead_needs_input_ttl, 30 days by default.
