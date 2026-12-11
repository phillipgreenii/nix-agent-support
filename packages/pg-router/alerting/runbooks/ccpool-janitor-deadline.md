# ccpool janitor keeps hitting its deadline

## What it means

the ccpool handler's janitor hit its deadline on its last 3 runs.

ccpool_janitor_deadline_hit was 1 on every run of the last 35 minutes (at least 3 runs): each run was cut off by its deadline, so roles late in the rotation are skipped and a pass may never finish.

## Where to check

- First check the janitor_run rows in the handler's events.jsonl (passes.<pass>.elapsed_ms names the slow pass) and host load, then run the janitor by hand with a longer --deadline.

## Possible causes

- The ccpool_janitor_last_run_seconds panel on the ccpool pools dashboard shows the run time creeping up before this fires.

## Resolution

Remove the cause found above. The alert resolves on its own once the condition stops holding.
