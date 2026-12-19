# Invariants — pg-connector

The rules pg-connector's umbrella follows, plus the one rule binding on every Tier-2 backend
(`INV-COMP-1`). See the [glossary](glossary.md), [interfaces](interfaces.md), [actors](actors.md),
and [journeys](journeys.md). IDs are **topical and stable**; numbering gaps are legal, and each
rule uses RFC 2119 language (`MUST`/`SHOULD`/`MAY`). The ID convention and the invariant/goal
distinction come from the behavior-docs method
(`phillipgreenii-nix-agent-support · behavior-docs/docs/behavior`).

## Capability scoping

- **`INV-CAP-1`** <!-- uuid: 40812675-88b2-40e8-9471-2381106587c3 --> — An interface's name and
  method set MUST correspond to exactly one capability (`pr`, `issue`, `ci`, `scm`, the
  cross-cutting `attention`/`search`, or any future entity type or cross-cutting capability) and
  MUST name no backend/system (GitHub, Jira, beads, git, …). The umbrella itself
  MUST know nothing about any backend's external system — that knowledge lives entirely behind
  `INTF-WIRE`, inside the backend. A single interface spanning more than one capability's own
  operations for one system (e.g. one interface mixing PR, CI, and Issue ops for "GitHub") is a
  violation of this rule even if every method it exposes is individually well-formed, because it
  makes adding a **system** and adding a **capability** the same, conflated change.

## The wire protocol

- **`INV-WIRE-1`** <!-- uuid: f7f35071-38eb-4941-a3af-2615734422dd --> — Every request/response
  pair, except the `capabilities` op, MUST use the envelope: request `{op, args}`; response
  `{protocolVersion, schemaVersion, result}` on success, or
  `{protocolVersion, schemaVersion, error: {code, message}}` on failure. A response carrying
  **neither** `result` nor `error` is a **protocol violation, never a success** — a backend
  answering "nothing to report" MUST send `"result": null` explicitly rather than omit `result`.
  A backend's process exit is `0` when the envelope carries a `result` and otherwise the shared
  exit code (`x/exitcode`) of the `error.code`: `not_found` 4, `unauthenticated` 8, `unavailable`
  3, `unknown_op` 20 (app-specific), `version_mismatch` 11, `invalid_argument` and
  `query_not_recognized` 2; `1` stays only for a failure with no classifiable error. The JSON
  `error.code` (`INV-ERR-1`) remains the contract a caller reads; the exit code is a parse-free
  hint that never disagrees with it.
- **`INV-WIRE-2`** <!-- uuid: db5f232e-084d-4efd-ab8c-7a6de399a643 --> — The `capabilities` op is
  the one exception to `INV-WIRE-1`'s envelope: on success its response is the bespoke top-level
  shape `{protocolVersion, schemaVersions, ops, vocabulary}`, never nested inside `result`. On
  **failure** it still uses the ordinary `{protocolVersion, schemaVersion, error}` envelope — so a
  caller decoding a `capabilities` response MUST check for the ordinary error envelope's `error`
  field **before** attempting to decode the bespoke success shape; skipping that check risks
  silently decoding a failure as a zero-value success.
- **`INV-WIRE-3`** <!-- uuid: 9c1e5f47-2b8a-4d6e-b3f9-7a4c1d8e6f52 --> — Every request MAY carry a
  `config` member alongside `op`/`args`: the umbrella copies a registered backend's own registered
  config block VERBATIM into every request it sends that backend (bead pg2-2j5ac.28.1). The
  umbrella MUST NOT validate `config`'s contents — it is opaque at the wire-envelope layer, since
  `INTF-WIRE` is capability-agnostic by design; only a capability's own dispatch table (or a value
  common to more than one capability, like the `list` op's own `queries` key) ever interprets it.
  One member is read at the wire layer itself: `timeouts.list`, `timeouts.show` and `timeouts.list_history`, Go duration
  strings from 1s to 300s that replace that op's call deadline for that backend (bead pg2-apllc).
  The umbrella reads them only to size its own exec deadline (the configured value plus the 5s
  kill margin) and never rejects one: an invalid or out-of-range value makes the BACKEND answer
  `invalid_argument` naming the key, and the umbrella meanwhile uses the op's default deadline.
  `config` MUST NOT be logged with a secret exposed — see `INV-STATE-1`. The umbrella copying
  `config` into every request does not oblige a backend to read policy from it: a daemon-backed
  backend (see the [glossary](glossary.md)) MAY take its policy from its own rendered config file
  instead (`INV-STATE-1`, ADR 0090), and for such a backend the copied `config` is not the source
  of its policy.

## Statelessness and daemon-backed backends

> ADR 0090 lifts the earlier ruling that every Tier-2 backend is stateless and that the umbrella
> alone owns the cache, the change decision and the cursors. It lifts a RESTRICTION: a backend
> MAY be stateful and MAY run a daemon, and none is required to. Every backend that is not
> daemon-backed stays exactly as the rules below describe.

- **`INV-STATE-1`** <!-- uuid: 4d8b2e91-7a3c-4f6d-9e1b-8c5a2d7f3b64 --> — A Tier-2 backend that is
  not daemon-backed MUST resolve any per-call, per-backend policy it needs (e.g. the `list` op's
  own named-query definitions, or `pg-connector-pr-github`'s own GraphQL rate-limit reserve) from
  the REQUEST's own opaque `config` member (`INV-WIRE-3`) alone — NEVER from a file, environment
  variable, or other local state it reads or resolves itself for that purpose. The umbrella is the
  sole place such a backend's own config is authored and read from disk; a backend that instead
  resolved its own config file would make the SAME backend binary behave differently depending on
  which host/process invoked it, defeating the umbrella's own single point of configuration.
  A request MAY supply parameter VALUES for a query (the `list` request's `params`, bead
  `pg2-eclw3j.3`), but the parameter names, the expressions and the value patterns come from the
  config alone; a value is data, never policy. A
  **daemon-backed backend** MAY read its per-call policy from its own rendered config file instead
  (ADR 0090): the daemon and its client both start from one config file, rendered from the same
  option that authors the registry entry, so the binary still behaves identically whichever
  host or process invokes it. Such a backend MUST take everything it needs (the origin's host, the
  paths of its tools, its state directory, its socket path, its queries and its settings) from
  that rendered config file and MUST NOT take any of them from the environment; environment
  overrides exist only for tests and a shadow-comparison harness (a backend MAY add an
  operator-diagnostics opt-in that opens a profiling listener only when set and changes no setting,
  such as `pg-connector-github`'s `PG_CONNECTOR_GITHUB_PPROF_ADDR`), so a daemon started by hand,
  with an empty environment and the root as working directory, behaves exactly as it does under
  its supervisor. This does not forbid a backend from resolving its OWN credentials or connection
  details independently (e.g. `pg-connector-pr-github`'s `gh`-mediated token,
  `pg-connector-issue-jira`'s `pjira` config file) — `INV-STATE-1` is scoped to PER-CALL POLICY the
  umbrella itself can vary per backend via `config`, not to a backend's own ambient
  identity/connection resolution. The umbrella's own ledger (`INV-LEDGER-FRESH-1`) is its own
  state, not a backend's, and is unaffected by this rule.
- A backend's own `config.queries` block (the `list` op's own named-query convention) MUST NOT
  define any built-in query name of its own; every name a caller can legitimately supply comes
  from that backend's own registered config, resolved centrally by that capability's dispatch
  table before ever reaching the backend's own `List` implementation (`INV-ERR-3`). This holds for
  a daemon-backed backend too: its queries come from its rendered config, not from a built-in.

## Caching

- **`INV-CACHE-1`** <!-- uuid: 892af663-9a46-4229-93d3-ac43d73f73c6 --> — For a backend that does
  not own its cache and changes, the umbrella-owned entity cache (`cmd/pg-connector/cache.go`,
  phase 14) is default-on per type, with an explicit opt-out per type (a `state:` key) and per
  backend (a `capabilities` `vocabulary` flag); an opted-out `(type, backend)` pair still keeps its
  ledger (the ledger of `INV-LEDGER-FRESH-1` is unaffected by a cache opt-out). The cache MUST NOT
  hold any content a backend did not already report to this umbrella through an ordinary op
  response — it is a copy of what was already returned, not an independent source of entity data.
  Caching this umbrella's own copy of what a backend already returned does NOT weaken `D3`
  (statelessness, `INV-STATE-1`): that backend itself gains no store; only the umbrella does. A
  capabilities-call failure while checking a backend's own per-backend opt-out MUST fail OPEN
  (caching stays enabled for that backend) rather than closed — an already-unavailable backend must
  not be made doubly unavailable by a second failed call. A backend that owns its cache and changes
  (a **daemon-backed backend** that declares `cache_opt_out` and `owns_changes`, ADR 0090) is
  outside this rule: `INV-CACHE-9` states what the umbrella does for it.

## Cache policy: detail level, read-through, refresher

> Written by bead `pg2-cw6b3.2` (spec
> `docs/superpowers/specs/2026-10-05-pg-desk-attention-evaluator-and-connector-refresh-cache-design.md`,
> section 6, "Direction 2: connector membership and refresh cache"). These rules extend
> `INV-CACHE-1`; they apply to the `pr` and `issue` types only, and only to backends that do not own
> their cache and changes (ADR 0090; `INV-CACHE-9` covers the others). The umbrella owns the policy,
> so such a backend stays free of any store of its own (`INV-STATE-1`) and a type adopts the policy
> by configuration.

- **`INV-CACHE-2`** <!-- uuid: 07a8d39c-758b-4fd7-a74b-051f9dc9868e --> — Every cache entry MUST
  record a level, `summary` (what `list` returns) or `detail` (what `show` returns). A `show`
  read-through (`INV-CACHE-4`) and the `show` stale fallback MUST be satisfied only by a `detail`
  entry, so a list summary is never served to a caller that asked for the full entity. A write of a
  `summary` MUST NOT replace or downgrade the content of a live `detail` entry for the same id; a
  write of a `detail` MUST replace any entry. An entry persisted before levels existed MUST be read
  as `summary`. A `summary` written by the refresher is stamped with the refresher's own freshness
  stamp (`INV-CACHE-6`); the stamp does not change the entry's level, content or `as_of`.
- **`INV-CACHE-3`** <!-- uuid: 001bf296-3510-4932-a944-fb3fef29ec8c --> — The `list` stale
  fallback MUST be scoped to the requested query: it MUST serve only cached entities whose ids are
  live members of that query's ledger index, and MUST serve nothing for a query whose ledger index
  holds no live member. It MUST NOT serve every cached entity of a backend regardless of the query.
- **`INV-CACHE-4`** <!-- uuid: 192b1938-cc33-4174-a375-076345b55aa4 --> — `pr show` and
  `issue show` MUST be served from a live `detail` cache entry whose age is within `read_ttl`
  without calling the backend, unless the caller passed `--fresh`. A read older than `read_ttl`
  (or with no entry) MUST fetch from the origin under a single-flight lock keyed by the entity, so
  concurrent readers of one entity collapse to one origin call: a reader that waited for the lock
  MUST re-check the cache and serve what the lock holder just wrote instead of calling the origin
  again. A failure to take the lock MUST fail open (the reader calls the origin itself) and MUST NOT
  turn a read into a failure. `read_ttl` defaults to 120 seconds; a configured value of `0` or
  `off` disables the read-through. An `unavailable` answer from the origin MUST still fall back to a
  stale `detail` entry marked `stale` (`INV-CACHE-1`). A type or backend opted out of the cache
  (`INV-CACHE-1`) MUST be neither read-through nor written. An entry dropped by a write to its
  entity (`INV-CACHE-10`) is no longer a live entry, so the next `show` of that entity reads the
  origin.
- **`INV-CACHE-5`** <!-- uuid: e96e5e10-0fb8-4ff4-b301-aac0b73da791 --> — A `show` answered by the
  umbrella MUST carry two additive fields beside the entity: `served_from`, `origin` when the
  answer was fetched from the origin by this call or `cache` when it came from a cache entry
  (including the stale fallback), and `age_seconds`, the whole seconds since the entity's own
  `as_of` (`0` for an origin answer). `--fresh` MUST bypass `read_ttl` and fetch from the origin;
  it MUST NOT disable the stale fallback. A cache-served answer MUST NOT advance any freshness
  stamp (`INV-LEDGER-FRESH-2`).
- **`INV-CACHE-6`** <!-- uuid: d3116653-4bd4-4aaf-9e6e-a865c3c7aa64 --> — `changes` MUST NOT be
  served from `read_ttl`: it is the thing that detects change, so it always asks the origin
  (unless `--cached`). When `refresh_after` is configured for the type (the refresher mode, off by
  default), `changes` MUST read membership with the ids-only `list`, MUST fetch an entity only for
  a member that is new to the ledger or that the refresher has not confirmed within
  `refresh_after`, and MUST classify changes only among the entities it fetched, so a member whose
  entry is young reports no change until it ages. The refresher fetches with the backend's batched
  `show_many` op, in chunks of at most 74 ids, when the backend lists it in its `capabilities`
  (`pr` only); otherwise, and for any id the batched call could not answer, it fetches with
  `show`, one call per entity. A `show_many` answer is SUMMARY level (the field set `list`
  returns, no comment or review bodies): a change that only edits comment text is caught at the
  next `show`, not by the refresher. Every entity it fetched MUST be written to the cache, as
  `detail` when it came from `show` and as `summary` when it came from `show_many`, only after the
  response has been written and flushed. A member counts as confirmed, and so is not fetched
  again, while EITHER its `detail` entry's own `as_of` OR the refresher's own freshness stamp
  (`refreshed_at` on the cache entry) is within `refresh_after`. The stamp is set only by a write
  the refresher makes; it MUST NOT be read by anything but this test, so a `summary` fetched by
  `show_many` counts as fresh for the refresher while it neither replaces a live `detail` entry
  (`INV-CACHE-2`) nor makes the entity satisfy a `show` read-through (`INV-CACHE-4`). A failed
  `show_many` chunk fails every id in it: those ids MUST NOT be retried one by one, stay aged for
  the next call, and make the pass incomplete; an `unavailable` chunk MUST stop the pass's
  further fetching. An id the batched call answered with nothing (a deleted or inaccessible node)
  MUST be confirmed with one `show`, which supplies its `detail` content or, when it fails,
  leaves the pass incomplete. A refresh pass in which any fetch failed is not a whole-query
  answer: it MUST record `last_error` with the code `truncated` and MUST NOT record
  `refreshed_at` (`INV-LEDGER-FRESH-3`), though the changes it did classify are still reported.
  Outside the refresher mode, `changes` MUST write each entity it listed to the cache as
  `summary`, after the response is flushed.
- **`INV-CACHE-7`** <!-- uuid: bb80b573-8500-45f0-b65e-ea1f39e4abe3 --> — In the refresher mode, an
  id that is in the ledger index but absent from a complete membership answer MUST be confirmed by
  one read of the entity before it is reported `removed`. If the read returns the entity (for
  example a PR that merged or closed), the `removed` row MUST carry that confirmed content. If the
  read answers `not_found`, the removal is confirmed and the row carries the last cached content.
  If the read fails any other way, the removal MUST be withheld: the id stays live in the ledger
  and the next call confirms it again, and the pass counts as incomplete (`INV-CACHE-6`). A
  truncated membership answer reports no removal at all (unchanged).
- **`INV-CACHE-8`** <!-- uuid: eab5289c-7cb4-437c-abf4-42b2ee6b9889 --> — The cache policy above
  MUST NOT change the `capabilities`-flag and `state:` opt-outs, the fail-open rule, the
  `unavailable` stale fallback, or the existing `0`/`2`/`3`/`4` exit codes of `show`, `list` and
  `changes`. A consumer that has just detected a change and needs the current entity MUST pass
  `--fresh` to `show`, because a `detail` entry younger than `read_ttl` is otherwise served; a
  caller that changed the entity through this umbrella needs no `--fresh` (`INV-CACHE-10`). This
  rule is scoped like the cache policy it constrains: it binds the umbrella-owned cache, so it
  applies to backends that do not own their cache and changes (`INV-CACHE-9`). For a backend that
  does, `--fresh` is forwarded to the backend as `fresh: true` and it is the backend that decides
  how current its answer is.
- **`INV-CACHE-9`** <!-- uuid: c9435bbd-8d45-4613-961d-84e719d85ccc --> — Toward a backend that
  owns its cache and changes (ADR 0090), the umbrella MUST NOT keep a cache or a change decision of
  its own, because the backend holds both. For a backend that declares `owns_changes`, the umbrella
  MUST forward `changes` and `changes_ack` to the backend, MUST acknowledge only what it has already
  flushed to its caller, and MUST fail closed (an `unavailable` answer) when the backend cannot
  answer, never falling back to a ledger diff of repeated `list` calls. For a backend that declares
  `cache_opt_out`, the umbrella MUST pass the backend's own annotations (`served_from`, `stale`,
  `age_seconds` and the field-group freshness) through unchanged, and MUST NOT write cache entries
  or cache tombstones for it. It MUST still stamp the ledger for such a backend
  (`INV-LEDGER-FRESH-5`). A backend that declares neither keeps every rule of this section
  (`INV-CACHE-1`).

- **`INV-CACHE-10`** <!-- uuid: b3b847bf-e445-4a13-a566-2918029907f8 --> — A write verb of the
  `pr` or `issue` type that the backend accepted MUST drop the written entity's entry from the
  umbrella-owned cache (`INV-CACHE-1`), whatever level the entry holds (`summary` or `detail`,
  `INV-CACHE-2`) and from every backend cache the write could have reached (the pinned backend, or
  every backend registered for the type), so that the next `show` of that entity reads the origin
  instead of serving the pre-write entity until `read_ttl` expires. The write verbs are `issue
comment`, `issue transition`, `issue update`, `issue close` and `pr review submit`. The drop MUST
  happen after the backend answered success and MUST NOT happen for a write that failed in any way
  (a failed write is not known to have changed anything). The drop deletes the entry; it MUST NOT
  leave a tombstone, because the entity has not left any query. It MUST be serialized with an
  in-flight `show` of the same entity (the single-flight lock of `INV-CACHE-4`), so a read that
  fetched the pre-write entity cannot store it after the drop. It MUST fail open like every other
  cache operation: a cache problem never turns a completed write into a failure. It MUST NOT touch
  the ledger: the ledger records query membership and a content hash, and the next `list` or
  `changes` poll re-derives both from the origin, so a write is reported as a change by that poll
  as for any other change. `issue create` holds nothing to drop (the new id has no entry) and is
  not a write verb for this rule. A backend that owns its cache (`INV-CACHE-9`) leaves the umbrella
  no entry to drop; read-after-write for such a backend is that backend's own rule.

## Ledger freshness

> Written by bead `pg2-ll4dw.1` (spec
> `docs/superpowers/specs/2026-10-05-pg-desk-attention-evaluator-and-connector-refresh-cache-design.md`,
> section 5, the freshness contract this set's half realizes). Freshness is the time
> of the last SUCCESSFUL origin fetch; the delta ledger is where the umbrella records it, per
> `(type, backend, query)` key, so a consumer can read data age locally without a network call.
> For a backend that owns its cache and changes the backend, not the umbrella, observes the origin
> fetch, so the same ledger is stamped from what the backend reports (`INV-LEDGER-FRESH-5`, ADR 0090).

- **`INV-LEDGER-FRESH-1`** <!-- uuid: d6ace83f-a679-4ea8-9cf6-05d637d209f7 --> — After each
  completed origin fetch for a ledger key, the umbrella MUST record that fetch's outcome on that
  key: on a whole-query answer it MUST record `refreshed_at`, the time of that fetch. A key with no
  recorded success has no `refreshed_at` (unknown, never a default time). For a backend that owns
  its changes the origin fetch is the backend's, and `INV-LEDGER-FRESH-5` says where the umbrella
  takes the outcome from.
- **`INV-LEDGER-FRESH-2`** <!-- uuid: 872fc219-5a0a-4d44-9fd3-03466805a948 --> — An answer served
  from the ledger or the entity cache without asking the origin (a `--cached` read, a cache
  fallback) MUST NOT record `refreshed_at`, and MUST NOT record a failure. Otherwise a cache would
  hide staleness behind a young timestamp.
- **`INV-LEDGER-FRESH-3`** <!-- uuid: 74bc6e39-0f55-443d-88bc-c9b31c3889f3 --> — A fetch counts as
  a success only when the origin answered for the whole query. A truncated or partial answer MUST
  NOT record `refreshed_at`; it MUST record `last_error` with the code `truncated`. A failed fetch
  MUST record `last_error` as `{at, code}`, where `code` is the wire error-taxonomy code of the
  failure, and MUST leave the previous `refreshed_at` unchanged. A backend that does not implement
  the query's `list` op at all (`unknown_op`) or does not define the query name
  (`query_not_recognized`) is not a failed source, and neither records anything. A failed fetch
  MUST NOT change the entity index, version counter, cursor, or any consumer position, and MUST NOT
  persist a `--reset` made for that call. `last_error` is retained after a later success, so a
  reader tells "failing since" from "recovered" by comparing `last_error.at` with `refreshed_at`.
  For a backend that owns its changes, "the origin answered for the whole query" is the backend's
  own report of a whole-query answer (`INV-LEDGER-FRESH-5`).
- **`INV-LEDGER-FRESH-4`** <!-- uuid: 5c1c53f6-58f1-41cb-b4eb-2c92da23a8b1 --> — `ledger show`
  MUST report `refreshed_at` and `last_error` for every matching key, as JSON `null` when absent
  (never omitted), so a consumer can distinguish "no success recorded" from a missing field. A
  ledger written before these fields existed reads as no recorded success.
- **`INV-LEDGER-FRESH-5`** <!-- uuid: 9d4453e8-0447-48ef-b017-5cdfb10fc0d5 --> — For a backend that
  owns its changes (ADR 0090), the ledger keeps its `(type, backend, query)` keys, so no row of a
  consumer's freshness view becomes a ghost. The umbrella MUST stamp `refreshed_at` and `last_error`
  on each key from the `sources_freshness[]` the backend returns on every forwarded `changes`
  answer, one entry per configured query: the time of the backend's last WHOLE-query origin answer
  and its last error. The umbrella MUST also stamp the consumer's `last_seen` on every forwarded
  call for that consumer, since the consumer's abandoned-row rule reads it. A cache answer still
  MUST NOT advance `refreshed_at` (`INV-LEDGER-FRESH-2`): the stamp reflects when the backend last
  heard from the origin, never when the umbrella last answered a caller. The backend's own `status`
  exposes the same values.

- **`INV-LEDGER-FRESH-6`** <!-- uuid: 3b1f6c52-8e0a-4d57-9a41-6c2d0e7b9f13 --> — The umbrella's
  ledger and cache files MUST be written durably: the new content is synced to disk before it is
  renamed into place, and the directory is synced after the rename. A ledger or cache file that
  does not decode MUST NOT wedge its key: the umbrella MUST rename it aside to a timestamped
  `.corrupt-` name in the same directory, log that to stderr, and continue from an empty ledger or
  cache. It MUST NOT report the source degraded for the undecodable file alone. A temp file left by
  a killed writer MUST be removed on a later save once it is older than one hour; a younger one is
  kept, since it may belong to a live writer.
- **`INV-LEDGER-FRESH-7`** <!-- uuid: ce2bdc75-3bcb-4f35-a366-b01f1d53d423 --> — Two calls that write one ledger key MUST take
  turns, and a write MUST start from the state the previous writer saved. A non-cached `changes`
  poll holds a per-key writer lock from reading the ledger through saving it (across the backend
  call, so a second poll of the SAME key waits behind the first, bounded by two minutes and the
  caller's context); the post-response cursor advance and the forwarded-call stamp re-read the
  current ledger under the same lock and change only their own fields. A cursor advance MUST NOT
  move a consumer's cursor backward, and a poll MUST NOT write an older snapshot over a newer one,
  so a `--reset` or a tombstone another poll saved is never lost. Reads (`--cached`, `ledger show`,
  the cache fallback) take no writer lock and never wait on a backend call. Every cache write is one
  read-modify-write of the current file under the cache lock, so a tombstone is never overwritten
  by an entry or an access bump read before it.

## Read as-of and staleness

- **`INV-ASOF-1`** <!-- uuid: 39888347-cfb9-45fd-b72e-b465e2337d15 --> — Every acted-on read seam
  MUST carry its own as-of time: per item on a machine read seam (a wire result carrying an entity
  or a list of them), or at the payload level on a payload that is not itemized. An item or payload
  with no usable as-of time MUST be reported **stale**. A consumer MUST NOT act on a read flagged
  stale — the acting decision is the consumer's, but the flag itself is the answering backend's
  obligation to raise correctly.
- **`INV-ASOF-2`** <!-- uuid: db0166e2-c744-4401-a055-f2847c2aed13 --> — **The staleness
  determination is the answering backend's alone.** The backend that answers a read is the sole
  computer of the as-of/stale determination on every read seam it publishes; a consumer MUST NOT
  re-derive its own staleness policy over the same facts — it MUST consume the flag the backend
  already computed (`INV-ASOF-1`). The bound past which a fact is judged stale is the backend's own
  tuning, tied to its own sync cadence, never a number this contract pins.

## Versioning

- **`INV-VER-1`** <!-- uuid: a47b92f1-34ec-451e-93ca-0e41e2f2081d --> — Every wire response MUST
  carry two independent version numbers: `protocolVersion`, one global integer for the envelope
  shape itself, and `schemaVersion`, one integer for whichever schema-bearing capability the
  invoked op belongs to. The two MUST NOT be coupled into one counter — a breaking change to one
  capability's own schema MUST NOT force every other, unrelated backend to redeploy just to stay
  "in version sync." A response whose `protocolVersion` does not match what the umbrella itself
  expects MUST be reported as `version_mismatch` rather than trusted, even if its `result`
  otherwise looks well-formed — a mismatched envelope version means the response's shape cannot
  actually be verified against what this build expects. `config validate`, whose per-backend row
  combines an `auth_status` check with a `capabilities` check, additionally MUST compare each
  capability a backend's `capabilities` response self-declares a `schemaVersion` for against this
  build's own current expectation for that capability, reporting `version_mismatch` on any
  disagreement over a capability **both sides know about**; a capability key the backend declares
  that this build does not recognize (e.g. a future capability this build has no opinion on) MUST
  NOT be treated as a mismatch by omission.

  A capability's own schema version moves only with that capability's own wire shape: for example
  the `issue` capability's additive `status_category` field moved `issue` from schema version 7 to
  8 (bead `pg2-mj0jv`) and left every other capability's version, and `protocolVersion`, untouched. The `created_at` field then moved it from 9 to 10 (bead `pg2-2j5ac.44.2`).

  ```mermaid
  flowchart TD
      recv["backend response received"] --> pv{"protocolVersion matches?"}
      pv -->|no| vm1["version_mismatch (INV-VER-1) - do not trust result"]
      pv -->|yes| iscaps{"was this a capabilities call?"}
      iscaps -->|no| ok["proceed - schemaVersion is this op's own capability's, already correct by construction"]
      iscaps -->|yes| cmp["compare each self-declared schemaVersions[cap] this build recognizes"]
      cmp --> known{"a recognized capability disagrees?"}
      known -->|yes| vm2["version_mismatch, naming that capability"]
      known -->|no| ok2["no mismatch - unrecognized capability keys are skipped, not flagged"]
  ```

## Error taxonomy

- **`INV-ERR-1`** <!-- uuid: 18167463-248b-4264-b08e-2dce05a601b9 --> — A wire-level failure's
  `error.code` MUST be one of exactly seven values: `not_found`, `unauthenticated`, `unavailable`,
  `unknown_op`, `version_mismatch`, `invalid_argument`, `query_not_recognized` (the seventh member,
  added for the `list` op's own named-query resolution — see `INV-ERR-3`). Each MUST map 1:1 to a
  Go sentinel error a caller can match with `errors.Is` rather than substring-matching `message`. A
  handler error that is not wrapped in one of these seven sentinels MUST be reported as
  `unavailable` — the taxonomy's closest fit for "something went wrong and this backend cannot
  currently be used" — rather than invent an eighth code or leave `error.code` unset.
- **`INV-ERR-2`** <!-- uuid: b2e4a6ea-a6e7-4de5-b317-1e2c29bbd83d --> — `not_found`,
  `invalid_argument`, and `unavailable` MUST NOT be conflated, because each answers a different
  question about who or what is at fault:
  - **`not_found`** — the request was well-formed and named a specific entity that genuinely does
    not exist. A **valid negative answer**, never a failure.
  - **`invalid_argument`** — the **caller's own** request was malformed (an empty required field,
    an id that does not even parse into this backend's own id shape). The backend itself is
    healthy; only the request was bad. The same code answers a refusal the tracker itself makes
    because of who holds the item: the beads backend reports bd's cross-actor claim refusal
    (`cannot close <id>: assignee is "<holder>", actor is "<closer>"; reclaim or use --force to
override`, from `close`, `update` and any other verb that returns it) as `invalid_argument`,
    never `unavailable`. The refusal is a standing fact about the item, so repeating the same call
    cannot succeed, and a caller that retries `unavailable` MUST NOT be sent a refusal under that
    code. Only a changed request (another actor, or an explicit reclaim or force) can succeed.
    The same holds for bd's two other standing close refusals, each reported as
    `invalid_argument`, never `unavailable`: closing an issue an open blocker still blocks
    (`cannot close blocked issue: <id> is blocked by [<blocker>] (use --force to override)`) and
    closing an issue that still has open children (`cannot close <id>: N open child issue(s);
close children first or use --force to override`).
    No eighth `conflict` code exists (`INV-ERR-1`).
  - **`unavailable`** — the backend itself cannot currently be used (down, unreachable, or any
    other backend-health problem).

  A backend reporting `unavailable` for what is actually a caller-input problem, or for what is
  actually a genuine "no such entity," misreports its own health and denies a health-reporting
  consumer of the ability to tell the two apart without parsing free-text `message`.

  ```mermaid
  flowchart TD
      err["backend op handler hits an error"] --> parse{"did the request even parse into this backend's own id/argument shape?"}
      parse -->|no| ia["invalid_argument - caller's fault, backend is healthy"]
      parse -->|yes| exists{"does the well-formed request name an entity that exists?"}
      exists -->|"no - genuinely doesn't exist"| nf["not_found - a valid negative answer, not a failure"]
      exists -->|"backend itself cannot answer right now"| un["unavailable - backend's own health problem"]
  ```

- **`INV-ERR-3`** <!-- uuid: 7b4f2a91-6c3d-4e8a-9f10-2d5e8a3c6b17 --> — `query_not_recognized`
  answers a question `INV-ERR-2`'s three-way split does not: the `list` op's own caller-facing
  query NAME (resolved against the backend's own `config.queries` block — see the `INTF-WIRE` op
  catalog's `list` row and `INV-STATE-1`) is not one this backend's own config defines. The request
  is well-formed and the backend is healthy — distinct from `not_found` (which answers "does a
  specific ENTITY exist," never "is this NAME even defined") and from `invalid_argument` (a
  malformed request SHAPE, not an unrecognized caller-facing name). A backend MUST NOT treat an
  unrecognized query name as a usage error, a crash, or a silently empty result — it MUST answer
  `query_not_recognized` — and MUST NOT ship any built-in query name of its own (`INV-STATE-1`), so
  every name a caller can legitimately supply comes from that backend's own registered config.

  Parameterized queries (bead `pg2-eclw3j.3`) do not loosen this: a query's parameter NAMES, its
  expressions and its value patterns are declared in the backend's own config only; a request
  supplies parameter VALUES only (the `list` request's optional `params` member), and each value
  MUST fully match its declared pattern or the call is `invalid_argument`. A request cannot declare
  a parameter, add an expression or change a pattern.

  The umbrella's own `list` fan-out (`INTF-CONNECTOR-CLI`) treats one backend answering
  `query_not_recognized` as "not applicable to this backend": skip it, report it in `sources[]` as
  `disabled`, and exclude it from degraded-outcome accounting (`INV-EXIT-2`'s same rule, applied
  here) — a fan-out where at least one OTHER backend recognizes the name is still exit-0 success.
  Only when EVERY registered backend of the type answers `query_not_recognized` does the umbrella
  fail the whole call, as its own CLI-level `invalid_argument` failure (never one of the fan-out
  scheme's `0`/`2`/`3` values) — a query name nothing recognizes is a config-authoring/caller
  mistake, not a partial-outage classification.

## Registry

- **`INV-REG-1`** <!-- uuid: 0b8b254c-3fcf-46ce-bbe7-1c9b1c03be0d --> — The `connector.<type>`
  registry MUST be flat and type-keyed at the top level. `issue`, `ci`, `pr`, `calendar`, and `mail` MUST
  be list-valued (zero or more simultaneously-registered backends); `scm` MUST be single-valued
  (exactly zero or one). Every registry entry MUST be either a bare backend binary name or an
  instance `{name, command}` as stated in `INV-REG-4` — there MUST be no `exec:`-prefix or other
  built-in/external distinction, because nothing is compiled into the umbrella itself
  (`GOAL-CONNECTOR-MIN-1`). (`thread` is also list-valued in practice but, as of this
  writing, is missing from this enumeration — a pre-existing gap this rule's own text has not yet
  been updated to close.)
- **`INV-REG-2`** <!-- uuid: 6ea815c2-293c-40ca-93d7-2d8cc1b73b93 --> — A **targeted** op MUST
  resolve to exactly one registered backend for its capability. When a capability's registry
  entry names zero backends, a targeted op against that capability MUST fail as a CLI-level error
  before any wire call is attempted.

  A capability's registry entry naming more than one backend resolves differently depending on
  whether the op is **id-keyed** (`show`, `files`, `commits`, `review submit`, `review pending`, `comment`, `transition`, `update`,
  `close`, `deps`, `dep_add` and `dep_remove` (optional ops; the aggregate rule of `INV-DEP-3` applies), `children` (an optional op: a backend answering `unknown_op` is skipped like a `not_found` one), `get_logs`, `rerun_failed`, `mail`'s `show`, `mark_read`, `mark_unread`, `archive`,
  `unarchive` and `fetch_attachment`, every `scm` targeted verb) or an **id-less write**
  (`issue create` today, the only member) — a split fixed
  by bead pg2-2j5ac.17.2's own operator ruling, deliberately narrow (see this rule's final
  paragraph):
  - **An id-keyed op, no `--backend` given** — the umbrella tries each registered backend in
    registration order, stopping at the first answer that is not `not_found` (the multi-instance
    resolution policy bead pg2-2j5ac.17.2 implements); it MUST NOT otherwise silently pick one of
    several registered backends without exhausting this policy. Any non-`not_found` error
    short-circuits immediately without trying the remaining backends; if every registered backend
    answers `not_found`, that is the aggregate result.
  - **An id-less write, no `--backend` given** — MUST hard-fail as a CLI-level error at N > 1,
    exactly as it did before the multi-instance policy existed; the try-each policy above does
    NOT extend to this case (bead pg2-2j5ac.17.2's own scope ruling: "the narrower question of
    what `create` SHOULD eventually do at N > 1 with no `--backend` given is explicitly out of
    scope," left for a separate bead).
  - **`--backend <binary>` given (either kind), amended by bead pg2-2j5ac.28.1** — every Tier-1
    verb (targeted, id-less, or `list`) accepts this flag; when present, the umbrella resolves
    DIRECTLY to that one named backend — validated against the capability's own registration, a
    CLI-level error if it names a backend not registered for that capability — skipping either
    resolution above entirely. On an id-less write with no meaningful fan-out (e.g. `issue
create`), `--backend` is how an operator resolves an otherwise-ambiguous N > 1 registration
    explicitly, rather than the umbrella guessing or hard-failing. On `list`, `--backend` pins the
    fan-out to exactly that one backend instead of querying every registered backend of the type.

  Selecting among multiple simultaneously-registered same-capability backends for an id-keyed op
  with NO `--backend` given and a first-tried non-`not_found` answer that is itself unhealthy
  (i.e., ranking/failover beyond "first non-`not_found` wins") is a future concern this set does
  not yet resolve.

- **`INV-REG-3`** <!-- uuid: 5adff190-3848-4fdb-b02b-16f4c8f55591 --> — `attention.sources`,
  `search.sources` and `activity.sources` MUST be flat, top-level, always-list-valued registry keys, independent of
  `connector.<type>` (never nested under it, never sharing its own zero/single/list-valued
  distinction per type). A backend name MAY be registered under one of these AND under a
  `connector.<type>` entry at once, with no cross-check between the two — the same binary
  answering more than one capability, extending `INV-REG-1`'s multi-capability-backend allowance
  to these three keys. None of the keys participates in `auth status`'s or `config validate`'s own
  fan-out — all resolve their backend set from `AllBackends` (`connector.<type>` only) — so a
  backend registered ONLY under `attention.sources`/`search.sources`/`activity.sources` reports its own health
  solely through `attention list`'s/`search`'s/`activity list`'s own `sources[]` rows, never through `auth
status`/`config validate`.
- **`INV-REG-4`** <!-- uuid: a9092e28-e3ad-4c3a-8d7c-9def36d2d111 --> — A registry entry, under any `connector.<type>` key or
  under `attention.sources`, `search.sources` or `activity.sources`, MUST be either a plain string
  (name and binary are the same word, command is `[name]`) or a mapping with the keys `name` and `command` and optionally `previous_names`. `command` MUST be a non-empty list of strings whose first word is a bare binary
  name (non-empty, no path separator, no whitespace); it MUST NOT be a shell string. A name MUST be
  non-empty, MUST NOT contain a path separator, and MUST NOT contain `__`. Within one list a name
  MUST appear at most once. A name registered under more than one key MUST have the same command
  under each. The umbrella MUST exec `command[0]` with `command[1:]` as its arguments and nothing
  after them, and MUST NOT interpret, expand or reorder them; the wire request on stdin is
  unchanged. The name is the identity used for `sources[]` rows, the `--backend` pin,
  `backends.<name>` and the cache and ledger keys. A `pg-connector-activity-*` capability-only
  backend MUST NOT appear under `connector.<type>` whether the prefix is on the name or on
  `command[0]`.
  `previous_names`, when present, MUST be a list of names that obey the name rules above, none equal
  to the entry's own name, none repeated, and none a currently registered backend; a name registered
  under more than one key MUST carry the same `previous_names` under each. Because the name is part
  of the ledger key, renaming a backend orphans the ledger filed under its old name (and re-emits
  every live entry as `added` on the first `changes` run) unless the old name is declared in
  `previous_names`: when an entry's own ledger file is absent, the umbrella MUST adopt, for the first
  previous name that has one, the ledger of the same type, query and instance discriminator by
  copying it under the ledger lock, MUST NOT overwrite an existing ledger, and MUST leave the old
  file in place. The cache is not adopted; it re-warms.

## CLI outcome reporting and exit codes

- **`INV-EXIT-1`** <!-- uuid: e804ff39-e941-4a3f-b754-d16a114eea9d --> — pg-connector's own CLI
  exit code MUST be computed from exactly one of two schemes, chosen by the invoked op's shape,
  and this scheme MUST NOT be built from, or confused with, `INTF-WIRE`'s per-error exit
  codes (`INV-WIRE-1`):
  - **Fan-out** (queries every backend registered for a type/capability — `ci list`,
    `auth status`, `config validate`, `attention list`, `search`): `0` every queried backend
    succeeded (no degraded/failed row); `5` Degraded (at least one backend succeeded and
    at least one did not); `3` Unavailable, the total failure (every backend failed, including the case of zero
    backends registered — a misconfigured host has nothing to report as success).
  - **Targeted** (resolves to exactly one backend — `show`, `files`, `commits`,
    `review submit`, `review pending`,
    `create`, `comment`, `transition`, `get_logs`, `rerun-failed`, `worktree add`/`remove`/`list`,
    `branch detect`): `0` the operation completed and produced a well-formed response (including
    a successful write); `4` NotFound (`not_found`) — a well-formed negative answer, MUST NOT share a code
    with an actual failure; `8` Denied (`unauthenticated`); `3` Unavailable (`unavailable`); `2`
    Usage (`invalid_argument`, `query_not_recognized`); `7` Config — the config could not be loaded
    or validated (no config file found, unreadable, unparseable, an unrecognised key, or a failed
    `config validate`/`config show` validation); this applies to a fan-out op too, since it fails
    before any response exists; `1` any other error (`unknown_op`/
    `version_mismatch`, or a CLI-level failure before any well-formed response was produced at
    all — no backend registered, an ambiguous multi-backend registration (`INV-REG-2`)). The wire
    error names are unchanged; only the process exit code is classified. Every code equals the
    same-numbered shared code of the workspace's `exitcode` package.

  A targeted op that reports a well-formed outcome in its `result` body, including one that did
  not do what was asked (for example `review submit`'s `no_change`, where nothing needed to be
  posted), exits `0`: the outcome is distinguished by the body's `status`, never by the exit code,
  and a caller MUST read it.

  `1` is otherwise reserved and MUST NOT be emitted by the fan-out scheme for an in-taxonomy
  outcome — it stays available as the CLI's own generic/unexpected-failure path.

  ```mermaid
  flowchart TD
      call["operator invokes a verb"] --> shape{"fan-out or targeted?"}
      shape -->|fan-out| fo{"how many backends succeeded / degraded?"}
      fo -->|"all succeeded"| e0a["exit 0"]
      fo -->|"some succeeded, some degraded"| e5["exit 5 (Degraded)"]
      fo -->|"none succeeded (incl. zero registered)"| e3["exit 3 (Unavailable, total failure)"]
      shape -->|targeted| tg{"outcome?"}
      tg -->|success| e0b["exit 0"]
      tg -->|"not_found"| e4["exit 4 (well-formed negative)"]
      tg -->|"unauthenticated"| e8["exit 8 (Denied)"]
      tg -->|"unavailable"| e3t["exit 3 (Unavailable)"]
      tg -->|"invalid_argument or query_not_recognized"| e2t["exit 2 (Usage)"]
      tg -->|"any other error, or a CLI-level failure before a response existed"| e1["exit 1"]
  ```

- **`INV-EXIT-2`** <!-- uuid: b7b485a1-15d4-4426-80ed-69cad23a0c0d --> — A `sources[]` row of
  status `disabled` (a backend correctly answering "not applicable" to an op it doesn't implement
  — e.g. `auth_status` when its provider implements no `AuthChecker`) MUST count as healthy for
  the fan-out exit code (`INV-EXIT-1`), never as a failure. A backend that is legitimately
  no-credential, or that legitimately doesn't implement an optional op, MUST NOT make a
  fully-correct, fully-configured host read as a standing partial outage forever.
- **`INV-OUT-1`** <!-- uuid: 4ada7880-6ff9-4e91-a3ac-96494cc38d6c --> — Every fan-out response
  MUST carry a `sources[]` array with exactly one row per backend actually queried —
  `{source, status, count, reason}`, `status` one of `succeeded`/`degraded`/`disabled` — and MUST
  NOT collapse that per-backend detail into one pass/fail signal. A degraded or disabled outcome
  MUST live in this JSON body, never as a stderr `WARNING:` line. `count` MUST be that backend's
  own raw, pre-merge item count, unaffected by any later cross-backend deduplication a fan-out's
  own merge stage performs.
- **`INV-FANOUT-1`** <!-- uuid: 995aa786-40bc-444a-a31d-eba8fe3d8c27 --> — A fan-out MUST issue its per-backend calls concurrently,
  so that a backend being down or slow delays only its own row: the fan-out's wall clock is that
  of its slowest backend, never the sum of every backend's deadline (operator ruling, Phillip,
  2026-10-09, bead pg2-55k6y). The concurrency is bounded by `state.fanout_concurrency` (a
  positive integer; default 8; `1` runs the calls strictly one after another). The response MUST
  stay deterministic and byte-identical to a serial run's: `sources[]` rows and every
  concatenated or grouped result are emitted in REGISTRATION order regardless of completion
  order. Each backend call keeps its own per-op deadline; a backend that fails, answers
  undecodably, or panics MUST yield its own `degraded` row and MUST NOT abort, delay or reorder
  its siblings. The concurrency applies to the per-backend work only: assembling the response
  and the entity-cache writes of `list` stay serial, in registration order. The one umbrella
  state written from a backend's own goroutine is `changes`' per-backend delta ledger (its
  refresh, save and freshness stamp), and each backend owns its own ledger and cache key
  (`INV-REG-4`), so no umbrella state is shared between concurrent calls. A
  single-backend call and a `--backend` pin run exactly as before. `INV-REG-2`'s try-each
  resolution of an id-keyed op is NOT a fan-out: it stays sequential, in registration order,
  because it stops at the first answer and a write op MUST NOT be sent to every backend.

## Cross-cutting capability aggregation

- **`INV-ATTN-1`** <!-- uuid: 5e51d13b-8f9e-4a7e-a882-462fdb16af7a --> — `attention list`'s
  aggregation MUST dedup every queried source's raw `list_attention` items by `{type, id}` into
  one merged item carrying a `via` list of every source that reported it — it MUST NOT simply
  concatenate them (unlike `ci list`'s own "runs concatenate" fan-out). A dedup group's own
  `summary`/`severity` MUST come from its most-severe contributing source (an absent/invalid
  severity ranks as `medium` for this comparison only — it MUST NOT be written back as `medium`
  on the wire); a tie at the same rank MUST be broken by `attention.sources` config order (the
  earliest-configured source wins). The merged list MUST then be sorted by severity rank
  descending, tiebroken by `via` length descending, tiebroken by the winning contributor's own
  config order ascending (and, within that, by its own original item order). No cap applies by
  default; an explicit `--cap N` truncates the already-merged/sorted list and MUST set
  `truncated`/`total_before_cap` only when the cap actually cuts items.
- **`INV-ATTN-URL-1`** <!-- uuid: 31ed884e-8c30-4792-9638-612b94096377 --> — An attention
  item's optional `url` (attention schema version 2) MUST name the item's OWN page — the alert in
  its source system, the PR, the issue — or, for a calendar event, its meeting join link (the
  event's `conferenceUrl`) when it has one, and nothing else: never a related entity's page
  (cross-entity links are not an attention concern). A source with no page for an item, and a
  calendar event with no join link, MUST omit `url` entirely (never an empty string). A join
  link MAY carry a join secret (a Zoom `?pwd=`): it MUST be passed through unmodified and item
  `url`s MUST NOT be logged. `url` MUST NOT be defaulted or synthesized by any
  caller, including `attention list`'s merge layer, which passes it through unread; a dedup
  group's `url` is the winning contributor's own (the same winner `INV-ATTN-1` selects for
  `summary`/`severity`). The `via`/`truncated`/`total_before_cap` aggregation fields remain the
  only fields the merge layer adds; `url` (like `group`, `INV-ATTN-GROUP-1`) is a per-source descriptive field and not one of them.
- **`INV-ATTN-GROUP-1`** <!-- uuid: 823c2aff-c8fc-45e6-b41a-a95c4423ed17 --> — An attention item's optional `group` (attention
  schema version 3) is the item's work-context group, an object `{key, label}`: `key` identifies
  the group and, when the group is anchored on an entity, is itself a `<type>:<id>` ref
  (`issue:ABC-1`, `pr:<owner>/<repo>#<n>`); `label` is the group's display name. A source with no
  grouping MUST omit `group` entirely (never `null`, never an empty object). `group` is
  descriptive only: it MUST NOT be defaulted or synthesized by any caller, including `attention
list`'s merge layer, which passes it through unread. A dedup group's `group` is the winning
  contributor's own (the same winner `INV-ATTN-1` selects for `summary`/`severity`/`url`): when
  that winner carries none, the merged item carries none, and a losing contributor's `group` MUST
  NOT be borrowed or combined. Adding `group` is additive: a version-2 consumer ignores the field,
  and a version-3 consumer tolerates its absence. A consumer MUST NOT infer a group's size or
  completeness from an `attention list` result, because `--cap N` truncates the item list
  (`INV-ATTN-1`), not groups. The human (`--output human`) rendering of `attention list` is
  unaffected by `group`.
  > **Entity attention is not a connector concern.** Whether a pull request, an issue or a thread
  > needs the operator is decided by `pg-desk`'s evaluator, not by the entity backends. The former
  > "CI failing on my PR" item (`type` `pr-ci`) is now the `pg-desk` rule `pr.own-ci-failing` (see
  > `docs/behavior/pg-desk/attention.md`), and the PR, Jira and beads backends no longer report entity
  > attention: each answers `list_attention` with `unknown_op`, which `attention list` treats as "not
  > applicable" for that source rather than a failure. `INV-ATTN-1` and `INV-ATTN-URL-1` continue to
  > govern every item that does reach the feed. One exception, for the beads backend only
  > (`INV-ATTN-BEADS-1`): it answers a label-driven `list_attention` again, by operator ruling.
- **`INV-ATTN-BEADS-1`** <!-- uuid: 20764bea-8ef7-4101-96d0-27a137652204 --> — The beads backend (`pg-connector-issue-beads`)
  MUST answer `list_attention` as a label-driven to-do list, and MUST NOT evaluate any other
  attention rule (no due-date, deadline or review rule: those stay `pg-desk`'s). It reports the
  beads of the tracker instance it serves that carry ANY label of the `attention_labels` list in
  its own `backends.<name>` config block, set per instance; there is no built-in default label set.
  When `attention_labels` is empty or missing it MUST answer `unavailable` naming
  `attention_labels`, before any `bd` call, and MUST NOT return an unscoped or empty-as-success
  result. A bead qualifies in stored status `open`, `in_progress` or `blocked` (a label is an
  explicit request for attention, so `blocked` still counts); `deferred` (the operator's own "not
  until later"), `closed`, `pinned` and `hooked` MUST NOT be reported. Each item is an
  `AttentionItem` with `type` `issue`, `id` the bead id, no `url` (`INV-ATTN-URL-1`: bd has no
  page), `severity` mapped from bd priority (P0 `critical`, P1 `high`, P2 `medium`, P3 and P4
  `low`), and a `summary` of the form `<title> [P<n>; <matched labels>]`. The tracker is not a
  field of the item: bead ids are unique per tracker prefix, and `via` names the instance. Items
  are ordered by bd priority ascending, then id. This reverses decision D3 of `pg2-m482k` for the
  beads backend only (operator ruling, Phillip, 2026-10-09, bead `pg2-wyeq4`, option B:
  "reintroduce list_attention in the beads backend, driven by a configurable attention_labels list;
  accept reversing D3 for beads"); the PR and Jira backends still answer `unknown_op`, and the
  retired CI attention item stays removed (see ADR 0081, Amendment 2026-10-09).
- **`INV-SEARCH-BEADS-1`** <!-- uuid: 8e459d29-474d-4e8a-b19e-be1d944c9c2a --> — The beads backend MUST answer `search` by
  wrapping `bd search` over the tracker instance it serves: the query is matched by bd (bead titles
  and ids, every status including `closed`, so a filed-or-fixed check cannot silently answer no)
  and each hit becomes a `SearchResult` of `type` `issue` with no `url`. The query text MUST reach
  bd as the value of `--query`, never as a flag. An empty query is `invalid_argument`. The backend
  declares the attribute names it fills under `capabilities.vocabulary.search_attributes`
  (`status`, `priority`, `labels`, `issue_type`, `assignee`, `owner`, `tracker`) so the umbrella's
  `--fields` check recognizes them, fills only the requested ones, and silently ignores any other
  requested name. The umbrella's `--since`/`--before` bound a hit's `updated_at` (since inclusive,
  before exclusive); a hit without a parseable `updated_at` is dropped from a bounded search.
- **`INV-SEARCH-1`** <!-- uuid: a9fdaa89-5b51-4d5f-8a2b-3d72a36a0326 --> — `search`'s aggregation
  MUST NOT merge or dedup across sources at all — unlike `attention list`'s `INV-ATTN-1`, each
  queried source's own results stay grouped under that source, in that source's own returned
  order, and groups themselves MUST be ordered by `search.sources` registration order, never
  interleaved. `search` takes no type-filter argument: "the queried type(s)" is simply the union
  of every type any registered source can return.

## Auth

- **`INV-AUTH-1`** <!-- uuid: 04bd52c1-e78b-44e3-87a9-c205f771f25b --> — A capability's own
  Provider interface MUST NOT require an auth-check method. A backend's concrete provider MAY
  implement the optional `AuthChecker` sub-interface (asserted by a type-check, never folded into
  the Provider interface itself); when it does, that capability's dispatch table gains an
  `auth_status` entry. When it does not, `auth_status`/`capabilities`-driven fan-outs (`auth
status`, `config validate`) MUST report that backend's row as `disabled` with a reason of "not
  applicable," recognized generically via the wire-level `unknown_op` code — never forcing a
  meaningless answer out of a backend with nothing to check.

## Composition boundary

- **`INV-COMP-1`** <!-- uuid: a2751d7e-938e-4ddb-ab99-aabe42ffd91e --> — A Tier-2 backend's own
  op handler MUST resolve a data need belonging to a **different** capability through its own
  direct, already-declared system access. It MUST NOT execute the `pg-connector` umbrella, or any
  other Tier-2 backend binary, to satisfy its own op. This rule binds `ACTOR-BACKEND`, not the
  umbrella — it is the one invariant in this set that constrains a backend's own behavior rather
  than the umbrella's. (One violation of this rule shipped and was found and fixed by hand before
  this set was authored; no automated regression guard exists yet — see the
  [README](README.md)'s realization-gap register.)

## Presentation

- **`INV-OUT-2`** <!-- uuid: b3c99196-b0ea-4bd5-84d2-31631b02cb4f --> — pg-connector's own CLI
  presentation mode (`--output json|human`) MUST default to `json` — the same stable,
  machine-readable envelope every existing script already parses — and MUST NOT be chosen by
  auto-detection (a TTY check or similar): the same invocation MUST always produce the same
  shape, regardless of what plumbing happens to sit between it and its caller. `--output` MUST be
  validated **before any backend is dispatched**, so an invalid value is caught with zero side
  effects rather than after a targeted write op has already run against a live backend. The
  output-mode choice MUST NOT alter `INTF-WIRE`'s own wire protocol in any way — it is a
  CLI-presentation concern layered entirely on top of an already-decoded, already-typed result.

## Alert capability

- **`INV-ALERT-1`** <!-- uuid: 2f06ab7b-1c8f-49cd-8ce8-915fc04ca9e4 --> — `alert` list results (`list`, and attention derived
  from them) MUST contain only actively-firing alerts. A named query narrows within the firing
  set and MUST NOT be able to make resolved, silenced, or inhibited alerts appear.
- **`INV-ALERT-2`** <!-- uuid: 0b779bda-7152-4c9d-86d2-39d3aa0f8849 --> — `Alert.acknowledged` is OPTIONAL and a pointer: absent
  means "this source cannot express it", NOT "unacknowledged". A consumer MUST NOT read absence
  as false.
- **`INV-ALERT-3`** <!-- uuid: 27864503-e22a-4236-96c0-a98c334120e5 --> — `Alert.id` MUST be stable across polls for the same
  firing instance (not derived from a start time or any value that changes while firing) and MUST
  be namespaced by provider, so ids are unique across sources (`{type, id}` is the attention
  merge key, `INV-ATTN-1`). Any future hide/ignore keys on `(alert, Alert.id)`.
- **`INV-ALERT-4`** <!-- uuid: 3d05165a-5cd8-424a-a653-b7ba5f405b1f --> — A backend maps its own source severity onto the
  attention `Severity` enum internally, in a closed table; the umbrella applies no mapping. An
  absent or unrecognized source severity is omitted, and MUST NOT be defaulted anywhere.
- **`INV-ALERT-5`** <!-- uuid: 23834005-df0f-4004-9660-2248f4120f0b --> — `alert` MUST NOT fall back to the umbrella entity cache
  (a cached firing set would render a stale "all clear" as current), so `stale` is always false.
  "Unknown" MUST be distinguishable from "none" via the `sources[]` row (`degraded` versus
  `succeeded` with `count: 0`, or fan-out exit `3`), never from an empty `entities`/`items` array.
- **`INV-ALERT-6`** <!-- uuid: 60fc604d-34bd-4739-9598-530d53a247a1 --> — The `alert` capability is read-only: no acknowledge,
  silence, or hide operation exists on `alert.Provider` or in the `alert` wire catalog.
- **`INV-ALERT-7`** <!-- uuid: 06f06803-001c-475c-aed8-7724c7a2ff58 --> — A backend registered for alerts answers `list_attention`
  directly, from its own data, and MUST NOT derive it by calling the umbrella or a sibling backend
  (`INV-COMP-1`). The umbrella MUST NOT derive attention items from `alert list`; the two
  registrations (`connector.alert`, `attention.sources`) are independent.
- **`INV-ALERT-8`** <!-- uuid: 711a14a6-cad8-4c1b-9256-689261e1270f --> — An acknowledged alert is still an active alert and MUST
  stay in a backend's `list_attention` result: acknowledgement MUST NOT remove it. The backend MUST
  emit its `severity` one level lower than the same alert unacknowledged (`critical` to `high`,
  `high` to `medium`, `medium` to `low`, `low` stays `low`), so unacknowledged alerts of the same
  source severity are considered first. Lowering applies only when `acknowledged` is present and
  true (`INV-ALERT-2`) and only to a present `severity` (`INV-ALERT-4`: never synthesized). The
  umbrella applies no alert-specific logic (`INV-ALERT-7`); its existing severity-rank sort
  provides the ordering.

## Router capability

- **`INV-ROUTER-1`** <!-- uuid: 5ff1df43-c8e9-4b3e-a08e-441a855cb167 --> — The `router` capability is read-only: its wire catalog is exactly `dispatches` and `summary`, and no operation that changes a router (pause, level, inject, compact, run) exists on `router.Provider` or in the `router` wire catalog.
- **`INV-ROUTER-2`** <!-- uuid: 8bf89cad-3fad-43fe-98e7-ba13480ceddb --> — `router` MUST NOT fall back to the umbrella entity cache: a record list is a live read of the router's own log, so `stale` is always false. "Unknown" MUST be distinguishable from "none" via the `sources[]` row (`degraded` versus `succeeded` with `count: 0`, or fan-out exit `3`), never from an empty `records`/`roles` array.
- **`INV-ROUTER-3`** <!-- uuid: 4b431486-ae09-4565-ad96-7eafd9d599ae --> — A `router` backend answers from the router's own read-only dispatch-history surface and MUST NOT start or contact a running router core to do so. The umbrella passes the role, time-window and outcome filters to each backend as written and never interprets a record, a failure class or a result verb (`INV-CAP-1`).

## Calendar identity matching

- **`INV-CAL-1`** <!-- uuid: cbbe6491-8676-42fb-a491-418f3f36f6a9 --> — A `calendar` backend
  matching an event's attendee identity against a configured `important_people` list MUST do so
  case-INSENSITIVELY, and MUST disambiguate an email-shaped entry from a bare username/display-name
  entry: an entry containing `@` matches only against an attendee's own `email` field (compared
  case-insensitively, with NO domain normalization — `alice@Example.com` and `alice@example.com`
  MUST be treated as the same address, but `alice@example.com` and `alice@sub.example.com` MUST
  NOT); a non-email entry matches only against an attendee's own `name` field (compared
  case-insensitively, exact string match — no fuzzy or substring matching). Every `calendar`
  backend implements this matching independently (backend-specific logic stays private to
  its backend, ADR 0124), so this invariant — not each backend's own private
  copy — is what keeps `pg-connector-calendar-osx-bridge` and a future `pg-connector-mail-osx-bridge`
  from silently drifting apart, even though the `important_people` config VALUES themselves are
  shared between them via nix. (How a `mail` backend splits a sender string into the name and
  email these rules compare against is fixed by `INV-MAIL-2`.)

  A backend MUST treat "organizer matching" as attendee-list matching only:
  `schema.CalendarEvent` (ported from `calendarapi.Event` [landed: `pg2-p9ap3`]) carries no
  separate `Organizer` field — only an `Attendees` list with no is-organizer marker at all — so
  there is no way to test "is this important person the organizer specifically" until
  `pg-osx-bridge-api`'s own wire shape gains one. A backend MUST NOT paper over this: it is a real,
  verified constraint of the underlying system, not an oversight in this invariant.

## Calendar attention ramp

> Operator ruling (Phillip, 2026-10-02, bead `pg2-pf1rb`): "lower attention for dailying meetings,
> higher attentino for 15 minutes before and highest for the duration of the meeting." Realized by
> `pg-connector-calendar-osx-bridge`'s `list_attention`; the rules below bind every `calendar`
> backend that reports calendar events as attention items. A `calendar` backend whose attention
> items are not calendar events is outside them: `pg-connector-calendar-task-focus` reports the
> focus service's tasks and cycles (see the focus service's own behavior docs, `docs/behavior/pg-task-focus`).

- **`INV-CAL-2`** <!-- uuid: a75011e5-d5f9-4ef1-b501-33231f795c9a --> — A `calendar` backend MUST
  report each event in its `list_attention` result at a `severity` determined by where `now` falls
  relative to the event, in three time tiers: an event that has not started and starts MORE than
  the lead time from now MUST be `low`; an event that has not started and starts WITHIN the lead
  time (`0 < start - now <= lead`, so exactly the lead time is inside) MUST be `high`; an event in
  progress (`start <= now < end`) MUST be `critical` for its whole duration and MUST drop out of
  the result once it ends (`end <= now`). The result MUST be a function of the backend's clock at
  call time alone — no state is kept between calls (`INV-STATE-1`).
- **`INV-CAL-3`** <!-- uuid: b6943fd0-1c4c-4d18-8dee-67ccebc55e9f --> — An all-day event has no
  meaningful start instant and MUST NOT be ramped: a backend MUST report it at `low` for as long
  as it overlaps the attention window and MUST NOT raise it by any other input (`INV-CAL-4`). It MUST
  NOT be reported `critical` for its day. Chosen over omitting it because an all-day event (a
  holiday, an out-of-office marker, a deadline) is still information a consumer MAY want, and a
  consumer can already filter on `low`; omitting would lose it silently.
- **`INV-CAL-4`** <!-- uuid: fcd393b5-d8d9-44aa-8c3c-dbb5b9445f3f --> — The attention level of a
  calendar event MUST be driven by time ONLY (`INV-CAL-2`, `INV-CAL-3`). The event's calendar
  `priority`, a match against `important_people` (`INV-CAL-1`), and a tentative RSVP MUST NOT
  affect it: the same event MUST yield the same `severity` whatever those three are. A tentative
  event is still reported (`INV-CAL-6` excludes only declined events) and sits at the same time
  tier as an accepted one. As a consequence `important_people` is currently UNUSED for attention:
  no `calendar` backend consumes the match, and the config key and `INV-CAL-1` matching are kept
  only as the contract for a future consumer.

  > Operator ruling (Phillip, 2026-10-03, recorded in bead `pg2-pf1rb`, CAL-RAMP-1): "for now, the
  > attention for calendar is only driven by time. for any iten on my calendar, which i have not
  > declined (so tenantivve and approved) will show for the day and bump up 15 minutes before and
  > through the meeting afterwhich it drops off. in-progress meetings must come back" — CAL-RAMP-1:
  > attention MUST be driven by time ONLY; calendar priority, `important_people` and tentative
  > status MUST NOT affect its level (for now). Implemented by bead `pg2-ib03r`, which SUPERSEDES
  > the earlier text of this invariant (a one-level, capped shift of the time tier by those three
  > modifiers, which `pg2-pf1rb`'s first landing, `86f026db`, had wrongly kept; removed).

- **`INV-CAL-5`** <!-- uuid: 23fb614d-c60f-40b3-9428-adb228d6a6d7 --> — The lead time and the
  look-ahead window MUST be per-backend config keys, `attention_lead_time` (default 15 minutes) and
  `attention_window` (default 24 hours), each a Go `time.ParseDuration` string. An event is a
  candidate only if it has not ended and starts before `now + attention_window` (an
  in-progress event is a candidate however long ago it started). A malformed duration, a negative lead time, or a non-positive window MUST
  answer `invalid_argument`. A zero lead time disables the `high` tier. Because the underlying
  range query is not relied on to return an event that started before `now`, a backend MUST widen
  its events query start into the past and filter locally, so an in-progress event is reported
  whether or not the range predicate returns overlapping events.
- **`INV-CAL-6`** <!-- uuid: 4180c936-1c67-412c-98bd-45ba8019f298 --> — A `calendar` backend MUST
  NOT report an event the user has declined (self RSVP `declined`, compared case-insensitively) in
  its `list_attention` result, in any tier. Declined events remain visible to the non-attention
  ops (`list`, `list_events`), which report the calendar, not what needs attention.
- **`INV-CAL-7`** <!-- uuid: 4ca2fd95-2112-45d9-b7be-1e9ba7d59e0a --> — A `calendar` backend's `list_attention` item MUST carry
  the event's meeting join link (its `conferenceUrl`) as the item's `url` when the event has one,
  per `INV-ATTN-URL-1`, and MUST omit `url` when the event has none. A link MUST also be
  omitted unless it is an absolute `http` or `https` URL with a host and only printable ASCII
  (no whitespace, no `|`, no control character): a consumer's one-line `text | href=url` menu
  entry cannot carry the others, and a non-web scheme is never a join link.

## Mail capability

> The `mail` capability's Tier-1 contract: `pkg/provider/mail`, `pkg/schema/mail.go`, and
> `ADR 0062` Decision item 10. The rules below bind every `mail` backend.

- **`INV-MAIL-1`** <!-- uuid: 789aae82-9baf-46cd-b3ba-c0ab2193fad9 --> — A `mail` backend MUST NOT expose any delete operation
  (permanently remove, move to trash, expunge, purge, or any equivalent), and the `mail.Provider`
  interface MUST NOT gain one: its op set is exactly `list`, `show`, `search_messages`, `mark_read`,
  `mark_unread`, `archive`, `unarchive`, and `fetch_attachment` (`INTF-WIRE`'s op catalog). `archive`
  is NOT deletion: the archived message MUST remain retrievable (`show`, `unarchive`). A removal
  path under any other name is a violation. Reason: the operator's firm requirement, "no deleting
  will occur", applies to the whole stack — the Tier-1 interface, every Tier-2 backend, and the
  bridge behind it — so that no bug, misuse, or prompt-injected caller can destroy mail through
  pg-connector. A test asserts both the interface's method set and the dispatch table's registered
  ops.
- **`INV-MAIL-2`** <!-- uuid: fdf56447-c6bd-4c30-902d-249fe696e677 --> — A message's sender is carried on the wire as ONE
  `"Name <email>"` string (`schema.MailMessage.Sender`), not as separate name and email fields. A
  `mail` backend matching a sender against a configured `important_people` list MUST first split
  that string into a name and an email, then apply `INV-CAL-1`'s rules to the result unchanged
  (case-insensitive; an entry containing `@` compares to the email only, with no domain
  normalization; any other entry compares to the name only, by exact match). The split: after
  trimming surrounding whitespace, if the string ends with `>` and contains a `<`, the email is
  the text between the LAST `<` and the final `>` (trimmed) and the name is the text before that
  `<` (trimmed, with one pair of enclosing double quotes removed when present); otherwise, if the
  trimmed string contains `@`, the whole string is the email and the name is empty; otherwise the
  whole string is the name and the email is empty. An empty name or email MUST match no entry. The
  parse is fixed here so that every `mail` backend and the `calendar` backend agree on identity
  matching (the same drift-prevention purpose as `INV-CAL-1`).
- **`INV-MAIL-3`** <!-- uuid: 5940c8e2-9b77-42f5-bf5c-bdf26a8796c2 --> — A `mail` backend MUST NOT derive any attention `severity`
  from a message's `mailbox_priority` or from an `important_people` match: mail attention, if a
  backend answers `list_attention` for mail at all, is time-driven only, exactly as `INV-CAL-4`
  rules for `calendar`, and a `mail` backend is NOT required to be registered under
  `attention.sources` (operator rulings, Phillip, 2026-10-05, beads `pg2-qc5uc.1` and
  `pg2-qc5uc.2`: attention for email is expected to be decided outside pg-connector, in `pg-desk`,
  because it needs information pg-connector does not have; the operator will re-evaluate
  `important_people` and mailbox tiers later). `mailbox_priority` is an OPTIONAL static tag on the
  wire and MAY be unset; an unset value is the expected steady state until tiers are decided, not
  a defect.
- **`INV-MAIL-4`** <!-- uuid: e17e00a3-01fa-4366-85cb-a18b9ec09aae --> — The `mail` backend's
  `list_attention` MUST answer an EMPTY list, however many messages are unread, flagged, or from an
  `important_people` sender, and however its mailboxes are tiered. Reason: `INV-MAIL-3` makes mail
  attention time-driven only, and an email carries no time-driven signal (unlike a calendar event's
  start and end); the operator has ruled that attention for email is decided in `pg-desk`, which has
  the context pg-connector lacks. The backend still answers the op (rather than `unknown_op`) so a
  deployment that does register it under `attention.sources` gets an empty, successful result
  instead of a failure. Mailbox selection, the optional `mailbox_priority` tag, and `important_people`
  stay available to `list` and `search_messages` and MUST NOT leak into attention. A mail backend
  that later derives attention items MUST do so under a new invariant that supersedes this one.
  - **Mailbox scope and duplicates (mail backend, freedom boundary made explicit).** `list` and
    `search_messages` with no `mailbox` query each CONFIGURED mailbox in order, because the bridge's
    own "no mailbox" does not mean "the configured set". A configured mailbox the bridge reports
    `not_found` for is skipped and MUST NOT fail the call; an explicitly named mailbox the bridge
    reports `not_found` for is passed through as `not_found`. One Message-ID filed under several
    configured mailboxes is merged to one entry, the earliest-configured mailbox winning.

## Attention content and connector observability

> Operator ruling (Phillip, 2026-10-02, bead `pg2-m482k`): "attention should be based on
> interesting things about the data. ie, meeting is soon, unread chat, reviewable pr which
> requires my approval", and "any pg-connector listing which returns the same thing as an alert,
> then we should remove that"; connectors "generate [their] own logs/events and register the logs
> and alerts into otel separately", with the common part living in the nix configuration, not in
> pg-connector. Written into this set by bead `pg2-5l0x4.3` (spec
> `docs/superpowers/specs/2026-10-05-pg-desk-attention-evaluator-and-connector-refresh-cache-design.md`,
> section 11), so the rules survive the bead that first recorded them.

- **`INV-ATTN-CONTENT-1`** <!-- uuid: 98d97b59-eec2-41b9-806b-229b5139c42d --> — An attention item MUST be about something
  interesting in the data the source reads (a meeting starting soon, an unread chat, a pull
  request awaiting the operator's review), and MUST NOT be about the health of the tool or the
  connector that produced it (an authentication failure, an outage, an exhausted quota). Tool
  health is reported through the connector's own observability (`INV-CONOBS-1`), not through
  `list_attention`.
- **`INV-CONOBS-1`** <!-- uuid: c2201575-aee2-475a-bcb9-db6bb4f7d67c --> — Each backend MUST be treated as an ordinary custom
  tool: it owns its own log/event path, emits rotating logs, emits metrics where useful, and
  declares its own alert rules.
- **`INV-CONOBS-2`** <!-- uuid: 46d6a22d-7f2a-4782-9f53-8f829861e09e --> — A backend for an external service MUST track the
  service's availability and the health of its authentication, and its quota where the service
  exposes one. This is an assumed capability of every such connector; retrofitting every existing
  connector is NOT required now (see the realization-gap register in the [README](README.md)).
- **`INV-CONOBS-3`** <!-- uuid: e7e93fe0-0bad-4c8c-8ca2-17594f77d49e --> — Registering a connector's observability (its log
  source, its metrics target, its alert rule files) MUST be done per connector in the nix
  configuration, separately from pg-connector's own configuration. What is shared across
  connectors is the nix observability options, NOT pg-connector: the umbrella MUST NOT be bound to
  any observability stack.
- **`INV-CONOBS-4`** <!-- uuid: 667c798d-6b1c-43f4-ad95-fddba5888626 --> — An attention listing that duplicates an alert MUST be
  removed: when an alert already raises a fact, a source's `list_attention` MUST NOT report the
  same fact again. The `alert` backend's own `list_attention` (`INV-ALERT-7`) is the one path by
  which an alert reaches attention.

## Review write surface

> What a backend that implements the optional review-writing ops (`review_submit`, `reply`) MUST
> hold about anything it posts to a code host.

- **`INV-REVIEW-1`** <!-- uuid: ea7a8bd0-e947-43db-9d98-e76c511cfa6e --> — **Never auto-submit.**
  A backend's review-writing write surface MUST create a pending review — review content held in
  the code host's own **pending** state; submitting it with a verdict is a separate, explicit act
  the backend MUST NOT perform on its own. On a code host with no concept of a pending review,
  review content MUST be held for the operator to post rather than published live.
- **`INV-ATTR-1`** <!-- uuid: 50c826f0-4852-4c4e-945e-573c39d51c7b --> — **Bot attribution.**
  Anything a backend posts to the code host under a shared or human account MUST carry an
  attribution mark: a human-visible marker distinguishing it as agent-generated, plus a
  machine-detectable invisible marker used to recognize the backend's own prior posts (dedup and
  identity).
- **`INV-REVIEW-3`** <!-- uuid: 1a763847-8b40-4500-ba7d-e982207b3503 --> — **A re-review adds to
  the one pending review.** A review write on a PR where the acting identity already holds a
  pending review MUST add to that review rather than create a second one, and MUST NOT delete,
  replace or submit it (submitting stays the separate act `INV-REVIEW-1` describes). Whether a
  pending review exists MUST be resolved by a fail-closed read: a failed or undetermined read MUST
  fail the write and MUST NEVER be taken as "no pending review". More than one pending review (a
  concurrent create, or a person starting one in the code host's web UI) MUST be detected and
  reported (`extra_pending_reviews`), never repaired by deleting one; the write MUST use the
  lowest-numbered review.

## Review head handling

> `review_submit` puts a finished review into the acting identity's pending review. A review is
> written against one commit of the PR (its **saved-at head**, see the glossary) while the PR
> keeps its own **live head**; the two can differ because the PR moved while the review was being
> written. These rules say which saved-at heads are accepted, where the content is anchored, and
> what follows from saving at a head that is no longer live.

- **`INV-REVHEAD-1`** <!-- uuid: f7a85793-e163-4b9a-87ac-a494cd2b0f54 --> — `review_submit`'s
  `head_sha` MUST be a full 40-character sha, compared case-insensitively; an abbreviated sha MUST
  be `invalid_argument` and MUST NOT be expanded. A `head_sha` equal to the PR's live head MUST
  behave exactly as a request for the live head always did. A `head_sha` that is not the live head
  MUST be accepted only when it is one of the PR's own commits; a sha that is not MUST be
  `invalid_argument`, its message MUST name both the requested sha and the live head, and nothing
  MUST be written. When the PR's commit list could not be read in full and the sha is not in the
  part that was read, the answer MUST be `unavailable` (fail closed), never `invalid_argument`:
  the sha may be among the commits not read.
- **`INV-REVHEAD-2`** <!-- uuid: 17bba3a6-c9ba-4ab7-ad75-6bf5674d6215 --> — A `review_submit`
  whose `head_sha` is not the live head MUST save its content at `head_sha` and MUST NOT anchor
  anything at the live head:
  - each new-point comment's `line` MUST be resolved in the diff the PR showed at `head_sha`
    (`RIGHT` against new-file numbering over context and added lines, `LEFT` against old-file
    numbering over context and removed lines), and the comment MUST be recorded against
    `head_sha` even when the pending review it joins was started at another commit;
  - a comment whose line is not in that diff, or whose file has no diff to read (too large,
    binary, rename without content change), MUST fail by itself as `anchor_rejected` through the
    ordinary per-comment failure reporting, and MUST NOT abort the run or the comments that can be
    anchored; a reply (`thread_id`) is unaffected, because it joins an existing thread;
  - when there is no pending review it MUST be created at `head_sha`, and when a body is written
    its section MUST be the one for `head_sha`, followed by a plain line that states the saved-at
    head and the live head at the time of saving, so an operator submitting the review can tell a
    mix of comments anchored at different commits apart.
- **`INV-REVHEAD-3`** <!-- uuid: 1e9fd060-0f51-4ec2-8cbf-ffbc339d3045 --> — The consequences of
  saving at a head that is no longer live:
  - the result's `head_sha` MUST be the saved-at head, `head_moved` MUST say whether it differs
    from the live head, and `live_head_sha` MUST be the live head read during the run;
    `status` keeps its three values and their meaning (`posted`, `append`, `no_change`);
  - a review so saved MUST count as stale for the live head in `review_pending` (it holds no
    comment at the live head and no section for it), so the live head is still seen as needing its
    own review;
  - a comment's identity for replay MUST be computed from
    the line the request carried, so replaying the identical request is idempotent
    (`already_present`). The converse is a KNOWN LIMIT: a later review at the live head that
    restates the same finding at the shifted line is a different comment and is written again; the
    mitigation is to show the later reviewer the comments already on the PR, not backend logic;
  - a request that saves at an earlier head MUST carry at most 20 comments (more is
    `invalid_argument`, nothing written), a lower bound than the live-head cap, because it needs
    extra reads inside the same 30s exec timeout that bounds a whole call.

## Issue dependencies

An issue dependency is a typed, directed edge between two issues of ONE issue backend:
`{from, to, type}` reads "`from` depends on `to`". These rules govern the `issue` capability's
dependency writes and the typed read of them (`STORY-CONNECTOR-OP-16`, `USECASE-ISSUE-DEPENDENCY-WRITE`).

- **`INV-DEP-1`** <!-- uuid: 1213641e-5858-43c5-8cfe-4210f10ab02d --> — A backend that supports dependencies MUST declare the
  dependency types it accepts under `capabilities.vocabulary.dependency_types`, the way it
  declares states and priorities. One portable type name, `blocks`, is reserved: a backend that
  supports blocking at all MUST map `blocks` to its own blocking type, and MUST declare every
  other type it accepts under its own native name, verbatim. A write naming a type the backend
  does not declare MUST fail `invalid_argument`, naming the accepted types. Both ends of an edge
  MUST belong to the same backend and tracker; an edge across backends MUST fail
  `invalid_argument` and write nothing.
- **`INV-DEP-2`** <!-- uuid: 1d300ba6-092c-4afe-aa7d-7e398eb97eee --> — Dependencies are written by two separate optional issue
  ops, `dep_add` and `dep_remove`, each taking `{id, to, type}` (`id` depends on `to`) and
  answering `{id, to, type, changed}`. `type` is required on both, so a removal never drops a
  different relation between the same pair. `dep_add` is idempotent: adding an edge that exists
  with the same type MUST succeed with `changed: false`. `dep_remove` of an absent edge MUST succeed
  with `changed: false`, not `not_found`, so a retried call is safe. An unknown endpoint MUST be
  `not_found`. A self-edge MUST be `invalid_argument`. The connector MUST NOT run its own cycle
  check: a cycle is refused only when the tracker refuses it. `issue create` MAY carry typed
  dependencies (the new issue depends on each named issue), under the same rules.
- **`INV-DEP-3`** <!-- uuid: 6161f31b-b1ee-431d-9d80-b83e3a730e69 --> — A backend that does not support dependencies MUST NOT
  register `dep_add` or `dep_remove`, so the op is absent from its `capabilities.ops` and a call
  answers the existing `unknown_op` code (no new error code). A write MUST NEVER be answered with
  an empty success that dropped the edge: an `issue create` that carries any dependency MUST be
  refused by such a backend before anything is created. For these two ops the umbrella's id-keyed
  resolution (`INV-REG-2`) MUST report `unknown_op` when ANY tried backend answered `unknown_op`,
  even if another answered `not_found`, and the message MUST name the backends that lack the op. A
  backend that creates first and links afterwards MAY fail between the two steps; it MUST then
  return the created id in the error detail, naming the edges that failed, and MUST NOT report
  success. An empty `deps` read from a backend that declares no `dependency_types` means
  "unsupported", not "none"; a caller that must tell them apart MUST read the capabilities first.
- **`INV-DEP-4`** <!-- uuid: 80525a1e-4d7f-44c0-8759-1fa429ceb7f0 --> — The `deps` read MUST keep its existing defaults (the
  recursive blocked-by set over the `blocks` type) and MUST additionally accept a repeatable `type`
  filter, a `direction` (`blocked-by`, the default, or `blocking`, the issues that depend on the
  given one) and a `depth` (`all`, the default, or `1`). A `type` not in the backend's
  `dependency_types` MUST be `invalid_argument`. Its result MUST additionally carry
  `edges: [{from, to, type}]` for the edges walked; `ids` and `entities` keep their meaning.
  `show` keeps its one-level `deps` of every type, parent-child included.
- **`INV-DEP-5`** <!-- uuid: f76e926f-6c25-49da-bf65-b0c5e14b3bc6 --> — An issue's `parent` field is outside the dependency
  write model: `parent-child` MUST NOT be in any backend's `dependency_types`, `dep_add` or
  `dep_remove` with that type MUST fail `invalid_argument` pointing to `issue create --parent`, and
  `parent` MUST stay its own field. The parent edge stays visible on read (`show.deps`).
- **`INV-DEP-6`** <!-- uuid: 19a76abb-a0f1-4118-b773-dca53bc55e37 --> — A dependency change MUST be reported by the existing
  `deps_changed` change kind (field `deps`, the sorted direct edge set of the issue that depends),
  for every backend that reports changes; no new change kind exists. A write MUST invalidate any
  cache of each issue whose cached detail it changes. The change feed of the issue depended ON does
  not report a new dependent: a consumer that must react to "something now depends on me" reads
  `deps` with `direction` `blocking`.
- **`INV-DEP-7`** <!-- uuid: 859cc314-3604-4ccc-91be-94d9c1936e55 --> — "Hand an issue to a person" is NOT a dependency
  operation: it is labelling the issue for that person through the existing `issue update` label
  fields (`add_labels`), and no dependency op or new command exists for it. Setting a deferral time
  is likewise not a dependency matter and is not part of this capability; it is the separate
  deferral field of `INV-DEFER-1`.
- **`INV-DEFER-1`** <!-- uuid: 29bff2d1-ced4-4997-82fa-6e40731cef92 --> — `issue update` MUST be able
  to set and to clear an issue's deferral time ("hidden until"). `fields.defer_until` sets it to a
  backend-native time expression and `fields.clear_defer` clears it, each in the same single call as
  every other field. A call carrying both MUST fail `invalid_argument`. The beads backend passes
  `defer_until` to `bd update --defer=<time>` verbatim (bd's own absolute and relative time forms)
  and maps `clear_defer` to `--defer=`; a time bd rejects is that call's error. A backend with no
  deferral notion MUST refuse a call carrying `defer_until` rather than ignore it (the Jira backend
  refuses every `update` today). An unset `defer_until` changes no deferral.

## Shared change engine

A daemon-backed backend that owns its changes (`owns_changes`) decides what changed with the
**shared change engine**, the one library every such backend is built on; each backend supplies
only its own **registration** (its entity kind, change kinds, groups and policies). These rules bind
the engine and the registration contract, so they hold the same for every backend built on it.
Rules that hold only for one backend live in that backend's own set.

- **`INV-HOIST-1`** <!-- uuid: 67659951-6995-4744-bf50-c8263adbde24 --> — The wire answer a daemon-backed backend gives to
  `changes`, `changes_ack` and the `ci` `changes` view MUST NOT change by any byte except
  through a reviewed change of that backend's schema version: moving or restructuring the engine's
  code MUST NOT alter an answer, so a consumer never sees a difference it did not ask for.
- **`INV-HOIST-8`** <!-- uuid: 8c5edd6c-b5c1-4fcf-a9e8-759265998157 --> — A consumer MUST hold exactly one **consumer cursor**
  per daemon. Its view and its scope are fixed by the call that created it. A call naming a
  different view MUST be `invalid_argument`; a call naming a different scope MUST be
  `invalid_argument` naming the bound scope, unless the call is a reset, which rebinds the cursor
  to the new scope at the head. A consumer's first poll with no scope MUST start at the tail of
  the log only after every configured watched query has its baseline, so the consumer is never
  handed a backlog the baseline run settled.
- **`INV-HOIST-9`** <!-- uuid: c037ce0d-d57d-4eb4-8f09-68f40313814a --> — When a store that holds more than one cursor row for
  one consumer is migrated to one cursor per consumer, every one-row consumer MUST keep its
  acknowledged position and last-seen time unchanged; a multi-row consumer MUST keep its lowest
  acknowledged position (ties broken by the lowest view, then the lowest scope); the dropped rows
  MUST be recorded in the store's metadata; and running the migration a second time MUST change
  nothing.
- **`INV-HOIST-11`** <!-- uuid: 9f1141c2-97dd-450b-a9cd-456237b31e89 --> — A store's schema ladder MUST keep its first three
  rungs byte-identical to the text a deployed store was built with, and MUST add exactly four more,
  in this order: store identity, watched flag, one cursor per consumer, entity closed-at time.
  Every schema version MUST have a fixture that opens and migrates to the top with its data
  intact.
- **`INV-HOIST-13`** <!-- uuid: 289ed096-08de-41d7-b419-04fe3c8fa575 --> — A baseline run of a watched query MUST append no
  change row. Under watched-only emission a known entity that becomes **watched** MUST append
  exactly one `added` row; an unknown entity arriving in a query whose baseline is settled MUST
  append exactly one; an entity never seen before that is watched directly MUST append none. One
  arrival MUST yield at most one row, whatever number of causes watch it.
- **`INV-HOIST-15`** <!-- uuid: de88892a-08cf-411f-85d0-39d988649131 --> — A watch option on a query run MUST be refused with
  `invalid_argument`, before the query runs, unless the backend's registration allows ad-hoc query
  watch. A watch option on a read of one entity MUST be accepted for every registration.
- **`INV-HOIST-16`** <!-- uuid: 3905bc76-ff57-4f03-8e1d-e13a18958163 --> — A registration that delivers by the watched flag
  MUST accept `changes` and `changes_ack` with no `query`, delivering every watched entity's rows
  to the consumer. Every answer of `changes` and `changes_ack` MUST carry the store's
  **store identity**. The umbrella MUST answer a query-less `changes` call for a backend that does
  not own its changes as a disabled source, naming the instance, and never by running its own
  ledger path (`INV-CACHE-9`).
- **`INV-HOIST-17`** <!-- uuid: 3795814f-39f9-4043-b153-06cf4f11e0ba --> — The metric names and label sets a backend built on the
  engine emits MUST stay stable: no new label value MUST appear because a consumer is unscoped (its
  `query` label takes the existing value `other`), and a backend MUST be able to choose its own
  metric-name prefix.
- **`INV-HOIST-18`** <!-- uuid: 93e6faa0-7555-44d0-86af-b4543b2c07a7 --> — A package of the shared change engine MUST NOT import
  a backend's command, a backend's internal package or any `package main`, so the engine stays
  usable by every backend and depends on none.
- **`INV-HOIST-20`** <!-- uuid: 661a01e4-d3b5-476d-9b73-6fff2195a652 --> — Writing back a full copy of an entity read earlier
  MUST NOT clear that entity's watched flag or its closed-at time: each is changed only by its own
  dedicated operation.
- **`INV-HOIST-21`** <!-- uuid: 2d152100-60ed-4a31-8a32-d2d3a859f955 --> — The ladder of the shared store is owned by the shared
  engine alone: a backend MUST NOT add a rung of its own, and a test MUST list the rung names and
  their order.
- **`INV-HOIST-25`** <!-- uuid: 21c33663-f58c-4b57-94b6-5bf4a9d5767a --> — The shared group service MUST NOT name an entity kind,
  a group name, a stamp meaning or a provider: the kind, the groups and the primary content come
  from the backend's registration. A second registration of invented names MUST pass the whole
  test set the first one does.
- **`INV-HOIST-26`** <!-- uuid: 163818ea-1241-4843-984c-60db97acef87 --> — The shared group service MUST decide retention by two
  facts only: a tombstoned entity is out, and a member of a configured query is in. It MUST hand
  every other retention decision to the registration's keep-alive policy and MUST NOT hold a
  window, an access-time rule or a closed-state rule of its own.

## Issue change emission

An `issue` backend that decides for itself what changed (the beads backend and the Jira backend)
reports changes for WATCHED issues only, and reports an issue's change once. These rules govern what
such a backend appends to its change feed, so a change consumer (`USECASE-POLL-CHANGES`) is not
flooded with events for issues nobody asked to follow. The rules keep the ids they were first
written under (the `INV-ICD` family); a number missing from the sequence is not defined here. The Jira
backend's own realization is in its set (`INV-JIRA-FRESH-3`, `INV-JIRA-WRITE-2`). These rules serve
`STORY-CONNECTOR-OP-18` and are traced by `USECASE-ISSUE-CHANGE-EMISSION`.

- **`INV-ICD-1`** <!-- uuid: 05c1520c-f46a-495b-b8a8-c7f2c0854262 --> — The `issue` entity of a
  backend that reports changes MUST carry a **comment summary**, the count of comments and the time
  of the latest comment, so that adding a comment is a visible difference in the compared content
  and produces a change. A backend that cannot derive the summary from what it holds MUST NOT
  report a comment as a change by any other proxy.
- **`INV-ICD-3`** <!-- uuid: 663cec32-5b0a-4695-91e6-dc2785f05c79 --> — A write to an issue MUST
  NOT depend on the daemon of a daemon-backed issue backend. The writing client MUST send the daemon
  a notice before the write (`write_begin`) and one after it (`invalidate`), each with a short
  delivery timeout, so the daemon holds its refreshes of that entity across the write and queues one
  re-pull after it. If the before-notice is not delivered in time the write MUST still proceed and
  the after-notice is skipped; if the after-notice is dropped the hold MUST expire by itself after a
  lease. A notice MUST NOT make the write fail. A write that creates an issue has no id yet and
  names the instance instead.
- **`INV-ICD-5`** <!-- uuid: 000cab60-9edf-413f-a8ca-aa64e35f6a2e --> — A difference in an issue's
  normalised content MUST produce a change row. When no specific change kind matches the
  difference, the row MUST carry the kind `fields_changed` naming the fields that differ; a
  classifier MUST NOT answer "no kind" for a real difference, because that loses the change. The
  rule applies equally to a backend's own detection and to a consumer's list-and-diff of a backend
  that does not own change detection.
- **`INV-ICD-9`** <!-- uuid: d375a724-16dd-42b9-b266-b19b94a1a5f9 --> — A beads issue backend,
  which is run once per call and keeps no daemon, MUST bound the load it puts on the `bd` tool by a
  budget of two parts. (a) A cap on the number of `bd` processes alive at once, counted across every
  backend process of the same host (and across trackers that share one dolt server), where a slot
  is held until the `bd` CHILD exits, not until the backend process does, so a backend killed at
  its deadline cannot release a slot while its child still runs. (b) A cap on `bd` processes
  started per minute. A call over budget MUST wait up to a short bound and then answer
  `unavailable`, which is retryable; the wait bound MUST be shorter than the poll interval of the
  callers that poll. A fixed share of the slots MUST be reserved for writes so reads cannot starve a
  write. If the shared budget state cannot be written the budget MUST fail open and say so in the
  backend's event log, rather than refuse every call. The budget bounds only the connector's own
  `bd` use.
- **`INV-ICD-13`** <!-- uuid: 834b48a8-2d13-4f1e-974b-5be84a58ecec --> — Nothing MUST be watched
  by default. An issue MUST become watched when it is a member of a query configured as watched, or
  when one read or lookup of that single issue carries the watch option; an ad-hoc query run MUST
  NOT watch the set it returns. A watched issue MUST stay watched after it leaves every query,
  until it is closed and past retention, and while it is watched the backend MUST deliver its rows,
  including `closed` and `reopened`. The backend MUST append change rows ONLY for watched issues:
  an issue that was only read or only tracked MUST deliver nothing.
- **`INV-ICD-14`** <!-- uuid: c099e89e-e0f2-4a46-8d6c-2102f91169f3 --> — (a) A query MUST be
  watched exactly when its entry in the connector's query configuration carries `watched = true`;
  the default is false. The configuration MUST author the flag once, and both the backend and
  every consumer that lists the watched queries MUST be given it from that one source, so the two
  cannot drift. An umbrella call MUST let a caller read each configured query's `watched` value from
  the backend's capabilities answer, and a consumer MUST check its own list of watched queries
  against it at start-up and report a mismatch as a failing health gate. A consumer MUST list only
  watched queries; a query that is not watched stays readable by every other reader and MUST
  produce no change event. (b) At entity level, an issue's stored record MUST carry a nullable
  `watched` mark (null means not watched), set when a watched query lists the issue and by a
  one-off watch of that issue, and set in the same write that first stores the issue so its
  first-observation row is deliverable.
- **`INV-ICD-15`** <!-- uuid: dc526143-73b7-4d03-af96-01bc6703946f --> — The connector and its
  consumers MUST NOT re-emit an issue that has not changed. For `issue` there MUST be no age-driven
  sweep, no timer, no `reconcile` change kind, no `sweep` or `local-reconcile` origin, and no
  acknowledgement or retry tier that appends a row. A row for an issue MUST be appended only for:
  (1) a real difference in the normalised content, including `closed`, `reopened` and `removed`;
  (2) the first observation of a watched issue after its query's baseline; (3) the late watch of a
  known issue; (4) propagation of a link or work change from a pull request to a watched linked
  issue; (5) an annotation write on a watched issue; (6) a consumer's explicit reset, which MUST
  replay only watched active issues, as kind `added` with origin `reset`, never as `reconcile`.
  Query-membership information (`entered_query`, `left_query`) MUST NOT be stored as a change row;
  an `entered_query` for an issue never seen before is delivered as its first-observation `added`
  row. Merely reading, tracking, hydrating or re-listing an issue MUST NOT append a row.
- **`INV-ICD-21`** <!-- uuid: cc533dd5-6886-4da3-874f-552e8cde10c5 --> — Watching MUST be
  observable by its outcomes, not only by process liveness, so a watched issue that silently stops
  being observed is noticed. An alert MUST exist for each of: (1) **orphan lag**, the age of the
  oldest issue read only because it is an orphan of a listing, above a bound; (2) **watched source
  not observed**, the age of the oldest successful observation of the source of any watched open
  issue, above one day; (3) **a member that should be watched is not**, a non-zero count, held
  across two consecutive polls, of members of a watched query whose stored record has no `watched`
  mark, excluding members of a query whose baseline is still in progress until it has been open one
  day; (4) **a failed decider run**, a decision dispatch for an `issue.changed` event that ended
  failed, which nothing re-runs until the issue next changes. Each alert MUST have an automated rule
  test with a positive and a negative case and MUST be registered with the probe that checks the
  alert set is live. Outcome alerts that derive from a store at scrape time MUST NOT fire while
  the process that exposes their series is down.

## Goal

- **`GOAL-CONNECTOR-MIN-1`** <!-- uuid: 5cc7f9a5-54a9-4bb9-93a6-09179abc65e8 --> — Keep the umbrella
  **minimal**: anything specific to a backend or an external system belongs behind `INTF-WIRE`,
  realized inside a Tier-2 backend, never in the umbrella. Adding a backend is therefore
  configuration (one `connector.<type>` registry line) and MUST NOT require an umbrella code
  change. `scm`'s own backend manages **local** git state rather than a remote system, which is
  why it is the one capability this set names as "local plumbing" rather than "a remote system
  the umbrella is ignorant of" — but this is a property of what `scm`'s backend happens to talk
  to, not a special case coded into the umbrella: the umbrella dispatches to the `scm` backend
  through the identical `INTF-WIRE` contract as any other capability, and knows nothing about git
  either.
