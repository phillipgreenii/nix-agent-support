# pg-router-source-pg-connector — behavior docs

`pg-router-source-pg-connector` is a small, standalone Go binary with four subcommands
(`changes`, `sweep`, `list`, `settle`) that lets a pg-router `[[query]]` command-type stanza consume
pg-connector without a shell/jq pipeline. It knows exactly two contracts — pg-connector's
`changes`/`list` wire envelopes, and pg-router's command-query rawItem array shape — and holds
NO state of its own: every fact it reports lives in pg-connector's own delta ledger (a sibling
component in this docket) or, for a backend that owns its changes (ADR 0090), in that backend's own
change feed, never in a file this binary writes itself.

This document is a plain statement of this adapter's own behavior, not a full application of the
repo's `behavior-docs` method (no separate actors/journeys/interfaces registers): the adapter has
no interface surface of its own beyond the two wire contracts already owned and documented
elsewhere (pg-connector's own `docs/behavior/interfaces.md`, pg-router's own
`internal/query/command.go` rawItem shape) — it is a pure translation layer between them.

## What it does

```mermaid
flowchart LR
    ROUTER["pg-router [[query]] stanza\n(command type)"]
    ADAPTER["pg-router-source-pg-connector\nchanges / sweep / list"]
    CONNECTOR["pg-connector\n(subprocess, exec'd — never a Go import)"]
    ROUTER -->|"execs, reads stdout JSON"| ADAPTER
    ADAPTER -->|"execs, reads stdout+stderr, reads exit code"| CONNECTOR
```

- **`changes <type> [<query>] --consumer <id> [--beads-dir <path>] [--retry-window <duration>] [--deferred-ack]`** —
  runs `pg-connector <type> changes [--query <query>] --consumer <id> --output json`, and reprints
  its response as one rawItem per reported change.

  **The query is optional (an unscoped consumer).** A call that names no query, or names an empty
  one, is an unscoped consumer: it reads the whole change feed of a backend that owns its changes,
  for the rows that backend delivers by its watched marker. The adapter then leaves `--query` out of
  the `pg-connector` call altogether (it never passes an empty one), so the umbrella forwards the
  call to the daemon without a query. A backend that does not own its changes cannot serve such a
  call; the umbrella answers for it as disabled with a reason that says a query is required, and
  that reason travels in the printed items' `degraded_reasons` like any other. The entity type stays
  required, and a third positional argument is a usage error. A consumer's metrics carry the label
  `query="other"` when it is unscoped (the daemon folds every non-configured query to `other`).
  `--retry-window` works for an unscoped consumer exactly as for a scoped one, so a deployment that
  stamps no `expiresAt` of its own MUST pass it: without it every event is born expired and a
  failed dispatch is never retried.

  **`cursor_expired`.** When the daemon refuses a poll with `cursor_expired:` (the consumer's cursor
  fell outside retention, for example after a store was moved aside), the umbrella answers with one
  degraded source whose reason is that message and no change, and acknowledges nothing. With a
  single owning backend (the unscoped consumer's case) that is a total failure: this adapter exits
  3, prints nothing on stdout, and writes `<backend>: cursor_expired: <message>` to stderr, so the
  producer tick of pg-router logs it and counts it as a failed source (`pg_router_source_failures_total`,
  the series the `pg-router-source-failure-rate` alert rule reads).
  The adapter never turns it into an empty list, which would read as "nothing changed". The
  recovery is a reset of the consumer (`--reset` on the umbrella call), which is the operator's
  step and not this adapter's. When another backend of the same call is healthy the outcome is
  degraded (exit 5, legacy 2) instead, and the reason travels in `metadata.degraded_reasons` of the printed
  items, as for any degraded source. Every printed item's `metadata.entity_id` is the
  bare entity id (always, bead `pg2-1ldvy`), and its `metadata.degraded_sources`
  names every backend that answered degraded on that ONE invocation (the same list on every item,
  never a per-entity fact). When at least one of those degraded backends also reported a reason
  (pg-connector's own `sources[].reason`), `metadata.degraded_reasons` carries it too, as a
  `{backend: reason}` map — omitted entirely when no degraded backend on that call reported one
  (bead `pg2-wa5uk`).

  **Cursor advance is at settlement, not at emit (ruling), for a query that opts in.** With
  `--deferred-ack` (which requires `--retry-window` and a backend that owns its changes) the adapter
  passes `--no-ack`, so `pg-connector changes` flushes its answer and acknowledges nothing. Without
  it the cursor still advances at emit, as before. Each printed item carries `ack` `{lane, token}`
  (lane is the backend name, token the position to acknowledge, section "Settlement" below), and
  pg-router acknowledges by running `settle`, which sends `changes-ack`, once every event up to that
  token has been accepted by every handler that matches it (pg-router `INV-EVT-10`). Delivery is
  at-least-once: a poll re-prints every row after the last acknowledged position, so an event that
  expired un-accepted, or a batch the adapter failed to print, is offered again at the next poll.
  A poll that returns no change acknowledges each succeeded source's `next_seq` itself. Pinned by
  `TestChanges_DeferredAck_PassesNoAck_CursorAdvancesOnlyOnSettle`, and the unchanged default by the
  renamed `TestChanges_WithoutDeferredAck_NeverPassesNoAck_CursorAdvancesAtEmit` (the existing
  pinning test, kept).

  `--retry-window <duration>` (bead `pg2-1ldvy`; default `0` = off) gives the router a bounded
  retry window per change. With the default, the item `id` is the bare entity id and the output is
  byte-identical to a call without the flag apart from `metadata.entity_id` and `metadata.emitted_at`; no `at`/`expiresAt` is
  printed, so every event is born expired and a failed dispatch is offered once (pg-router
  INV-EVT-4). Only when the window is greater than zero:
  - the item `id` becomes `<entity id>@<12 hex>`, the first 12 hex characters of the SHA-256 over
    the canonical JSON of `{change, source, entity_id, head_sha?, version?}` (keys in that order,
    `head_sha`/`version` taken from the entity only when it carries a non-null one). Nothing else
    reaches the digest: not `as_of` or `stale` (which vary per fetch; pg-connector's own ledger
    hash excludes the same two), and not content such as the title or comment counts. Two reports
    of the same row therefore get the same id (a crash re-report, or a repeated identical row,
    dedupes in the queue: "a duplicate, never a loss"), while a new head, a new change kind, or a
    different source gets a new id and is queued as a separate event even while the first is in
    flight. One exception, so that an entity which leaves a query and later re-enters it is offered
    again: for a row whose change kind is `added` and whose entity carries neither `head_sha` nor
    `version` (an entity with no revision marker, such as a bead), the digest input also carries,
    under `--deferred-ack`, the row's own `seq`, as a last key `seq`; otherwise the adapter's emit
    time at millisecond precision as a last key `emitted_at`. Such a row has nothing else that tells one entry into the query from the
    next, and the router never forgets an id it has delivered while it is retained (INV-EVT-3), so
    without the emit time every re-entry would hash to the id of the first one and be dropped as a
    duplicate. Every other row, including every `changed` row, is unaffected, so content-only changes
    of an entity that stays in the query still coalesce into the earlier event. The invariant this
    relies on: a re-printed row is the same log row, so it has the same `seq`, hence the same id,
    and the router absorbs it (INV-EVT-3), while a later `added` row for the same entity is a new
    log row with a new `seq`;
  - the item carries `at` (this invocation's emit time, UTC, whole seconds, one value for every
    item of the call) and `expiresAt` = `at` + window, so the router retries a failed dispatch of
    that event until `expiresAt` (INV-EVT-4) and dedupes the same id for as long as it is retained
    (INV-EVT-3).

  `as_of` and `emitted_at` are this adapter's own field names, not the router's: `as_of` is the
  moment a connector answer was read (a per-fetch value), and `emitted_at` is the moment this
  adapter printed a row.

  For a backend that owns its changes (ADR 0090), each reported change also carries a sequence
  number `seq`, the change `kinds` and the changed `fields`, and the adapter decodes all three and
  prints each, when the row carries it, on the item's `metadata` under the keys `seq`, `kinds` and
  `fields` (`fields` exactly as sent, never re-encoded). Each is independent: one that is absent or
  `null` is printed as nothing, and a row that carries none of them (a row from a backend that does
  not own its changes) prints exactly as it always did. A `seq` that is not a number, a `kinds` that
  is not an array of strings, or a `fields` that is not an array makes the call fail and print
  nothing on stdout. Only `kinds` and `fields` stay out of the digest above (plus `seq` for an added row without a revision marker under `--deferred-ack`, as stated there). The event id stays stable because
  each row carries its own `version` and `head_sha`: a row that is redelivered keeps its id even
  after a newer change to the same entity, and two rows for one entity in one poll get two ids.

  The suffix exists only on `changes` items. Every other query keeps bare ids. A consumer that
  uses `Item.ID` as a bead or entity id does NOT get a bare id from a retry-windowed `changes`
  call, including a ccpool role fed by `changes issue escalated-work`: the adapter always prints
  the suffixed id there, and the real entity id stays in `metadata.entity_id`. The ccpool handler
  (`pg-router-handler-ccpool`) therefore maps every dispatched item back to `metadata.entity_id`
  before it renders `{{.BeadID}}`, refreshes the bead or stamps the session's external id (bead
  `pg2-xbppib`), so a ccpool role, such as the escalation triager, sees the bare bead id; the
  command handler (`pg-router-handler-command`) deliberately does not, and a command role sees
  the router's own `<entity id>@<12 hex>` id. A negative window is a usage error.

  Known trade-offs of the digest, accepted with the retry window (bead `pg2-1ldvy`); they hold only
  for backends that do not own their changes:
  - **A -> B -> A flip.** If a PR's head goes A, then B, then back to A inside one window, the third
    report hashes to the first report's id and is deduped while that event is still retained: a
    rare lost update, caught by the next sweep. The emit time is deliberately NOT part of the
    digest, because it would defeat crash re-report dedup.
  - **Re-entry of a revision-less entity.** An entity with no `head_sha` or `version` that leaves a
    query and re-enters it (a bead escalated, handed away and escalated again) gets a new id on each
    `added` row, because of the emit time above; a `changed` row of an entity that stays in the
    query does not, and coalesces.
  - **Content-only changes on one head** (a comment, a label) are `changed` rows with the same
    head, so they share an id inside the window and coalesce into the first event; the next sweep
    picks up what the window absorbed.
  - **Id-only catch-up rows.** pg-connector's ledger holds hashes, not entity bodies, so a row it
    re-reports from the ledger (a catch-up after a missed or crashed poll) carries only
    `{"id": ...}`: no `head_sha`, so its digest is over `{change, source, entity_id}` alone and two
    such rows for one PR coalesce inside the window whatever their heads. Rows classified by the
    same call's own refresh carry the full entity and are unaffected.

  Event volume for a backend that owns its changes. Its rows carry a per-entity `version`, which is
  part of the digest, so every content change (a comment, a label, a review) is its own `pr.changed`
  event rather than coalescing into the first event on that head. This is intended: a desk-pr run is
  now a set of local reads, so per-change events are cheap and the periodic sweep is no longer
  needed to catch what the window would have absorbed. The shadow run measures the resulting event
  rate.

- **`sweep <type> <query>... [--since <bound>] [--beads-dir <path>]`** — runs
  `pg-connector <type> list --query <query> --ids-only [--since <bound>] --output json` once per
  named query (one or more); `--since`, when given, is forwarded unchanged to every call (a bound
  is an RFC3339 timestamp, a Go duration such as `40m`, or whole days; pg-connector parses and
  applies it, narrowing each list to entities updated in that window, and the adapter adds no
  parsing of its own), and when omitted the whole matched set is listed. A narrowed sweep only
  re-surfaces entities whose own last-updated time moved, so it does not re-surface a change that
  leaves that time alone (for a PR, a mergeability or CI change); a deployment that narrows its
  periodic sweep SHOULD keep a second, unnarrowed sweep on a longer period. For a backend that owns
  its changes (ADR 0090) the narrowed periodic sweep is retired, since that backend catches such
  changes itself, and the unnarrowed sweep stays as the longer-period backstop. The sweep unions the matched ids by reading each response's top-level `present_ids` array
  (never `entities`, which is always empty for `--ids-only`), and prints one rawItem per unioned
  id with `title` equal to the id and `metadata` exactly `{"change": "sweep"}`. It never runs a
  second, full fetch to backfill title/other fields — its purpose is a cheap reconciliation
  signal by id, not a content refresh.
- **`list <type> <query> --backend <binary> [--beads-dir <path>] [--title-prefix <p>] [--issue-type <t>] [--exclude-title-prefix <p>]...`**
  — runs `pg-connector <type> list --query <query> --backend <binary> --output json` (a full,
  non-`--ids-only` fetch), applies the post-filters (case-sensitive exact title prefix; exact issue-type equality; and the
  repeatable `--exclude-title-prefix`, which drops every entity whose title starts with any given
  prefix, case-sensitive and exact like `--title-prefix`), all ANDed together, and prints one
  rawItem per surviving entity, with `metadata` copied from the entity's own metadata map as-is.
  An empty `--exclude-title-prefix ""` is a usage error (it would match every title); with no
  `--exclude-title-prefix` the output is unchanged. Only `list` has this flag (not `changes` or
  `sweep`).

- **`settle <type> [<query>] --consumer <id> --lane <backend> --through <token>`** — the
  acknowledgement half of a deferred-ack query. Deferred acknowledgement is an opt-in of one query,
  not a default of the adapter. The adapter's `changes` subcommand gains `--deferred-ack`, which the
  operator sets on exactly the queries that declare `settle`. With it the adapter passes `--no-ack`
  (pg-connector `INTF-WIRE-ACK-1`) and the umbrella no longer acknowledges. Without it nothing changes, so the
  deployed queries that read a backend that does not declare `owns_changes` (the beads feeds are the
  live example) keep working: the umbrella marks such a row disabled under `--no-ack` and, when it is
  the only backend, fails the call `invalid_argument`. The adapter MUST refuse `--deferred-ack` (exit
  non-zero, a message that names the backend) for a backend that does not own its changes, and MUST
  refuse it without `--retry-window`. The only caller of `pg-connector <type> changes-ack` is the
  adapter's `settle` subcommand, which the core runs, never the core directly.

  `settle` runs `pg-connector <type> changes-ack --consumer <id> [--query <query>] --next-seq <N>
--backend <lane> --output json`, where `<N>` is derived from the token (section "Settlement"
  below), prints nothing on stdout, and exits 0 on success. A non-zero exit (including a refused or
  failed `changes_ack`) is the failure the core logs and retries. The `--backend <lane>` argument
  pins the acknowledgement to the one backend whose cursor the lane names (`changes-ack` accepts
  `--backend`, pg-connector `INTF-WIRE-ACK-2`). `--beads-dir` is not offered on `settle`: it has no use for an
  `owns_changes` backend. A consumer reset is an operator step and is not signalled by the adapter.

  **Settlement.** For each source row of a `changes` answer, the adapter assigns the lane (the
  backend name) and tokens as follows:
  - Each item's token is its own `seq`, rendered as a decimal string.
  - The **last** item of a lane in the call carries the source row's scanned `next_seq` instead of
    its own `seq`, because `next_seq` is the position the umbrella acknowledges (pg-connector `INTF-WIRE-ACK-2`:
    "the scanned `next_seq` of a `sources[]` row, not the `seq` of the last change returned").
    Acknowledging `next_seq` once the last item is settled also moves the cursor past scanned rows
    that produced no change.

  A mid-batch `seq` is a valid token: the feed's Ack treats `next_seq` as "received everything up to
  here", a value at or below the stored position is a no-op, a value above the log head is refused,
  and a poll returns the rows after the stored position in ascending `seq`. A row's own `seq` is
  therefore an exact position. The adapter MUST emit each lane in the umbrella's order, ascending,
  without coalescing or reordering rows (an entity changed twice in one poll is two items), because
  the core's frontier is list order.

  **Item ids under `--deferred-ack`.** A query that declares `settle` MUST use per-change ids. The
  adapter refuses `--deferred-ack` without `--retry-window`, so every item id is
  `<entity id>@<12 hex>` of a change digest. Without per-change ids, an entity id retained while its
  lane's frontier is held would make a new change of that entity a duplicate (INV-EVT-3 lane
  retention): the core would drop it and the source's cursor would pass it, a silent loss. The digest
  already keys on `version` and `head_sha`, so two different changes of one entity differ, and a
  redelivered row (same entity, same version) has the same id and is absorbed. For the rare row with
  neither marker the digest input carries the row's own `seq` as its last key, in place of the emit
  time, so a redelivered row is the same id and a re-entry (a new log row, new `seq`) is a new id; a
  row without `seq` cannot occur under `--deferred-ack`. A query without `--deferred-ack` keeps
  today's rule. Ids of such rows change on deploy for a query that opts in: anything retained under an
  old id is not de-duplicated against the new id once, at the cutover (one duplicate per held row,
  bounded by the poll in flight). An id is opaque to handlers, so a `seq`-dependent id is acceptable.

## Entity types

`<type>` is a free-string positional passed straight to pg-connector as the capability name; the
adapter has no allowlist of types. What a type can do is decided by pg-connector's own verbs:

- **`calendar`** has a `changes` verb, so `changes calendar <query> --consumer <id>` works like
  `pr`/`issue`/`thread`: one rawItem per change with `type` `calendar`. A calendar entity carries no
  `head_sha` or `version`, so with `--retry-window` two `changed` reports of one event inside the
  window share an id (the same content-only trade-off listed above).
- **`mail`** has NO `changes` verb, and its `list` has no `--query` flag, so `changes`, `sweep` and
  `list` all fail for `mail` today (exit 1, pg-connector's `unknown flag: --query` on stderr).
  Polling new mail through this adapter needs a mail delta feed in pg-connector first.

## Exit codes

This binary's own exit codes are the shared workspace codes of `x/exitcode`
(`github.com/phillipgreenii/x/exitcode`), never pg-connector's own codes re-emitted as its own.
pg-router's command-query runner treats `0` as success, `9` as busy and every other code as a
failed source, so the distinct failure codes are for operators and scripts:

| pg-connector's own CLI exit                                           | This adapter's own exit | What happens                                                                                                                                                                                                                                              |
| --------------------------------------------------------------------- | ----------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 0 (complete) or 5 `Degraded` (a legacy 2 is accepted too)             | 0                       | stdout JSON parsed; rawItems printed (degraded backends, and any reason they reported, named in the items)                                                                                                                                                |
| 3 `Unavailable` (total failure), or pg-connector could not be started | 3 `Unavailable`         | nothing printed on this adapter's own stdout; pg-connector's own captured stderr is copied to this adapter's own stderr for diagnosis, and any `sources[].reason` pg-connector's own stdout carries (a `cursor_expired:` reason included) is appended too |
| 8 `Denied` (unauthenticated)                                          | 8 `Denied`              | as for 3                                                                                                                                                                                                                                                  |
| 1 (invalid_argument/other) or any other code                          | 1 `Error`               | as for 3                                                                                                                                                                                                                                                  |
| (none: this adapter's own command line is wrong)                      | 2 `Usage`               | an unknown verb or flag, a missing required flag, a wrong argument count, a negative `--retry-window`, an empty `--exclude-title-prefix`, or `sweep` with no query name; the diagnostic is on stderr and pg-connector is never run                        |

The legacy `2` for degraded is the umbrella's pre-shared-code value (2 is now the shared usage
code and degraded moved to 5). The adapter accepts both so it and the umbrella can land in either
order; a new umbrella's usage exit 2 carries no items JSON on stdout, so it still ends as a
failure here.

A pinned poll (`--backend <binary>`) against a beads backend can find the backend's own `bd`
budget with no free slot within its wait bound: pg-connector then reports `unavailable`, which is
**retryable**. This adapter treats that outcome as a **skipped poll**, not a failure: it exits 0,
prints an empty item array (`[]`) on stdout and one line on stderr saying the poll was skipped
because the `bd` budget was full. pg-router therefore sees a poll that found nothing new, logs no
"source failed" warning and counts no source failure, and the source is polled again at its next
tick. The decision, with the options it was weighed against:

- **Chosen: map the denial to a skipped poll in this adapter.** A denial is the budget doing its job
  (capping load on the tracker's dolt server), not a fault in the source, and it happens before any
  `bd` process starts, so nothing was read, written or acknowledged: pg-connector's ledger cursor
  does not move, and the next poll sees everything this one would have. The denial is recognised
  only when pg-connector's own failed call reported at least one `sources[]` reason and EVERY
  reason carries the marker text `bd budget denied (retryable)`. A genuine `bd` failure (a crash, a
  timeout, an auth error), a degraded row with any other reason, a failure with no reason, and a
  mixture of a denial with any other reason are all still failures (exit 3 for pg-connector's total failure).
- **Rejected: raise the budget's wait bound.** The bound MUST stay shorter than the shortest pinned
  poll interval (10 seconds) so a denied poll ends before the next starts; a bound of about 15
  seconds breaks that, and a longer wait does not stop a denial when the budget stays full, it only
  delays it.
- **Rejected: reserve read slots for pg-router.** Interactive and drain `bd` calls share the one
  budget on purpose; a router-only reserve idles slots they could use and changes the capacity
  model for a condition that is already harmless.

For `sweep`, a denial on any named query skips the whole poll (empty array), never a partial list.

`sweep`'s own "zero query names given" case never reaches a pg-connector subprocess at all — it
is classified directly as the same non-zero exit, with this adapter's own usage message on
stderr.

## Telemetry (D24)

This binary emits **no OpenTelemetry or Prometheus telemetry of any kind**. It has no metrics
exporter, no tracer, and no persistent process — every invocation is a single one-shot CLI call
that execs pg-connector once (or, for `sweep`, once per named query) and exits.

Logging is stderr-only, and only on a failure path: on a total-failure or invalid_argument
outcome from pg-connector, this adapter copies pg-connector's own captured stderr bytes verbatim
to its own stderr, and — since pg-connector's own stderr is always empty for an ordinary fan-out
failure by design — additionally decodes pg-connector's own stdout JSON for any `sources[].reason`
a degraded/failed backend reported and appends that too (bead `pg2-wa5uk`; this is what lets the
real cause, e.g. a rate-limit message, survive all the way to pg-router's own producer-tick WARN
log instead of a bare "exit status N"); on a purely local usage error (e.g. `sweep` given zero
query names, or a malformed JSON response this adapter could not decode), it writes its own
one-line diagnostic to stderr instead. On success it writes nothing to stderr at all — the printed
rawItem array on stdout is the only output.

## Realization gaps

This set's **realization-gap register** (the method's realization-gap rule): intended behavior this adapter has not
built yet, one row per gap. This README states behavior in sections rather than in id-bearing
elements, so the first column names the section the gap is against.

| Element | Intended                                                                                                                                | Where the implementation stands                                      | Tracked by                 |
| ------- | --------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------- | -------------------------- |
| `sweep` | for a backend that owns its changes the narrowed periodic sweep is retired and the unnarrowed sweep stays as the longer-period backstop | no backend owns its changes yet, so both sweeps are still configured | `pg2-z5fax` (later phases) |

## External references

This adapter cites three invariants that the pg-router set owns, because pg-router's event queue is
the consumer of what it prints, and two interfaces that the pg-connector set owns, because the
umbrella's `changes` and `changes-ack` calls are what it reads and settles through.

| Name              | What it is                                                                                                                                     | Owner set-path                                                           | Owner UUID                                                                                                                                              |
| ----------------- | ---------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `INV-EVT-3`       | the core de-duplicates by event `id` across the retained id set                                                                                | `phillipgreenii-nix-agent-support · packages/pg-router/docs/behavior`    | [d54ad229-ed48-4862-aa27-bc2181b4d6c4](https://github.com/phillipgreenii/nix-agent-support/blob/main/packages/pg-router/docs/behavior/invariants.md)    |
| `INV-EVT-4`       | retry is bounded by the event's expiry, evaluated at attempt time: an attempt made after it expired is that handler's last                     | `phillipgreenii-nix-agent-support · packages/pg-router/docs/behavior`    | [840afb74-2159-447f-985b-33b27dfc35da](https://github.com/phillipgreenii/nix-agent-support/blob/main/packages/pg-router/docs/behavior/invariants.md)    |
| `INV-EVT-10`      | a cursor-feed source's cursor moves only on settlement                                                                                         | `phillipgreenii-nix-agent-support · packages/pg-router/docs/behavior`    | [7ec4604c-764f-4fac-b0f8-b1e3fe8789bb](https://github.com/phillipgreenii/nix-agent-support/blob/main/packages/pg-router/docs/behavior/invariants.md)    |
| `INTF-WIRE-ACK-1` | a forwarded `changes` call accepts `--no-ack`: the umbrella flushes its output and acknowledges nothing, leaving every position for the caller | `phillipgreenii-nix-agent-support · packages/pg-connector/docs/behavior` | [5cc545cb-cd5d-4c09-b4f1-49bd3cbb6d82](https://github.com/phillipgreenii/nix-agent-support/blob/main/packages/pg-connector/docs/behavior/interfaces.md) |
| `INTF-WIRE-ACK-2` | the `changes-ack` verb acknowledges the scanned `next_seq` of a forwarded `changes`, an empty poll included                                    | `phillipgreenii-nix-agent-support · packages/pg-connector/docs/behavior` | [11ebd164-3c10-4d90-8c40-05624cbe07d0](https://github.com/phillipgreenii/nix-agent-support/blob/main/packages/pg-connector/docs/behavior/interfaces.md) |

## Out of scope

- The delta-ledger engine and the `changes`/`ledger show`/`ledger clear` CLI verbs this adapter's
  own `changes`/`sweep` calls consume — owned by pg-connector itself (this docket's sibling
  packets).
- The GitHub fingerprint cursor and the three ZR `[[query]]` stanza rewrites that actually invoke
  this adapter — this docket's sibling packets.
