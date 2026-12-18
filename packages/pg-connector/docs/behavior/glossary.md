# Glossary — pg-connector

Vocabulary for pg-connector's own umbrella and wire protocol. A concrete backend's own external
system (GitHub, beads, local git, …) defines its own terms, out of this set's scope.

## Tiers and roles

- **Tier 1 — umbrella** — `pg-connector` itself: the sole user-facing CLI, the sole holder of the
  shared entity-type schemas and the wire protocol, and the registry that resolves a capability to
  its backend(s). A **Facade** over N pluggable backends.
- **Tier 2 — backend** — one thin binary per (entity type, external system) pair, speaking only the
  wire protocol, with no independent CLI identity a human types directly (a daemon-backed
  backend MAY offer `status`; `ACTOR-BACKEND`). An **Adapter**
  translating one external system into a capability's generic wire contract, realized as a
  **process-boundary adapter** (a separate OS process, not an in-language object).
- **Tier 3 — consumer layer** — tooling built on top of pg-connector's own verbs (a TUI, a pg-router
  role, …); out of this set's scope (`## Scope`).
- **Backend implementer** — the role of building a Tier-2 backend against a capability's Provider
  interface and the wire protocol; realized by `ACTOR-CONNECTOR-OP` acting in that capacity, mirroring the
  method's own convention of not minting a second actor purely for a build-time role. For the two
  cross-cutting capabilities (`attention`, `search`) this role has a second shape: a **standalone
  plugin** — a binary implementing nothing but `attention.Provider`/`search.Provider`, composing
  `pg-connector`'s own other verbs instead of talking to an external system directly (see
  "Cross-cutting capabilities" below).

## Capabilities and entity types

- **Capability** — the general term: a single-purpose Go `Provider` interface plus its own
  wire-op catalog. An interface's name and method set MUST correspond to exactly one capability
  and MUST name no backend/system (`INV-CAP-1`). The **entity types** below plus the two cross-cutting capabilities `attention`/`search` (see
  "Cross-cutting capabilities"), which are capabilities but NOT entity types — neither is tied to
  one kind of external record.
- **Entity type** — a capability tied to one kind of external record: one of `pr`, `issue`, `ci`,
  `scm`, or `alert` in this set's extent (`thread`/`calendar`/`mail` are likewise entity
  types). Every entity type is also a capability; `attention`/`search` are the
  two capabilities that are not entity types.
- **`pr`** — a pull/merge request: identity and review/feedback state. Carries no
  category/disposition write fields of its own — bead pg2-2j5ac.28.7 retired the `categorize`/
  `feedback_set` ops (no backend keeps category state, `D3`); category/disposition are re-derived by `pg-desk`'s
  interpreter rather than persisted by any backend.
- **`issue`** — a tracked issue (Jira/beads/GitHub Issues, …): identity, state, and read+write ops
  (show, create, comment, transition).
- **`ci`** — a build/run linked to a PR: identity, status/conclusion, and read+write ops (list
  runs, get logs, rerun failed).
- **`scm`** — local git state (worktrees, cwd→branch resolution); unlike the other three, it syncs
  no remote entity.
- **`alert`** — a currently-firing signal from a monitoring system: read-only, firing-only
  (`INV-ALERT-1`), with backends that implement `attention` directly (`INV-ALERT-7`).
- **`mail`** — an email message in a mailbox: read-only listing and search, mark read/unread,
  archive/unarchive, and attachment fetch, with NO delete operation of any kind (`INV-MAIL-1`).
  Its sender is one `"Name <email>"` string (`INV-MAIL-2`), and its optional mailbox-priority tag is
  never an attention input (`INV-MAIL-3`).
- **Alert** — the `alert` entity's shared wire shape: a provider-namespaced stable `id`
  (`INV-ALERT-3`), `provider`, `title`, optional `description`/`severity`/`acknowledged`/`url`,
  `since`, flat `attributes`, per-provider `extensions` (opaque to Tier 1), `as_of`, and an
  always-false `stale`. It has no state field: an alert that resolves leaves the list.
- **Firing** — the only alert state the capability reports. A query narrows within the firing
  set and MUST NOT widen it (`INV-ALERT-1`).
- **Acknowledged indicator** — the OPTIONAL `acknowledged` field on an alert. Absent means "this
  source cannot express it", never "unacknowledged" (`INV-ALERT-2`). An acknowledged alert stays in
  attention at a one-level-lower severity (`INV-ALERT-8`).
- **Episode** — one firing interval of an alert (`rule_id`, optional `alert_id`, `started_at`,
  optional `ended_at`; omitted `ended_at` means still firing), returned by `alert history`.

## Cross-cutting capabilities

- **Attention** — a cross-cutting, fan-out-only capability (no targeted form at all): "everything
  that currently qualifies for attention," aggregated across every backend registered under
  `attention.sources`. Unlike `pr`/`issue`/`ci`/`scm` it is not tied to one entity type — an
  attention item's own `type` field names whatever kind of thing a source reports (a PR, an
  issue, a CI run, …) — and it MAY be implemented either by a capability's own Tier-2 backend
  alongside its normal ops, or by a dedicated standalone plugin implementing nothing else.
- **Attention item** — the attention capability's shared wire shape: `{type, id, summary}` plus
  an optional `severity`, an optional `url` (the item's own page, or a calendar event's meeting join link; never defaulted —
  `INV-ATTN-URL-1`) and an optional `group` (`{key, label}`, the item's work-context group, never
  defaulted — `INV-ATTN-GROUP-1`). Deliberately stateless — it MUST NOT gain any acknowledge/hide/unhide
  field or method; resolving the underlying condition is how an item stops appearing, entirely
  out-of-band from this capability.
- **Severity** — the attention capability's closed four-value enum (`low` | `medium` | `high` |
  `critical`), each with a canonical rank used only by `attention list`'s own merge/sort
  (`INV-ATTN-1`) — never to default a source's own unopinionated (omitted) severity.
  A `calendar` backend derives it from time, not a static label: `low` far out, `high` within the
  lead time, `critical` while the event runs (`INV-CAL-2`..`INV-CAL-7`).
- **Search** — the second cross-cutting, fan-out-only capability: "every result a query matches,"
  reported per-source and never merged across sources (unlike attention's own dedup). Same two
  implementer shapes as attention — a capability's own Tier-2 backend, or a dedicated standalone
  plugin (`INV-SEARCH-1`).
- **Search result** — the search capability's shared wire shape: the core `{type, id, title, url,
source}` plus an optional `attributes` map carrying whatever type-declared or backend-declared
  extension attribute a query's `fields` list requested and the returning backend chose to
  populate. Carries no score/rank/relevance field under any name.
- **Activity** — the third cross-cutting, fan-out-only capability: "what the operator did, and
  what happened to their entities, within a time range." Range-shaped and stateless — it has no
  cursor, no ledger and no cache entry — and its results are concatenated across sources in
  configuration order, each row carrying its `source`, never merged, deduplicated or capped.
  Implemented by a capability's own Tier-2 backend, scoped to the operator's own identity.
- **Activity item** — the activity capability's shared wire shape: `{id, kind, entity_type,
entity_id, occurred_at, summary, as_of, stale}` plus an optional `approximate` marker, an
  optional `url` and `labels`, and an opaque `fields` map the umbrella passes through unread. The
  `kind` values are source-defined.
- **`attention.sources` / `search.sources` / `activity.sources`** — the three top-level,
  always-list-valued registry keys backing these capabilities, siblings of — never nested under —
  `connector.<type>` (`INV-REG-3`). A backend name MAY be registered under one of these AND under
  a `connector.<type>` entry at once (the same binary answering more than one capability); its
  health under one registration is reported independently of the other, and none of the keys
  participates in `auth status`'s or `config validate`'s own fan-out (`INV-REG-3`).

## Registry

- **Registry** — the `connector.<type>` configuration the operator authors, resolved by the
  umbrella into the backend instance(s) registered for each capability (`INV-REG-1`).
- **Instance** — a registry entry `{name, command}`; its name is the backend's identity, its
  command the argv the umbrella runs (`INV-REG-4`). A plain string is the instance whose name and
  sole command word are that string. An instance MAY list
  `previous_names` so its ledger survives a rename (`INV-REG-4`).
- **List-valued entry** — a capability whose registry entry names zero or more backends (`pr`,
  `issue`, `ci` today); a **fan-out** op queries every one of them.
- **Single-valued entry** — a capability whose registry entry names exactly one backend (`scm`
  today, by design — it has no analogous multi-backend future).
- **Targeted-op resolution** — resolving a targeted op to exactly one registered backend for its
  capability: the capability's registry entry names exactly one backend, or (with more than one)
  the umbrella resolves directly to the one the operator names via `--backend`, or — for an
  **id-keyed** op only (`show`, `files`, …) — tries each registered backend in registration
  order, stopping at the first non-`not_found` answer. An **id-less write** (`issue create`
  today) has no try-each fallback: with more than one registered backend and no `--backend`, it
  hard-fails as a CLI-level error (`INV-REG-2`).
- **`--backend <binary>`** — the flag every `pr`/`issue`/`ci`/`scm` Tier-1 verb accepts (`attention
list`/`search` accept no such flag — see "Cross-cutting capabilities" above) to resolve directly
  to one named, already-registered backend: on an id-keyed targeted op it skips the try-each
  policy above, on `list` it pins the fan-out to that one backend, and on an id-less write with no
  meaningful fan-out (`issue create`) it resolves an otherwise-ambiguous multi-backend
  registration explicitly (`INV-REG-2`).

## The wire protocol

- **Wire protocol** — the one-shot, exec-per-call, JSON-on-stdin/JSON-on-stdout contract every
  Tier-2 backend speaks to the umbrella (`INTF-WIRE`).
- **Envelope** — the request/response shape every op except `capabilities` uses: request
  `{op, args}`; response `{protocolVersion, schemaVersion, result}` on success or
  `{protocolVersion, schemaVersion, error: {code, message}}` on failure. Exactly one of `result`
  or `error` is present; a response carrying neither is a protocol violation, not a success
  (`INV-WIRE-1`).
- **Op** — one named operation a backend answers (e.g. `show`, `files`, `list_runs`,
  `worktree_add`). A per-capability op catalog is enumerated in `interfaces.md`.
- **`protocolVersion`** — one global integer versioning the envelope shape itself, independent of
  any capability's own schema (`INV-VER-1`).
- **`schemaVersion`** — one integer per schema-bearing capability, versioning that capability's own
  field shape independently of every other capability's (`INV-VER-1`).
- **`capabilities` op** — the capability-discovery op; its response is a bespoke top-level shape
  (`{protocolVersion, schemaVersions, ops, vocabulary}`), not the ordinary envelope, except when it
  fails, which still uses the ordinary error envelope (`INV-WIRE-2`).
- **`auth_status` op** — the optional auth-preflight op a backend answers only if its concrete
  provider implements `AuthChecker` (`INV-AUTH-1`).
- **Status category** — an `issue` entity's `status_category`: the tracker's own coarse grouping of
  its status name, one of `new`, `indeterminate` or `done`, or absent when the backend has none (the
  beads backend never sets one; Jira's legacy "No Category" maps to absent). It is what a consumer
  reads to tell started from finished work without listing status names.
- **`vocabulary`** — a per-entity-type, per-backend map of a backend's own accepted values for a
  field this set does not pin to one cross-backend enum (e.g. an issue backend's own transition
  target-state names), declared in that backend's own `capabilities` response.
- **dependency** — a typed, directed edge `{from, to, type}` between two issues of one issue backend:
  `from` depends on `to`. Distinct from an issue's `parent` field, which is not a dependency
  (`INV-DEP-5`).
- **`dependency_types`** — the list under an issue backend's `capabilities.vocabulary` of the
  dependency type names it accepts on write and filters on read; its absence means the backend does
  not support dependency writes. `blocks` is the one reserved portable name (`INV-DEP-1`).

## Error taxonomy

- **Error taxonomy** — the closed seven-value set a wire-level failure's `error.code` MUST be
  drawn from: `not_found`, `unauthenticated`, `unavailable`, `unknown_op`, `version_mismatch`,
  `invalid_argument`, `query_not_recognized` (`INV-ERR-1`).
- **Sentinel error** — the Go-side counterpart of each taxonomy code (`ErrNotFound`, …), so a
  caller uses `errors.Is` rather than substring-matching a message.
- **`not_found`** — a well-formed request named a specific entity that genuinely doesn't exist; a
  valid negative answer, never a failure (`INV-ERR-2`).
- **`invalid_argument`** — the caller's own request was malformed (an empty required field, an id
  that doesn't even parse into this backend's own id shape); the backend itself is healthy
  (`INV-ERR-2`).
- **`unavailable`** — this backend cannot currently be used; also the default fallback code for an
  error a handler returned without wrapping any of the seven sentinels (`INV-ERR-1`).
- **`query_not_recognized`** — the `list` op's caller-facing query NAME is not one the backend's
  own `config.queries` block defines; the request is well-formed and the backend is healthy
  (`INV-ERR-3`).

## The `list` op and named queries

- **`list`** — the `pr`/`issue`-only op resolving a caller-facing query NAME against the backend's
  own `config` block, returning every matching entity (`entities`), the complete current id set
  (`present_ids`), an always-`null` `cursor`, and a `truncated` flag.
- **Named query (alert sense)** — for `alert`, the query name is OPTIONAL: omitted means a
  backend's entire firing set, unfiltered, which is a fixed connector semantic rather than a
  built-in query name. A backend ships no built-in query names; an unknown non-empty name answers
  `query_not_recognized`.
- **Named query** — a `config.queries.<name>` entry: a caller-facing name mapped to one or more
  backend-native query expressions (GitHub search syntax, JQL, a bd argument vector, …), resolved
  centrally by the capability's own dispatch table before the backend's `List` is ever called.
- **`config` block** — the opaque `backends.<binary>` registry entry (`INV-WIRE-3`) the umbrella
  copies verbatim into every wire request sent to that binary; never validated by the umbrella,
  interpreted only by the backend (or a value shared across capabilities, like `queries`).
- **Statelessness** — the default property of a backend that is not daemon-backed: it MUST resolve
  per-call policy (named queries, a rate-limit reserve, …) from the request's own `config` member
  alone, never from a local file/env it reads itself for that purpose (`INV-STATE-1`), and it keeps
  no store of its own. It is NOT a property of every Tier-2 backend: a connector MAY be stateful
  and MAY run a daemon, and none is required to (ADR 0090, which lifted that restriction).
- **Daemon** — a long-running process that a backend MAY run, one per upstream rate-limit domain,
  with its own clock for its upstream reads and its own persistent store; a supervisor starts it and
  restarts it. It is the store's only writer. The backend's per-call process (client mode) forwards
  each request to it and answers `unavailable` when it cannot be reached (ADR 0090). pg-router
  remains the scheduler of consumer polls; the daemon's clock is for upstream reads only.
- **Daemon-backed backend** — a Tier-2 backend served by a daemon. It MAY read its per-call policy
  from its own rendered config file (`INV-STATE-1`), MAY own its cache and its change decisions
  (`owns_changes`, `cache_opt_out`), and MAY offer `status` (`ACTOR-BACKEND`). A backend that is not
  daemon-backed is unchanged.
- **`owns_changes`** — a `capabilities` declaration by which a backend says it decides what changed
  for its types and owns its consumers' cursors: the umbrella forwards `changes` and `changes_ack`
  to it, and never falls back to a ledger diff for it (`INV-CACHE-9`).
- **`cache_opt_out`** — a `capabilities` declaration by which a backend says it owns its cache: the
  umbrella passes its cache annotations through and writes no cache entry or tombstone for it
  (`INV-CACHE-9`). Distinct from the per-backend `vocabulary` opt-out of `INV-CACHE-1`, which makes
  the umbrella stop caching a backend that does not own its cache.
- **`sources_freshness[]`** — the per-query report a backend that owns its changes returns on each
  forwarded `changes` answer: the time of its last whole-query origin answer and its last error. The
  umbrella stamps the ledger from it (`INV-LEDGER-FRESH-5`).
- **`last_seen`** — the time a consumer last called `changes` through the umbrella, stamped on the
  ledger on every forwarded call for a backend that owns its changes (`INV-LEDGER-FRESH-5`).

## Entity cache policy

- **Shared change engine** — the one library every daemon-backed backend that owns its changes is
  built on: its store, schema ladder, consumer cursors, watched flag, group service and metrics. A
  backend supplies only its **registration** (`INV-HOIST-1`, `INV-HOIST-18`).
- **Registration** — a backend's declaration to the shared change engine: its entity kind, change
  kinds, groups, keep-alive policy and whether a query run may watch ad hoc (`INV-HOIST-15`,
  `INV-HOIST-25`, `INV-HOIST-26`).
- **Consumer cursor** — a consumer's one stored position in a daemon's change log, with the view
  and scope of the call that created it (`INV-HOIST-8`, `INV-HOIST-9`).
- **Watched** — an entity flag, set by a watched query or a read with the watch option and never
  cleared while the entity exists; only a watched entity yields change rows (`INV-HOIST-13`,
  `INV-HOIST-20`).
- **Store identity** — the one identifier a daemon's store carries, answered with every `changes`
  and `changes_ack` so a consumer can tell a replaced store from the one it knew (`INV-HOIST-16`).
- **Entity cache** — the umbrella-owned, on-disk copy of what a backend that does not own its
  cache already returned, one file per `(type, backend)` (`INV-CACHE-1`). Each entry records a
  level. A backend that owns its cache (`cache_opt_out`) keeps its own entity cache instead, and
  the umbrella holds none for it (`INV-CACHE-9`).
- **Level (`summary` / `detail`)** — what an entity cache entry holds: `summary` is what `list`
  returns, `detail` is what `show` returns. Only `detail` satisfies a `show` (`INV-CACHE-2`).
- **`read_ttl`** — the age within which `pr show` and `issue show` are served from a `detail`
  entry without calling the backend (`cache_read_ttl`, default 120 seconds; `INV-CACHE-4`).
- **Single flight** — the per-entity lock that collapses concurrent `show` readers of one entity
  into one origin call (`INV-CACHE-4`).
- **`served_from` / `age_seconds`** — the two additive fields a `show` answer carries: whether this
  call fetched from the `origin` or served a `cache` entry, and the seconds since the entity's
  own `as_of` (`INV-CACHE-5`).
- **`--fresh`** — the `show` flag that skips `read_ttl` and asks the origin (`INV-CACHE-5`).
- **Invalidate on write** — dropping an entity's entry from the entity cache once a write verb on
  it succeeded, so the next `show` reads the origin (operator ruling on `pg2-tseur`,
  `INV-CACHE-10`).
- **Refresher** — `changes` run with `cache_refresh_after` set: it reads membership cheaply,
  re-fetches only new or aged entities (in batches of at most 74 with `show_many` where the backend
  has it, one `show` each otherwise), confirms removals, and writes `detail` entries for what
  `show` returned and `summary` entries for what `show_many` returned (`INV-CACHE-6`,
  `INV-CACHE-7`).
- **`refresh_after`** — the age past which the refresher re-fetches a tracked entity
  (`cache_refresh_after`, no default; the refresher is off while it is unset).
- **Refresher stamp** — the `refreshed_at` field of a cache entry: when the refresher last confirmed
  the entity at the origin at any level. It lets a `summary` fetched by `show_many` settle a member
  for the refresher without making the entity look `detail`-fresh to a `show` (`INV-CACHE-6`,
  `INV-CACHE-2`).
- **`show_many`** — the optional `pr` op that fetches the summary-level PR of many ids at once
  (`INTF-WIRE`); a backend that lacks it is refreshed with `show`.

## Outcome reporting and CLI exit codes

- **pg-connector's own CLI exit code** — the exit code the `pg-connector` process itself returns to
  its own caller; a layer separate from, and never built from, the wire protocol's per-error exit
  codes (`INV-EXIT-1`).
- **Targeted op** — an op that resolves to exactly one registered backend by id (e.g. `show`,
  `files`, `get_logs`); uses the `0`/`4`/`8`/`3`/`2`/`1` exit-code scheme.
- **Fan-out op** — an op that queries every backend registered for a type/capability at once (e.g.
  `ci list`, `auth status`, `config validate`); uses the `0`/`2`/`3` exit-code scheme, and its
  response carries a `sources[]` outcome row per backend queried (`INV-OUT-1`).
- **`sources[]` row** — one fan-out response row, `{source, status, count, reason}`; `status` is
  `succeeded`, `degraded`, or `disabled` (a well-formed "not applicable," never a failure).
  `count` is that backend's own raw, pre-merge item count.

## Auth and composition

- **`AuthChecker`** — the optional Go sub-interface (`CheckAuth`) a backend's concrete provider MAY
  implement, asserted by a type-check rather than required by the capability's own Provider
  interface (`INV-AUTH-1`).
- **Composition boundary** — the rule that a Tier-2 backend MUST resolve a cross-capability data
  need through its own direct system access, and MUST NOT execute the `pg-connector` umbrella or a
  sibling Tier-2 backend binary to satisfy its own op (`INV-COMP-1`).

## Presentation

- **Output mode** — pg-connector's own CLI presentation mode, `json` (default; the stable
  machine-readable envelope) or `human` (a readable rendering of the same already-decoded result),
  selected by the explicit `--output` flag and validated before any backend is dispatched
  (`INV-OUT-2`). Distinct from, and never a substitute for, the wire protocol's own JSON shape.

## Review heads

- **Tool marker** — the hidden marker the tool stamps on a review comment it writes: `<!-- pg-fp:<fp> -->`
  on a comment `review_submit` writes, `<!-- pg-reply:<fp> -->` on a reply written with `tool_reply` or posted by `reply`
  (the same fingerprint). Both identify the tool as the author and carry no decision; both make the
  comment present for a replay. `show` reports the second as a comment's `tool_reply`.
- **Review digest** — the hash `review_submit` and `review_pending` return over a pending review's id,
  body and every comment id and body; it changes on any edit to the review. `review_publish` refuses a
  request whose digest differs from the review's current one.
- **Pending review / published review** — a review is **pending** until `review_publish` publishes it
  and **published** after; only a PR is **draft**. A reply posted by `reply` is published at once and
  never part of the pending review.
- **Tool-owned review** — a pending review that `review_pending` reports `tool_owned`: every comment
  and the whole body are the tool's own and there is no other pending review.

- **Live head** — the commit the PR's branch points at right now, as read during the call
  (`review_submit`'s result `live_head_sha`, `review_pending`'s `head_sha`). It moves whenever
  the PR's author pushes.
- **Saved-at head** — the commit a review's content was written against and is recorded at:
  `review_submit`'s request `head_sha`, echoed in the result's `head_sha`. Normally the live
  head; when the PR moved on while the review was being written it is an earlier commit of the
  PR and the result's `head_moved` is true (`INV-REVHEAD-1`, `INV-REVHEAD-2`, `INV-REVHEAD-3`).
