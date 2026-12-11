# ccpool janitor runs but reclaims nothing or keeps failing

## What it means

the ccpool handler's janitor keeps failing a pass, or runs without reclaiming anything while a pool is full.

Either a janitor pass reported errors on every run of the last 35 minutes (ccpool_janitor_pass_errors, label pass), or the janitor ran at least 30 times in 6 hours, reclaimed nothing in any pass (ccpool_janitor_reclaimed) and a ccpool pool had no free slot throughout (ccpool_pool_capacity dim=free).

## Where to check

- First check the janitor's log for `janitor: pass failed` lines, then `ccpool --pool <pool> list --json` for idle, errored or orphaned rows holding slots, then run the janitor by hand.

## Possible causes

- A full pool of sessions that are really working also reclaims nothing, so the second case can be a false alarm.

## Resolution

Remove the cause found above. The alert resolves on its own once the condition stops holding.
