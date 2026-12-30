# pg-ccaudit

Indexes Claude Code transcripts into SQLite so that asking "which tool calls are
failing, at what measured cost, and where does each fix belong" is a **query**
rather than a scan of a multi-gigabyte JSONL corpus.

Scanning the corpus raw is not a theoretical problem: the census that produced
this tool tried it twice and stalled a supervising agent's 600-second progress
watchdog both times. It completed only once the mechanical extraction was lifted
out of the agent entirely. This package is that extraction, made incremental,
resumable, and schedulable.

## Commands

| Command                                  | What it does                                                                     |
| ---------------------------------------- | -------------------------------------------------------------------------------- |
| `pg-ccaudit ingest`                      | Index new and appended transcripts. Writes. Single-instance.                     |
| `pg-ccaudit status`                      | Coverage and staleness. Read-only.                                               |
| `pg-ccaudit query <name> [args…]`        | Run a named, versioned canned query. Read-only.                                  |
| `pg-ccaudit queries [--verbose]`         | List the canned queries, with notes and SQL under `--verbose`.                   |
| `pg-ccaudit schema [--thinking]`         | Print the DDL.                                                                   |
| `pg-ccaudit candidates`                  | Tier 1 of the mistake census: structural candidates, SQL only.                   |
| `pg-ccaudit classify`                    | Tier 2: which candidates are real, with a reported run cost.                     |
| `pg-ccaudit report`                      | Tier 3: ONE ranked report, mistakes and failures, each routed.                   |
| `pg-ccaudit evaluate`                    | Score a classifier against the gold set AND the naive baseline.                  |
| `pg-ccaudit gold <seed\|sample\|status>` | Maintain the evaluation set and count the file channel.                          |
| `pg-ccaudit prune [--days N] [--yes]`    | Drop indexed history older than N days (default 45), VACUUM (needs ~2x db free). |

Paths resolve from `--db` / `--root`, else `PG_CCAUDIT_DB` / `PG_CCAUDIT_ROOT`
(the home-manager module exports both), else
`$XDG_DATA_HOME/pg-ccaudit/transcripts.db` and `~/.claude/projects`.

The database is **global, not per-project**: cross-project analysis over every
project directory is the point of the index, so a per-repo database would answer
none of the questions it exists for.

## The properties that matter

### Ingestion is incremental, resumable, and idempotent

Change is detected on `(path, size, mtime)`, and a changed file is re-parsed from
a stored **byte offset** rather than from the start. That is what makes a ~15
minute sweep affordable at all: transcripts are append-only while a session runs,
so a naive re-scan would re-parse the ACTIVE session's file on every single tick.

- A file whose size **shrank**, or whose mtime moved **backward**, was rewritten
  (compaction does this) and is re-indexed from zero, its stale rows purged first.
- A stored offset is verified to land just after a newline before it is trusted.
  One byte of extra reading converts a silently corrupt resume — parsing from the
  middle of a record — into a clean re-ingest.
- Every insert is an upsert on a natural key (`(path, seq)`, or `tool_use_id`), and
  the records plus the new offset commit in **one transaction**. So no crash can
  leave the offset ahead of the data, and replaying a byte range can never
  double-count. Correctness is chosen over throughput here deliberately; the full
  corpus still indexes in well under a minute.

### Malformed input costs a LINE, not a FILE

A line that does not decode increments `lines_bad` and is skipped. Records on both
sides of it are still indexed. `lines_ok` / `lines_bad` are recorded per file, so
coverage is **provable** rather than assumed.

An unterminated **trailing** line is different: it is a torn write from a session
that is still appending. It is neither parsed nor counted as malformed, the offset
stops before it, and the file is recorded `complete = 0` so a later tick picks the
record up whole. Partial ingestion is therefore always distinguishable from
complete ingestion.

### `is_error` is present-and-true, never a boolean default

`"is_error": false` appears thousands of times in the corpus. "Not an error" and
"no result recorded" are distinct conditions, and treating the field as a plain
bool with a zero value would silently merge them — miscounting every rate derived
from it, in a direction nothing else would reveal.

### Successful result bodies are NOT stored — length only

Measured on a stratified sample scaled to the corpus: successful tool-result bodies
scale to **~322 MB**, error bodies to **~1.8 MB**. That is 180x the volume for zero
analytical value, because a census of FAILURES never reads a SUCCESS body. So a
successful result contributes `content_len` and nothing else, while error bodies
and tool-call inputs are stored **untruncated**.

Truncating at extraction time is not a harmless economy. The shell prototype capped
tool inputs at 160 characters, which cut the closing quote off every long command
and produced a 470-row phantom `NOCMD` bucket — an artefact that looked exactly
like a finding.

### The writer is single-instance; the query path is read-only

`ingest` takes an advisory file lock (`ingest.lock`, beside the database). A second
concurrent ingest **detects it, does nothing, and exits zero** — an overlapping
tick at a 15 minute cadence is expected, not an error. Two writers racing on the
same transcript's resume offset is the one way this design could corrupt its own
coverage accounting.

`query` and `status` latch `PRAGMA query_only`, so they cannot write, and they
**never trigger an ingest**. They report how far behind the index is and stop. That
mirrors this machine's standing posture against tools that transparently start
their own background work.

### Scheduled, not hooked

The sweep is a nix-declared launchd user agent on darwin and a systemd user timer
(`pg-ccaudit-ingest.timer`) on Linux, both behind
`phillipgreenii.programs.pg-ccaudit.sweep.enable`, **not** a Claude Code session-end
hook. A hook fires only when a session ends cleanly, and abnormally-terminated
sessions are disproportionately the interesting ones — a stalled or crashed session
is itself evidence of the waste being measured. Hooking session end would drop the
strongest signal in the corpus while appearing to have full coverage. A flake check
(`test-pg-ccaudit-declares-no-hooks`) enforces the absence.

## Canned queries

Named **and versioned**, so two audits produce comparable numbers and an agent runs
`pg-ccaudit query error-rate-by-tool` instead of re-deriving SQL that differs for
reasons nobody can reconstruct. A version bump means the SQL's meaning changed; the
registry test pins every name to its current version.

| Name                         | Answers                                                                                                                  |
| ---------------------------- | ------------------------------------------------------------------------------------------------------------------------ |
| `error-rate-by-tool`         | Per-tool error counts **with denominators**                                                                              |
| `top-signatures`             | Ranked normalized error signatures                                                                                       |
| `bash-by-lead-cmd`           | Per-leading-command Bash rates                                                                                           |
| `session-concentration`      | The runaway discount: total / distinct sessions / worst session                                                          |
| `retry-chains`               | Same tool re-called after a failure within N line ordinals                                                               |
| `error-then-narration`       | The prose written on the line right after a failure                                                                      |
| `sidechain-split`            | Every signature split by `is_sidechain` — decides where a fix belongs                                                    |
| `cost-by-signature`          | Measured cost per signature (read its notes)                                                                             |
| `hook-rejections`            | True totals from recorded `hookErrors` — **reads zero today**, see below                                                 |
| `first-seen`                 | Earliest/latest occurrence, ranked by first — did this class start when?                                                 |
| `last-seen`                  | Same columns ranked by most recent — did the documented fix work?                                                        |
| `concentration-by-signature` | The runaway discount for EVERY signature at once                                                                         |
| `failed-reads-by-root`       | Failing Read/Edit/Write/Bash calls grouped by their PRE-normalized root, flagged as fabricated or legitimate (see below) |
| `coverage`                   | Indexed coverage: the proof behind every number above                                                                    |

Tier 1 of the mistake census (below) adds nine more. All are SQL over the index with
no model calls:

| Name                    | Answers                                                              |
| ----------------------- | -------------------------------------------------------------------- |
| `human-turns`           | Turns a person TYPED, and the inflation a naive count would report   |
| `typed-turn-candidates` | Each human turn paired with the agent action just before it          |
| `interruptions`         | Interruption sentinels, with the call the person cut short           |
| `denied-tool-calls`     | Calls a person or the permission layer refused, split by who refused |
| `hook-refusals-in-body` | Hook/guard refusals read out of the result BODY, where they land     |
| `undo-signatures`       | git undo / write-then-delete / an Edit reversing an Edit             |
| `file-churn`            | One file edited N+ times in one session (N defaults to 5)            |
| `escaping-retries`      | The same command re-issued with only quoting changed                 |
| `ack-markers`           | The `Correction:` stem and older ack phrases — SUPPLEMENTARY only    |

Every query takes `--since` / `--until` (ISO-8601 prefixes, `--until` exclusive) and
`--format table|tsv|json`. Every rendering is stamped with the query name, its
version and the window, so a pasted result is self-describing.

### Session scope: `--cwd-prefix` / `--exclude-cwd-prefix`

Seven lens queries (`error-rate-by-tool`, `top-signatures`, `cost-by-signature`,
`retry-chains`, `denied-tool-calls`, `interruptions`, `hook-refusals-in-body`)
also take a repeatable `--cwd-prefix DIR` and a repeatable
`--exclude-cwd-prefix DIR`. Passing either flag to any other query is a usage
error (exit 2), as is an empty or relative prefix. With neither flag the result
is unchanged. Each of the seven queries' versions was bumped by one when the
filter was added (`cost-by-signature` went 2 to 3), and the version, as ever, is
printed with the result.

- A session's first cwd is the first NON-NULL cwd among its events (lowest `seq`,
  earliest `ts` breaking a tie, then file path); the first event of most
  sessions records no cwd, so it is skipped. A session is in scope when its first
  cwd is under any `--cwd-prefix` (several prefixes are an OR). Later events
  that wander out of the prefix do not matter.
- A session with no cwd on any event (and an event with no session id) is never
  matched by `--cwd-prefix`; `--exclude-cwd-prefix` does not drop it.
- Cost follows the query window, not the table: the first cwd is looked up only
  for sessions with an event in `--since`/`--until`, through `idx_events_ts` and
  `idx_events_session`. The ingester creates both indexes (`CREATE INDEX IF NOT
EXISTS`, no schema-version bump, no re-ingest) the next time it opens the
  database; until then scoped queries are correct but scan the whole table. The
  indexes add roughly 1.4 GB to a 6 GB database and two b-tree inserts per
  ingested event.
- The window also drives the OUTER query of `error-rate-by-tool` and
  `interruptions` (both v4): `error-rate-by-tool` reads the in-window events
  through `idx_events_ts` and searches `tool_calls` by `(path, seq)`, instead of
  scanning every tool call and probing `events` for each; `interruptions` rolls up
  the previous tool line only for the interrupted turns, not for every call. An
  unbounded run (neither `--since` nor `--until`) of `error-rate-by-tool` would
  walk the whole `ts` index and probe `tool_calls` per event, so it runs the
  previous statement (`UnboundedSQL`, tool-call driven) instead; the rows are
  identical, and a test compares both statements, NULL-`ts` events included.
  Measured on the 2M-event synthetic fixture (opt-in, `PG_CCAUDIT_BIGFIXTURE=1`,
  scoped by `--cwd-prefix`/`--exclude-cwd-prefix`, cold): previous statement
  13.7 s, window-driven statement 24.5 s, dispatched unbounded run 10.3 s.
- Matching is by whole path component and case-sensitive: `/a/b` matches `/a/b`
  and `/a/b/c`, not `/a/bc`. A trailing slash on a prefix is ignored.
- Only `events.cwd` is used; `files.project_dir` is empty on the recorder feed
  path and lossy elsewhere.

Worktree sessions (finding, 2026-11-06): the index stores `events.cwd` exactly as
the transcript line carries it, so a session whose lines record the worktree path
is attributed to that path and a prefix containing it matches (a test proves this
with a synthetic transcript). Whether Claude Code itself writes the worktree path
rather than the main checkout is not something this repository can prove; check it
by hand against your own index with one query and `--cwd-prefix`, confirming the
row count is at most the unfiltered count.

### `skill-calls`: which skills are used

`pg-ccaudit query skill-calls [--since T] [--until T] [--cwd-prefix DIR ...] [--exclude-cwd-prefix DIR ...]`
counts Skill tool calls, one row per skill. It is the eighth query that takes the
scope flags, with the semantics above. The skill name is the `skill` field of the
Skill tool call's input (`tool_calls.input_json`, where `tool_name = 'Skill'`);
a call with no skill name is counted under the empty name. Columns: `skill`,
`calls` (Skill tool calls naming it), `sessions` (distinct sessions that made at
least one), `first_ts`, `last_ts`. Rows are ordered by `calls` descending, then
name. The window applies to the call's own event timestamp.

### Two things worth knowing before you quote a number

**`cost-by-signature` reports two cost columns, and the obvious one is not the
answer.** Claude Code writes a top-level `durationMs` only on `system` events —
turn and hook summaries — and **never** on the user event that carries a
`tool_result`. So `duration_ms_sum`, summed over the failing results' own events
rows, is legitimately near zero and MUST NOT be reported as the cost of the
failures. `elapsed_ms_sum` is the real measurement: wall time between the
`tool_use` line's recorded timestamp and its result's. It is still MEASURED, not
estimated. For a batch of parallel sibling calls the per-call values overlap, so
treat the sum as an upper bound on serial cost.

**The hook rejections are NOT in the `hookErrors` field, and both readings ship.**
Measured over 408,651 indexed events: 406,373 carry no `hookErrors` key at all and the
remaining 2,278 carry a literal `[]`. Not one non-empty payload exists, so
`hook-rejections` — which is a correct reading of the schema — returns **zero rows**,
while hook refusals demonstrably happen. They arrive as prose in the `tool_result`
**body**. `hook-refusals-in-body` (bead `pg2-v150u`) reads them there: 160 rows across
78 sessions, 100 of them in a subagent. `hook-rejections` was deliberately left
UNCHANGED beside it — it is the durable detector the day Claude Code starts populating
the field, and it is still named as an empty detector on every report, so that
transition stays visible instead of being papered over.

Two things make the body reading a detector rather than a grep. The marker must appear
in the body's **opening** — the prefix up to the first newline or sentence end — and a
body beginning `Exit code` is excluded outright, because a hook denies **before** the
command runs and so a refusal never has an exit code to report. Without both guards the
worst false positive in the corpus lands: `go test ./internal/rules/primarycommit`
prints the hook's own refusal text verbatim in its failure output, so a plain
`LIKE '%refusing%'` counts the hook's unit test as a hook rejection. The vocabulary is
refusal **verbs** taken from the hook implementations' `Reject` reasons rather than
phrases, because the phrases drift: the same guard that once said `access to .git
directory is blocked` now says `refusing to write git metadata under .git/ directly`,
and both wordings are in the corpus. Recall against the two known-present classes is
41/41 and 5/5; against the hand-enumerated inventory of guard refusals it is 160/203
(78.8%), the gap being one guard whose refusal contains no refusal verb at all.

**`retry-chains` uses a window of 6 line ordinals by default.** A retry cycle is at
minimum `[tool_use] -> [tool_result] -> [tool_use]`, three lines, and Claude writes
one line per content block, so a batch of parallel sibling calls plus their results
can separate a failure from its retry by several lines. Six spans roughly two
intervening turns while still excluding a same-tool call from a genuinely later
phase of the session. Candidates are scoped to the same `session_id` **and** the
same file, because `seq` is a per-file line ordinal — a gap computed across two
files is meaningless. `identical_input = 1` is the strongest signal in the set: the
same input re-sent after a failure.

**`top-signatures` cannot isolate a FABRICATED absolute root, and that is by
design.** The signature normalizer collapses every absolute-ish path to the
literal `PATH` — that is what makes signatures comparable across sessions — so a
`Read` of `/home/...` on a machine whose real roots are `/Users`, `/Volumes`,
`/nix`, `/private` normalizes to the same key as a genuinely missing file at a
real root, and the two become indistinguishable. `failed-reads-by-root` (bead
`pg2-hyn34`) reads `tool_calls.input_json` directly instead of the normalized
signature — the `file_path` field for `Read`/`Edit`/`Write`, and the first
`/`-starting shell word for `Bash` — and flags each extracted root against
`:valid_roots` (default `/Users,/Volumes,/nix,/private`, override it for a
different machine). A root outside that set is the mechanical fabricated-root
tell; the normalizer is deliberately left untouched.

## The mistake census

The failure census above can only find what announces itself — `is_error == true`.
That is the **cheap** half of the waste: a failed command is usually self-correcting
inside one round trip and the agent notices unaided. Two expensive classes are
invisible to it. Work that SUCCEEDED technically and was **wrong** emits no error at
all. And a correction a **person** had to type means nothing in the harness caught
it: no exit code, no schema, no hook.

Three tiers, cheapest first.

### Tier 1 — structural candidates (`pg-ccaudit candidates`)

Nine SQL detectors, no model calls, tuned for **recall**. Measured corpus-wide they
reduce 405,986 events to ~2,100 candidates, which is what makes a careful semantic
pass affordable at all. Most of what they return is NOT a mistake; deciding that is
Tier 2's job and Tier 1 does not attempt it.

Keyword matching is deliberately **not** among them, because it was measured and
does not work. Over **every** stored human turn — 1,209 of them, not a sample — the
four candidate patterns match a combined **3** turns (`i said` 0, `why did you` 0,
`you should have` 1, `not what i` 2), or 0.25%. A keyword detector's ceiling on this
corpus is therefore 3 detections. People correct in unboundedly varied phrasing and
the vocabulary cannot be enumerated. Every detector is therefore structural — a `promptSource`, a sentinel the harness writes, a JSON
field, a repeated key, a reversed string — with one exception, `ack-markers`, which
is lexical and marked SUPPLEMENTARY in the type system so it cannot quietly become
primary.

**`type == "user"` is not a human turn**, and this is the single most important number
in the census. Measured over 2,428 transcripts: 90,579 user records, of which 1,183
are `typed` and 26 `queued`. The rest are harness injections (`system`, `sdk`),
slash-command and skill expansions, and 84,556 tool results, which are not turns at
all. Reading every user record as a turn inflates the count **74.9x**, so
`human-turns` reports that factor alongside the count.

### Tier 2 — semantic classification (`pg-ccaudit classify`)

Two classifiers ship, and the naive one is the **bar**, not a fallback:

- `--classifier baseline` — "every typed turn following a tool call is a correction".
  Zero model calls, deterministic.
- `--classifier cli` — the semantic pass, via `claude -p --output-format json`. In-house
  rather than an external framework; see `docs/adr/0045-mistake-census-tiers-built-in-house.md`.

The run cost is reported on stderr whether or not the pass succeeded, because an
unbounded classification pass over a growing corpus is how this stops being run.
Calls are **batched** (10 candidates by default) because the per-CALL overhead of
priming the harness system prompt is measured at 21,882 cache-creation tokens — far
more than the candidate content.

`pg-ccaudit evaluate` scores both over the same gold set and **exits non-zero** if
the semantic classifier does not beat the baseline on correction F1. That comparison
is on the correction binary rather than multi-class accuracy, because a classifier
answering `not-a-mistake` to everything scores well on accuracy while finding
nothing. It also reports the measured **recall of the `Correction:` marker**
(rules M-1..M-3), so marker compliance is known rather than assumed.

### Tier 3 — routing and one ranked report (`pg-ccaudit report`)

Every finding carries **exactly one** route — global rule, workspace rule, skill,
slash command, subagent prompt template, hook, permission config, or an explicit
not-actionable close. Nothing is emitted unrouted, because an unrouted finding is a
finding nobody owns: it reads as work, belongs to no artifact, survives every review,
and is still there next census.

`is_sidechain` is what decides the subagent row, and its absence is what forced an
entire set of adopted instruction fixes to be re-routed by hand. A rule in the
always-on user rules does **not** reliably reach a subagent.

Mistakes and command failures are ranked in **one** list, not two, ordered by

```text
score = occurrences x (1 + cost_ms/1000) x preventability(route)
```

with the weights printed in the report so any row's position is re-derivable.

### Two things the ranking gets right that are easy to get wrong

**A span is only a cost when BOTH endpoints are agent actions.** The gap between the
agent's last action and a human turn, an interruption or a rejection is however long
the _person_ took to read, think and act. Measured, that was 8,390,705,460 ms
(2,330 hours) across 719 typed turns, and feeding it in as "cost" put the noisiest
signal at the top of the report by three orders of magnitude. Such findings are
therefore ranked with **no** cost term, on frequency and preventability alone.

**A zero from a detector is not evidence.** The report names every detector that
returned nothing, because a silently empty one is indistinguishable from a healthy
one — and there is a live example: `hook-rejections` is correct and returns zero rows
corpus-wide, because Claude Code writes `hookErrors: []` and puts the rejection in the
`tool_result` body instead. Collecting that signal elsewhere did **not** retire the
report: `hook-refusals-in-body` now finds the refusals, and `hook-rejections` still
runs, still returns zero, and is still named — because the day that zero changes is the
day the structured field started arriving, and suppressing it would discard the only
evidence of the transition.

**A hook refusal is never routed to "add a hook" by default.** The hook already exists
and already fired; that is the only reason there is a refusal to detect, so routing
there would rank a solved problem at the highest preventability weight in the table.
The class is genuinely mixed and only Tier 2 can split it — the `.git` guard has fired
on a `find … -not -path` command, which is approver-rule tuning, while the `sleep`
guard fired 80 times across 80 distinct sessions, which is a reflex an instruction
should have prevented. The existing taxonomy already expresses both, so no
signal-specific rule was added: `permission-friction` routes the false positives to the
approver, `guidance-defect` routes the instruction cases back to the instruction, and
anything unclassified falls through to the main-loop/subagent split.

### The undercount the report must always state

The operator sometimes writes a correction into a **file** rather than into a session:
the `feedback_*.md` memories under `~/.claude/projects/*/memory/`, and a workspace
`FEEDBACK.md` (18 such files found on this machine). Those corrections are
structurally invisible to a transcript census — there is no turn to detect — so a
transcript-derived correction count is a **lower bound**, short by an unknown margin.
`pg-ccaudit gold seed` counts the channel and `report` states it. Presenting the
transcript-only figure as "the correction rate" is wrong.

### The gold set is not in this repository

Every entry quotes a real transcript or the operator's own critique, so the default
location is beside the index (`$PG_CCAUDIT_GOLD`, else
`$XDG_DATA_HOME/pg-ccaudit/goldset.jsonl`). The only gold data in git is the small
synthetic fixture the tests use. Each entry records its **labeller**, because that
bounds what the evaluation proves: an agent-labelled set measures agreement between
two models, and only an operator-labelled one measures agreement with the person whose
attention the corrections cost.

An unlabelled entry from `gold sample` carries no `labeller` at all — there is no
sentinel constant for "awaiting a verdict" in the `gold` package (checked: `Entry`'s
only enum-like field is `Source`, not `Labeller`). Bead `pg2-uth8o`'s rebuild used the
plain string `pending-operator-review` for this state (applied to the JSONL data only,
not a code change) so a `grep` over the file distinguishes "still needs a person" from
"labelled" without decoding JSON. This is a **convention**, not something the tool
enforces — a future `gold sample` run still writes an empty `labeller`, and that is
fine (`Entry.Labelled()` keys on `class`, never on `labeller`).

#### Persistence: the set must not evaporate a second time

The set that existed before bead `pg2-uth8o` (63 entries: 45 agent-labelled +
18 file-channel) was deleted from `$XDG_DATA_HOME/pg-ccaudit/goldset.jsonl` with no
copy anywhere else, and was **unrecoverable** — it is genuinely gone, not merely
misplaced, because a hand-labelled verdict exists nowhere but that one file.

The **file-channel** portion is cheaply regenerable at any time — it is a
deterministic read of files that live independently of the gold set
(`feedback_*.md` under `~/.claude/projects/*/memory/`, plus a workspace `FEEDBACK.md`):

```bash
pg-ccaudit gold seed -feedback "$PN_WORKSPACE_ROOT/FEEDBACK.md"
```

The **hand-labelled** portion is not: once a person spends attention labelling a
sampled candidate's `class`, that verdict has no other source. Losing the file again
loses that work permanently, exactly as it did before this rebuild.

Chosen persistence strategy (do the OTHER option instead only with a documented reason
here): a plain backup copy, kept OUTSIDE `$XDG_DATA_HOME` so an `~/.local/share` wipe
cannot take out both copies at once, and outside git for the same reason the primary
file is outside git (every entry quotes real transcript text or the operator's own
critique):

```bash
cp "$PG_CCAUDIT_GOLD" "$PN_WORKSPACE_ROOT/.local-backups/pg-ccaudit/goldset.jsonl"
```

`$PN_WORKSPACE_ROOT` (the workspace root) is not itself a git repository, so nothing under
`.local-backups/` can be accidentally committed. This is a **manual** step — nothing
in `pg-ccaudit` runs it automatically — so re-run it after any session that adds
labels, most importantly after an operator labelling pass, since that is the
irreplaceable half of the set.

## Schema

`pg-ccaudit schema` prints it. `files`, `events`, `tool_calls`, `tool_results`,
`assistant_text`, `user_text`, plus the `feed_cursors` and `router_sessions`
side tables — exactly that set by default, asserted by a test, so anyone comparing
against the specification finds no surprises. `thinking` is
created **only** under `ingest --thinking`, which is off by default: thinking blocks
are ~94 MB corpus-wide and no shipped query reads them yet.

`user_text` is schema 2 (bead `pg2-oisvb`) and it applies the same rule as
`tool_results`, rather than reopening it. `text_len` is **always** populated so every
prose record stays countable; `text` is stored only for a real human turn or the
interruption sentinel. Measured, that is 0.4 MB — against ~35 MB to store every prose
record in full, most of it the same skill and slash-command boilerplate re-injected
thousands of times.

A schema bump **clears the database** so the next sweep re-ingests from zero. That is
the only correct migration here: the bumps that add captured data (schemas 1 to 2) add
data that was never written to the database in the first place, so there is nothing to
backfill from, and leaving the old rows in place would answer the new queries with
structurally valid, silently incomplete numbers.

Schema 3 (bead `pg2-pqsvsl`) changes no DDL. It excludes the status-line capture
files (`<session>.status.jsonl`, rate-limit records rather than transcript events)
from discovery, matching `claude-transcript`'s `DiscoverTranscripts`. The bump is
what purges the `files` and `events` rows an earlier sweep already wrote for them:
ingest never deletes a row for a file it stops discovering, so without the bump
those rows would keep inflating coverage counts. A full corpus re-ingest is measured at 2,430 files /
1.3 GB in 35 s.

### `router_sessions`: which router role started a session

A transcript does not record the environment of the process that wrote it, so the
events table cannot say which pg-router role, dispatch or work item started a
session. `router_sessions` (one row per Claude session id) adds that by joining two
logs pg-router already writes; nothing is captured from a session or its process.

| Column           | Source                                                                |
| ---------------- | --------------------------------------------------------------------- |
| `session_id`     | pool event log `uuid` (the Claude session id); primary key            |
| `ccpool_session` | pool event log `name`, equal to the handler log's `session`           |
| `role`           | handler event log `dispatch_end` `role`                               |
| `item_id`        | `dispatch_end` `item_id`                                              |
| `dispatch_id`    | `dispatch_end` `dispatch_id`                                          |
| `event_id`       | `dispatch_end` `event_id`                                             |
| `outcome`        | `dispatch_end` `outcome`                                              |
| `started_at`     | earliest pool log `ts` for the session                                |
| `ended_at`       | the `dispatch_end` `time` (the latest one when a session has several) |

The join is `pool.name = handler.session` for rows with `kind = "dispatch_end"`.
`pg-ccaudit ingest` runs it before the recorder feed, with these rules:

- Defaults: every `<state>/pg-router-ccpool*/events.jsonl` except the handler's
  directory (one per configured pool), and
  `<state>/pg-router-ccpool-handler/events.jsonl`, where `<state>` is
  `$XDG_STATE_HOME` or `~/.local/state`. Override with the repeatable
  `--router-pool-log` and `--router-handler-log`; `--no-router` skips the step.
- Numbered rotations (`events.jsonl.1`, `.2`, ...) of each log are read too.
- Incremental: each log file's size and mtime are remembered (in `feed_cursors`,
  under `router-log:<path>`). When none changed nothing is read; when any changed,
  all are re-read and the join is recomputed and upserted, so the two halves of a
  session may arrive in either order. A session appears once its `dispatch_end`
  row exists.
- A missing log is a warning on stderr and a no-op. A bad line is counted and
  skipped. No problem in this step fails the ingest.
- The table is created with `CREATE TABLE IF NOT EXISTS`: no schema-version bump
  and no re-ingest, because none of its data comes from the transcripts.

`denied-tool-calls`, `hook-refusals-in-body`, `retry-chains` and
`failed-reads-by-root` accept `--role NAME` (keep only that role's sessions;
`interactive` selects sessions with no `router_sessions` row) and
`--group-by-role`. Either option adds a trailing `role` column; `--group-by-role`
orders the row-level queries by role and, for `failed-reads-by-root`, makes the
group key `(root, role)`. Without them the results are unchanged. A database that
predates the table reports that `pg-ccaudit ingest` must run once first.

## Nix

Built with `mkGoApp` on the **gomod2nix** engine, Pattern A (`phillipg-nix-repo-base`
ADR 0008): `go.mod` and the committed `gomod2nix.toml` sit side by side at the
package root, there is no `vendorHash`, and no local `replace` means no `modRoot`.
Refresh dependencies with:

```bash
../update-gomod2nix-deps.sh .
```

`claude-transcript` was evaluated and **not** reused. Its `Event`/`Block` types
carry only what its three existing consumers need and omit every field this index is
about — the `tool_use` input, the `tool_result` `content` and `is_error`,
`parentUuid`, `isSidechain`, `cwd`, `gitBranch`, `durationMs` — and its reader is a
whole-file scan with no byte-offset resume, which is the one property T-1a makes
mandatory here. Adding those fields would change a type three other packages depend
on, for a smaller result than writing the ~150 lines of decoding this package needs.

## Tests

`go test ./...`, gated in `nix flake check` as `pg-ccaudit-go-tests`. Every
filesystem scenario is built in `t.TempDir()` from a committed fixture corpus under
`internal/ingest/testdata/`; **no test reads the real transcript corpus or the real
index**. Every canned query is asserted against hand-computed answers over that
fixture — "returns without error" is not the bar, because a query that silently groups
the wrong thing returns cleanly and reports a wrong number.

There are **three** fixture corpora and the separation is deliberate rather than
untidy: `corpus` (the failure census), `mistakes` (Tier 1) and `refusals` (the hook
refusals). Each new scenario set adds user records and error signatures, so folding one
into another would move every hand-computed answer in the older tests — `human-turns`'
record tally and `concentration-by-signature`'s signature count both shift — and a fix
to one query could then only be made by re-deriving assertions it has nothing to do
with.

The refusal fixture is **half negative cases**, and that half is the point. It carries a
`go test` failure body that quotes the hook's own refusal verbatim, an Edit payload that
discusses blocking, a successful `cat` whose output is full of refusal verbs, and the
permission layer's own denials — every one of which a naive text match counts as a hook
rejection.

## Ingest source: the recorder feed

`pg-ccaudit ingest` no longer reads Claude's `*.jsonl` files. It polls the
recorder daemon's change feed through four subscriptions, each naming source
`claude-transcript` (so a status file is never ingested) and each with its own
cursor kept in the `feed_cursors` table:

1. lines: every transcript line with its indexed scalar fields and no bodies (the
   `events` rows); a `system` line is also read once through `raw` for
   `hookCount` and `hookErrors`, which the recorder does not index;
2. tool calls and results without bodies (id, `is_error`, body length); a tool
   call's line is read once for its input, which the feed cannot project;
3. error bodies: only the results where `is_error` is true, read from the
   recorder's copy;
4. text: the human and assistant text records (thinking blocks only while the
   thinking capture flag is on), read from the recorder's copy.

`seq` is the record's offset within one file id and generation (`path` is
`<file>/g<gen>`), so the adjacency joins keep their meaning. A new subscriber
starts from a snapshot, an expired cursor resyncs from a snapshot, and a reset
entry is applied (by the lines subscription, which rewinds the other three to a
snapshot) before the records that follow it. With the recorder down, ingest says
"recorder offline", exits 0 and polls again at the next tick; it never falls back
to the files.

The recorder feed never fills the `files` columns `size`, `mtime`, `complete`,
`lines_ok`, `lines_bad` or `resume_offset`: each `files` row is a placeholder.
When every row is a placeholder, `pg-ccaudit status` (and the staleness note on
every query) says "not tracked on the recorder feed" and reports event, file and
session counts from `events` instead of an all-zero `coverage` table and "index
current"; `status --json` carries `recorder_feed` and `events`. The `coverage`
query itself is unchanged and still reads zeros on this feed.

Freshness on this feed does not use the placeholder columns. The staleness note
(and `status`) reports the newest and oldest indexed event `ts` and the number of
files with no indexed event, all from index end-reads. Two opt-ins add more:

- `--recorder` (on `status` and `query`, with `--socket` to name the recorder)
  asks the recorder for the newest record time it holds for the transcript source
  and reports the lag between that and the newest indexed event. It is bounded to
  5 seconds, and a recorder that is down is reported in the note, never fatal. The
  figure is the newest record time per file, the nearest thing the recorder
  exposes to a transcript's modification time.
- `status --fast` skips every scan of `events`: the event count becomes an upper
  bound (the largest rowid), and the distinct-session and files-with-no-event
  counts are omitted (the latter seeks `events` once per file). A test asserts
  with `EXPLAIN QUERY PLAN` that the fast statements never scan or probe `events`
  per file.

### Reading the database read-only

Prefer `pg-ccaudit query ...` (and `status`): both open the database with
`PRAGMA query_only` latched, so no statement can write, and the main database
file is never modified. They deliberately open the file read-write at the OS
level rather than with SQLite's `mode=ro`, because a `mode=ro` connection to a
WAL database fails with "unable to open database file" when the `-shm` file
cannot be created.

For ad-hoc `sqlite3` access to the large WAL database:

- `file:<db>?mode=ro` from an ordinary shell. It needs to read (and, if absent,
  create) the `-wal` and `-shm` files beside the database.
- `file:<db>?immutable=1` from a sandbox that cannot write next to the database.
  SQLite then skips the WAL and locking entirely, so it may read a stale snapshot,
  or an inconsistent one, while ingest is writing. Use it only when `mode=ro`
  fails, and treat the numbers as approximate.

A snapshot is resumable: each page is committed together with its position (a
`<subscription>.snapshot` row in `feed_cursors` holding the snapshot cursor and
the next page token), and the subscription's own cursor is saved only with the
last page. A run cut short by the recorder's read deadline therefore continues at
the next page on the next run, and that (retryable) deadline error ends the cycle
with "ingest INCOMPLETE: ... N "<subscription>" pages (M entries) saved by this run"
and exit 0. Repeated runs that save 0 pages for the same subscription are stuck; look
at the recorder's `query_timeout` log events. Pages with 0 entries are progress. A saved position the recorder rejects as expired restarts the snapshot
from the first page.

While any of the four subscriptions is loading (the first load, or a reload after
the recorder re-parsed files or a cursor expired), `status` and the note on every
query say "LOAD INCOMPLETE" and name the unfinished ones, and
`status --json` lists them in `loading` with `stale: true`. The lines load first, so
events can reach the present while `tool_calls` and `tool_results` are still empty.

Known gap: the recorder does not index `promptSource`, so it is filled only on
lines the ingest reads whole (user text, tool calls, error results).
`status` and `query` no longer compare the index with the disk.
