# Investigation: pa-monitor assemble_resolve sub-phases at host load 30 or more, 2026-12-01

Scope: which part of the `assemble_resolve` scan phase carries its cost at host load of 30 or more,
following the 2026-11-23 poll (`2026-11-23-pa-monitor-session-lag-30min-poll.md`), which measured
`assemble_resolve` at 4433 ms mean over a mixed-load window and 15.1 s at load 41 to 64. Installed
build `0.0.0-c042fba8`, which carries the `assemble_resolve_*` sub-phase timers and the held-file and
session gauges. Evidence is local and read-only: the local Prometheus (127.0.0.1:9090), the daemon's
local pprof socket, and `uptime`. This repo is public, so the page names no organization repo, PR or
tracker id.

## Method

- Window 2026-12-01T19:35:07Z to 19:47:31Z (14:35 to 14:47 EST), 13 samples about 60 s apart. Every
  sample records `uptime` and the cumulative `pa_monitor_poll_phase_duration_sum` and `_count` of every
  `assemble*` phase, plus `pa_monitor_scan_held_files`.
- Mean = (sum at last sample - sum at first sample) / (count at last - count at first). Sums are in
  milliseconds.
- Load was not created by the agent; it was already high. Every sample is at 1-minute load 36.8 or
  more (table below), so all 13 samples, and all 12 intervals between them, qualify as load 30 or more.
- One 20 s CPU profile and one heap profile were taken from the daemon pprof socket at 19:37:08Z (load
  49.8 / 57.1 / 65.6).

## Results

Load and counts per sample (1 / 5 / 15 min load averages):

| sample (UTC) | load 1 / 5 / 15       | held files |
| ------------ | --------------------- | ---------- |
| 19:35:07     | 47.06 / 56.50 / 66.72 | 13910      |
| 19:36:07     | 56.86 / 57.81 / 66.54 | 13912      |
| 19:37:08     | 60.39 / 59.44 / 66.60 | 13913      |
| 19:38:29     | 36.78 / 52.00 / 63.10 | 13914      |
| 19:39:29     | 39.44 / 49.98 / 61.58 | 13914      |
| 19:40:29     | 44.74 / 49.40 / 60.56 | 13914      |
| 19:41:29     | 44.84 / 48.36 / 59.40 | 13915      |
| 19:42:29     | 46.71 / 48.93 / 58.90 | 13915      |
| 19:43:30     | 64.07 / 53.63 / 59.98 | 13915      |
| 19:44:30     | 55.36 / 52.62 / 59.15 | 13915      |
| 19:45:30     | 73.87 / 58.35 / 60.83 | 13915      |
| 19:46:30     | 72.28 / 61.09 / 61.70 | 13916      |
| 19:47:31     | 55.25 / 58.46 / 60.70 | 13918      |

Sessions: `pa_monitor_scan_sessions` = 537 (read at 19:47 and again at 19:48; it did not change).
`pa_monitor_scan_dirty_files` = 0 (warm; no fold backlog).

Phase means over the window (27 scans for every phase except `assemble_fold`, 26):

| phase                        | delta sum (ms) | delta count | mean (ms) = sum / count |
| ---------------------------- | -------------- | ----------- | ----------------------- |
| assemble                     | 662404         | 27          | 24533                   |
| assemble_scan                | 613697         | 27          | 22730                   |
| assemble_fold                | 8265           | 26          | 318                     |
| assemble_resolve             | 568684         | 27          | 21062                   |
| assemble_resolve_sessions    | 564131         | 27          | 20894                   |
| assemble_resolve_keep        | 1774           | 27          | 66                      |
| assemble_resolve_set_records | 1898           | 27          | 70                      |
| assemble_resolve_prune       | 683            | 27          | 25                      |
| assemble_reconcile           | 220            | 27          | 8                       |
| assemble_pr                  | 15764          | 27          | 584                     |
| assemble_providers           | 3196           | 27          | 118                     |

Calculations: `assemble_resolve` 568684 / 27 = 21062 ms. The four sub-phases sum to
564131 + 1774 + 1898 + 683 = 568486 ms, which is 99.97 percent of the `assemble_resolve` delta
(568684), so nothing material is outside them. `assemble_resolve_sessions` is 564131 / 568684 = 99.2
percent of `assemble_resolve`, and 564131 / 662404 = 85.2 percent of the whole `assemble` phase.

Per-interval `assemble_resolve` mean (delta sum / delta count, load at the interval end): 28.9 s
(1 scan, load 56.9), 23.3 s (2, 60.4), 21.9 s (5, 36.8), 12.6 s (3, 39.4), 18.6 s (2, 44.7),
12.4 s (3, 44.8), 19.9 s (2, 46.7), 23.4 s (1, 64.1), 21.9 s (3, 55.4), no scan (73.9), 50.6 s
(2, 72.3), 13.9 s (3, 55.3). The mean is 12 to 51 s at every load seen here (36.8 to 73.9).

## What `assemble_resolve_sessions` does

It is the per-session loop in `Monitor.Scan` (`packages/pa-monitor/internal/core/corpus/monitor.go`). For
each of the 537 sessions it calls `resolve`, which iterates the whole held-file map
(`m.rd.files`, about 13914 entries) to collect the session's project candidates, and `subagents`, which
iterates the whole map again. That is 537 x 13914 = 7.47 million map visits per pass, so about 14.9
million per scan, with no recorder, network, subprocess or lock in the loop (consistent with the earlier
finding). `resolve` also repeats the full map pass when the project pass finds no candidate.

## CPU profile and heap profile (19:37:08Z, load 49.8 / 57.1 / 65.6)

- 20.16 s profile, 3.93 s CPU total (19.5 percent of one core for the whole daemon).
- `Monitor.Scan` cumulative 1.83 s, of which `Monitor.subagents` 0.89 s (flat 0.84 s) and
  `Monitor.resolve` 0.85 s (0.59 s in map iteration) = 1.74 s, 95 percent of `Scan` CPU. The rest of
  the daemon (sqlite, syscalls) is the other 2.1 s.
- No garbage collection frames appear among the top CPU nodes. The heap in use is 50 MB, so GC is not a
  candidate.
- Interpretation (assumption stated): the 20 s window holds at most one full scan at a cycle of about 27 s
  (12.4 minutes / 27 scans = 27.6 s), so about 1.7 s of CPU per scan loop. A wall time of 21 s for 1.7 s
  of CPU is a stretch factor of 21.1 / 1.74 = 12. A scan that needs about 1.7 s of CPU takes about 21 s
  of wall time only if the daemon gets about 8 percent of a core, i.e. CPU starvation at host load 37
  to 74 on 11 cores. The 1.5 to 2.5 s `assemble_resolve` of the 2026-11-23 quiet half (load 14 to 23)
  matches the unstarved CPU cost.

## Findings

1. Criterion 1: results above (means for `assemble_resolve` and every sub-phase, held files 13910 to
   13918, sessions 537, load recorded per sample, all 13 samples at 1-minute load 36.8 or more).
2. Criterion 2: `assemble_resolve_sessions` carries 99.2 percent of `assemble_resolve` (20894 of 21062
   ms). The profile shows its CPU is two full scans of the held-file map per session (`resolve` and
   `subagents`), O(sessions x held files); GC and a very large file set are not the cause (held files
   13.9 thousand, heap 50 MB), but the loop's size makes it cost about 1.7 s of CPU, which host load
   stretches about 12 times. Host load itself cannot be fixed by the daemon, so the controllable part is
   the CPU the loop needs.
3. Criterion 3, the fix the evidence points to: remove the per-session scan of the whole map. Index the
   held files once per scan (or maintain the index as files are folded): a map of project slug to
   transcript files for `resolve`, a map of (project, session) to subagent files for `subagents`, and a
   session-id map for the fallback pass. Each session then touches only its own project's files, so the
   loop drops from about 14.9 million map visits to a few thousand. If the per-scan CPU falls by even 20
   times (1.7 s to under 0.09 s), the 12 times stretch seen here gives about 1 s or less at load 37 to
   74, which meets the parent target of an `assemble_resolve` mean under 1 s at load 30 or more. This is
   a projection; it must be confirmed by repeating this measurement after the change. The keep,
   set-records and prune sub-phases (66, 70 and 25 ms) need no change.
4. Not measured: the number of scans in the profile window (so the per-scan CPU of 1.7 s is an upper
   bound inference), and `db_write_sessions`, which was outside this bead's scope.

The raw samples were taken by a shell loop against Prometheus and are not stored in the repository.
