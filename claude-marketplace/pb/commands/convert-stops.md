---
description: >-
  One-time conversion of existing work beads that still carry the old-style `human` or `escalated`
  stop label: `pb convert-stops` lists the candidates deterministically and one cheaper-model
  `pb:convert-batch-worker` subagent per batch decides, bead by bead, whether to leave it, fold the
  answer in, convert it into support-requests, or report that it cannot tell. Takes the tracker root
  as its one required argument. `--dry-run` writes nothing to the tracker and reports the proposed
  result per bead; `--batch <n>` works only the prepared batch numbered <n>. Never asks questions
  mid-run.
argument-hint: "<tracker-root> [--dry-run] [--batch <n>]"
---

# /convert-stops

You are the ORCHESTRATOR of a one-time conversion of the open beads in ONE tracker that carry the
old-style stop labels (`human` or `escalated`) and are not themselves support-requests. A
`pb:convert-batch-worker` decides each bead; you only prepare, dispatch and report. Nobody
answers questions during the run: anything that needs a person goes into the final report.

The run is a **Pipeline**: `pb convert-stops prepare` (deterministic candidate list and batch
files), a bounded pool of workers, then `pb convert-stops report` (deterministic assembly). You
MUST NOT compute candidates, batches or totals by hand, and you MUST NOT mutate beads yourself.

## Arguments

- `ROOT`: the first argument, REQUIRED, an absolute tracker root. When it is missing or is not an
  absolute path, STOP and say so in one line. You MUST NOT fall back to the session's directory
  or environment: a pool session's tracker is pinned by its handler, and `ROOT` is the only
  source of truth. Pass `ROOT` on everywhere: to `prepare --dir`, to every helper call as
  `--bd-dir`, to every `bd` call as `bd -C`, and to each worker.
- `--dry-run`: workers write nothing to the tracker and record only their proposed result.
- `--batch <n>`: work only the prepared batch numbered `<n>`, counting from 1 (`B01` is 1).
  `--dry-run` and `--batch` are independent: a dry run covers every batch it is given.

## Setup (do this once)

- **PREFLIGHT:** run `pb convert-stops --help`. If it fails, STOP and tell the operator exactly:
  `pb too old or not installed; run pn workspace apply`.
- **ACTOR:** run `pb actor --role unstick --scratchpad <this session's own scratchpad dir>` and use
  what it prints for the whole run (the conversion is a sweep, so it takes the sweep role).
- **WORKDIR:** this command makes it, in this session's own scratchpad directory (the one your
  session names), as `<scratchpad>/convert-stops-<YYYYMMDD-HHMMSS>`: create it by writing a first
  file `WORKDIR/started.txt` with the Write tool (no shell `mkdir`). There is no flag for it. The
  directory MUST be absolute and MUST NOT exist before.
- Invoke the Skill `beads-lifecycle:beads-lifecycle` once and follow its trigger table for the
  files it names for a conversion of stop labels.
- **Shell:** hooks here commonly deny `$(...)` substitution and `cd DIR && cmd` compounds. Use
  literal paths and files under WORKDIR.

## Stage 1: prepare

```text
pb convert-stops prepare --workdir WORKDIR --dir ROOT
```

The first line is `outcome=prepared batches=<n> beads=<n>`. It lists every bead whose status is
not closed that carries `human` or `escalated` and is not a support-request (the default batch
size is 10; `--batch-size <n>` changes it) and writes `WORKDIR/batches/B<NN>.json`, one file per
batch, each bead with its type, labels and whether a blocker with `filed_by=conversion` already
exists. When `beads=0`, skip to Stage 3.

## Stage 2: dispatch the worker pool

- One `subagent_type: pb:convert-batch-worker` per batch, in the background, with at most **4**
  running at once; refill a slot as soon as a worker hands back. With `--batch <n>` dispatch only
  the batch numbered `<n>`.
- Dispatch prompt:

  ```text
  WORKDIR=<abs> BATCH=<B01.json> ACTOR=<actor> ROOT=<abs> DRYRUN=<1 or 0>.
  Decide each bead in WORKDIR/batches/<BATCH> per your agent instructions and write one
  result file per bead under WORKDIR/results/. Return the terse per-bead summary.
  ```

- Ignore a completion notice for a hand-back you have already logged.
- A worker hand-back that reveals a mistake affecting the whole run: put the correction in the
  remaining dispatch prompts.

## Stage 3: report

Run it, with the same WORKDIR:

```text
pb convert-stops report --workdir WORKDIR
```

Then show the session the whole output of that command, unabridged, followed by the work
directory's path on its own line. That output is the report a caller of this command gets: the
first line `outcome=reported leave=<n> fold-in=<n> convert=<n> cannot-tell=<n>`, a blank line,
and one entry per bead with its id, its outcome and, for `convert`, each request the worker filed
or proposes. Beads in a prepared batch that no worker reached are listed under `no result`.
Add at most five lines of your own on anything that needs the operator (a `cannot-tell` bead, a
worker failure); do not restate the totals.

## Rules

- The orchestrator MUST NOT mutate beads. Only workers write, and under `--dry-run` not even they.
- A re-run is safe: a bead without its label is not a candidate, and a worker never files a
  request the conversion already filed for the bead.
- The conversion is removed after its last run; it is not a standing sweep.
