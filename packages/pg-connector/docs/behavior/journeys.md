# Journeys & open questions — pg-connector

User stories, one end-to-end journey, the use cases that journey composes, and open questions.
Together they establish the extent, since a set's extent is exactly what its stories, use cases,
and journeys require (`phillipgreenii-nix-agent-support · behavior-docs/docs/behavior · INV-11`).
See the [glossary](glossary.md), [actors](actors.md), [interfaces](interfaces.md), and
[invariants](invariants.md) — every ID cited below resolves in one of those files.

## User stories

**Operator (`ACTOR-CONNECTOR-OP`)**

- **`STORY-CONNECTOR-OP-1`** <!-- uuid: 359d0179-476e-4f95-9ac2-b157a6979f95 --> — configure the
  `connector.<type>` registry once and use one umbrella for every entity type, so no tool talks
  to GitHub/Jira/beads/git directly, and adding a backend never touches the umbrella's own code.
  _(→ `USECASE-CREATE-BACKEND`, `USECASE-REGISTER-BACKEND`; `INV-CAP-1`, `INV-REG-1`,
  `GOAL-CONNECTOR-MIN-1`.)_
- **`STORY-CONNECTOR-OP-2`** <!-- uuid: 48c85fad-4c27-4118-9d4b-f5e290c85479 --> — get one command's read
  on every registered backend's auth and capability/schema health, so I know a backend is usable
  before relying on it rather than after a call fails against it. _(→ `USECASE-FANOUT-CALL`;
  `INV-AUTH-1`, `INV-VER-1`, `INV-OUT-1`.)_
- **`STORY-CONNECTOR-OP-3`** <!-- uuid: 4598e6fc-2c4f-4ce8-9d7b-a303ebb61b6b --> — get a distinguishable
  partial-vs-total failure on a multi-backend fan-out, so automation can gate on more than a bare
  pass/fail. _(→ `USECASE-FANOUT-CALL`; `INV-EXIT-1`, `INV-EXIT-2`, `INV-OUT-1`.)_
- **`STORY-CONNECTOR-OP-4`** <!-- uuid: 79b4c6aa-02c1-43df-9982-5b3806059801 --> — get a definitive
  not-found answer for one PR/issue/run/worktree without that reading as a broken backend, so I
  can script around a real negative without a false alarm. _(→ `USECASE-TARGETED-CALL`;
  `INV-EXIT-1`, `INV-ERR-1`, `INV-ERR-2`.)_
- **`STORY-CONNECTOR-OP-5`** <!-- uuid: 97f957bf-7b32-4e52-bdff-e69d0837cb8c --> — implement a new Tier-2
  backend for a capability by speaking one small wire protocol and implementing one small Go
  interface, never touching the umbrella's own code, and never reaching back into the umbrella or
  a sibling backend to get data my own backend needs. _(→ `USECASE-CREATE-BACKEND`; `INV-CAP-1`,
  `INV-WIRE-1`, `INV-WIRE-2`, `INV-COMP-1`, `GOAL-CONNECTOR-MIN-1`.)_
- **`STORY-CONNECTOR-OP-6`** <!-- uuid: 6699bfda-f2ca-4c6b-b113-7ea7a1157631 --> — get the same call
  rendered either as the stable JSON envelope my scripts already parse, or as readable text for
  my own terminal, chosen explicitly rather than guessed from my environment. _(→
  `USECASE-CHOOSE-OUTPUT`; `INV-OUT-2`.)_
- **`STORY-CONNECTOR-OP-7`** <!-- uuid: 1a6e9d34-8c52-4f71-b3a9-6d8e2c5f9a17 --> — enumerate every `pr`/
  `issue` entity matching a named query I define once in config, fanned out across every backend
  that recognizes it, without the umbrella ever needing to know what that query means to each
  backend's own system — and get a clear, distinct signal (never a crash or an empty result) when
  I name a query no backend recognizes. _(→ `USECASE-NAMED-QUERY-CALL`; `INV-WIRE-3`,
  `INV-STATE-1`, `INV-ERR-3`.)_
- **`STORY-CONNECTOR-OP-8`** <!-- uuid: 4fe4ecd0-7cca-49a3-b15e-9b9b20d78d5f --> — get one deduped,
  severity-ranked view of everything my registered attention sources raise (a source decides
  for itself what it contributes, so an entity backend need not contribute entity attention),
  and one search query answered across every registered source grouped by where each result came
  from — both aggregated the same way regardless of how many sources are registered or which
  entity types they cover, without learning any source's own query language. _(→
  `USECASE-CROSSCUT-FANOUT-CALL`; `INV-REG-3`, `INV-ATTN-1`, `INV-ATTN-GROUP-1`, `INV-ATTN-CONTENT-1`,
  `INV-SEARCH-1`.)_

- **`STORY-CONNECTOR-OP-9`** <!-- uuid: 9aa838f2-a978-4842-a33d-3ec21dedc9e6 --> — read what is currently firing (and, for triage, what
  fired within a window) from every registered alert backend through the same umbrella, and tell
  "nothing is firing" apart from "I could not find out" without inspecting an empty list. _(→
  `USECASE-ALERT-READ`; `INV-ALERT-1`, `INV-ALERT-5`, `INV-ALERT-7`, `INV-OUT-1`.)_
- **`STORY-CONNECTOR-OP-10`** <!-- uuid: bb3b0ee0-1e88-4311-8a0d-b7c8a8d34bec --> — learn that a connector is
  unhealthy from that connector's own logs, metrics and alert rules, and learn what deserves my
  attention from the attention feed, so the feed never fills with tool-health items or repeats a
  fact an alert already raised. _(→ `USECASE-BACKEND-OBSERVABILITY`; `INV-ATTN-CONTENT-1`,
  `INV-CONOBS-1`, `INV-CONOBS-2`, `INV-CONOBS-3`, `INV-CONOBS-4`.)_
- **`STORY-CONNECTOR-OP-11`** <!-- uuid: 8635a83d-372a-4e1f-934a-cf0de20865da --> — save a finished review
  at the commit I reviewed even though the PR has since moved on, so the comments sit on the lines I
  actually read and a later review of the new head is still seen as needed, and be told plainly
  when the commit I name is not one the PR has. _(→ `USECASE-TARGETED-CALL`; `INV-REVHEAD-1`,
  `INV-REVHEAD-2`, `INV-REVHEAD-3`, `INV-REVIEW-1`, `INV-REVIEW-3`, `INV-ATTR-1`.)_
- **`STORY-CONNECTOR-OP-12`** <!-- uuid: eced1e3e-d6a9-4ff5-9081-24442d63e4e4 --> — poll what changed for a
  query from a backend that decides for itself what changed, receiving every change at least once
  and acknowledging only what I have actually received, and — when that backend's daemon is down —
  get a clear, retryable `unavailable` that names where to look rather than an empty "nothing
  changed" or old content the umbrella does not hold. _(→ `USECASE-POLL-CHANGES`,
  `USECASE-DAEMON-DOWN-READ`; `INV-CACHE-9`, `INV-LEDGER-FRESH-5`, `INV-ERR-1`, `INV-EXIT-1`.)_
- **`STORY-CONNECTOR-OP-13`** <!-- uuid: a260725e-4e73-4368-b752-046812439ff9 --> — read the same PR or
  issue repeatedly without every reader calling its origin, and be told for each answer whether it
  came from the origin or from a cache entry and how old it is, so a cache never passes stale
  content off as current, and so a PR or issue I have just changed through the umbrella reads back
  as changed rather than as its pre-write copy. _(→ `USECASE-CACHED-READ`; `INV-CACHE-4`,
  `INV-CACHE-5`, `INV-CACHE-10`, `INV-LEDGER-FRESH-2`, `INV-LEDGER-FRESH-4`, `INV-ASOF-1`, `INV-ASOF-2`.)_
- **`STORY-CONNECTOR-OP-14`** <!-- uuid: a8d513e2-b211-40f8-8d0b-9f13239f48ad --> — see my calendar in the
  attention feed so that a meeting stands out as it nears and while it runs, at a level that
  follows the clock alone and never my guess at its importance. _(→ `USECASE-CALENDAR-ATTENTION`;
  `INV-CAL-2`, `INV-CAL-3`, `INV-CAL-4`, `INV-CAL-6`.)_
- **`STORY-CONNECTOR-OP-15`** <!-- uuid: 4778d7fa-0a22-4142-9aef-754c2e469909 --> — read and sort my mail
  through the umbrella knowing that nothing in the stack, whatever its name, can delete a message,
  and that mail does not add items to the attention feed on its own. _(→ `USECASE-MAIL-READ`;
  `INV-MAIL-1`, `INV-MAIL-3`, `INV-MAIL-4`.)_
- **`STORY-CONNECTOR-OP-16`** <!-- uuid: 4d4afc24-d415-4a9c-be2d-99995da232c2 --> — record that one issue is blocked by (or otherwise
  related to) another through the umbrella, in the issue's own tracker, and be told plainly when
  the backend cannot hold such a link, so no edge is ever silently dropped and a request that
  needs a person is handed over by labelling, not by an invented edge. _(→
  `USECASE-ISSUE-DEPENDENCY-WRITE`; `INV-DEP-1`, `INV-DEP-2`, `INV-DEP-3`, `INV-DEP-4`,
  `INV-DEP-5`, `INV-DEP-6`, `INV-DEP-7`.)_
- **`STORY-CONNECTOR-OP-17`** <!-- uuid: 08efe028-acf5-405a-873c-880df4a1714a --> — as the implementer of a daemon-backed backend, build its
  change feed on the one shared change engine by writing only its own registration, so every such
  backend polls, acknowledges, baselines and migrates its store the same way and none can drift
  from another or from the rules a consumer already relies on. _(→ `USECASE-SHARED-CHANGE-ENGINE`;
  `INV-HOIST-1`, `INV-HOIST-8`, `INV-HOIST-9`, `INV-HOIST-11`, `INV-HOIST-13`, `INV-HOIST-15`,
  `INV-HOIST-16`, `INV-HOIST-17`, `INV-HOIST-18`, `INV-HOIST-20`, `INV-HOIST-21`, `INV-HOIST-25`,
  `INV-HOIST-26`.)_
- **`STORY-CONNECTOR-OP-18`** <!-- uuid: 1f0d585b-86a2-4605-93fd-cff620d4f8eb --> — choose which issues are
  followed and be told exactly once when a followed issue really changes (a comment, a label or a
  close included), never for one that has not changed, with the load on the tracker bounded and a
  followed issue that stops being observed raised as an alert, so the role that acts on changes is
  not flooded and not left blind. _(→ `USECASE-ISSUE-CHANGE-EMISSION`; `INV-ICD-1`, `INV-ICD-3`,
  `INV-ICD-5`, `INV-ICD-9`, `INV-ICD-13`, `INV-ICD-14`, `INV-ICD-15`, `INV-ICD-21`.)_
- **`STORY-CONNECTOR-OP-19`** <!-- uuid: 6a0f1c2e-3b7d-4e58-9c41-0d2b8f7a5e13 --> — ask a work router, through the same umbrella and without reading its log files, how its roles have been working over a window: the dispatch records filtered by role, time and outcome, and per role the dispatches, errors by failure class, re-runs and result verbs, with an unreadable log shown as unknown rather than as an empty list. _(→ `USECASE-ROUTER-READ`; `INV-ROUTER-1`, `INV-ROUTER-2`, `INV-ROUTER-3`, `INV-OUT-1`.)_

## Journey

### `JOURNEY-CONNECTOR-FLOW` — the end-to-end arc, and one call's life along it <!-- uuid: 49d62f4d-4f8c-4335-8b24-266d0e6ca63a -->

**Actors:** `ACTOR-CONNECTOR-OP`, `ACTOR-BACKEND`.
**Level:** summary.
**Intent:** tell the whole arc once — how the use cases compose, and what becomes of one CLI
invocation as it travels from the operator to a registered backend and back.
_Requires:_ `INV-CAP-1`, `INV-WIRE-1`, `INV-REG-1`, `INV-REG-2`, `INV-EXIT-1`, `INV-OUT-1`,
`GOAL-CONNECTOR-MIN-1`.
_Includes:_ `USECASE-CREATE-BACKEND`, `USECASE-REGISTER-BACKEND`, `USECASE-TARGETED-CALL`,
`USECASE-FANOUT-CALL`, `USECASE-CHOOSE-OUTPUT`, `USECASE-POLL-CHANGES`, `USECASE-DAEMON-DOWN-READ`.

**The arc.** A backend implementer builds a Tier-2 backend against a capability's Provider
interface and the wire protocol (`USECASE-CREATE-BACKEND`) and registers it under
`connector.<type>` (`USECASE-REGISTER-BACKEND`). An operator then invokes the umbrella: a
**targeted** op resolves to the one backend registered for that capability and reports its
outcome via the targeted exit-code scheme (`USECASE-TARGETED-CALL`); a **fan-out** op queries
every registered backend of a type/capability at once and reports a `sources[]` row per backend
plus the fan-out exit-code scheme (`USECASE-FANOUT-CALL`). Either kind of call is rendered in
whichever presentation mode the operator chose (`USECASE-CHOOSE-OUTPUT`). When the registered
backend is a daemon-backed one that owns its changes, a polling consumer's `changes` call is
forwarded to it and acknowledged only after the output is flushed (`USECASE-POLL-CHANGES`), and a
read against its unreachable daemon ends as a retryable `unavailable` (`USECASE-DAEMON-DOWN-READ`).

```mermaid
flowchart TD
    impl["backend implementer builds a Tier-2 backend (USECASE-CREATE-BACKEND)"] --> reg["operator registers it under connector.<type> (USECASE-REGISTER-BACKEND)"]
    reg --> invoke["operator invokes a pg-connector verb"]
    invoke --> shape{"targeted or fan-out op?"}
    shape -->|targeted| tgt["resolve exactly one registered backend (INV-REG-2), dispatch, report 0/4/8/3/2/1 (USECASE-TARGETED-CALL)"]
    shape -->|fan-out| fan["dispatch to every registered backend of the type, build sources[], report 0/5/3 (USECASE-FANOUT-CALL)"]
    tgt --> render["render per --output json|human (USECASE-CHOOSE-OUTPUT)"]
    fan --> render
```

```mermaid
sequenceDiagram
    actor Op as operator
    participant Umb as umbrella
    participant BE as Tier-2 backend
    Op->>Umb: pg-connector <capability> <verb> [--output ...] [args]
    Umb->>Umb: validate --output pre-dispatch (INV-OUT-2)
    Umb->>Umb: resolve connector.<type> (INV-REG-1, INV-REG-2)
    Umb->>BE: INTF-WIRE: {"op": "...", "args": {...}}
    BE-->>Umb: {protocolVersion, schemaVersion, result} or {..., error: {code, message}}
    Umb->>Umb: classify outcome -> pg-connector's own exit code (INV-EXIT-1), never INTF-WIRE's own 0/1
    Umb-->>Op: rendered result/outcome; process exit code
```

## Use cases

### `USECASE-CREATE-BACKEND` — implement a Tier-2 backend for one capability <!-- uuid: da0238bf-1142-4c94-84e1-418457911e72 -->

**Actors:** `ACTOR-CONNECTOR-OP` (as the backend's implementer), `ACTOR-BACKEND`.
**Level:** user-goal.
**Preconditions:** none.
**Intent:** build a Tier-2 backend against exactly one capability's Provider interface and
`INTF-WIRE`'s common wire contract, so the umbrella can dispatch to it without any code change of
its own.
_Requires:_ `INV-CAP-1`, `INV-WIRE-1`, `INV-WIRE-2`, `INV-AUTH-1`, `INV-COMP-1`, `GOAL-CONNECTOR-MIN-1`.

**Flow.** The implementer picks exactly one capability (`pr`, `issue`, `ci`, or `scm`) and
implements that capability's own small Go Provider interface (never a monolithic
multi-capability interface, `INV-CAP-1`); wires it into a `NewDispatchTable` that answers that
capability's own op catalog (`interfaces.md`) plus the common `capabilities` op (mandatory,
`INV-WIRE-2`) and, if it has anything to check, `auth_status` via the optional `AuthChecker`
sub-interface (`INV-AUTH-1`); and ships it as its own binary speaking `INTF-WIRE`'s envelope
(`INV-WIRE-1`). Any data the implementation needs that belongs to a **different** capability MUST
be resolved through this backend's own direct system access, never by executing the umbrella or a
sibling backend binary (`INV-COMP-1`) — the umbrella gains no new dependency and no new process in
the call graph just because one backend happens to need data another capability's backend usually
supplies.

```mermaid
flowchart TD
    pick["pick exactly one capability (pr/issue/ci/scm)"] --> impl["implement that capability's Provider interface"]
    impl --> wire["build NewDispatchTable: the capability's own ops + capabilities (mandatory)"]
    wire --> auth{"anything to auth-check?"}
    auth -->|yes| ac["implement AuthChecker; auth_status entry appears"]
    auth -->|no| noac["implement nothing extra; auth_status stays absent (INV-AUTH-1)"]
    ac --> cross{"needs data from a DIFFERENT capability?"}
    noac --> cross
    cross -->|yes| direct["resolve it via this backend's own direct system access - never exec pg-connector or a sibling backend (INV-COMP-1)"]
    cross -->|no| ship["ship the binary"]
    direct --> ship
```

Extensions:

- The backend has no remote-credential concept at all (e.g. a purely local-git `scm` backend): it
  simply does not implement `AuthChecker`, and any `auth_status`/`capabilities`-driven fan-out
  reports it as `disabled: "not applicable"` (`INV-AUTH-1`), not a forced or broken answer.

### `USECASE-SHARED-CHANGE-ENGINE` — give a daemon-backed backend its change feed from the shared change engine <!-- uuid: 81ea7cce-5034-4cd8-8226-2f33ebe696ac -->

**Actors:** `ACTOR-CONNECTOR-OP` (as the backend's implementer), `ACTOR-BACKEND`.
**Level:** user-goal.
**Preconditions:** the backend is daemon-backed and declares `owns_changes`.
**Intent:** decide what changed, keep one cursor per consumer and answer `changes` and
`changes_ack` for a new backend by supplying a registration to the shared change engine, without
writing or copying change-decision code.
_Requires:_ `INV-HOIST-1`, `INV-HOIST-8`, `INV-HOIST-9`, `INV-HOIST-11`, `INV-HOIST-13`,
`INV-HOIST-15`, `INV-HOIST-16`, `INV-HOIST-17`, `INV-HOIST-18`, `INV-HOIST-20`, `INV-HOIST-21`,
`INV-HOIST-25`, `INV-HOIST-26`, `INV-CACHE-9`.

**Flow.** The implementer writes the backend's **registration**: its entity kind, change kinds,
groups, keep-alive policy and whether a query run may watch ad hoc. The engine supplies the store
with its schema ladder (`INV-HOIST-11`, `INV-HOIST-21`), the one cursor per consumer
(`INV-HOIST-8`), the watched flag and the rows it yields (`INV-HOIST-13`, `INV-HOIST-20`), the
group service and its retention (`INV-HOIST-25`, `INV-HOIST-26`) and the metrics
(`INV-HOIST-17`). A consumer then polls with or without a query (`INV-HOIST-16`) exactly as in
`USECASE-POLL-CHANGES`; every answer carries the store's identity, and a store carrying older
cursor rows is migrated without moving any consumer (`INV-HOIST-9`). The engine imports nothing of
any backend (`INV-HOIST-18`), and a backend's answers stay byte-stable until its schema version is
changed on purpose (`INV-HOIST-1`).

Extensions:

- A query run asks to watch its members but the registration does not allow it: the call is
  `invalid_argument` and the query is not run (`INV-HOIST-15`).
- A consumer names a view or scope other than the one its cursor holds: the call is
  `invalid_argument` (`INV-HOIST-8`).

### `USECASE-REGISTER-BACKEND` — register an implemented backend under `connector.<type>` <!-- uuid: 0fdc74b6-b29f-4518-b3fc-2e75f150944e -->

**Actor:** `ACTOR-CONNECTOR-OP`.
**Level:** user-goal.
**Preconditions:** the backend has been implemented (`USECASE-CREATE-BACKEND`).
**Intent:** put an implemented backend's binary name into the `connector.<type>` registry so the
umbrella can dispatch to it.
_Requires:_ `INV-REG-1`, `INV-REG-2`, `INV-REG-4`.

**Flow.** The operator adds the backend's bare binary name, or an instance `{name, command}` when
the same binary must run more than once with different arguments, under its capability's
`connector.<type>` entry — appending to the list for `pr`/`issue`/`ci`, or setting the single
value for `scm`. No `exec:` prefix or other built-in/external marker is written, because nothing
is compiled into the umbrella (`INV-REG-1`). Registering a second backend for a capability that
already has one does not, by itself, break every targeted op against it (`INV-REG-2`): an
**id-keyed** targeted op (`show`, `files`, …) resolves via the try-each policy
`USECASE-TARGETED-CALL` describes regardless of how many backends end up registered. Only an
**id-less write** (`issue create` today, the one member) still requires either exactly one
registered backend or an explicit `--backend` pin once a second is added — that op alone
hard-fails at N > 1 with no pin.

Extensions:

- The capability is `scm`: the registry entry is a single scalar value, not a list; registering a
  second backend under it is a configuration error the registry itself rejects, never a silent
  overwrite.
- The same binary must serve two data sources (two bead trackers): the operator registers two
  instances with distinct names and per-instance arguments (`INV-REG-4`); each is a separate
  backend for fan-out, pinning, config and cache purposes, and an id-keyed op tries them in
  registration order like any other pair.

### `USECASE-TARGETED-CALL` — invoke a targeted op and read its outcome <!-- uuid: e799d106-9348-4dcc-be8c-cc36111f8823 -->

**Actor:** `ACTOR-CONNECTOR-OP`.
**Level:** user-goal.
**Preconditions:** the target capability's registry entry resolves to exactly one backend, or —
for an **id-keyed** op — to more than one, resolved via the try-each policy below
(`USECASE-REGISTER-BACKEND`, `INV-REG-2`).
**Intent:** call an op that resolves to exactly one backend's own answer and get back a result or
a definitive, correctly-coded negative — never a health problem misreported as one, or the
reverse.
_Requires:_ `INV-REG-2`, `INV-WIRE-1`, `INV-ERR-1`, `INV-ERR-2`, `INV-EXIT-1`.
_Includes:_ `USECASE-CHOOSE-OUTPUT`.

**Flow.** The umbrella resolves the capability's registered backend(s). With exactly one
registered, or an explicit `--backend` pin, it dispatches one `INTF-WIRE` request directly to
that backend. With more than one registered and no pin: an **id-keyed** op (`show`,
`files`, …) tries each in registration order, dispatching to the next only when the current
one answers `not_found`, and short-circuiting immediately on any other outcome (`INV-REG-2`); an
**id-less write** (`issue create` today) instead fails as a CLI-level error before any wire call
is made at all — the try-each policy does not extend to it. Whichever path produced a reply, the
umbrella classifies it into its own targeted exit code: `0` on a well-formed `result` (including
a successful write); `4` when the reply's (or, on the try-each path, the aggregate) `error.code`
is `not_found` — a well-formed negative answer, not a failure; `1` for any other error, or for a
CLI-level failure before any well-formed response existed at all (no backend registered, an
id-less write ambiguous at N > 1 with no pin, a bad flag). The result is then rendered per the
operator's chosen output mode (`USECASE-CHOOSE-OUTPUT`).

```mermaid
flowchart TD
    call["operator invokes a targeted verb"] --> n{"how many backends registered, or --backend pinned?"}
    n -->|"zero"| e1a["exit 1 - CLI-level failure, no wire call made"]
    n -->|"one, or --backend pins one"| dispatch["INTF-WIRE request to that backend"]
    n -->|"N greater than 1, no pin, id-keyed op"| tryeach["try each in registration order, stop at first non-not_found (INV-REG-2)"]
    n -->|"N greater than 1, no pin, id-less write"| e1c["exit 1 - CLI-level failure, no wire call made"]
    dispatch --> outcome{"reply?"}
    tryeach --> outcome
    outcome -->|"result set"| e0["exit 0"]
    outcome -->|"error.code == not_found"| e4["exit 4 - well-formed negative (INV-ERR-2)"]
    outcome -->|"unauthenticated"| e8["exit 8 - Denied"]
    outcome -->|"unavailable"| e3b["exit 3 - Unavailable"]
    outcome -->|"invalid_argument, query_not_recognized"| e2b["exit 2 - Usage"]
    outcome -->|"any other error.code"| e1b["exit 1"]
```

Extensions:

- The reply's `error.code` is `invalid_argument`: the request itself was malformed — exit `2`
  (Usage), the same code as `query_not_recognized` and the shared usage code (`INV-ERR-2`,
  `INV-EXIT-1`).
- The op is an id-less write (`issue create`) and more than one backend is registered with no
  `--backend` pin: the umbrella fails before any wire call at all, rather than trying each as the
  id-keyed path above does — the multi-instance try-each policy is scoped to id-keyed ops only
  (`INV-REG-2`).

### `USECASE-FANOUT-CALL` — invoke a fan-out op across every registered backend and read its outcome <!-- uuid: f325a8b7-c43f-4b97-839f-2e32871a68d7 -->

**Actor:** `ACTOR-CONNECTOR-OP`.
**Level:** user-goal.
**Preconditions:** none — a fan-out MAY run against zero registered backends (reported as total
failure, `INV-EXIT-1`) rather than requiring any minimum registration.
**Intent:** call an op that queries every backend registered for a type/capability at once (`ci
list`, `auth status`, `config validate`) and get back a per-backend outcome breakdown plus one
exit code distinguishing all-succeeded from partial from total failure.
_Requires:_ `INV-VER-1`, `INV-AUTH-1`, `INV-EXIT-1`, `INV-EXIT-2`, `INV-OUT-1`, `INV-FANOUT-1`.
_Includes:_ `USECASE-CHOOSE-OUTPUT`.

**Flow.** The umbrella dispatches one `INTF-WIRE` request per registered backend of the type
(concatenating results across backends for `ci list`; combining two checks — `auth_status` and
`capabilities` — into one row per backend for `config validate`), builds one `sources[]` row per
backend queried (`succeeded`/`degraded`/`disabled`, never collapsed), and computes its own exit
code from those rows: `0` if none are `degraded`; `5` (Degraded) if at least one is `degraded` and at least
one is healthy (`succeeded` or `disabled`); `3` (Unavailable) if none are healthy at all, including the
zero-backends-registered case. A `disabled` row (a backend correctly answering "not applicable" —
e.g. no `AuthChecker` implemented) counts as healthy, never as a failure (`INV-EXIT-2`). For
`config validate` specifically, a `capabilities` response's self-declared `schemaVersions` is also
checked against this build's own expectations, and any recognized-capability disagreement is
folded into that backend's row as `degraded` with a `version_mismatch` reason (`INV-VER-1`). The
per-backend requests run concurrently, so a backend that is down or slow delays only its own row
and the fan-out takes as long as its slowest backend, not the sum of every backend's deadline;
the rows and every merged result still come out in registration order (`INV-FANOUT-1`). The
merged result is then rendered per the operator's chosen output mode (`USECASE-CHOOSE-OUTPUT`).

```mermaid
flowchart TD
    call["operator invokes a fan-out verb"] --> list["resolve every backend registered for the type"]
    list --> loop["dispatch INTF-WIRE to each; build one sources[] row per backend (INV-OUT-1)"]
    loop --> tally{"tally rows"}
    tally -->|"none degraded"| e0["exit 0"]
    tally -->|"some healthy, some degraded"| e5["exit 5"]
    tally -->|"none healthy (incl. zero backends)"| e3["exit 3"]
```

Extensions:

- The op is `config validate`: each backend's row combines its `auth_status` outcome and a
  `schemaVersions` comparison from its `capabilities` response into one verdict — a `disabled`
  `auth_status` (no `AuthChecker`) does not by itself degrade the row (`INV-AUTH-1`,
  `INV-EXIT-2`), but a recognized-capability `schemaVersion` mismatch does (`INV-VER-1`).

### `USECASE-NAMED-QUERY-CALL` — invoke `list` by name and read a distinct unrecognized-query signal <!-- uuid: 2e7c9a41-5b83-4f96-a1d2-8e3c6b9f4d70 -->

**Actor:** `ACTOR-CONNECTOR-OP`.
**Level:** user-goal.
**Preconditions:** the operator has authored a `backends.<binary>.queries.<name>` block for at
least one registered `pr`/`issue` backend.
**Intent:** enumerate every entity a named query matches, fanned out across every backend that
recognizes the name (or pinned to one via `--backend`), with a query name no backend recognizes
reported distinctly rather than as a crash, a usage error, or a silently empty result.
_Requires:_ `INV-WIRE-3`, `INV-STATE-1`, `INV-ERR-3`, `INV-REG-2`, `INV-EXIT-1`, `INV-OUT-1`.
_Includes:_ `USECASE-CHOOSE-OUTPUT`.

**Flow.** The umbrella resolves the backend set exactly as `USECASE-FANOUT-CALL` does — every
backend registered for the type, or exactly one if `--backend` pins it — and, for each, attaches
that backend's own registered `config` block VERBATIM onto the `list` request (`INV-WIRE-3`).
Each backend resolves the caller's query name against its own `config.queries` (never a name it
ships built in — `INV-STATE-1`) and returns matching entities, or `query_not_recognized` if its
own config doesn't define that name. The umbrella reports a `query_not_recognized` backend as
`disabled` in `sources[]` (excluded from degraded accounting, same as any other `disabled` row) —
unless EVERY queried backend answers it, in which case the whole call fails as the umbrella's own
`invalid_argument` CLI-level error instead of the ordinary fan-out exit-code scheme (`INV-ERR-3`).
The merged result is rendered per the operator's chosen output mode (`USECASE-CHOOSE-OUTPUT`).

```mermaid
flowchart TD
    call["operator invokes pr/issue list --query NAME"] --> resolve["resolve backend set (every registered, or --backend pins one)"]
    resolve --> loop["per backend: attach its own config block, dispatch list (INV-WIRE-3)"]
    loop --> reply{"reply?"}
    reply -->|"entities matched"| ok["sources[] row: succeeded"]
    reply -->|"query_not_recognized"| disabled["sources[] row: disabled (INV-ERR-3)"]
    reply -->|"any other error"| degraded["sources[] row: degraded"]
    ok --> tally{"every queried backend answered query_not_recognized?"}
    degraded --> tally
    disabled --> tally
    tally -->|yes| einval["exit 2 - umbrella-level invalid_argument (INV-ERR-3)"]
    tally -->|no| fanexit["ordinary fan-out exit code 0/5/3 (INV-EXIT-1)"]
```

Extensions:

- A `config.queries` value is a list of expressions: the backend runs each, unions the results
  deduplicated by id, and reports `truncated` if any one member's own search reported truncated
  (`INV-STATE-1`).

### `USECASE-CROSSCUT-FANOUT-CALL` — invoke the attention or search fan-out and read its aggregated outcome <!-- uuid: 8794553a-233c-44b4-9480-851511311eab -->

**Actor:** `ACTOR-CONNECTOR-OP`.
**Level:** user-goal.
**Preconditions:** none — like `USECASE-FANOUT-CALL`, MAY run against zero registered sources
(reported as total failure, `INV-EXIT-1`).
**Intent:** call `attention list` or `search <query>` — the two capabilities with no targeted
form at all — and get back every registered source's own contribution, aggregated per that
capability's own rule, plus the ordinary fan-out exit code.
_Requires:_ `INV-REG-3`, `INV-EXIT-1`, `INV-OUT-1`, `INV-ATTN-1`, `INV-ATTN-URL-1`, `INV-ATTN-GROUP-1`,
`INV-ATTN-CONTENT-1`, `INV-CONOBS-4`, `INV-SEARCH-1`, `INV-ATTN-BEADS-1`, `INV-SEARCH-BEADS-1`.
_Includes:_ `USECASE-CHOOSE-OUTPUT`.

**Flow.** The umbrella resolves the backend set from the capability's own top-level key
(`attention.sources` or `search.sources`, never `connector.<type>` — `INV-REG-3`) and dispatches
one `INTF-WIRE` request per registered source, building one `sources[]` row each exactly as
`USECASE-FANOUT-CALL` does. It then aggregates the per-source raw items by that capability's own
rule — `attention list` dedups by `{type, id}` and ranks by severity (`INV-ATTN-1`), passing each
item's optional own-page `url` and optional work-context `group` through unread and never
defaulting either (`INV-ATTN-URL-1`, `INV-ATTN-GROUP-1`); `search`
keeps every source's results in its own group, ordered by registration order, with no
cross-source merge at all (`INV-SEARCH-1`) — and computes the SAME fan-out exit code
`USECASE-FANOUT-CALL` does from the `sources[]` rows. Neither verb accepts `--backend` or
attaches a `backends.<binary>` config block (unlike every `pr`/`issue`/`ci`/`scm` verb), and
neither participates in `auth status`'s or `config validate`'s own fan-out. The aggregated
result is then rendered per the operator's chosen output mode (`USECASE-CHOOSE-OUTPUT`).

```mermaid
flowchart TD
    call["operator invokes attention list or search QUERY"] --> resolve["resolve sources from attention.sources or search.sources (INV-REG-3)"]
    resolve --> loop["dispatch INTF-WIRE to each; build one sources[] row per source"]
    loop --> agg{"which capability?"}
    agg -->|"attention"| dedup["dedup by type+id, rank by severity (INV-ATTN-1)"]
    agg -->|"search"| group["group by source, registration order, no merge (INV-SEARCH-1)"]
    dedup --> exit["fan-out exit code 0/5/3 (INV-EXIT-1)"]
    group --> exit
```

Extensions:

- `attention list --cap N` truncates the already-merged/ranked list, setting `truncated`/
  `total_before_cap` only when the cap actually cuts items — the fan-out exit code is unaffected.
- `search --fields ...` requests specific result attributes; an unrecognized one produces a
  `warnings[]` entry, never an error and never a `sources[]`-level failure.
- A beads backend among the sources contributes to `attention list` only the beads of its tracker
  that carry one of its configured attention labels, and answers `unavailable` naming the setting
  when none is configured (`INV-ATTN-BEADS-1`). It answers `search` by wrapping the tracker's own
  search over every status, closed beads included (`INV-SEARCH-BEADS-1`).

### `USECASE-ISSUE-DEPENDENCY-WRITE` — add, remove and read a typed issue dependency, or be refused <!-- uuid: 2710e6f8-f773-4ad1-b913-72eaae5661d8 -->

**Actor:** `ACTOR-CONNECTOR-OP` (directly, or via automation such as triage tooling).
**Level:** user-goal.
**Preconditions:** one or more backends registered under `connector.issue`.
**Intent:** (1) say that issue A depends on issue B with a type (`blocks` or a backend-native one)
and read it back; (2) remove exactly that edge; (3) learn at once, from an error and never from an
empty success, that a backend cannot hold dependencies.
_Requires:_ `INV-DEP-1`, `INV-DEP-2`, `INV-DEP-3`, `INV-DEP-4`, `INV-DEP-5`, `INV-DEP-6`,
`INV-DEP-7`, `INV-REG-2`, `INV-ERR-1`.
_Includes:_ `USECASE-TARGETED-CALL`.

**Flow.** `dep_add` and `dep_remove` are targeted, id-keyed writes: a retried call is safe because
an edge already present (or already absent) answers `changed: false`. A type the backend does not
declare, a self-edge, a cross-backend edge and the `parent-child` type are `invalid_argument`; an
unknown endpoint is `not_found`. A backend with no dependency support answers `unknown_op`, and on a
deployment with several issue backends `unknown_op` from any one of them is the aggregate answer, so
the refusal is never mistaken for a missing issue. `deps` reads the edges back, narrowed by type and
direction, each hop typed in `edges`. Handing an issue to a person is not part of this flow: it is
an `issue update` label write.

```mermaid
flowchart TD
    call["issue dep add / remove, or create with deps"] --> res["id-keyed resolution across issue backends"]
    res --> sup{"backend declares dependency_types?"}
    sup -->|"no"| unk["unknown_op: refused, nothing written"]
    sup -->|"yes"| val{"type declared, endpoints valid?"}
    val -->|"no"| bad["invalid_argument or not_found"]
    val -->|"yes"| wr["write the typed edge: changed true or false"]
```

### `USECASE-ISSUE-CHANGE-EMISSION` — follow chosen issues and be told once when one changes <!-- uuid: eae11b95-e884-4664-8220-1a16c0f5cabc -->

**Actor:** `ACTOR-CONNECTOR-OP` (directly, or via a change consumer such as a scheduler role).
**Level:** user-goal.
**Preconditions:** one or more issue backends registered under `connector.issue` that decide for
themselves what changed.
**Intent:** (1) choose which issues are followed, by marking a configured query as watched or by
watching one issue on a read, so nothing is followed by default; (2) receive one change for each real
difference of a followed issue, including a comment, a label-only edit and a close, and none for an
issue that has not changed; (3) have the load on the tracker bounded and a followed issue's silent
loss of observation raised as an alert rather than found by chance.
_Requires:_ `INV-ICD-1`, `INV-ICD-3`, `INV-ICD-5`, `INV-ICD-9`, `INV-ICD-13`, `INV-ICD-14`,
`INV-ICD-15`, `INV-ICD-21`.
_Includes:_ `USECASE-POLL-CHANGES`.

**Flow.** The operator sets `watched = true` on a query, or reads one issue with the watch option;
the backend records the issue as watched and keeps it watched until it is closed and past retention.
Only a watched issue appends rows. A real difference in its normalised content appends exactly one
row, `fields_changed` when no more specific kind fits, and a comment is such a difference because
the entity carries a comment summary. Reading, re-listing, or a write by this system appends no row
of its own; a write notifies the daemon before and after, and never waits on it. A beads backend
holds its `bd` use inside the process and per-minute budget and answers `unavailable` over it. The
outcome alerts fire when a watched source goes unobserved for a day, a query member is missing its
watched mark, orphans lag, or a decision dispatch ends failed.

```mermaid
flowchart TD
    cfg["operator marks a query watched, or watches one issue"] --> w["issue is watched"]
    r["issue read or listed only"] --> none["no row, no event"]
    w --> d{"normalised content differs?"}
    d -->|"no"| quiet["no row: nothing re-emitted by age, timer or retry"]
    d -->|"yes"| row["one row: specific kind, else fields_changed"]
    row --> poll["consumer polls and acknowledges"]
    w --> obs{"observed within a day, mark present?"}
    obs -->|"no"| alert["outcome alert"]
```

### `USECASE-ISSUE-UPDATE-DEFER` — set or clear an issue's deferral time in one update <!-- uuid: de811dfd-6959-4b9e-85a9-90bfdc900187 -->

**Actor:** `ACTOR-CONNECTOR-OP` (directly, or via automation such as triage tooling).
**Level:** user-goal.
**Preconditions:** one or more backends registered under `connector.issue`.
**Intent:** (1) hide an issue until a time by setting its deferral time through `issue update`,
alongside any other field, in the same single call; (2) clear that deferral time again; (3) learn at
once, from an error and never from a silent no-op, that the call was contradictory or that the
backend cannot defer.
_Requires:_ `INV-DEFER-1`, `INV-REG-2`, `INV-ERR-1`.
_Includes:_ `USECASE-TARGETED-CALL`.

**Flow.** `issue update` is a targeted, id-keyed write. `fields.defer_until` sets the deferral time
from a backend-native time expression and `fields.clear_defer` clears it. A call carrying both is
`invalid_argument`, and a time the backend rejects is that call's error. A backend with no deferral
notion refuses a call carrying `defer_until` rather than ignoring it. A call carrying neither
leaves the deferral unchanged.

```mermaid
flowchart TD
    call["issue update with fields"] --> res["id-keyed resolution across issue backends"]
    res --> both{"defer_until and clear_defer both set?"}
    both -->|"yes"| bad["invalid_argument: nothing written"]
    both -->|"no"| sup{"backend has a deferral notion?"}
    sup -->|"no, defer_until given"| ref["refused: nothing written"]
    sup -->|"yes, or no defer field given"| wr["apply the fields in one call; deferral set, cleared or unchanged"]
```

### `USECASE-ROUTER-READ` — read a work router's dispatch history and per-role outcomes <!-- uuid: 2d77d807-ebc8-4e45-8c10-dcc50b271fc9 -->

**Actor:** `ACTOR-CONNECTOR-OP` (directly, or via a Tier-3 consumer such as an assistant that reports whether roles work).
**Level:** user-goal.
**Preconditions:** zero or more backends registered under `connector.router`.
**Intent:** answer "do the roles work, and how many dispatches failed" without reading a router's log files by hand.
_Requires:_ `INV-ROUTER-1`, `INV-ROUTER-2`, `INV-ROUTER-3`, `INV-EXIT-1`, `INV-OUT-1`.
_Includes:_ `USECASE-FANOUT-CALL`, `USECASE-CROSSCUT-FANOUT-CALL`.

**Flow.** `router dispatches [--role R]... [--since T] [--until T] [--outcome O]` fans out across `connector.router` and concatenates the records; `router summary` takes the same filters and concatenates each backend's per-role counts. Reachable with nothing recorded is `succeeded`, `count: 0`, exit `0`; an unreachable backend is `degraded` (exit `5` with surviving sources, `3` when none survive) and a consumer MUST read that as UNKNOWN, never as an empty list (`INV-ROUTER-2`). The capability is read-only (`INV-ROUTER-1`).

### `USECASE-ALERT-READ` — read currently-firing alerts, their history, and the unknown-versus-none distinction <!-- uuid: 32809625-aff9-4052-9f86-523438b9e392 -->

**Actor:** `ACTOR-CONNECTOR-OP` (directly, or via a Tier-3 consumer such as a menu bar indicator or a
triage tool).
**Level:** user-goal.
**Preconditions:** zero or more backends registered under `connector.alert` and/or
`attention.sources`.
**Intent:** (1) an indicator reads `attention list` and renders "no alerts", the surviving items
plus an "incomplete" marker, or "unknown"; (2) a triage tool reads `alert list` and
`alert history` and applies its own grouping policy; (3) either can tell none from unknown.
_Requires:_ `INV-ALERT-1`, `INV-ALERT-2`, `INV-ALERT-3`, `INV-ALERT-4`, `INV-ALERT-5`,
`INV-ALERT-6`, `INV-ALERT-7`, `INV-ALERT-8`, `INV-EXIT-1`, `INV-OUT-1`, `INV-ATTN-1`,
`INV-CONOBS-4`.
_Includes:_ `USECASE-FANOUT-CALL`, `USECASE-CROSSCUT-FANOUT-CALL`.

**Flow.** `alert list [--query NAME]` and `alert history --since T --until T [--query NAME]` fan out
across `connector.alert` and concatenate (no cross-source dedup); `alert show ID` is targeted.
`attention list` reads `attention.sources`, where an alert backend answers `list_attention`
itself (`INV-ALERT-7`). Reachable with nothing firing is `succeeded`, `count: 0`, exit `0`; an
unreachable backend is `degraded` (exit `5` with surviving sources, `3` when none survive) and a
consumer MUST read that as UNKNOWN, never as an empty list (`INV-ALERT-5`).

Each backend maps its source's own severity onto the attention severity scale itself and omits a
severity it cannot map rather than inventing one (`INV-ALERT-4`). An acknowledged alert stays in the
attention result, one severity level lower than the same alert unacknowledged, so unacknowledged
alerts are read first (`INV-ALERT-8`). The capability is read-only: there is no verb to
acknowledge, silence or hide an alert (`INV-ALERT-6`).

```mermaid
flowchart TD
    call["alert list / history / attention list"] --> fan["fan out to registered backends"]
    fan --> row{"backend outcome"}
    row -->|"reachable, nothing firing"| none["succeeded, count 0: render none"]
    row -->|"reachable, firing"| some["succeeded: render items"]
    row -->|"unavailable or malformed"| unk["degraded: render unknown or incomplete"]
```

### `USECASE-POLL-CHANGES` — poll a daemon-backed backend's `changes` and acknowledge only what was delivered <!-- uuid: 95adcf12-95c5-4bfb-90db-1532eed2ca77 -->

**Actor:** `ACTOR-CONNECTOR-OP` (a polling consumer: a scheduler role or a script).
**Level:** user-goal.
**Preconditions:** the target capability has a backend that declares `owns_changes`
(`INTF-WIRE`'s section "A daemon-backed backend"), and the consumer polls with a stable
`--consumer` name and a `--query` the backend recognizes.
**Intent:** learn every change to the entities of one query, at least once and in order, without
the umbrella deciding what changed, so a crash between receiving and acting loses nothing.
_Requires:_ `INV-CACHE-9`, `INV-LEDGER-FRESH-5`, `INV-LEDGER-FRESH-2`, `INV-LEDGER-FRESH-7`, `INV-EXIT-1`, `INV-OUT-1`,
`INV-ERR-1`.
_Includes:_ `USECASE-CHOOSE-OUTPUT`.

**Flow.** The consumer runs `changes --query Q --consumer C`. The umbrella forwards the call to the
backend instead of diffing its ledger (`INV-CACHE-9`) and receives the changes after C's
acknowledged position for Q, each with its `seq`, `kinds` and `fields`, a `next_seq` per source, and
`sources_freshness[]`. It stamps the ledger's `refreshed_at` and `last_error` for each of the
backend's queries and the consumer's `last_seen` from that answer (`INV-LEDGER-FRESH-5`), writes the
output to the consumer and flushes it, and only then sends `changes_ack` with the `next_seq` it
received. The rows are not acknowledged by being returned: a consumer that crashes before the flush
is handed the same changes again on its next poll. A poll that returns no change still sends
`changes_ack`, so a quiet query's position keeps moving. The first poll of a new
(consumer, kind, query) key starts at the tail of the log, so a new consumer is not handed every open
entity at once. The result is rendered per the operator's chosen output mode
(`USECASE-CHOOSE-OUTPUT`) and the call's exit code follows `INV-EXIT-1`.

```mermaid
sequenceDiagram
    participant C as consumer
    participant UMB as umbrella
    participant BE as daemon-backed backend
    C->>UMB: changes --query Q --consumer C
    UMB->>BE: changes {query, consumer}
    BE-->>UMB: changes (seq, kinds, fields), next_seq, sources_freshness[]
    UMB->>UMB: stamp refreshed_at, last_error, last_seen (INV-LEDGER-FRESH-5)
    UMB-->>C: write and flush the output
    UMB->>BE: changes_ack {consumer, query, next_seq}
    Note over C,BE: crash before the flush: no ack, the next poll redelivers (at-least-once)
```

Extensions:

- The backend cannot answer (its daemon is down): the source is `degraded` with the `unavailable`
  reason, nothing is delivered, no `changes_ack` is sent and the position does not move, and the
  umbrella never falls back to a ledger diff (`INV-CACHE-9`). The consumer retries the same poll
  (`USECASE-DAEMON-DOWN-READ`).
- The consumer's position fell outside the backend's retention, or the backend recovered from a
  corrupt store: the call is answered `invalid_argument` whose message starts with `cursor_expired:`
  and tells the consumer to re-run with `--reset`, which replays the query's current members as
  `added` and moves the consumer to the tail of the log (`INV-ERR-1`).
- `--cached`: the backend answers from what it already has without running the query, and the answer
  advances no `refreshed_at` (`INV-LEDGER-FRESH-2`).
- The consumer wants the CI view of the same query: `ci changes` returns
  the PR rows whose kinds include `ci_changed`, `entered_query`, `left_query` or `removed`, with the
  same acknowledgement and retention rules. Against a `ci` backend that does not declare
  `owns_changes` the umbrella itself answers for that source, naming the instance and saying it does
  not own changes, and does not forward the call; if every queried `ci` backend is such a source, the
  whole call is `invalid_argument`.

### `USECASE-DAEMON-DOWN-READ` — read from a daemon-backed backend whose daemon is down, and retry <!-- uuid: 85f23c4e-f32c-4b58-bfa9-f0975195541c -->

**Actor:** `ACTOR-CONNECTOR-OP` (a person, a script, or a skill that reads `pr` or `ci`).
**Level:** user-goal.
**Preconditions:** the target capability has a daemon-backed backend that declares `cache_opt_out`,
and its daemon cannot be reached.
**Intent:** tell an outage from a real answer, learn where to look, and recover by retrying, without
the umbrella serving old content it does not hold or hiding the outage.
_Requires:_ `INV-CACHE-9`, `INV-ERR-1`, `INV-EXIT-1`, `INV-OUT-1`.
_Includes:_ `USECASE-TARGETED-CALL`, `USECASE-FANOUT-CALL`.

**Flow.** The umbrella still learns the backend's declarations, because the backend answers
`capabilities` without its daemon (`INTF-WIRE`), so the outage is never mistaken for a backend that
opted out of the cache. The read is forwarded; the backend retries a refused connection for part of
the request's deadline, then answers `unavailable` with a message naming the socket path and the
supervisor's restart hint. The umbrella holds no cache entry for this backend and so serves nothing
in its place (`INV-CACHE-9`): a targeted read exits `3` (Unavailable), and a fan-out read reports the source
`degraded` (`INV-EXIT-1`, `INV-OUT-1`). The caller treats `unavailable` as retryable, retries after
a short wait, and gets a normal answer once the supervisor has restarted the daemon. The operator
who needs the cause reads the backend's own `status`, which still reports the supervisor probe's
answer, the socket path, the store's size and age, and the log paths when the daemon is down, and
which `auth status` and `config validate` also show as rows.

```mermaid
flowchart TD
    read["caller reads pr or ci"] --> fwd["umbrella forwards to the backend (cache_opt_out: no umbrella cache)"]
    fwd --> up{"daemon reachable?"}
    up -->|"yes"| ans["answer with served_from, stale, age_seconds, groups[]"]
    up -->|"no, refused: backoff within the deadline"| una["unavailable: names the socket and the restart hint (INV-ERR-1)"]
    una --> retry["caller treats it as retryable and retries"]
    retry --> read
```

Extensions:

- The daemon answers `unavailable` with a `migrating:` message: it is up but still migrating its
  store, and the caller retries as above.
- The caller needs a read of its own write after a push or a PR creation: it passes `--fresh` on the
  read or runs `pr refresh <id>`; a polling caller does neither.

### `USECASE-CACHED-READ` — read an entity through the umbrella's cache and tell how fresh the answer is <!-- uuid: 556f9d0e-57cb-48aa-b844-4267ebad6f25 -->

**Actor:** `ACTOR-CONNECTOR-OP`.
**Level:** user-goal.
**Preconditions:** the `pr` or `issue` backend does not own its cache and changes (a backend that
does is `USECASE-POLL-CHANGES`'s and `USECASE-DAEMON-DOWN-READ`'s case), and neither the type nor
the backend has opted out of the cache.
**Intent:** read an entity repeatedly without every reader calling the origin, and learn for each
answer whether it came from the origin or from a cache entry and how old it is, so the cache never
passes stale content off as current.
_Requires:_ `INV-CACHE-1`, `INV-CACHE-2`, `INV-CACHE-3`, `INV-CACHE-4`, `INV-CACHE-5`,
`INV-CACHE-6`, `INV-CACHE-7`, `INV-CACHE-8`, `INV-CACHE-10`, `INV-LEDGER-FRESH-1`,
`INV-LEDGER-FRESH-2`, `INV-LEDGER-FRESH-3`, `INV-LEDGER-FRESH-4`, `INV-LEDGER-FRESH-6`, `INV-ASOF-1`, `INV-ASOF-2`,
`INV-EXIT-1`, `INV-OUT-1`.
_Includes:_ `USECASE-CHOOSE-OUTPUT`.

**Flow.** The operator runs `show`. A live full-detail cache entry within `read_ttl` answers it
without calling the backend; an older or missing entry is fetched from the origin, and concurrent
readers of one entity collapse to one origin call. A list summary never answers a `show`, and a
summary never replaces a detail entry (`INV-CACHE-2`, `INV-CACHE-4`). The answer says whether it
was `served_from` the origin or the cache and its `age_seconds`; `--fresh` skips the read-through
but never the stale fallback (`INV-CACHE-5`). When the origin is `unavailable` the umbrella serves
the stale entry marked `stale` rather than failing, and a `list` fallback serves only the entities
that are live members of the requested query (`INV-CACHE-1`, `INV-CACHE-3`). `changes` always asks
the origin, so that it can detect change; in its refresher mode it fetches full entities only for
members that are new or aged, and confirms a disappearance with one read before reporting `removed`
(`INV-CACHE-6`, `INV-CACHE-7`). A write the backend accepted drops the written entity's entry, so the
next `show` reads the origin rather than the pre-write entity (`INV-CACHE-10`). Every completed origin fetch is stamped on the query's ledger key:
a whole-query answer records `refreshed_at`; a partial or failed one records `last_error` and
leaves `refreshed_at` alone; an answer served from the cache or ledger advances nothing; and
`ledger show` reports both fields for every key, as `null` when absent
(`INV-LEDGER-FRESH-1`, `INV-LEDGER-FRESH-2`, `INV-LEDGER-FRESH-3`, `INV-LEDGER-FRESH-4`). The
result is rendered per the operator's chosen output mode (`USECASE-CHOOSE-OUTPUT`), and the
opt-outs, the fail-open rule and the exit codes of `show`, `list` and `changes` are unchanged by
the cache policy (`INV-CACHE-8`, `INV-EXIT-1`).

```mermaid
flowchart TD
    show["operator runs show"] --> fresh{"--fresh, or no live detail entry within read_ttl?"}
    fresh -->|"no"| hit["serve the cache entry: served_from cache, age_seconds (INV-CACHE-4, INV-CACHE-5)"]
    fresh -->|"yes"| origin["fetch from the origin under a single-flight lock (INV-CACHE-4)"]
    origin --> ok{"origin answered?"}
    ok -->|"yes"| stamp["serve served_from origin; stamp the ledger key (INV-LEDGER-FRESH-1)"]
    ok -->|"unavailable"| stale["serve the stale detail entry marked stale; stamp nothing (INV-CACHE-1, INV-LEDGER-FRESH-2)"]
```

Extensions:

- The type or the backend opted out of the cache: `show` is neither read through nor written, and
  the ledger is still kept (`INV-CACHE-1`, `INV-CACHE-4`).
- A consumer that has just detected a change and needs the current entity passes `--fresh`, because
  a detail entry younger than `read_ttl` is otherwise served (`INV-CACHE-8`).
- The operator changed the entity through the umbrella (an accepted `issue comment`,
  `issue transition`, `issue update`, `issue close` or `pr review submit`): the write drops the
  entity's cache entry, so the next `show` reads the origin instead of serving the pre-write entity
  until `read_ttl` expires; a failed write drops nothing and the ledger is not touched
  (`INV-CACHE-10`).

### `USECASE-CALENDAR-ATTENTION` — see calendar events in the attention feed, ramped by time alone <!-- uuid: 8bf21ca6-1f5e-43be-a397-436ef2252c5d -->

**Actor:** `ACTOR-CONNECTOR-OP` (typically a consumer reading `attention list`, such as an indicator).
**Level:** user-goal.
**Preconditions:** a `calendar` backend that reports calendar events as attention items is
registered under `attention.sources`.
**Intent:** see what is coming up on the calendar and what is happening now, at an attention level
that depends only on where the current time falls relative to the event.
_Requires:_ `INV-CAL-1`, `INV-CAL-2`, `INV-CAL-3`, `INV-CAL-4`, `INV-CAL-5`, `INV-CAL-6`,
`INV-CAL-7`, `INV-ATTN-URL-1`, `INV-STATE-1`.

**Flow.** The backend considers every event that has not ended and starts before `now` plus the
look-ahead window (`attention_window`, default 24 hours); an in-progress event is a candidate
however long ago it started, and a declined event is never reported (`INV-CAL-5`, `INV-CAL-6`). An
event that starts later than the lead time (`attention_lead_time`, default 15 minutes) from now is
`low`; one that starts within the lead time is `high`; one in progress is `critical` for its whole
duration and drops out once it ends. An all-day event is always `low` (`INV-CAL-2`, `INV-CAL-3`).
The level depends on time only: the event's priority, a match against `important_people` and a
tentative reply never change it, and the backend keeps no state between calls (`INV-CAL-4`,
`INV-STATE-1`). A malformed duration, a negative lead time or a non-positive window is answered as
`invalid_argument` (`INV-CAL-5`). An event with a meeting join link carries it as the item's
`url`; one without omits `url` (`INV-CAL-7`, `INV-ATTN-URL-1`).

```mermaid
flowchart TD
    ev["calendar event"] --> declined{"declined by the user?"}
    declined -->|"yes"| omit["not reported (INV-CAL-6)"]
    declined -->|"no"| allday{"all-day event?"}
    allday -->|"yes"| low1["low (INV-CAL-3)"]
    allday -->|"no"| when{"where does now fall?"}
    when -->|"starts later than the lead time"| low2["low (INV-CAL-2)"]
    when -->|"starts within the lead time"| high["high (INV-CAL-2)"]
    when -->|"in progress"| crit["critical until it ends (INV-CAL-2)"]
```

Extensions:

- A backend that matches an attendee against a configured `important_people` list, for a purpose
  other than attention, matches case-insensitively: an entry containing `@` is compared only to the
  attendee's email, with no domain normalization, and any other entry only to the attendee's name,
  by exact match, never by substring (`INV-CAL-1`).

### `USECASE-MAIL-READ` — read and triage mail with no way to delete it <!-- uuid: a9d4d76b-5fd6-4a66-b5b3-6e71097b621b -->

**Actor:** `ACTOR-CONNECTOR-OP`.
**Level:** user-goal.
**Preconditions:** a `mail` backend is registered under `connector.mail`.
**Intent:** list, read, search and sort mail through the umbrella, certain that no operation of the
whole stack can destroy a message, and without mail producing attention items of its own.
_Requires:_ `INV-MAIL-1`, `INV-MAIL-2`, `INV-MAIL-3`, `INV-MAIL-4`, `INV-CAL-1`.

**Flow.** The only operations a `mail` backend offers are `list`, `show`, `search_messages`,
`mark_read`, `mark_unread`, `archive`, `unarchive` and `fetch_attachment`; none removes, trashes or
purges a message, and an archived message stays retrievable (`INV-MAIL-1`). `list` and
`search_messages` with no mailbox named cover every configured mailbox in order, skip a configured
mailbox the bridge does not know, and show a message filed under several mailboxes once
(`INV-MAIL-4`). When a backend matches a sender against `important_people`, it first splits the
one `"Name <email>"` sender string into a name and an email by the fixed rule, then applies the
calendar matching rules unchanged (`INV-MAIL-2`, `INV-CAL-1`). The backend derives no attention
level from a mailbox's priority tag or from that match, and its `list_attention`, where it is
registered under `attention.sources` at all, answers an empty, successful list (`INV-MAIL-3`,
`INV-MAIL-4`).

```mermaid
flowchart TD
    req["operator asks a mail backend for an operation"] --> known{"one of the eight operations?"}
    known -->|"no, including any removal under any name"| refuse["not offered (INV-MAIL-1)"]
    known -->|"yes"| run["run it; archive keeps the message retrievable (INV-MAIL-1)"]
    run --> att{"is the operation list_attention?"}
    att -->|"yes"| empty["answer an empty successful list (INV-MAIL-4)"]
```

### `USECASE-BACKEND-OBSERVABILITY` — keep a backend's own health out of attention and in its own telemetry <!-- uuid: a4bd8e4a-e378-496e-8d6b-42bfd7f119b8 -->

**Actor:** `ACTOR-CONNECTOR-OP`, acting as backend-implementer (see the [actors](actors.md) page).
**Level:** subfunction.
**Preconditions:** a backend, new or existing, for an external service.
**Intent:** the operator learns that a connector is unhealthy (unauthenticated, unavailable, out
of quota) from that connector's own logs, metrics and alert rules, and learns what deserves their
attention (a meeting soon, an unread chat, a pull request awaiting their review) from
`attention list`, without the two ever being mixed.
_Requires:_ `INV-ATTN-CONTENT-1`, `INV-CONOBS-1`, `INV-CONOBS-2`, `INV-CONOBS-3`, `INV-CONOBS-4`.

**Flow.** The backend writes its own rotating log/event stream, emits its own metrics where
useful and declares its own alert rules; for an external service it tracks availability,
authentication health and, where exposed, quota (`INV-CONOBS-1`, `INV-CONOBS-2`). Registering
those with the observability stack is done per connector in the nix configuration, never in
pg-connector's own configuration (`INV-CONOBS-3`). The backend's `list_attention` reports only
interesting things in the data (`INV-ATTN-CONTENT-1`), and omits any fact an alert already raises
(`INV-CONOBS-4`).

```mermaid
flowchart TD
    health["connector health: auth, outage, quota"] --> own["backend's own log, metrics, alert rules"]
    own --> nix["registered per connector in nix, not in pg-connector config"]
    data["interesting data: meeting soon, unread chat, review requested"] --> attn["list_attention item"]
    alertfact["a fact an alert already raises"] -. "MUST NOT also be an item" .-> attn
```

### `USECASE-CHOOSE-OUTPUT` — choose the CLI's presentation mode <!-- uuid: 632b7e23-25c8-43e2-9572-65f3547023bd -->

**Actor:** `ACTOR-CONNECTOR-OP`.
**Level:** subfunction.
**Preconditions:** none — this applies identically to every targeted or fan-out call.
**Intent:** render a call's already-decoded result as the stable JSON envelope, or as readable
text, chosen explicitly rather than inferred.
_Requires:_ `INV-OUT-2`.

**Defined once, included by reference.** Both `USECASE-TARGETED-CALL` and `USECASE-FANOUT-CALL`
include this rather than restating it, because the choice and its validation timing are identical
for either call shape.

**Flow.** `--output` defaults to `json`. The value is validated the moment the umbrella parses
its arguments, strictly **before** any backend is dispatched, so an invalid value is rejected with
zero side effects — no backend has been invoked, no write has happened. On the success path,
`json` mode prints the wire envelope (or the merged fan-out envelope) verbatim, byte-for-byte what
pg-connector has always printed; `human` mode renders the same already-decoded, already-typed
result as text instead. Neither mode alters `INTF-WIRE`'s own protocol.

```mermaid
flowchart TD
    parse["umbrella parses --output"] --> valid{"json or human?"}
    valid -->|neither| fail["reject before dispatch - zero side effects (INV-OUT-2)"]
    valid -->|yes| proceed["dispatch as normal (USECASE-TARGETED-CALL / USECASE-FANOUT-CALL)"]
    proceed --> render{"which mode?"}
    render -->|json| j["print the wire envelope verbatim (default; existing scripts unaffected)"]
    render -->|human| h["render the same decoded result as text"]
```

## Open questions

- **`OQ-EXIT-1`** <!-- uuid: 8f72c935-6feb-473d-a73f-ee1e02b3ca48 --> — **Settled
  (2026-11-12, operator ruling of 2026-11-11 on the shared exit codes).** `INTF-WIRE`'s exit codes
  widened from a plain `0`/`1` to the shared `x/exitcode` values per `error.code` (`INV-WIRE-1`).
  The JSON body stays the contract; no consumer branches on the wire-level exit code.

- **`OQ-REVHEAD-1`** <!-- uuid: 61b91b5b-82ce-4904-bbba-a8036d1e02a7 --> — **Settled
  (2026-10-08, live introspection and the real verb against a scratch repository).** Is the host
  operation that appends a comment to a pending review at an explicit commit, by diff position
  (the one `INV-REVHEAD-2` relies on, as opposed to the line-and-side one used for the live head),
  deprecated or scheduled for removal in the host's schema? No. Introspecting the host's GraphQL
  schema on 2026-10-08 (the host publishes no schema version number, so the date is the record)
  showed `addPullRequestReviewComment` not deprecated, with none of its input fields deprecated
  (`pullRequestReviewId`, `commitOID`, `path`, `position`, `body`, `inReplyTo`); the only deprecated
  mutations were the classic-projects ones. The host also accepted a variable declared
  `GitObjectID!` for `commitOID` and `Int!` for `position` in the mutation document the backend
  sends. What introspection cannot show is a future removal; a later deprecation is detectable by
  repeating the introspection, and is not guarded against by the backend.
- **`OQ-REVHEAD-2`** <!-- uuid: 0b3c7e52-9a4d-4f18-8e6b-5d2c1a7f9e30 --> — **Settled
  (2026-10-08, scratch repository).** A pending review that was started at a THIRD commit (neither
  the live head nor `head_sha`), then appended to with the explicit commit `head_sha`: does each
  comment stay anchored at `head_sha`? Yes. A pending review started at the live head (a third
  commit) and then appended to at each of two earlier commits kept its review-level commit at the
  live head, while each appended comment was recorded against the commit named in its own request,
  and the host re-mapped each comment's current line (a line 5 at the earlier commit showed as
  line 6 after a line was inserted above it). A review that an earlier-head save itself creates
  carries `head_sha` as its review-level commit and counts as stale for the live head
  (`INV-REVHEAD-3`).
- **`OQ-REVHEAD-3`** <!-- uuid: c4d8a1f6-3e07-4b92-a5d0-7f1e8b2c6a49 --> — **Settled for the
  situations observed (2026-10-08, scratch repository).** Positions are computed from the
  difference between the base branch's CURRENT tip and `head_sha`, because that is what the host's
  compare read offers; the host's own diff view may use the commit the PR diverged from. Observed
  with the base branch advanced by a commit that edits the top of a file the PR also edits, a file
  renamed with a content change, and a second file in the same difference: the two agreed in every
  case. Each comment landed on the line it named, on both sides (`RIGHT` on an added line and on a
  context line, `LEFT` on a removed line), in each file independently. A `LEFT` comment named by
  the OLD path of a renamed file, and one named by the NEW path, both landed on the old line under
  the new path; a `RIGHT` comment named by the OLD path of a renamed file failed alone as
  `anchor_rejected` while the others landed. Not observed, and so still not guaranteed: an advance
  of the base that changes where the PR diverged from it (for example a merge of the base into the
  PR), and a patch the host omits.
