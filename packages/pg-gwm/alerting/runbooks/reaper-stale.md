# pg-gwm reaper is stale

## What it means

`pg_gwm_reaper_last_success_age_seconds` or `pg_gwm_last_reap_age_seconds` is above 1800 seconds (three reaper intervals), or the reaper has never run (`pg-gwm-reaper-stale`, warning).

## Where to check

- The reaper launchd agent and its log.
- `pg-gwm reap --all-repos` run by hand, reading its warnings.

## Possible causes

- The reaper agent is not loaded or keeps failing.
- A reap that keeps being skipped for one repository, so its age grows.
- A run that exceeds `--deadline` plus git's stop grace.
- The reaper was never enabled on this host.

## Not caused by

A sleeping host: the rule is gated on Prometheus's own self-scrape being dense for the last 18 minutes.

## Resolution

Restart the reaper agent, run `pg-gwm reap --all-repos` by hand and fix what its warnings name. The alert clears when the ages drop below 1800 seconds.
