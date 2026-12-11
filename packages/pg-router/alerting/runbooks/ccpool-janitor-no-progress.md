# ccpool janitor sees candidates but reaches none

## What it means

a ccpool janitor pass has seen candidates but examined none for at least 6 runs.

For a pass and role (labels pass, role), every sample of the last 2 hours, at least 6 runs, shows ccpool_janitor_candidates above 0 while ccpool_janitor_examined and ccpool_janitor_cached stay 0: the janitor runs but reaches nothing, so sessions of that role pile up.

## Where to check

- First check the janitor_run rows in the handler's events.jsonl for that pass and role (list_ms, probe_ms, scan_ms of a pass that records them, whether the run outcome is deadline), then the ccpool_janitor_phase_seconds gauge, then run the janitor by hand; the steps are in docs/runbooks/ccpool-janitor-progress-alerts.md.

## Possible causes

- The threshold comes from the 2026-11-13 measurement: healthy runs never went more than 5 in a row without reaching anything, the 2026-11-11 stall went 16.

## Resolution

Remove the cause found above. The alert resolves on its own once the condition stops holding.
