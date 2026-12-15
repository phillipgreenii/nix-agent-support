# pg-desk — gather

Gather is stage 1 of the pipeline (see [`pipeline-run.md`](pipeline-run.md)). It MUST call only
`pg-connector` — never `gh`, `bd`, `pjira`, or any other system client, per the composition rule
(D10) — and MUST read only the ids it is handed plus what the store already links; it MUST NOT
widen its scope to survey. Each fact lands in the `entity` table stamped with the `AsOf` time
`pg-connector` reported.

## Phase 9 inputs

Of the design's full input set, this phase gathers: `pr show`, `pr files`, `pr commits`, `ci
list` for the PR, `issue list --query work-beads` matched to the PR by metadata or title key, and
`issue deps --full` (for waiting-on-me). Every `pg-connector issue` exec — in gather, and later in
sync — MUST carry the beads backend's workspace variable (`PG_CONNECTOR_ISSUE_BEADS_DIR`,
falling back to `BEADS_DIR`) for the PR's own repository, because that backend refuses to run
without one.

- **INV-GATHER-1.** <!-- uuid: 14785b7f-52b1-4256-8651-23cbf9b5d1b9 --> A gather's `pr` reads MUST NOT pass `--fresh`. The daemon-backed GitHub backend owns the PR cache
  and its changes (ADR 0090), so a gather that runs because that backend delivered a change reads
  entity state the backend already keeps current, and it is the backend that decides how current each
  read is (`INV-CACHE-8` in `packages/pg-connector/docs/behavior/invariants.md`: a consumer that just
  detected a change passes `--fresh` only where the backend does not own its freshness). The same
  calls therefore cost no extra reads from the origin. The `issue` reads keep `--fresh`: the
  triggering entity pipeline's `issue show` MUST pass it, because `issue` is served by another
  backend that does not own its freshness, and a read without it could hand the hydration the very
  entity state the change was detected against. The head check (`pr head-check`, see
  [`operator-commands.md`](operator-commands.md)) keeps `--fresh` too: it is the precondition of a
  write, and a precondition MUST read its own writes. The secondary `issue show` lookups of linked
  tickets are display data and MAY be served from the cache.

The `issue list --query work-beads` answer covers every PR's beads, so the PR's stored facts MUST
keep only the part about that PR: its own work beads (matched by the same metadata or title key,
sorted by id, each passed through verbatim) and each source's name and status. The other PRs' beads,
the per-source counts and reasons and the id list MUST NOT be stored: nothing reads another PR's
bead out of a PR's facts, and keeping them made them most of every PR's stored size. An answer that
cannot be decoded is stored as received. Rows written before this rule shrink when their PR is next
hydrated; there is no backfill.

The `ci list` payload is stored verbatim with the PR's facts, so any per-job results it carries
travel with it (no separate store field or migration). Job results are optional: pg-connector
attaches them only to completed, non-passing runs on the PR's current head, so an absent `jobs`
list means "not fetched", never "no jobs". [`interpret.md`](interpret.md)'s review-exempt checks
rule reads them and treats their absence as not exempt.

**Per-run budget.** `pr files` and `pr commits` are keyed by `head_sha` in the store and are not
re-fetched when the head is unchanged. A `sweep` run skips stage 1 entirely for an entity whose
content hash is unchanged since its last run.

**Degradation.** A gather failure on any input other than the triggering entity itself degrades
that run: interpret proceeds with whatever it has, the interpretation is marked `degraded` naming
the failing input, and the run still exits `0` to pr-pool. A backend answering `unavailable` is
such a degradation. Only a failure to fetch the triggering entity itself is a hard failure (see
[`pipeline-run.md`](pipeline-run.md) for the resulting exit code).

A `pr show` that succeeds but reports a truncated review read is a degradation too. The connector
returns `connections.<threads|comments|reviews>.truncated: true` when its time budget or item cap cut
the set short, so the returned threads, comments or reviews are PARTIAL. Gather MUST mark the run
degraded naming `pr show truncated: <connections>`, and interpret MUST derive the same mark from the
stored `pr show` when the facts lack it. Nothing MAY conclude "no unresolved thread" from a truncated
set: the degraded interpretation keeps attention rules from raising on it (see
[`attention.md`](attention.md) INV-ATTNEVAL-6), and a degraded entity hydration keeps the previous
snapshot and stays due. A connection of exactly the cap, or an absent `connections` report, is
complete.

**`--change removed` handling.** Gather re-reads the triggering entity with `pr show`, and the
result decides what "removed" meant: `open` means the PR merely left the named query (only query
membership and match reasons update); `merged` or `closed` is a confirmed closure; `not_found` is
treated as a closure with reason `gone`, and the run exits `0`. An id the store does not know
about is a no-op.

## Phase 13 input: the Jira ticket-key scan

Phase 13 (docket `pg2-2j5ac.40`) adds a seventh input to the same PR-gather call above, for the
`pr`-triggered path only: every Jira ticket key found in the triggering PR's branch name, title,
and body — recognized by the configured `ticket_patterns` list, never a hardcoded pattern — is
looked up with `issue show <ticket-key>` (fanned out across every registered issue backend by
`pg-connector` itself, exactly like any other `issue show` call; gather does not pin `--backend`).
Each recognized key is recorded two ways:

- As a cross-reference row (`repo`, `pr`, `<pr-id>`, `issue`, `<ticket-key>`, evidence), written
  immediately as the key is recognized — one write per `(key, field)` pair, so a key found in more
  than one of branch/title/body is written once per field it appears in. This happens regardless
  of whether the paired `issue show` call below succeeded: the row records that the PR's own text
  references the key, independent of whether the tracker currently answers for it.
- Into the gathered facts, keyed by ticket key, when `issue show` succeeds — consumed by
  interpret's layered urgency signal (see [`interpret.md`](interpret.md)) without a second gather,
  including when the SAME stored facts are later re-interpreted by `run issue <jira-ticket-key>`
  (see [`run-issue.md`](run-issue.md)), which never re-gathers.

An unconfigured (empty) `ticket_patterns` recognizes no key at all — this input then makes no
calls, exactly its pre-Phase-13 behavior; this is a safe default, not a regression. A `not_found`
answer from `issue show` is a well-formed negative answer (the cross-reference row is still
written), not a degradation; any other failure degrades this run exactly like every other
non-triggering-entity input, naming `issue show`.

## Phase 13 input: linked threads (eighth input)

Phase 13's Slack-half sibling packet ("pg-desk run thread") adds an eighth input, in the same
place as the seventh (the `pr`-triggered path only; never on a `--change removed` re-read or a
sweep-unchanged skip): a passive STORE READ of every thread already cross-referenced to the
triggering PR (the `xref` table's forward lookup, `from_type="pr"`/`to_type="thread"` — the reverse
of [`run-thread.md`](run-thread.md)'s own xref writes). This is a store read ONLY — gather never
calls `pg-connector-thread-slack` itself; `run thread`'s own active cross-referencing, triggered by
the thread-me feed, is what populates these links in the first place.

Populated into the gathered facts as, at minimum, each linked thread's own id. A fresh fetch of the
full `Thread` entity (for its permalink) is a known, documented gap in this phase: no packet
through Phase 13 persists a thread's own facts anywhere this read could recover a permalink from
without a live `pg-connector-thread-slack` call, which this input is deliberately forbidden from
making. A read failure degrades this run exactly like every other non-triggering-entity input,
naming `linked threads`; zero linked threads is a normal, expected outcome (most PRs have none),
not a degradation.

## Stack parents

When the triggering PR's base branch is the head branch of an open PR in the same repository,
gather records that parent into the facts' `stack_parents` (nearest first): its id, head and base
branch, state, `mergeable` and `merge_state_status`. The chain is followed up with a depth cap and a
visited set, and ends at a merged, closed or unstored PR. This is a store read ONLY (the stored PR
rows, as the stack dependency source reads them), never a pg-connector call, so a parent's
mergeability is as current as its own stored row. A read failure degrades the run, naming
`stack parents`; a PR stacked on nothing has no stack parents, which is not a degradation. interpret
uses it for the stacked-parent conflict in [`interpret.md`](interpret.md)'s hard-blockers rule.

## Pending-review state (PR entity seam)

The PR adapter of the generic entity seam (the `pr` gatherer that `refresh`, `changes` and `show
--refresh` hydrate through) adds the PR's pending-agent-review state to its facts, after the inputs
above. It is not gathered by the legacy `run`/`sync` path, whose facts are unchanged, and not on a
`--change removed` re-read. One read, through `pg-connector`:

- **The pending review.** `pr review pending <id>`, the structured lookup of the acting identity's
  pending review (entity-change-flow design 9.1a), stored verbatim as `review_pending.result`
  (`{"pending": false, ...}` or the record with its review-level commit, `comments_total`,
  `comments_at_head`, `extra_pending_reviews`, `last_append` and `stale` flag). There is no second
  lookup implementation here: the counts, the head and the stale verdict are the connector's.
  "Stale" means nothing is anchored to the current head (no comment made at it, no body section
  for it, no review of the viewer at it); a review reused across heads keeps its old review-level
  commit and is not stale for that reason alone. A stored record without `comments_at_head`
  predates this and reads `unknown`.

The read does not degrade the hydration. A degraded hydration writes nothing, so the previous
snapshot (possibly "current" or "none") would keep standing as if it were fresh. A failed read is
recorded in the facts instead (`review_pending.error`) and read back as `unknown`; see
[`show.md`](show.md), "Pending review". A `not_found` answer, any other failure and a result that
is not a pending-review record are all failures.

The read is read-only: gather posts, deletes and submits no review and writes no bead.

## Issue facts and `issue_deps` (issue entity seam)

The issue adapter of the generic entity seam stores `issue_show` (the connector's `issue show
<id> --fresh` result, whose `deps` field holds the DIRECT typed edges `{id, type}`) and, only when
`hydration.read_issue_deps` is true, `issue_deps` (`issue deps <id> --full`: the recursive set the
issue is blocked by). The key, its default (`false`) and the failure rule (a failed deps read fails
the hydration) are in [`changes.md`](changes.md), "Issue-dependency hydration". The switch is read
where the pipeline builds the gatherer that hydrates issues, so `changes`, `refresh` and `run issue`
all honor it.

## Exit codes, telemetry, and logs

Gather has no exit code of its own; it contributes to `run`'s exit code (`0` on success or a
degraded fetch, `1` only when the failing fetch is the triggering entity itself — see
[`pipeline-run.md`](pipeline-run.md)).

Gather emits nothing over OpenTelemetry or Prometheus through Phase 13 (D24; OpenTelemetry export
is a later observability item, resolved by the observability review `pg2-7kizi`). Its activity is
part of `run`'s structured JSON log line to stderr; a degraded input (including a Jira `issue
show` failure, named `issue show`, or a linked-threads read failure, named `linked threads`) is
reported there, and `--verbose` includes it in the three-stage timeline.

## Out of scope

The ACTIVE half of thread cross-referencing — scanning a thread's own permalink/text for PR/issue
references and writing the resulting xref rows — is [`run-thread.md`](run-thread.md), not gather;
gather's own eighth input above is a passive read of links that command already wrote. Gather
keys the cross-reference rows it writes and reads by the repository the pull request's id names when
that is a configured repository, else the primary one (see [`config.md`](config.md), "Choosing a
repository"); a ticket key is looked up in the `beads_dir` of that repository.
