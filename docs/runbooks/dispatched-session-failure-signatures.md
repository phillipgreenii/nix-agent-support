# Runbook: dispatched-session failure signatures (first seen, how often)

Bead: `pg2-8rgnl`. Contract: `INV-CCH-9`'s "Dispatch result" bullet in
`packages/pg-router-handlers/docs/behavior/invariants.md`.

## What is recorded

When a session dispatched by `pg-router-handler-ccpool` or `pg-router-handler-command` fails, exits without completing its bead,
or is hard-stopped by the budget watchdog, the handler appends one `dispatch_result` record to its
event log, `<stateDir>/events.jsonl` (the state directory is `originProbe.stateDir`, else the
handler's default state directory). Each record carries `time`, `failure_signature`,
`signature_evidence`, `role`, `pool`, `bead`, and `session`. A budget hard stop also carries
`limit`, `used`, and `cap`.

`dispatch_result` is the failure outcome only: every row carries a `failure_signature`. A dispatch
that did not fail writes a `dispatch_end` record instead (`outcome` `completed`, `unclaimed-end`,
`peer-held`, `needs-input-stalled` or `interrupted`), so the queries below never see a success. A
command-backed role writes the same `dispatch_result` with an empty `pool` and `session`.

`failure_signature` is one of `git-auth`, `git-network`, `mount-or-path`, `budget`, `index-lock`,
`api-transient`, `api-rate-limit`, `api-auth`, `context-limit`, `session-errored`, `session-idle`,
`session-gone`, `permission-denied`, `needs-person`, `transient` (these three only on a hand-back, from the
worker's own `HANDBACK reason=` line), `launch-failed`, or `unknown`. A worker that hands its bead back writes a
`dispatch_end` with outcome `handed-back` and the same `failure_signature` and `signature_evidence` fields. `signature_evidence` is redacted and at most 300 characters. There is
no metric and no separate store: the event log is the record.

```mermaid
flowchart LR
    S["session fails or is hard-stopped"] --> C["classify last 64 KB of transcript\n+ last observed ccpool session facts\nBEFORE the session is closed"]
    C --> E["dispatch_result event\n(failure_signature, evidence, role, pool, bead, session)"]
    E --> J["jq recipes below"]
```

## Recipes

Set `LOG` to the event log path. The recipes were verified against the fixture
`packages/pg-router/internal/handlers/executor/testdata/dispatch-results.jsonl`, which a Go
test (`TestRunbookRecipes`) runs when `jq` is on `PATH`.

First occurrence of signature `git-auth` (change the signature to look at another):

```bash
jq -s 'map(select(.kind=="dispatch_result" and .failure_signature=="git-auth"))
       | min_by(.time) | {time, role, pool, bead}' "$LOG"
```

Counts per day, per signature:

```bash
jq -r 'select(.kind=="dispatch_result") | "\(.time[0:10]) \(.failure_signature)"' "$LOG" \
  | sort | uniq -c
```

Counts per signature, role, and pool:

```bash
jq -r 'select(.kind=="dispatch_result")
       | "\(.failure_signature) \(.role) \(.pool)"' "$LOG" | sort | uniq -c | sort -rn
```

Fixture output for the first recipe is `2026-09-23T14:01:00.000000000Z` / `worker` / `default` /
`zr-1`; the second prints `2 2026-09-23 git-auth`, `1 2026-09-24 budget`, `1 2026-09-24 unknown`.

## Reading the result

- `api-transient`, `api-rate-limit`, `api-auth`, and `context-limit` mean Claude Code wrote that
  API error into the transcript tail (a 5xx or `529 Overloaded`, a dropped socket or idle
  stream; a usage limit, a spend limit such as `You've hit your individual spend limit`, or a
  429; a 401 or `Please run /login`; `Prompt is too long`). Evidence is the matching transcript
  line.
- `unclaimed_end` records (a drain session that ended without claiming its bead) carry the same
  `failure_signature` and `signature_evidence`, and still no `dispatch_result`. An end whose
  signature is `api-rate-limit`, `api-transient` or `api-auth` (an expired login; operator ruling,
  Phillip, 2026-12-02) is exempt from the two-strike policy: the bead
  gets no `drain-unclaimed-end` label and no `human` (an existing label is left as it was), and the
  handler's error carries `session ended on a usage limit or API outage`, which pg-router counts as
  `reason="usage-limit"`. Every other signature keeps the two strikes. To list the exempt ends:

  ```bash
  jq -r 'select(.kind=="unclaimed_end" and (.failure_signature=="api-rate-limit"
         or .failure_signature=="api-transient" or .failure_signature=="api-auth"))
         | "\(.time) \(.role) \(.bead) \(.failure_signature)"' "$LOG"
  ```

- A session that DIES (the `dispatch_result` path, not an unclaimed end) with signature
  `api-rate-limit` or `api-transient` is exempt from the role's failure action too, for every
  role including the escalation triager: the claim is released, the bead gets no `human` and no park
  note, and the handler's error carries the same `session ended on a usage limit or API outage`
  text. The `dispatch_result` is still written. To list them:

  ```bash
  jq -r 'select(.kind=="dispatch_result" and (.failure_signature=="api-rate-limit"
         or .failure_signature=="api-transient"))
         | "\(.time) \(.role) \(.bead) \(.failure_signature)"' "$LOG"
  ```

- `session-errored`, `session-idle`, and `session-gone` mean no transcript text explained the
  exit, so the ccpool session facts last observed named it: state `errored` (a StopFailure with
  no recognizable error text), state `idle` (the turn ended and the bead is not complete), or a
  dead pane or a row that left the list. Their evidence, and the evidence of `unknown`, is the
  facts line (`ccpool-session: state=... live=... present=... close_reason=...`) followed by
  `| tail:` and the last three non-empty transcript lines, so it is never empty. ccpool exposes
  no process exit status or signal, so none is recorded.
- A `session-idle` on a `close-or-release` or `close-or-handback` (drain) role means the session's transcripts were quiet
  for the window AND no Bash call was still unanswered inside its declared timeout plus a 30 second
  grace (bead `pg2-r4ig2`; before it, a subagent inside one long hook run was closed as
  `session-idle` with its call killed, tool result `Exit code 137`). So a `session-idle` whose
  subagent transcript ends in a Bash `tool_use` with no `tool_result` is only possible after the
  call's timeout plus grace passed (a hung call, or a dead session): read the tail of the newest
  file under `<session>/subagents/`. A call started with `run_in_background` is not seen by this
  test.
- A `session-idle` with `live=true` on any role also means that the transcript showed no unended
  Monitor inside its timeout and no unended background subagent within two hours of its launch: a
  session that waits on either is not ended (`INV-CCH-28`). If the evidence tail says that the
  session waits on one, the handler that wrote it predates that rule, or the harness changed the
  wording of its records: compare the transcript's tail with the fixtures in
  `packages/claude-transcript/testdata/pending`.
- An `unknown` signature means the session was still alive and working when the failure was
  recorded (for example, `not complete within MAX_WAIT`), or no session row was ever observed. It
  is not evidence of success or of a specific cause; read its evidence.
- A stop the handler's own code decides (a budget stop, a session death, a wait bound, a stall, an
  unclaimed end, a pool eviction, an unsplittable or failed split) on a work bead that carries none
  of `escalated`, `human` or `attention` files ONE open `support-request` that blocks the work bead
  (metadata `filed_by=pg-router-handler` and `stop_cause`, the cause, kind and rung from the case
  table of ADR 0141), and the claim is released only after the blocking edge is read back. The work
  bead itself carries none of `escalated`, `human` or `attention`. The event log records the filing
  as `support_request_filed` (`cause`, `rung`, `support_request`, `reused`, `repeat`), a degraded
  filing (tracker without the type, or a failed filing) as `support_request_degraded`, and a stop
  that files nothing because the bead is already labeled as `support_request_skipped`. A role whose
  `on_failure` names the removed value `add-human` fails `pg-router doctor` and the deployment
  build; it names `support-request` now.
- Records written before this change do not exist; "first seen" is the first record in the log,
  not the first failure ever.
- If a metric is wanted later, file a separate bead deciding the wire transport; the handler has
  no OTel emitter.
