# pg-claude-code-recorder start is stuck

## What it means

`startup_elapsed_seconds` has been above 1800 for a minute (`pg-ccrec-startup-stuck`, warning): the daemon is up and scrapable but has not finished starting. It opens its metrics listener first, then reads the journal, opens the index database, replays unapplied journal records and runs the copy and settle recoveries; only after that does it serve requests and copy files. The gauge is 0 once it serves. On a store of the live size a normal start takes 12 to 14 minutes on the loaded shared host (the longest observed on 2026-12-17 was about 860 s), so the 30 minute bound (1800 s, about twice the longest normal start) separates a slow start from a hung one. While the start runs the recorder copies nothing and clients (`ccpool state`, `pa-monitor`) wait or get no answer; files changed meanwhile are caught up afterwards (no loss while `remove.enable` is false).

## Where to check

- The recorder log: `launchd-stderr.log` in the launch agent log directory (in Loki: `{service_name="pg-claude-code-recorder"} | json`). Find the last `startup_phase_begin` without a `startup_phase` of the same `phase`: that is the phase it is in (`store_journal_read`, `store_open_db`, `store_replay`, `copier_recover`, `settle_recover`).
- A goroutine dump or CPU profile from the pprof socket (`pprof.sock` in the state directory) when the daemon runs with `--pprof`.
- Host load: the phases are CPU and I/O bound and slow down under a load average in the tens.

## Possible causes

- `store_journal_read` decodes the whole journal (about 2 GB, about 2.9 million records at the last measure): one minute of CPU on a quiet core, many times that under load.
- `settle_recover` walks every file's ranges and reclaims each; it took 95 to 350 seconds on recent starts.
- A previous stop that overran the shutdown deadline left more to replay or recover.
- A hang (a locked database, a blocked filesystem call): the phase shows no progress and the load is low.

## Resolution

Wait while the phase is still advancing (the log's last phase moves and the process uses CPU). If it makes no progress, take the goroutine dump first, then restart the agent with `launchctl kickstart -k gui/$(id -u)/<label>`.

This alert replaces what `pg-ccrec-daemon-down` used to catch during a start: the daemon-down rule now sees a scrape-able daemon from the first seconds of a restart, so a hung start shows here, not there.
