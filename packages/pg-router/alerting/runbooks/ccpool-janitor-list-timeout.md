# ccpool janitor session list keeps timing out

## What it means

more than 25% of the ccpool janitor's passes spent 55 seconds or more listing, over 6 hours.

ccpool_janitor_phase_seconds (pass closed_bead_reconcile, phase list) was 55 seconds or more in over 25% of the samples of the last 6 hours (at least 24 samples) and of the last hour: the session list is hitting its 60 second kill, the usual baseline being about 8.5% of sweeps.

## Where to check

- First check host load and which child is stuck (tmux, the ccpool sqlite store or git on a live checkout) by running `ccpool --pool <pool> list --all --json` by hand and timing it, then the steps in docs/runbooks/ccpool-janitor-progress-alerts.md.

## Possible causes

- A killed list makes the sweep act on nothing for that role in that run, so candidates wait longer.

## Resolution

ccpool_janitor_phase_seconds (pass closed_bead_reconcile, phase list) was 55 seconds or more in over 25% of the samples of the last 6 hours (at least 24 samples) and of the last hour: the session list is hitting its 60 second kill, the usual baseline being about 8.5% of sweeps.
