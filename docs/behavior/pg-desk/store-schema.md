# pg-desk — store and schema

`pg-desk` keeps one SQLite store at `$XDG_STATE_HOME/pg-desk/store.db`. A new store is created
directly at schema version 2 (see "The schema version" below). It MUST be opened in WAL mode with a
busy timeout, so `serve`, the CLI, and `run` can overlap safely. Every pipeline run MUST take a
per-`(type, id)` lock (the same per-entity locking discipline the retired PR tool uses today) so a
cascaded re-run and a direct run for the same entity serialize rather than race — this will matter
once `pr-pool` dispatches handlers in parallel. Rows are keyed by `repo`, so a second repository is
additive to the schema: a store MAY hold rows of several repositories, and no row of one repository is
read or written under another's key (see [`config.md`](config.md), "Repositories").

## The schema version

The store has one schema, **version 2**: the schema the entity change flow needs. The version is
SQLite's `user_version`; `meta.schema_version` mirrors it so that `pg-desk status` can print it.

An earlier **version 1** schema, a migration ladder that built it and an explicit cutover verb
(`pg-desk migrate --cutover`) that moved a store from version 1 to version 2 have all been retired,
because every store had been cut over. There is no version-1 code path left.

- Creating a store (opening a path that holds no schema at all) MUST create the whole version-2
  schema as ONE transaction and set `user_version` and `meta.schema_version` to 2 inside it. Either
  every table is created and the store reports version 2, or the file is left empty (version 0, no
  tables). Two openers racing on a new file MUST end with exactly one schema: the one that loses
  finds version 2 under the write lock and does nothing.
- Opening an existing store for ordinary use MUST accept version 2 and MUST NOT rewrite
  `meta.schema_version`. It MUST refuse a store newer than version 2 (it reports the store as newer
  than the binary supports; that refusal is what makes rolling back safe). It MUST refuse a store
  still on version 1 with an error that wraps the store's retired-schema error and says this release
  no longer migrates version 1 (a release that still has `pg-desk migrate --cutover` must bring it
  forward first). The refusal changes nothing in the file.
- `status` and `doctor` MUST open the store without creating a schema and without the version gate,
  so they can report on a store that has no schema yet and do not create one behind the operator's
  back. On a store on version 1 `status` MUST fail with the retired-schema error and `doctor` MUST
  report the failure in its `change_flow` and `focus` sections (and fail). A store with no schema
  yet is reported as such by both, never as an error.
- Read-only opens (`links`, `attention`, the attention plugin) open a store of any version without
  writing. Every command that needs the version-2 schema MUST check for it right after opening the
  store and MUST refuse, with the same retired-schema error, a store that is not on version 2.
- The `entity`, `interpretation` and `xref` accessors have a single shape: there is no version-1 read
  mode. Writing an interpretation also needs version 2: see "Interpretation writes need schema 2".

A test pins the creation script to a golden description (tables, columns, types, defaults, keys,
indexes and the version stamps) that was captured from the retired ladder plus cutover, so the
single creation script and the two steps it replaced describe the same schema.

## Tables (schema version 2)

- **`entity`** — one row per `(type, id)`: for `pr`, `issue` and `thread` the last-gathered facts,
  for `matter` the matter record `pg-desk` itself owns (see "Matters (schema version 2)" below). For
  the gathered types it holds the facts as of the time `pg-connector` reported them, with a staleness flag, a content hash (`head_sha` too, for files/commits), and the
  change-flow bookkeeping columns: `version` (integer, not null, default 0), `hydrated_at`
  (nullable text), `active` (integer, not null, default 1) and `list_fp` (nullable text). `list_fp`
  is the list fingerprint the caller observed at the entity's last SUCCESSFUL hydration, the baseline
  against which a later list fingerprint is compared. A row with no `list_fp` (NULL, which reads
  back as the empty string: a row created by `--reset`) has no baseline and is therefore treated as
  changed once. The store only stores the value; it never computes or recomputes a fingerprint. It
  also carries `first_seen_at` (nullable text): when pg-desk first inserted the row, stamped exactly
  ONCE by the insert (the write's own time; `as_of` for the plain upsert) and never rewritten by any
  update. It is the daily-focus rank's age fallback (the change log is pruned and cannot supply it).
  It reads back as the empty string when NULL. A row whose `version` is 0 (inserted by a plain
  upsert, never hydrated) is updated in place by the first versioned write.
- **`interpretation`** — ownership, enrichment, urgency, category, feedback dispositions,
  approvals, gate state, match reasons, panel placement, `ready_to_promote`, `degraded`, and the
  stamp (see "The interpretation stamp" below). Written by interpret, through the one interpretation
  writer (see [`reinterpret.md`](reinterpret.md)). No write carries a sync error: the old
  `sync_error` column does not exist. It also carries the CI rollup state in `ci_state` and the
  as-of time it was computed for in `ci_state_as_of` (both TEXT, NULL for a row written before the
  columns existed); a reader trusts the state only when `ci_state_as_of` equals the row's `as_of`,
  so a row rewritten by an older binary, which leaves the columns untouched, is never misread. The
  columns are added by the same kind of idempotent ensure step as the stamp, and change neither
  `user_version` nor `meta.schema_version`. It also carries `waiting_on_since` (TEXT, RFC3339, NULL
  for a row written before the column existed): when `approvals.waiting_on` last took its current
  value. The one interpretation writer keeps the stored value while `waiting_on` is unchanged and
  sets it to the new row's `as_of` when the value changes, the row is new, or the stored value is
  NULL (so for a row that predates the column it is the first interpretation after the upgrade, a
  lower bound). One preference overrides that rule: when the stored reason is `review-requested`
  and the connector reported a review-request time for the operator's own login (the
  `review_requested_at` entry of `pr show`, the latest request event not followed by a removal),
  the writer stores that request time instead, even when pg-desk first observed the PR later, and a
  re-request (a later event) restarts the wait. A request for someone else or for a team, an absent
  field, and every other reason leave the `as_of` rule unchanged. The request time is read from the
  stored facts on each interpretation, so a restart does not move it. It is persisted, so a restart does not move it. The dashboard serves it as
  `waiting_on_since` on each entry that has one. `pr show --json` serves it as
  `decorations.waiting_on_since`, and `pr open --json` and `open --json` as `waiting_on_since` on
  each row, each read from the stored column (so a restart does not move it) and omitted when
  NULL; `waiting_on_me_since` carries the same value and is present only while `waiting_on` is
  `me`. The column is added by the same kind of idempotent
  ensure step.
- **`xref`** — cross-reference edges (`from`/`to` type and id, the evidence that produced the link,
  first-seen and last-confirmed times) and, for where a link came from and what it means: `origin`
  (`derived:<extractor>` or `external:<actor>`), `relation`, `actor`, `acted_at` and `reason`. Its
  primary key is `(repo, from_type, from_id, to_type, to_id, relation, origin)`. Derived rows for an
  entity are replaced on each of that entity's hydrations; external rows persist until removed; no
  suppression state is stored. The original cross-reference accessors (written by gather's own
  ticket-key scan, read back by `run issue <jira-ticket-key>`'s reverse lookup and the Slack half;
  see [`gather.md`](gather.md) and [`run-issue.md`](run-issue.md)) read and write exactly the rows
  marked `origin` `derived:legacy`, `relation` `references` (the legacy marker). A matter's links are
  derived rows too, of origin `derived:matter` (see "Matters (schema version 2)" below).
- **`annotation`** — key/value: `repo`, `entity_type`, `entity_id`, `key`, `value`, `origin`,
  `set_by`, `set_at`, keyed by `(repo, entity_type, entity_id, key)`. Hidden state and reason, WIP
  state and per-`(PR, comment)` disposition overrides are reserved keys, each with its own value
  shape:
  - key `hidden`, whose value is the JSON object `{"value": <true|false>, "reason": <text|null>}`
    (a JSON boolean, not a number);
  - key `wip`, whose value is the text `true` or `false`;
  - key `disposition.<comment_id>`, whose value is the disposition text.

  Written only by the CLI — an operator or an agent, through `hide`, `unhide`, `wip`, `annotate`,
  `suppress` or `feedback set` — and MUST NEVER be written by the pipeline. Human and agent
  annotations therefore survive every pipeline run by construction: no pipeline stage writes this
  table.

- **`change_log`** is append-only: `seq` (integer, autoincrementing primary key), `repo`,
  `entity_type`, `entity_id`, `version` (integer), `kinds` (a JSON array), `origin` and `at`, all
  not null, with an index on `(repo, entity_type, entity_id, seq)`.
- **`consumer`**: `name`, `type`, `cursor` (integer, not null, default 0) and `seen_at` (nullable),
  keyed by `(name, type)`.
- **`meta`** — schema version, last heartbeat, last run, and last sweep times. Written by store
  creation and `heartbeat` (the `last_sweep` key, written by the deleted `pg-desk sweep`, is no
  longer written) — `last_run` is reserved in this same table but not yet written by any command (a
  separate, pre-existing gap). The `reinterpret.last_run` key holds the counts of the last
  interpretation catch-up pass as one JSON document (finish time, source `heartbeat` or `pr
reinterpret --open`, selected, changed, unchanged, stamped only, skipped, failed and remaining); it
  is written only by a pass that selected at least one row and is read by `status`. The per-entity
  keys of the deleted `reconcile` (its stamps and deferral counters) and of the `sync_error` retry
  state (`sync_retry.<entity id>`) are no longer written; a store may still hold old ones, which
  nothing reads. The change flow's `changes` call keeps, per type and watched query, its last
  listing status in the key `change_flow.listing.<type>.<query>` (value: JSON `{"status":
"ok"|"degraded"|"failed", "reason": <the envelope sources[] reason, empty for ok>, "at": <RFC3339
time of the call>}`). It is written after every non-`--cached` call for each consulted query, so
  that read-only consumers (`focus show`'s coverage header, the `/metrics` listing gauge, `doctor`)
  can tell a failed or truncated category without a tracker call; see [`changes.md`](changes.md).
- **The four focus tables** are created empty. They use an internal surrogate key with the natural
  key as a `UNIQUE` constraint, a deliberate divergence from the other tables. The foreign keys are
  enforced (every store connection turns them on):
  - **`focus_period`** is one row per focus period: `id` (autoincrementing key), `period_type` (`day`,
    `week` or `sprint`; only `day` is used so far), `period_key` (the period's canonical text, for
    example `2026-09-23`), `cap` (the cap in force for the period, NULL until a run sets one),
    `closed_at` and `close_note`. `(period_type, period_key)` is unique.
  - **`focus_selection`** is the CURRENT plan and nothing else (no history): `id`, `focus_period_id`
    (a foreign key to `focus_period`), `repo`, `entity_type` (`pr` or `issue`), `entity_id`,
    `selected_at`, `rank_position` (the row's place in the frozen plan), and `tier` (`overdue`,
    `started` or `not_started`, NULL for a hand-add). `(focus_period_id, repo, entity_type,
entity_id)` is unique, and `(repo, entity_type, entity_id)` is a foreign key to `entity`, so a
    selection can never name an entity pg-desk never gathered.
  - **`focus_draft`** holds the ONE stored draft: the single row `id = 1` (a check rejects any other
    id), with `period_type`, `period_key`, `cap`, `made_at` and `body_json`. The period need not
    have a `focus_period` row, so it is not a foreign key.
  - **`focus_run`** is one row per non-dry-run focus verb run: `id`, `run_id` (unique), `verb`
    (`select`, `pull`, `close` or `repair`), `focus_period_id` (an optional foreign key to
    `focus_period`), `started_at`, `actor`, `exit_code` (NULL until the run is finalised) and
    `counts_json`. It is run telemetry, not plan history.

  The focus tables are SQLite rows: they emit nothing over OpenTelemetry or Prometheus and write no
  logs of their own. The code that reads and writes them belongs to the `focus` command group.

Store creation appends nothing to `change_log`, registers no consumer, writes no row of the focus
tables and writes no `meta` key other than `schema_version`. The first ordinary open of the new
store then records `entity_focus_shape` (see "The narrow entity projection" below).

The columns, the table and the `meta` keys that the watched-only `issue` change flow adds on top of
this schema are not a new schema version: see "Watched-entity columns,
the failed-ingest table and the feed markers (schema version 2)" below.

## The narrow entity projection

The `entity` table carries a trigger-maintained narrow projection of each row's facts, served by a
covering index, so a reader that needs only a few small values never decodes the full facts. The
projection carries, for a PR, `pr_show.draft`, `pr_show.branch` and `pr_show.base`, and for an
issue, `issue_show.status_changed_at`, `issue_show.operator_updated_at` and the top-level
`issue_deps`, alongside the keys it already carried.

- The projection has a shape version, stored in the `meta` key `entity_focus_shape`. When a binary
  with a newer shape opens the store, it recreates the triggers and re-projects every entity row
  once, in one write transaction. This is a one-time rewrite of every entity row, hundreds of MB
  through the write-ahead log, at the first ordinary open after the upgrade. While that rewrite
  holds the write lock, other writers (a second open, a hide or WIP annotation write) wait up to
  the store's busy timeout and can fail with "database is busy"; this happens once. A store with no
  `entity_focus_shape` (created before the key existed, or just created) takes this path, and a
  stored shape newer than the binary's is left alone.
- A new shape MUST only add keys: an older binary reads a newer shape's projection unchecked.
- A reader MUST fall back to full facts while the stored shape is older than its own. This matters
  to the read-only opens (`attention` and the plugin), which never run the ensure step and so can
  meet a store the upgrade has not reached.
- The step changes neither `user_version` nor `meta.schema_version`.

## The interpretation stamp

The `interpretation` table carries a nullable text `interp_version`: the stamp of the build and the
interpretation-relevant configuration that computed the row (see [`reinterpret.md`](reinterpret.md),
"The stamp"). A NULL stamp means the row was written before stamping and differs from every stamp.

- The column is added by an idempotent ensure step run when the store is opened for ordinary use,
  guarded by a check of the table's columns, and a freshly created store already has it. It does not
  change the schema version, so `user_version` and `meta.schema_version` are unchanged; a store
  created by an earlier release gains the column on its first ordinary open.
- Readers that never run the ensure step (the read-only and raw opens that `status`, `doctor`,
  `freshness`, `links`, `attention` and the focus verbs use) MUST select the stamp as NULL when the
  column is absent, decided from the table's columns before the query. Any query that counts or
  filters on the stamp MUST follow the same rule, and `status` MUST then report the behind count as
  unknown, never as zero.
- The stamp is written by the one interpretation writer from the store handle's stamp, so no caller
  can omit it. A handle with no stamp writes NULL (read-only tools and tests).
- An interpretation row that failed to re-interpret carries the stamp followed by `!failed`.
- A write of the stamp alone MUST change no other column.
- The **behind query** returns the keys (repository, entity type, entity id) of the `pr`
  interpretation rows of one repository whose stamp differs from the handle's stamp (a NULL stamp
  differs from every stamp) and that are not marked failed under that stamp. It reads only the
  interpretation table joined to the entity row WITHOUT its facts, so a query that finds nothing is
  cheap, and it orders open PRs first without reading facts: active entities before inactive ones,
  then the most recently hydrated first, then by entity id; a row whose entity is gone is still
  returned, last, so its failure can be recorded. A caller may bound the number of rows returned.
- The behind query MUST answer "unknown", never "none", when it cannot decide: on a store that is not
  on schema 2 and on a store whose interpretation table has no stamp column yet. A handle with no
  stamp cannot ask the question (it would find every row behind forever), so the query refuses it.

## Interpretation writes need schema 2

Every command that writes an interpretation (hydration, `refresh`, `changes`, `run issue`, `run
thread`, `pr reinterpret`, the heartbeat catch-up) MUST require schema 2 before it writes
anything, and on a store that is not on version 2 MUST refuse with the retired-schema error. There
is no version-1 write mode and no unconditional write mode: the `sync_error` fallback and the "write
whatever is there" interpretation write of the old schema are removed.

The interpretation write is one transaction that takes the write lock first, so a competing writer
waits rather than failing with a busy error; it reads the old row inside that transaction; and it
is skipped only when the entity's stored `content_hash` differs from the facts the interpretation was
derived from (see [`reinterpret.md`](reinterpret.md), "The write").

## Entity versions and the change log (schema version 2)

`entity.version` and `change_log` move together, through one write primitive.

- An entity write MUST be conditional on the version the writer read. The write updates the row
  only where `version` still equals that value, sets `version` to that value plus one, and appends
  one `change_log` row naming the new version, all in ONE transaction. Either both persist or
  neither does, so a log record's version always names a snapshot that exists.
- When the stored version differs from the one the writer read (a newer snapshot exists, or the
  row is absent and the writer expected a nonzero version), the write MUST change nothing and MUST
  report a typed version conflict. An older snapshot MUST NOT overwrite a newer one. Retrying (re-read,
  re-classify, write again) is the caller's policy, not the store's.
- A first write (expected version 0) inserts the row with version 1. A row at
  version 0 (never hydrated) is updated in place. When two first writers race for an absent entity, exactly one
  wins and the other gets the version conflict.
- A hydration write MAY carry the observed list fingerprint. When it does, `list_fp` is set in the
  same statement and transaction as the snapshot, the version bump, `hydrated_at`, `active` and the
  `change_log` row, so a failed write or a lost version race leaves `list_fp` unchanged along with
  everything else. When the write carries no fingerprint, the stored `list_fp` MUST be preserved.
- Every lost race is counted; the count is exposed for the observability metric.
- Reads return the entity with its version and its `list_fp` (the empty string when NULL).
- `change_log` is append-only. Helpers read it after a given `seq` for one entity type (ascending
  by `seq`, limited) and per entity (newest first, limited). A caller that must append inside its
  own transaction uses the same append primitive.
- These operations need the version-2 schema and refuse a store that is not on it.
- For an `issue` entity the append that this primitive performs is subject to the delivery gate, and
  the entity row carries two further kinds of write that bump no version; both are described in
  "Watched-entity columns, the failed-ingest table and the feed markers (schema version 2)" below.

## The `interpretation_changed` change kind (schema version 2)

A re-interpretation of a PR whose `waiting_on` or panel changed appends one `change_log` record of
kind `interpretation_changed`, in the same transaction as the interpretation write, at the entity's
current version, with the origin of the flow that re-interpreted. When the change includes
`waiting_on`, the same record's kinds also hold `waiting_on_changed`, `waiting_on_from:<previous>`
and `waiting_on_to:<new>` (the previous and new `waiting_on` values; its `at` is the transition
time), so `pr history` shows each waiting_on transition; a panel-only change carries none of the
three. It does not bump `entity.version`.
It is history only: the delivery gate withholds only `issue` rows, no code validates a kind against a
catalogue, `pr history` and the change-flow metrics print kinds verbatim, and the one consumer of `pr`
(`annotation-items`) prints only `annotation_changed` rows and advances past the rest. For an `issue`
or a `thread` no such record is ever appended.

## Annotations and cross-reference links (schema version 2)

- Every annotation write that CHANGES the stored value (a set of a different value, or a first set), and
  every delete of an existing key, MUST append one `change_log` record with kind
  `annotation_changed` in the SAME transaction as the write; if the append fails the annotation
  write is rolled back. A set of the value the key already holds MUST write nothing and append no
  record: the stored `origin`, `set_by` and `set_at` keep their earlier values (the read of the stored
  value and the write share one transaction, so two concurrent writes of one value append one record). The record carries the entity's CURRENT version (a version of 0, a
  never-rehydrated entity, is valid) and the annotation's `origin` and time. An annotation write
  MUST NOT bump `entity.version`. For an `issue` entity that is not watched the delivery gate
  withholds that record (the annotation itself is still written), and the write MUST report that it
  changed something separately from the record's sequence number, so a written annotation never reads
  as unchanged because no record was appended.
- Annotating (or deleting an annotation of) an entity that has no `entity` row MUST return an error
  and write nothing. Deleting a key that does not exist changes nothing and appends nothing.
- The reserved keys are `hidden` (JSON `{"value": true|false, "reason": text|null}`), `wip`
  (`true`/`false`), `disposition.<comment_id>` (`will-fix`, `wont-fix` or `no-action`),
  `suppress.<kind>`, `force_review`, `ready_to_land`, `focus_selected` and `decider.<name>.<k>`. Each row records
  `origin`, `set_by` and `set_at`.
- The key/value annotation API is the only annotation API; it refuses a store that is not on
  version 2.
- Cross-reference links are read and written with `origin` and `relation`. Derived links (origin
  `derived:<extractor>`, any entity type) for an entity are replaced as a set each time that entity
  is hydrated: links still present keep their first-seen time and refresh last-confirmed, links no
  longer present are deleted. Replacement never touches external rows or the legacy rows owned by the
  old accessors.
- External links (origin `external:<actor>`, with actor, time and optional reason) persist until
  removed. Each row is one claim on a link, so one link can carry a derived and an external claim
  at once, as two rows. Adding an external link when a derived link with the same source, target
  and relation exists MUST still record the external claim as its own row, so the link survives
  through that claim if a later hydration of the source entity no longer derives it. An external
  link MUST NOT override a derived one: adding, refreshing or removing an external claim MUST NOT
  write, replace or remove a derived row, and while a derived row exists it stays exactly as the
  last hydration left it. Removing an external link removes only the named actor's row; it MUST
  NOT remove a derived row or another actor's link.

## Consumer cursors and change-log pruning (schema version 2)

A consumer is a named reader of `change_log` for one entity type. Its `consumer` row holds the
`cursor` (the highest `seq` it has been handed and confirmed) and `seen_at`.

- Delivery is at-least-once. Reading and advancing are separate steps so the caller flushes its
  output between them: a read returns records after the cursor (ascending by `seq`, optionally
  limited) and MUST NOT move it; the caller advances to the last `seq` it delivered only after the
  flush. A crash between flush and advance re-delivers the same records (a duplicate); it never
  skips one. Consumers MUST tolerate duplicates.
- A read registers the consumer on first use (cursor 0) and stamps `seen_at`. A peek (the read behind
  `--cached`) has no side effect: it does not register, stamp `seen_at`, or move the cursor; an
  unregistered consumer peeks from cursor 0.
- The cursor only moves forward on advance: advancing to a `seq` at or below it changes nothing.
  Advancing or resetting an unregistered consumer is a typed not-registered error. A reset sets the
  cursor to 0 so the next read replays the log from the start (the only backward move).
- Consumers can be listed (ordered by type, then name) and forgotten (forgetting an absent consumer is
  not an error). These are store primitives; the CLI verbs belong to the `changes` phase.
- Two callers for the same `(type, consumer)` serialize through a cross-process advisory lock the
  caller holds across read, flush and advance; the second reads from the cursor the first advanced.
  Different consumers or types do not contend.
- Pruning deletes `change_log` rows that are older than the retention (default 14 days, by the row's
  `at`) AND that every non-stale consumer of the row's entity type has passed. The horizon is per
  type: only consumers registered for that type hold its rows back, and with no non-stale consumer
  every row older than retention is prunable. A consumer is stale when its `seen_at` is NULL or older
  than the stale-after parameter (default 7 days) and is excluded from the horizon. Retention and
  stale-after are parameters; wiring them to configuration belongs to the `changes` phase.
- Pruning never deletes a row of entity type `matter`, whatever its age: a matter's change records
  are its history, and nothing outside the store can rebuild them (see [`matter.md`](matter.md)).

## Matters (schema version 2)

A matter (see [`matter.md`](matter.md)) is a fourth entity type, `matter`, stored in the `entity`
table. It adds no table, no column and no schema version: `user_version` and `meta.schema_version`
do not change.

- **The row.** `repo` is the primary repository, `entity_id` the decimal matter id, and every other
  column is set as [`matter.md`](matter.md), "The record", lists (no hydration column is ever set).
- **The facts paths.** The facts document has one section, `matter`, holding `title`, `description`,
  `status`, `tags`, `external_refs`, `links` (each `{relation, target: {type, id}}`), `created_at`,
  `created_by` and, while closed, `closed_at`, `closed_by` and `close_reason`.
- **The `derived:matter` origin.** A matter's links are projected into `xref` rows of origin
  `derived:matter`, one per entry of `links[]`, from the matter to its target, replaced as a set by
  every matter write inside the same transaction. They exist only for reverse lookups. Like every
  derived set they are never touched by an external claim; unlike the others, no hydration replaces
  them, because nothing hydrates a matter.
- **The write path.** A matter write is one transaction that allocates the id (on create), writes
  the row at the next version or, for an import, at the exported version and `first_seen_at`,
  replaces the `derived:matter` rows and appends the change-log record. It runs under the one matter
  lock.
- **`meta` keys.** `matter.last_id` holds the last matter id issued (absent means 0), advanced in the
  insert's transaction; `matter.last_export_at` holds the time of the last complete export.
- **Pruning.** Rows of type `matter` are exempt from change-log pruning (above).
- **The listing exclusion.** The store's listing of entity rows (every row, the change-flow keys, the
  narrow focus projection) leaves `matter` rows out by default, and a caller that needs matters reads
  them through the matter listing. The repository-wide listing of link rows likewise leaves out every
  row with a `matter` end; the reads of one entity's links keep them. The count of entity rows still
  includes matters. The walks this
  exclusion covers, and the few that see matters, are listed in [`matter.md`](matter.md), "Kept out
  of the pipeline".

## Watched-entity columns, the failed-ingest table and the feed markers (schema version 2)

The `issue` change flow is per backend and watched-only: only an entity the operator's configuration
or a one-off lookup has marked watched produces change rows, and each backend instance is served by its
own detector (a feed for a backend that owns its changes, a list-and-diff for one that does not). That
needs per-entity facts the version-2 schema above does not carry, and the store keeps them without a
new schema version.

### Columns, and the one additive mechanism

`entity` carries four further nullable columns:

- **`backend`** is the name of the backend instance that serves the entity, so a per-backend rule is
  applied per entity and never per type. NULL means the backend is not known yet.
- **`watched`** marks the entity as watched. NULL means the mark was never stated, 1 means watched,
  and 0 means stated not watched; a read treats NULL as not watched.
- **`read_attempt_at`** and **`read_ok_at`** are the time of the entity's last attempted and last
  successful by-id read of a watched entity that no watched query lists any longer, the figures that
  order those reads and the age that alerts on them (see [`changes.md`](changes.md)). NULL means never.

The storage additions (these columns and the failed-ingest table below) use ONE additive mechanism, and
no other:

- A table is created only if it does not already exist, and a column is added only when the table's own
  declared columns show it absent, because SQLite has no add-column-if-absent. The check and the add
  run on every ordinary open of the store, in a separate function that runs after the schema check, so
  a store created by an earlier release gains them and a freshly created store already has them. The function is idempotent, and it tolerates a second
  process that added a column between its check and its add.
- `user_version` and `meta.schema_version` MUST NOT change: a newer version would make a binary built
  before the additions refuse the store, and an older binary MUST still open it (it neither reads nor
  writes the additions).
- A read-only open never changes the store, so every read-only verb MUST tolerate a store that lacks a column or
  the table: the column reads as NULL (an unwatched entity with no known backend and no read times) and
  the table reads as empty.

### The column-only write

The store has a write primitive that sets only the columns above. It appends no `change_log` row,
does not bump `entity.version`, and leaves the snapshot, `list_fp`, `hydrated_at` and `active`
untouched (the one version-bumping write remains the entity write above). It is used:

- from a feed row, to record the `backend` the row's pinned call came from and the `watched` mark of an
  entity the feed reports;
- from a listing, for a listed entity whether it was just created, changed or unchanged, so a listed
  entity learns its `backend` and `watched` mark without a hydration;
- by the one-shot backfill of `backend` and `watched` (see [`operator-commands.md`](operator-commands.md),
  "issue backfill-backend");
- to stamp `read_attempt_at` and `read_ok_at`. An unchanged by-id read of a watched entity writes
  nothing else: no row and no version bump.

A first write of an entity (the hydration write itself) MAY set `watched` in the same statement as the
snapshot, as it sets `list_fp`, so that a first observation passes the delivery gate below.

### The delivery gate

Every row appended to `change_log` goes through one function. For an `issue` entity that function
withholds the append (no row, no sequence number, no error) unless the entity is watched. "Watched"
means the `watched` mark as it stood before the statement, or the mark the same write sets. The gate
applies whatever the origin of the row: a hydration or `refresh`, link and work propagation from a pull
request change, and an annotation write.

- A write that CLEARS the mark does so after the append, in the same transaction, so a `closed` or
  `removed` row of a watched entity is always appended and delivered and the gate never hides the row
  that ends the watch.
- The snapshot, version, annotation and link writes proceed whether or not the row is withheld; only
  the row is withheld, so no event can follow from the write.
- A withheld append reports sequence `0`. A caller that must know whether its own write changed
  anything (an annotation write) gets that as a separate flag, never inferred from the sequence.
- The gate is on APPEND, not on read: filtering the log by the mark when it is read would hide a
  `closed` row once the mark is cleared. A WATCHED issue still receives propagated rows.
- Rows already in `change_log` when the gate takes effect are not rewritten; each is consumed once
  through the consumers' cursors.

### The failed-ingest table

`ingest_failed` is a small table holding the feed rows that could not be hydrated: one row per
`(backend instance, entity id, feed seq)` carrying the identity of the backend's own store the `seq`
belongs to, the change kinds of the row (a JSON array), the time the failure was first recorded and the
latest error text, the typed class of the latest failure (`failure_class`, empty when the failure carried
none) and, once the class is permanent, the time the entry was flagged (`flagged_at`, empty while it is
retryable). Recording the same key again updates the error text only and keeps the first-failed
time. The feed
is acknowledged by position, so a row that fails is recorded here and passed over, and one permanently
failing issue never blocks every other issue's feed.

- Every unflagged entry is retried at every poll. There is no attempt counter, no backoff and no timer:
  the entry is level-triggered, and it is deleted when its entity hydrates. An entry whose failure class
  is permanent (`not_found`, `invalid_argument`) is flagged, and a flagged entry is not retried: it stays
  until a later successful commit for the same entity deletes it. The flag, once set, is never unset, and a
  flagged entry does not count as pending hydration backlog.
- Its oldest age and its count (the `pg_desk_ingest_failed` series and the `doctor` gate; see
  [`operator-commands.md`](operator-commands.md), "doctor") are the signal that ingest is failing.
- A redelivered feed row for a `seq` that already has an entry is skipped and adds no second entry.
- A store move-aside loses the table after its rows were already acknowledged, so those entities are
  not hydrated from the feed again; the recovery is the dropped-key runbook of
  [`operator-commands.md`](operator-commands.md), "Dropped-key runbook".

### Feed and baseline markers in `meta`

`meta` keeps four more families of keys for the issue flow:

- **`change_flow.feed_seq.<instance>`** holds, for one backend instance's change feed, the identity of
  that backend's own store and the highest feed `seq` pg-desk has committed from it. It is written in
  the SAME transaction as the commit of each feed row, so a crash between a commit and its
  acknowledgement can never leave the marker behind the data. A row whose store identity equals the
  marker's and whose `seq` is at or below it is a redelivery and is skipped: it appends no row, bumps
  no version and produces no event. A different store identity (a moved-aside backend store restarts
  its sequence at 1, so `seq` alone would skip new rows) or an answer that the consumer's key expired
  (`cursor_expired:`) resets the marker before any row is processed. The records that follow the
  commit (derived links, interpretation, cross-references) are written after it, so a crash in between
  loses them for that one entity and the redelivered row is skipped; the recovery is
  `pg-desk issue refresh <id>`.
- **`change_flow.baseline.<query>`** holds the time a watched query's baseline completed, for the
  backends that keep no baseline of their own. A watched query with no marker is in its baseline run: its
  members are marked watched and appended no row (see [`changes.md`](changes.md)). The marker is
  written only in the poll in which the last unhydrated member was hydrated, so a baseline that takes
  several polls stays silent throughout. A store move-aside loses every marker, and each watched query
  then baselines again, silently.
- **`change_flow.baseline_open.<query>`** holds the time of the first poll that began a watched query's
  baseline, written once and left alone after that, so the doctor and the outcome rules can tell a
  baseline open for more than one day (see [`changes.md`](changes.md)). The marker's presence ends the
  baseline; the open key stays.
- **`change_flow.listing_ok.<query>`** holds the RFC3339 UTC time of the last successful COMPLETE
  listing of a watched listed (beads) query: a poll writes it only when the listing failed on no backend,
  degraded on none and was not truncated, so a failed, degraded or truncated listing leaves it
  unchanged, and a query whose listing never succeeded has no key.
  `change_flow.listing.<type>.<query>` above is overwritten by every call, failures included, so it
  cannot say when a query was last observed; this key can. The beads half of
  `pg_desk_watched_source_observed_age_seconds` reads it (see [`serve.md`](serve.md)).

### PR lane state in `meta`

The PR lane's persisted state lives in `meta` too, written by `pg-desk pr lane-record` and
`pg-desk pr mark-inactive` and read by `serve` at scrape time. It adds no table, no column and no schema version: `user_version` and `meta.schema_version` do
not change. Every key starts with `pr_lane.`, and none of them is the
configuration key `pr_lane.mode`, which keeps the rendered configuration as its one source:

- **`pr_lane.runs.<stage>.<class>`** — one counter per lane-run series (see [`serve.md`](serve.md)).
- **`pr_lane.decisions.<rule>|<action>|<outcome>|<reason>`** — one counter per decisions series.
- **`pr_lane.skips.<reason>`** — one counter per skip reason (today `own-origin`): the deliveries the
  composed command ended before the lock because the decider itself wrote the annotation that caused
  them. A skip bumps only this counter and writes no other lane key.
- **`pr_lane.marked_inactive`** — the count of PRs marked inactive.
- **`pr_lane.state.mode`**, **`pr_lane.state.flip_at`**, **`pr_lane.state.last_run_at`** — the lane-level
  mode, the flip time (an RFC 3339 time) and the time of the last recorded run.
- **`pr_lane.state.lookup_items`** — the decider's last reported lookup size. A `pr_lane.state.lookup_ceiling`
  row written by an earlier version is no longer read and is ignored.
- **`pr_lane.timings.<stage>.<field>`** — the per-stage duration aggregate, `field` one of `count` (runs
  that reported the stage), `sum_ms` (a counter of whole milliseconds) and `last_ms` (the last run's value);
  `stage` is one of the eight of the stage-duration series in [`serve.md`](serve.md). A run without a
  timing for a stage writes nothing for it.
- **`pr_lane.pr.<normalized id>`** — one JSON value per PR (`mode`, `residual`, `residual_since`,
  `last_outcome`, `updated_at`).

Every counter is incremented by ONE statement that adds the delta inside SQLite
(`INSERT ... ON CONFLICT (key) DO UPDATE SET value = CAST(meta.value AS INTEGER) + excluded.value`, the
value kept as text as the table requires), never by a read followed by a write, so concurrent runs (the
backfill beside live dispatches, in one process or several) lose no increment. The change-flow hydration
totals that the dead-man alert reads use the same increment. A per-PR key is written only by the run for
that PR, which holds the per-PR lock, so it needs no atomic form. The flip time is written by an insert that
only succeeds when the key is absent, so exactly one of several concurrent first apply runs sets it.

The lane-level mode and the flip time follow the CONFIGURED `pr_lane.mode`. A recorded run writes them, and
the PR's own key, only when the run's mode equals the configured one: the first such run in `apply` that
finds the lane-level mode not yet `apply` sets the flip time once (a later PR's first apply run does not move
it), and a recorded run that leaves `apply` clears it, so a later flip starts a new one. A run in another
mode (a by-hand `plan` run after the flip) writes its counters and the last-run time and nothing else, so it
cannot overwrite a PR's persisted apply-mode residual or mode and hide it from the alert that reads
`mode="apply"`. The read-only residual `plan` that an `apply` run makes afterwards is not a recorded run: it is
reported as the apply run's residual and never sets the lane-level mode. The flip time is a display value;
the rollback listing is bounded by the backfill driver's flip marker, not by this key.

## Invariants

- **INV-STORE-1.** <!-- uuid: 9489e4b0-84a9-4c17-acae-982ab8b8b5bd --> The `backend`, `watched`, `read_attempt_at` and `read_ok_at` columns and the failed-ingest
  table MUST be added by one additive mechanism that creates a table only if absent and adds a column
  only when the table lacks it, run on every ordinary open of the store, and MUST NOT change
  `user_version` or `meta.schema_version`.
- **INV-STORE-2.** <!-- uuid: c94fa528-0030-4085-ad67-d1a84680a320 --> An ordinary open by a binary built before these additions MUST succeed, and a read-only open
  of a store without them MUST succeed and read each missing column as NULL and the missing table as empty.
- **INV-STORE-3.** <!-- uuid: 03d2cfe4-d3e0-4c45-8964-0e7c2760b8f6 --> The column-only write MUST append no `change_log` row and MUST NOT bump `entity.version`, and
  MUST NOT change the snapshot, `list_fp`, `hydrated_at` or `active`.
- **INV-STORE-4.** <!-- uuid: 5a812909-a964-4e30-a82b-1a6fe2d2796d --> For an `issue` entity the one append function MUST withhold the row (no row, no sequence number,
  no error) unless the entity's `watched` mark, as it stood before the statement or as the same write sets
  it, is set, whatever the origin of the row.
- **INV-STORE-5.** <!-- uuid: 24948b53-d6eb-44a9-9e5e-a74d91475e8f --> A write that clears the `watched` mark MUST do so after the append and in the same transaction, and
  the gate MUST be applied on append, never on read.
- **INV-STORE-6.** <!-- uuid: e8ecda4e-b010-439c-a267-2e88b9874b80 --> A write whose row the gate withholds MUST still apply its snapshot, version, annotation and link
  changes, and a write that needs to know whether it changed anything MUST receive that separately from
  the sequence number.
- **INV-STORE-7.** <!-- uuid: a7e60418-44e4-4b06-ab1f-75a1c751c977 --> A feed row that fails to hydrate MUST be recorded in the failed-ingest table with its entity id
  and `seq`, and every entry MUST be retried at every poll with no attempt counter, backoff or timer.
- **INV-STORE-8.** <!-- uuid: 7e7a860b-63c9-41ee-a1f4-df62c58545f2 --> `change_flow.feed_seq.<instance>` MUST be written in the same transaction as the commit of each
  feed row, MUST hold both the backend store's identity and the highest committed `seq`, and a row it
  identifies as a redelivery MUST append no row, bump no version and produce no event.
- **INV-STORE-9.** <!-- uuid: 5f21abb6-468d-4cdb-8d1b-efb1335bc922 --> `change_flow.baseline.<query>` MUST be written only in the poll in which the last unhydrated
  member of the query's baseline run was hydrated.
- **INV-STORE-10.** <!-- uuid: fa94ad18-f4fa-4725-91cd-58557f3373ce --> The PR lane state MUST live in `meta` under `pr_lane.`-prefixed keys, none equal to the configuration key
  `pr_lane.mode`, and MUST NOT change `user_version` or `meta.schema_version`.
- **INV-STORE-11.** <!-- uuid: 98d7a9dd-28bb-44c6-bca7-e811f481373d --> A lane counter and the change-flow hydration totals MUST be incremented by one statement that adds
  inside SQLite, so concurrent writers lose no increment.
- **INV-STORE-12.** <!-- uuid: e7ba0000-b19e-4502-8ca6-1ce4b0d3aa05 --> The lane-level mode, the flip time and a PR's lane state MUST be written only by a recorded run whose
  mode equals the configured `pr_lane.mode`; the flip time MUST be set once, by the first such `apply` run that
  finds the lane-level mode not yet `apply`.
- **INV-STORE-13.** <!-- uuid: 5c8e2a47-1b69-4d03-a7f5-92e0d6b3c814 --> Every entity, interpretation, cross-reference, annotation and change-log row MUST be keyed by its
  repository, so two repositories that hold the same entity id (for example the same pull-request number)
  keep separate rows: a read, a write, an annotation or a deactivation for one repository MUST NOT be
  visible to, or alter, the other's.

## Exit codes, telemetry, and logs

The store has no CLI surface of its own — it is a shared data layer every other `pg-desk` command
opens. A failure to open or create it surfaces as the _calling_ command's own failure: for `run`,
that is exit `1` (a store error, per [`pipeline-run.md`](pipeline-run.md)); every other command's
floor is `0` on success and non-zero when the store cannot be opened.

The store emits nothing over OpenTelemetry or Prometheus on its own (D24) and writes no logs of
its own — a store-open or creation failure is logged by whichever command tried to open it
(structured JSON on stderr for `run`; plain CLI error text otherwise).

## Out of scope

The `xref` table is now populated (Phase 13, the Jira half only — see [`gather.md`](gather.md));
the Slack half (permalink cross-references, `to_type="thread"` rows) is this docket's sibling
packet. The `ledger` table is populated by sync (Phase 10). Several repositories in one store are in
scope (see [`config.md`](config.md), "Repositories").
