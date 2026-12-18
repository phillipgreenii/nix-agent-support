# Interfaces — pg-router

This file follows the interface convention of the behavior-docs method
(`phillipgreenii-nix-agent-support · behavior-docs/docs/behavior`): an **interface** is a
boundary described by **what crosses it** and **what must hold**, so the parties on each side
can be confirmed to agree — never _how_ it is implemented. See the [glossary](glossary.md) for
terms, [actors](actors.md) for who sits on each side, [invariants](invariants.md) for the rules,
and [journeys](journeys.md) for the flows that exercise these interfaces.

pg-router's core is a **dispatcher**: everything outside it is a pluggable **participant** reached
through one of the interfaces below. Which concrete implementation fills a participant — a bead
store, a session runner, prometheus — is uninteresting to the core; only these contracts are. (The concrete
implementations and any organization-specific workflow live in a downstream deployment set that
implements these interfaces.)

The five interfaces, each named for its boundary rather than a number, are described on **two axes**
— the **kind** of party on the far side, and whether that party is an **essential or optional
participant** in the system's own operation (the split this set's [README](README.md) draws). Kind
alone would flatten the second axis away, because four of the five counterparties are the same kind:

| Interface      | Boundary                                 | Counterparty (kind)                       | Participation | Initiator                    |
| -------------- | ---------------------------------------- | ----------------------------------------- | ------------- | ---------------------------- |
| `INTF-SOURCE`  | typed events into the core               | `ACTOR-SRC` event source (implementer)    | essential     | core (pull) or source (push) |
| `INTF-HANDLER` | events out to a handler; acceptance back | `ACTOR-HDL` event handler (implementer)   | essential     | core                         |
| `INTF-MON`     | the metric catalog out                   | `ACTOR-MON` monitoring sink (implementer) | optional      | either (sink declares)       |
| `INTF-STORE`   | key/value scratch for core state         | `ACTOR-STO` storage (implementer)         | optional      | core                         |
| `INTF-CLI`     | operator commands; manager callbacks     | `ACTOR-OP` operator (**actor**)           | driving port  | operator / manager           |

The sections below follow that ordering — **essential** participants first, then **optional** ones,
then the **driving port** last. `INTF-CLI` is last because it is the odd one out on both axes: its
counterparty is an **actor** rather than an implementer, so there is nobody to run a conformance
suite on the far side, and it drives the system rather than participating in the event path.

```mermaid
flowchart LR
    subgraph core["pg-router core — dispatcher + registry"]
      C["route event → a bound handler"]
    end
    SRC["event source"] -- "INTF-SOURCE: typed events" --> C
    C -- "INTF-HANDLER: dispatch event → handler session" --> HDL["event handler"]
    HDL -. "INTF-HANDLER: accept or decline (reply)" .-> C
    C -- "INTF-MON: metric catalog" --- MON["monitoring sink"]
    C -- "INTF-STORE: get/put/delete" --- STO["storage (optional)"]
    OP["operator"] -- "INTF-CLI: run / inspect" --> C
```

## The common manager contract

Every participant interface shares one shape. `INV-INTF-1` (in [invariants](invariants.md))
requires it; the details are here.

- **A message schema, carried over a transport contract.** Every request and reply is defined by the
  interface's formal **message schema** — the shape layer, and what the two sides must agree on — and
  that schema is carried over a **transport contract**. One message schema MAY be realized over
  several transport contracts, so a participant speaking a different transport still conforms so long
  as it carries the same schema. Which transport is the default, and what its payloads look like
  concretely, is a realization decision
  (`phillipgreenii-nix-agent-support · packages/pg-router/docs/decisions · DEC-WIRE-1`).
- **Schema versioning.** Every request and reply is **versioned**, and a party that receives a
  version it **cannot handle MUST report it rather than guess**.
- **Tracking id.** Every core→participant request carries a **tracking id** unique to that call, and
  a deferred result or a later callback **MUST be correlatable back to the originating call** — by
  echoing the core's id, or by returning the participant's own id in the deferred acknowledgement,
  which the core then stores and maps back. Either way the core can match a later delivery to the
  original call. The tracking id is per-call.
- **Deferred replies.** A reply is **either** an inline result **or** a **deferral**. Where a
  deferred reply still **owes the core a result**, the participant later reaches the core over its
  **callback** channel, keyed by the tracking id — `INTF-SOURCE`'s deferred `query`, whose events
  arrive later via `ingest-event`. Where the deferred reply **is** the acceptance and the core is owed
  nothing further — `INTF-HANDLER`'s `dispatch` — **no later callback follows**. The core handles
  either form on every call; a participant does not declare a sync/async mode up front. Which calls a
  given interface may defer is shown in that interface's sequence diagram below.
- **Callback.** When the core needs to be reached back, it hands the participant a **single
  ready-to-run callback** already carrying everything needed to reach and authenticate against the
  core. The participant appends its own arguments and runs it, and **MUST NOT have to assemble the
  core's address or credential itself** — so no participant carries addressing or credential logic of
  its own to get wrong. The one concrete callback target for a deferred or pushed **result** is the
  `INTF-CLI` `ingest-event` subcommand — a **source**'s. A handler needs no callback target for a
  result: its acceptance already arrives in the **dispatch reply**, so nothing is left for it to call
  back about there. **Self-status** (below) is a separate need every participant kind carries, and it
  gets its own callback target, `INTF-CLI`'s `self-status` subcommand, regardless of kind.
- **Coarse outcome, rich reply.** A call's outcome is signalled **coarsely by the transport** — it
  worked, it failed unexpectedly, it was invoked wrongly, or the participant is busy — with the **rich
  outcome carried in the reply body**. A participant in a degraded state MAY answer with the coarse
  signal alone and no body, so declining never depends on being able to compose a reply. On the
  default CLI transport those four signals are the exit codes `0` ok, `1` unexpected error, `2`
  **usage** error, and `9` **`busy`** — a **capacity decline** covering two distinct callers: a
  **participant's pre-accept decline** on offered work (`INV-CONC-1`), and the **core's own
  read-refusal** on a saturated **read** verb (`status`, `mon.read`) it is too busy to serve right
  now — the core declining, not a participant, and nothing was accepted or attempted either way,
  so the caller simply retries later
  (`phillipgreenii-nix-agent-support · packages/pg-router/docs/decisions · DEC-WIRE-1`). A
  **participant's** decline body MAY carry two further optional fields: a **kind** (`busy`, `fault`
  or `neutral`; **absent means `busy`**, so every participant that sends no kind keeps its meaning)
  and a **bounded, redacted detail** saying why. The kind is how the participant tells the core how
  the decline counts toward the role's progress gauges (`INV-OBS-3`, `INTF-MON`): `busy` is a
  capacity decline, `fault` a decline that is a defect to count against the role, `neutral` one that
  counts toward neither. The core **never reads the decline's `reason` for counting**
  (`GOAL-MIN-1`). **One offer is one call to the role's listener**; a re-offer is a separate offer
  (`phillipgreenii-nix-agent-support · packages/pg-router/docs/decisions · DEC-WIRE-1`). The **low** codes
  carry meanings general to any app, which is why `2` is **reserved** for usage and `busy` sits
  outside that band rather than on `2`; a caller reading one as the other would treat a decline as a
  typo, and a typo as "re-offer later"
  (`phillipgreenii-nix-agent-support · packages/pg-router/docs/decisions · DEC-WIRE-1`). Code `3` is the shared
  **unavailable** code: a caller that cannot locate or reach a running core exits `3`, and no code is
  reserved to the core. The core's own **pre-flight** failure (a config or startup precheck failing
  **before any work begins**, `exitPrecheck`) is the shared **config** code `7`. Codes `20` to `63`
  are a participant's own, and `64` to `78`, `124`, `126`, `127`, `128+n` and `255` are never used
  (`ADR 0127`; `phillipgreenii-nix-agent-support · packages/pg-router/docs/decisions · DEC-WIRE-1`).
- **Self-status.** Any participant MAY push its **own** status — `healthy` / `degraded` /
  `unavailable` — independent of any per-item outcome. This is the participant reporting on
  **itself**, and it is the **only** status channel into the core: an `unavailable` self-report is a
  **pre-accept decline** the core acts on by re-offering the event while it is unexpired
  (`INV-FAIL-1`, `INV-CONC-1`). It is distinct from the accept-or-decline reply a participant gives to
  one dispatched item, and pg-router takes no per-item progress stream at all. **The push reaches the
  core over its own callback**: every registered participant — regardless of kind — is handed the
  `INTF-CLI` `self-status` subcommand at registration, naming the tracking id, the participant's own
  registered id, and the status value; the core records it against that participant's registry entry.
  This is a **separate** callback from `INTF-SOURCE`'s `ingest-event` (which carries events, not
  self-status, and only a source gets it) — self-status is common to the whole manager contract, not
  one interface's own concern.
- **Registry & lifecycle.** A participant **registers** with the core (joins the **registry**) to
  receive lifecycle signals and to make its callback reachable, and **deregisters** on exit. The
  lifecycle, its state diagram, and the registration message itself are the next section.
- **Conformance suite.** Each interface ships a suite of **positive and negative checks** that
  invoke the subcommands and assert the replies match the JSON Schema, so an implementation can
  verify it adheres _before_ the core is trusted to route through it (`INV-INTF-2`).

## Lifecycle

The core signals a participant through a fixed lifecycle. For an executable participant these are
realized as spawn/stop; for a daemon participant that may outlive the core, as register/deregister.
The core tolerates participants whose lifetime is shorter or longer than its own; **multiple**
participants of any kind may exist, and one process MAY implement several interfaces at once (the
core neither knows nor cares).

**Registering** is one message, common to every kind. The participant names its own chosen **id**
and its **kind** (`source` | `handler` | `monitor` | `storage`), and MAY carry an initial
**self-status** value — applied through the very same self-status path the common contract states
above, the instant registration succeeds, rather than a field the core gives special meaning to
inline. The reply hands back **two** ready-to-run callback commands (the common contract's
"Callback", above): an **event-delivery callback**, present only for a **source** — the sole kind
with an event-delivery callback target (`ingest-event`) — and **empty** for every other kind, a
**handler** included, because a handler's acceptance already arrives in its dispatch reply and
there is nothing left for it to call back about there; and a **self-status callback**, which every
kind gets, because self-status is common to the whole manager contract regardless of kind. The
message: request `{ schemaVersion, id, kind, self }`, reply
`{ schemaVersion, accepted, callback, selfStatusCallback }`. **Deregistering** on exit removes the
participant from the registry; no further message crosses for it.

```mermaid
stateDiagram-v2
    [*] --> starting
    starting --> started: ready to serve
    started --> stopping: orderly shutdown requested
    stopping --> stopped: drained
    stopped --> [*]
    starting --> crashing: sudden failure
    started --> crashing: sudden failure
    stopping --> crashing: sudden failure
    crashing --> [*]
    note right of started
      Messages are accepted ONLY here:
      after started, before stopping.
    end note
    note right of crashing
      Best-effort signal on sudden
      shutdown; MAY not be delivered.
    end note
```

- **`starting`** — the participant is initializing (opening its store, registering). The core does
  **not** yet route messages to it, and does not yet rely on its callback.
- **`started`** — the participant is serving. **This is the only state in which messages are
  accepted** — core→participant requests and participant→core callbacks. `INV-INTF-1` states this
  boundary as a rule.
- **`stopping`** — an orderly shutdown is underway. The core stops issuing _new_ requests; in-flight
  deferred work MAY complete on the callback channel or be abandoned. New messages are not accepted.
  A handler whose dispatch supervises its own long-running work independently of the core (a
  session that lasts far longer than any shutdown budget) MAY declare, in its role's own entry in
  the core's configuration, that its dispatch **survives the core's shutdown** (`INV-ROLE-3`). For such a role the core **MUST NOT** cancel
  an in-flight dispatch when it stops and **MUST NOT** wait for it to finish; the offer is left
  un-accepted, so the next core re-offers the event (`INV-EVT-1`) in its first offer pass, before
  its first source query (`INV-LIFE-3`), and the handler absorbs the
  duplicate onto the work already running (`INV-EVT-2`; a command handler does so by declining
  the redelivery while an earlier run of the event is alive, `INV-CMA-11`). A role that makes no such declaration
  keeps the default: in-flight dispatches get a bounded drain, then are cancelled.
- **`stopped`** — the participant has drained and deregistered; no messages cross.
- **`crashing`** — a **best-effort** signal emitted on a _sudden_ shutdown (crash or forced kill)
  from any active state. It is a courtesy, not a guarantee: it MAY be lost entirely. A participant
  or the core that receives it SHOULD treat the peer as immediately gone. Because it is best-effort,
  no correctness rule may depend on it — it only lets the healthy side react faster than a timeout.

## Event delivery (shared by `INTF-SOURCE` and `INTF-HANDLER`)

Delivery of an **event** from a source to a handler goes through the core's **durable, ordered,
de-duped, retention-bounded queue** and is **at-least-once** (`INV-EVT-1`,
`phillipgreenii-nix-agent-support · packages/pg-router/docs/decisions · DEC-EVENT-2`). An event is
enqueued durably and the core **offers it until a handler accepts** (`INV-CONC-1`), and **every
matching handler gets at least one opportunity** — nothing is dropped un-offered. An event carries an
optional **`at`** (the source stamp; absent, the core's own ingest-now applies) and an optional
**`expiresAt`** (an absolute instant; absent, `at` applies). If the event is **already expired at the
moment an attempt is made, that attempt is the last one for that handler**, after which the event is
dropped unconditionally (unconsumed-expired, `INV-EVT-4`). An accepted event is **retained** while its
`id` is still needed for de-duplication and while any matching handler is still owed an attempt, and
delivery **survives a restart**.

**Acceptance** is the reply that hands responsibility to the handler: an inline **completion**
(synchronous) or a deferred **ack** (asynchronous), keyed by the tracking id. The core's delivery
responsibility ends at acceptance; the durable record is written **after acceptance is confirmed**,
so a **narrow crash window** (accepted but not yet persisted) MAY redeliver. Therefore:

- an **event handler MUST tolerate duplicates** (be idempotent) — the crash window, a pre-accept
  re-offer while the event is unexpired, or a source re-emitting can redeliver the same event
  (`INV-EVT-2`);
- the core **de-duplicates by event `id` across the retained id set** — including ids already
  delivered/accepted (`INV-EVT-3`) — so a source never has to track "did I already emit this". With
  the born-expired default that retention window is roughly one dispatch cycle, so a pull source's
  next-trigger re-emit is **not** deduped (`INV-EVT-3`);
- a **pull source** re-derives current truth on its next **query trigger**, unless it is a
  **cursor-feed source** (see "Acknowledgement of a cursor-feed source" under `INTF-SOURCE`), which is
  told what the core has finished with and re-offers anything it was not told about; a **push-only
  source**'s events are now **durable through their retention** (no longer lost on a core restart),
  lost only if nothing accepts them before they expire.

A callback bearing a **tracking id the core does not recognize** (never issued, or already expired and
evicted) is **acknowledged and ignored** — a logged no-op, not an error, and it does not resurrect an
expired event (`INV-INTF-1`).

## `INTF-SOURCE` — event source <!-- uuid: fe42416a-5f10-4db1-b8c3-46b1609213c7 -->

- **Counterparty:** `ACTOR-SRC`, a pluggable event source. **Initiator:** core (**pull**) or source
  (**push**). **Multiplicity:** zero or more.
- **Purpose:** supply typed **events** for the core to route.

**One opaque invocation, not a menu of source kinds.** There is exactly **one** source contract. To
pull, the core makes **one invocation** of the source and reads the reply against the **query-reply
contract** below; it does not know — and **MUST NOT** be told — **what kind** of source it is
invoking or how that source arrives at its events. Whatever a particular source needs in order to
answer (a tool it drives, a query language, credentials, paging, a cache) sits **inside** the
invocation the operator configures, and is **never** a case the core distinguishes: the core would
otherwise hold one tool's configuration inside its own, which is what `GOAL-MIN-1` forbids and what
the boundary principle in this set's [README](README.md) rules out. So **adding a source is
configuration**: name the invocation, the event types it emits, and — for a pull source — its query
trigger. The core gains nothing.

A cursor-feed source adds one more opaque invocation, the query's `settle` command, which the core
runs with a lane and a token and never interprets. "One invocation" therefore means: one invocation
to pull, and, for a source that keeps a cursor, one to report; the core still learns nothing about
what either does.

**Pull mode.** The core invokes `query` on a **query trigger** — **periodic** (a tick, on that
source's own configured period), **threshold** (queue-depth back-pressure), or **manual** (the
smoke affordance only, `USECASE-VERIFY-PARTICIPANT`). A timer query MAY also use the **calendar**
trigger (`INV-EVT-6`, `INV-EVT-7`), which fires at a local time of day on chosen weekdays (see "Timer
queries: metadata and the calendar trigger" under Configuration, below). The reply carries events
inline, or defers and delivers them later on the callback (the `ingest-event` target).

**Push mode.** The core never calls `query`; the source invokes the `ingest-event` callback as
external facts arrive. No source, push or pull, registers into the self-report registry today — a
source's liveness is reported entirely through its own `lastTick`/staleness fields (`INTF-CLI`,
below), never registry membership. Self-report registration stays **handler-only** (the common
manager contract's "Registry & lifecycle", above): the standalone Registry pane this line once
implied no longer exists as a separate operator-facing surface, and self-report state, when
present, renders instead as a column on the Listeners pane.

**The query trigger belongs to the core, and stays.** Deciding **when to poll** is pg-router's own
scheduling decision, taken from pg-router's own state; it is not part of the source's configuration and
a source is never asked when it would like to be queried. That is why the trigger stays in this
contract while the query's internals do not — the two look alike from outside and are opposite sides
of the boundary.

**What a source declares — and what it does not.** A source declares the **event types it emits**;
that declaration, its invocation, and its mode are the whole of its configuration. The declared
emitted types are a **contract boundary and MUST stay one**: the wiring validation runs on them in
**both** directions (`INV-WORKFLOW-1`, `USECASE-VALIDATE-CONFIG`) — a bound `type` no source emits is an
**orphan event type** and an emitted `type` no binding declares is an **unhandled source output**, and
both are **blocking errors** — and neither check has anything to compare without them. What a source does **not** declare is which of its fields may be
matched, or any shape for `payload`: **matchability is the handler's alone** (`INV-DISP-1`).

**Event shape.** An event carries the following fields, and nothing here constrains how a source
arrives at their values:

- `id` — unique; the core de-duplicates on it across the retained id set (`INV-EVT-3`).
- `type` — the **primary matcher**: a **binding** MUST match it before anything else applies.
- `at` — **optional** source stamp. Absent, the core's own "now" at ingest is used (`INV-EVT-1`).
- `expiresAt` — **optional**, an **absolute instant**. Absent, `at` is used, so an event carrying
  neither field is **born expired**: offered once to every matching handler, then dropped
  (`INV-EVT-4`). Setting it in the future is how a retry window is requested; nothing computes a
  duration. A command-query source supplies both per record (`at`, `expiresAt`: RFC 3339), and the
  producer path carries them onto the queued event unchanged.
- `notBefore` — **optional**, an **absolute instant** (RFC 3339). The queue MUST NOT offer the event
  to any handler before it; absent, there is no gate. `expiresAt` still bounds the event: one whose
  `expiresAt` passes before `notBefore` is dropped unoffered. A gated event does not block later
  events for the same handler (ADR 0121 D3).
- `generation` — **optional** non-negative integer, the redrive generation (original = 0). The queue
  stores it verbatim; absent means 0.
- `payload` — MUST be a JSON **object** (a keyed structure, never a bare scalar/array), so a handler
  always receives a struct. `payload` is itself **optional** on the wire — a source MAY omit it
  entirely — but a handler is never handed nothing in its place: the core **realizes an absent
  `payload` as the empty object at decode**, and **always emits `payload`** — present, an object —
  **on the wire**, whether or not the originating event carried one. The core neither reads nor
  validates it, save for a single path a **binding** names for narrowing (below). Its **shape is
  not declared anywhere** — see `OQ-EVT-CATALOG`.
- `ack` — **optional**, a source's handle for the acknowledgement report below: an object with exactly
  two string fields, `lane` and `token`. The core never matches on it and never interprets either
  string; it keeps both with the event, durably, for as long as the event counts toward its lane's
  frontier. An event without `ack` takes no part in the settlement report. Events that enter by
  `ingest-event`, by a push inject or by a redrive carry no `ack` and the core never synthesizes one,
  so they never hold a lane.

**Matching (what a binding may match).** A **binding** matches an event over its **fields**, and
**matchability is the handler's alone** — a source declares nothing about which of its fields may be
matched:

- `type` is the **primary matcher** and **MUST** match; a binding does not match an event whose `type`
  it does not name, whatever else that event carries;
- a binding **MAY** then carry one **narrowing predicate** over a **payload path it names itself**,
  applied **only after** the type match succeeds. The core reads **only that path** and nothing else
  in the payload, so `payload` stays opaque everywhere the binding does not point — it is the
  **binding**, not the source, that makes one path readable _for matching_;
- a field or payload path a binding names that is **absent** on a given event **simply does not
  match** — that is a non-match, not an error.

This is the field-matching model `INV-DISP-1` states as a rule.

A named path **cannot be validated when the config is authored**, because no per-`type` payload shape
is declared anywhere (`OQ-EVT-CATALOG`); **while that open question stands**, a mistyped path narrows
to nothing and nothing reports it. That is the deferred catalog's consequence, not a property of path
matching: settling `OQ-EVT-CATALOG` gives config-time validation a shape to check the path against.

**Unknown type.** An event whose `type` **no configured binding declares at all** is **rejected** to
the source — it is **not** enqueued, it is named in the reply's `rejected` list (`INTF-CLI`), and the
core records it to logs and metrics. It is a genuine error rather than a silent drop, and the same
condition already fails **pre-runtime validation**, which blocks startup (`USECASE-VALIDATE-CONFIG`,
`INV-WORKFLOW-1`). A `type` that **is** declared by a binding but whose binding is merely **disabled
for this run** is the other case: that event **is** accepted and enqueued, is offered to nobody, and
is dropped **unconsumed-expired** — counted by the unconsumed-expired metric, because run-scoping is
not a config defect (`INV-DISP-3`).

**The query-reply contract carries events or a deferral, and nothing else, except that an event MAY carry the optional `ack` handle (event shape, above) — so it stays as it is.** The reply itself is unchanged; `ack` is part of an event.
A reply says either "here are events" or "later, on the callback"; it carries no view into how the
source produced them and no per-run stream about the source itself. The source side therefore has
**no twin** of the handler-side internals the boundary principle puts outside this contract: there is
nothing here to trim, and a later reader MUST NOT trim it by analogy with the handler side. What the
core acts on — the events, and whether it must wait — is exactly what crosses.

```mermaid
sequenceDiagram
    participant Core as core
    participant Src as event source (INTF-SOURCE)
    Note over Core,Src: pull — inline reply
    Core->>Src: query { schemaVersion, id, callback }
    Src-->>Core: { id, events: [Event] }
    Note over Core,Src: pull — deferred reply
    Core->>Src: query { schemaVersion, id, callback }
    Src-->>Core: { id, deferred: true }
    Src->>Core: ingest-event { id, events: [Event] }
    Core-->>Src: { id, accepted }
    Note over Core,Src: push — source-initiated
    Src->>Core: ingest-event { id, events: [Event] }
    Core-->>Src: { id, accepted } — a type no binding declares is rejected, never queued (INV-DISP-3)
```

**Acknowledgement of a cursor-feed source.** A source whose answer is the part of a log after a
per-consumer cursor cannot re-derive truth on its next trigger, so it MUST NOT advance that cursor
until the core says the events it produced are settled. A `[[query]]` of such a source declares a
**`settle`** invocation (a command, run exactly as the query's own command is, `strict_base_env`
included) and MAY declare **`ack_hold_limit`** (a duration; see below). Both are absent for every
other source, and a source that declares neither behaves as before. On a query that declares no
`settle`, the core ignores an `ack` object on an event (no ledger, nothing held, nothing run).

- **Lane and token.** Each event the source emits carries `ack.lane` and `ack.token` (event shape,
  above). A lane is one independent ordered feed of the query. Within one lane the order of emission
  is the order of tokens.
- **Settled.** An event is settled when every handler that matches it has accepted it (`INV-EVT-1`),
  or no handler matches it (nothing was owed, `INV-DISP-3`), or the hold limit abandoned it. An event
  that expired while a matching handler never accepted it is NOT settled (`INV-EVT-4` retires it from
  the queue, not from its lane).
- **Ledger and restart.** The ledger of a lane is the emitted list of its latest successful poll. A
  newer successful poll of the same lane replaces the list (the source's own cursor has by then moved
  past what it no longer lists). A re-emitted event keeps the settlement already recorded for its id,
  and takes the token of the newest poll, since the token is only used to build the report. The core
  never compares tokens: the frontier is the token of the last event in list order whose predecessors
  are all settled. What is persisted for a restart is the list (id, token, first-seen time) and the
  settled ids; after a restart the core re-evaluates the frontier from them and from the durable
  queue.
- **At most one report in flight per lane.** The core runs at most one `settle` per lane at a time;
  frontier advances during a run are coalesced into one follow-up report with the newest frontier.
- **Refused events are unsettled.** An event the core refuses at ingest (`log_full`, `log_unwritable`,
  an unknown type, a malformed event; `invariants.md`, `INV-DISP-3` and its neighbors) is never
  enqueued, so no queue entry holds it. The ledger still lists it, as unsettled, and its hold clock
  starts the first time the core sees its id on that lane. The frontier therefore neither passes it
  (no loss) nor holds forever: `ack_hold_limit` abandons it visibly like any other.
- **Report.** When the frontier of a lane advances, the core runs the `settle` invocation with
  `--lane <lane> --through <token>` appended, where `<token>` is the token of the highest event such
  that it and every earlier event of the lane are settled. The core MUST NOT report a token past an
  unsettled event. The report is **idempotent** (the same frontier reported twice is harmless) and
  carries no event ids.
- **A failed report is not an error for the event.** A `settle` that exits non-zero or times out is
  logged and counted (`pg_router_source_settle_failures_total`, labelled by query), and is retried at
  the next frontier evaluation, which runs on every settlement and on every query trigger of that
  query. Events are never re-enqueued by a failed report.
- **Hold limit.** The core MUST NOT hold a lane's frontier behind an unsettled event for longer than
  the query's `ack_hold_limit` (default 24 hours, and MUST NOT be shorter than the longest retry
  window the query's source applies; the source's own window is opaque to the core, so config
  validation checks only that the limit is greater than zero). Measured from the first moment the
  core saw that event's id on that lane (ingested, or refused at ingest), past the limit the core
  **abandons** the event: it counts `pg_router_source_ack_abandoned_total` (labelled by query and
  event type), logs the event id, and treats the event as settled for the frontier. This is a bounded,
  visible loss and the only one the design permits.
- **Declared with a stable id.** A query that declares `settle` MUST have an item id that is stable
  per change and distinct per change; config validation cannot check this (the id is the source's), so
  the adapter refuses `--deferred-ack` without `--retry-window`.
- **Fan-out re-open.** A duplicate hit (`INV-EVT-3`) on a retained lane event that is still unsettled
  MUST re-open attempts, with a new `at` and `expiresAt` window, for the handlers that have not
  accepted it, and MUST NOT re-run a handler that already accepted it. Without this, an event accepted
  by one handler and expired without another is retained, its re-offer is dropped, the other handler
  never gets it and the lane waits for the hold limit.
- **Redelivery is expected.** While a lane's frontier is held, the source re-offers every event after
  the last reported token on each poll. The core's de-duplication (`INV-EVT-3`) absorbs the re-offer of
  an event it still holds. To make that absorption cover the hold, an accepted event's id is retained
  until its lane's frontier has passed it (the lane retention of `INV-EVT-3`).
- **Restart.** The lane ledger is durable. After a restart the core rebuilds each lane's frontier from
  the durable queue and ledger and re-evaluates the report, so a crash between acceptance and report
  loses nothing.
- **Reset.** Resetting a consumer's cursor is an operator step; the adapter does not signal it to the
  core. The operator drops the query's lane ledger (`pg-router ledger drop <query>`, with the router
  stopped) before the reset; a dropped ledger is re-derived from the next poll, and the redelivery it
  causes is absorbed as at-least-once duplicates. The order and checks are in the package README.

## `INTF-HANDLER` — event handler <!-- uuid: 10939663-7a48-4d44-8c4a-9a2df8ae4654 -->

- **Counterparty:** `ACTOR-HDL`, a pluggable event handler. **Initiator:** core. **Multiplicity:**
  one or more. (A configured handler is a **role**, which names the **adapter** that runs it
  (`INV-ROLE-1`); the core knows only the interface.)
- **Purpose:** run a handler against one event as a **handler session**, tracked by the request's
  tracking id, and report its outcome.

**Dispatch (core → handler).** The core hands over **one event** under **one tracking id**, and the
handler answers in one of exactly two ways:

- **Reply (sync)** — an inline **completion** carrying an outcome: the handler took the event and
  finished it inside the call.
- **Reply (deferred)** — an **ack**: the handler took the event and will run it on its own. The core
  never holds an open call across long or paused work, and **the ack is the last thing the core is
  owed** for that dispatch.

**Role context.** A request to a role's adapter carries, besides the event, the **role object**: the
role's name and its opaque configuration table, exactly as the operator declared them
(`INV-ROLE-2`). It rides in the request payload of every request that role's adapter receives —
`dispatch` and both lifecycle hooks below — never in an argument, an environment variable or a file.
The core does not read the table; the **adapter** decodes it strictly on every call and fails a call
whose table has a field it does not know, and the deployment checks each role's table when it
builds the configuration, so a dropped or misspelled field surfaces before apply. Registering is
not involved: no new message exists for this, and the role's adapter starts fresh for each call. The
concrete shape is `phillipgreenii-nix-agent-support · packages/pg-router/docs/decisions · DEC-WIRE-3`.

**An adopted dispatch reports its own start.** A handler that **adopts** a dispatch an earlier core's
offer started and left running (the `stopping` state) **MAY** carry that dispatch's original
start in an optional `startedAt` of either reply (an RFC 3339 instant). The core **MUST** use a
reported start, in place of the re-offer, as the dispatch's start for the accepted-dispatch record,
the `queue_wait` and `run` measures and the event log row, when it lies between the event's enqueue
instant and this offer's own start. It **MUST** ignore, and log, one outside that range or malformed,
and a reply without the field **MUST** leave the offer's own start, so a handler that adopts nothing
is unaffected (`DEC-EVENT-5`).

**A moot dispatch is completed as skipped, not declined.** A handler that finds a dispatch moot
(its bead already closed, say) **MUST** accept it and reply with an inline outcome that also
carries the optional `skipped`, a short reason tag, instead of declining it: a decline is
re-offered until the event expires, and the per-handler queue is serial (`DEC-EVENT-2`), so a dead
event declined at the head would block every later event. The core **MUST** treat the reply as an
ordinary accept (the event settles on its first offer), **MUST** count it apart from a real
completion (the **skipped** counter, never **throughput**) and **MUST NOT** treat it as the role's
progress. The reason is the handler's own vocabulary and the core never reads it beyond bounding it
as a label (`GOAL-MIN-1`).

**A reply's outcome MAY report side-effect calls.** A handler whose payload made side-effect calls
(a command role's payload printing a `calls` array on its last output line) **MAY** carry them in the
inline outcome next to, or without, the actions: each entry is `site`, `callee`, `reason` and `n`, the
number of such calls. The handler **MUST** have validated them (a malformed entry is dropped and its
count carried as a reject count, an unknown `reason` is `other`, at most 16 distinct `site`/`callee`
pairs per role with the rest as `overflow`). An outcome with calls and no actions is a structured report
of zero actions, never a verbatim verb. The core **MUST** count each entry on the
`role_side_effect_calls` counter (`INV-OBS-1`) and **MUST NOT** let the calls change the dispatch's
outcome, progress or retry (`GOAL-MIN-1`).

**A handler's run status is not part of this contract.** The core's delivery responsibility ends at
acceptance (`INV-EVT-1`, `INV-FAIL-1`), so how far a handler has got, what it is doing, and how it
finished are the **handler's** to expose on the **handler's own** surface (for a session-backed
handler, the session runner's own CLI — which pg-router's implementation already reads directly
rather than being pushed to, so nothing that works today depended on a status callback). The core keeps only what it
needs to route: acceptance per `(event, handler)`, queue depth, and the unconsumed-expired count
(`INV-OBS-1`).

A handler reporting **its own** health — `healthy` / `degraded` / `unavailable`, over the common
**self-status** channel above — is a **different channel**, and pg-router **does** act on it: an
`unavailable` self-report is a **pre-accept decline** that drives the core's re-offer (`INV-FAIL-1`,
`INV-CONC-1`). Self-status describes the **participant**; it never describes one dispatched event, so
the two never collide.

**Failure class** (coarse; response follows the **acceptance boundary**, `INV-FAIL-1`). This
vocabulary is the **handler-side** contract — a handler reports these and `INV-FAIL-1` routes them —
and it is deliberately **not** the list of things pg-router measures. pg-router **classifies and counts**
the **delivery-side** cases only: a **pre-accept decline** (`unavailable`, or a **`busy`** decline) and
a **dispatch failure** where the core could not hand the event over at all (`INV-OBS-1`).
The three **post-accept** classes — `retryable`, `resource-limit`, `critical` — pg-router merely **hands
over**; they are the accepting **handler's own observability concern** and live on the handler's own
surface (for a session-backed handler, the session runner's own metrics and logs), so their absence from pg-router's
metric catalog is the boundary working, not an oversight. The one deliberate exception is a
`resource-limit` budget stop, whose handler error text carries the budget-stop sentinel below and is
counted under `handler-error` with `reason="budget-exceeded"` (`DEC-OBS-3`); and a handler error from
an escalation-triage role (role name contains `triage`) is counted under `handler-error` with
`reason="triager-failure"` instead, so triager failures never share the worker/review failure-rate
series (`DEC-OBS-3`, amended); and a handler error carrying the **upstream-killed sentinel** below (an
upstream call killed by the connector's exec timeout) is counted with `reason="upstream-killed"` so
isolated kills do not page individually (`DEC-OBS-3`, amended); and a handler error carrying the
**usage-limit sentinel** below (a session that died on an account usage or spend limit or an API
outage) is counted with `reason="usage-limit"`, an external limit that does not page
(`DEC-OBS-3`, amended); and a handler error the core classifies as transient class `unavailable` (the
connector wire taxonomy's retryable code, the test that decides a router re-run) that none of those
claims is counted with `reason="upstream-unavailable"`, so a failure the router re-runs does not page
individually (`DEC-OBS-3`, amended). A failure **before** the handler's payload is ready is not a post-accept
class at all: it is a **pre-accept decline** (`INV-FAIL-1`), reported as a decline with an optional
**kind** and **detail** (`DEC-WIRE-1`), never as a handler error.

| class            | meaning                                                       | response                                            |
| ---------------- | ------------------------------------------------------------- | --------------------------------------------------- |
| `retryable`      | transient (network blip, flake)                               | post-accept: handler retries; MAY surface / re-emit |
| `resource-limit` | a capacity/quota ceiling (e.g. a usage window) — not a defect | post-accept: handler pauses, resumes once it lifts  |
| `unavailable`    | cannot take work now (down, starting, or at capacity)         | pre-accept decline: core re-offers while unexpired  |
| `critical`       | MUST NOT be retried; a human is needed                        | post-accept: surfaced to a human; never re-offered  |

The core itself re-offers **only on a pre-accept decline** — an `unavailable` report, or a **`busy`**
decline when the handler is at capacity (`INV-CONC-1`). Once a handler **accepts** an event,
retry/resume/persistence is the **handler's** responsibility (`INV-FAIL-1`), not the core's.

**Budget-stop sentinel.** When a handler stops a session because it hit its budget (tokens, cost, or
time), the error text it reports on exit **MUST begin with the stable substring
`session budget exceeded`**, followed by `key=value` context: `role`, `pool`, `bead`, `session`,
`limit` (`tokens` | `cost` | `time`), `used`, `cap` (tokens = count, cost = USD, time = seconds), and
`elapsed` (seconds). It **MUST NOT** carry prompt or bead content. The core cannot test error identity
across the process boundary, so it matches on this leading substring; the handler MAY use
`errors.Is` on its own side. The substring is a **contract**: changing it breaks the core's
`reason="budget-exceeded"` classification and the alert rules built on it (`DEC-OBS-3`).

**Upstream-killed sentinel.** When a handler's upstream call is killed by the connector's exec
timeout (for example a slow `gh` call SIGKILLed after 30s), the error text it reports **MUST contain
the stable substring `scriptout:` together with EITHER `signal: killed` OR `deadline exceeded
after`** (for example `exit 1: unavailable: scriptout: pg-connector-pr-github: signal: killed`, or
`exit 1: unavailable: scriptout: unavailable: deadline exceeded after 31.2s (limit 30s) in op=show
...: context deadline exceeded`). The second form is the connector's own structured deadline error,
which wraps whatever the killed child reported; that child text is `signal: killed` for most calls
but plain `context deadline exceeded` for some, so the deadline text is the same event. The core
cannot see a handler's own error class across the process boundary, so it matches on this text, and
it **MUST require `scriptout:`**: `signal: killed` alone is also what an out-of-memory kill of any
worker or agent session looks like, and that **MUST NOT** be tagged `upstream-killed` (nor
`deadline exceeded after` without `scriptout:`). Precedence among `handler-error` reasons is
**triager-failure, then budget-exceeded, then upstream-killed**. The two substrings are a
**contract**: changing any of the three breaks the core's `reason="upstream-killed"` classification and the
sustained-only alert rule built on it (`DEC-OBS-3`). Other slow-GitHub failures that do not carry
both substrings (for example `error connecting to api.github.com`) are **not** covered and keep
counting under the residual failure-rate series.

**Usage-limit sentinel.** When a handler's session ended without claiming its bead, or died while
running under any role, because it hit an account usage or spend limit or an API outage (the handler's
`api-rate-limit` and `api-transient` failure signatures), or, for a session that ended without claiming
its bead only, because the Claude login expired (the `api-auth` failure signature; the handler's
error text then names `api-auth` in its parenthesis and reuses this same substring, so the core counts
it under `reason="usage-limit"` too; the login-expiry alert, not this series, is what pages), the error text it reports **MUST contain the stable substring
`session ended on a usage limit or API outage`** (for example `zr-1: session ended on a usage limit
or API outage before claiming its bead (api-rate-limit; no strike counted)`). The handler exempts
such an end from its own strike policy
(the handler's own no-strike rule for such an end),
so the error is the only signal the core receives; the core cannot see the handler's failure
signature across the process boundary, so it matches on this text, and it counts the error as a `handler-error` with `reason="usage-limit"`.
Precedence among `handler-error` reasons is **triager-failure, then budget-exceeded, then
upstream-killed, then usage-limit, then upstream-unavailable**. The substring is a **contract**: changing it breaks the core's
`reason="usage-limit"` classification and the residual failure-rate exclusion built on it
(`DEC-OBS-3`). An unclaimed end for any other cause carries no such substring and keeps counting
under the residual failure-rate series.

**A failure before the payload is ready is a decline.** A handler that cannot bring its payload to
the point where it has taken over the work (a launch that fails, times out or ends before it is
ready) **MUST** answer the offer with a **pre-accept decline** (`busy` exit code, `DEC-WIRE-1`), not
with a handler error, and the event does not count as delivered (`INV-FAIL-1`). The decline carries
a **reason** of the handler's own, an optional **kind** (`busy`, `fault` or `neutral`; absent means
`busy`) and an optional **bounded, redacted detail**. The core re-offers it as any decline
(`INV-FAIL-2`) and counts it toward the role's progress gauges by its kind (`INTF-MON`). An offer
handed back because the core is shutting down is **not** such a decline: it counts toward neither
gauge, so a shutdown is never read as a fault.

**Validate (optional).** A handler MAY implement a `validate` subcommand: **JSON in** (a role
object, `INV-ROLE-2`), **a list of problems out** (empty when the configuration is valid). It is the
adapter's **one validation entry point**, used by the build that renders a role's configuration, by
the core at startup (`INV-ROLE-5`) and by `doctor` (`INTF-CLI`). A handler **without** it answers
with the **usage exit** (code `2`, `DEC-WIRE-1`), which the core reads as **not supported**, never
as a failed validation. A handler that does not answer validate within a short timeout is reported
as not answering by `doctor`. `validate` verifies nothing about pg-router, and it never runs the
payload.

**Obligations.** A handler **MUST tolerate a duplicate event** (be idempotent) and **MUST support
the deferred form**, so a paused or long-running handler session never pins an open call from the
core.

```mermaid
sequenceDiagram
    participant Core as core
    participant H as event handler (INTF-HANDLER)
    Note over Core,H: sync dispatch
    Core->>H: dispatch { id, event }
    H-->>Core: { id, outcome }
    Note over Core,H: deferred dispatch - the ack IS the acceptance
    Core->>H: dispatch { id, event }
    H-->>Core: { id, deferred: true }
    Note over Core,H: nothing further is owed - the run, its progress and its outcome are the handler's own
    Note over Core,H: a pre-accept decline is a busy decline or an unavailable self-status, and the core re-offers
```

**Lifecycle hooks: `postStartup`/`preShutdown` (pg2-oju6w.15).** Distinct from `dispatch`, the core
sends each ENABLED handler exactly two additional messages across its whole process lifetime, never
per event: `postStartup` once, immediately after the core itself finishes booting, and
`preShutdown` once, at the point the core's own shutdown sequence used to sweep every session that
handler's kind had created itself. The core no longer inspects or closes a handler-owned session at
all, and a handler MUST NOT sweep its own sessions inside `preShutdown` either: the hook runs on
the shutdown critical path, which the launchd stop budget bounds, so a handler MUST answer it at
once and leave cleanup to its own scheduled or per-dispatch work (the ccpool handler does so: its
`preShutdown` touches nothing). The core also bounds the hook with a short timeout, so a slow or
hung handler cannot spend the stop budget. Both hooks answer with a
sync outcome only; **neither has a deferred form** — there is no event to hand back later, so a
handler has nothing to defer.

A handler shared by several roles (several roles naming the same adapter command) receives BOTH
hooks once per role, not once per process: the core holds no cross-role de-duplication state (`GOAL-MIN-1` — this is exactly
the kind of participant-topology knowledge the core must not carry), so a shared process simply
answers the identical hook more than once. This is a documented cost, not a defect: a handler's own
`preShutdown` implementation MUST be safe to invoke redundantly (idempotent), the same tolerance
`INTF-HANDLER`'s "Obligations" paragraph already requires of `dispatch` for a duplicate event.

**A `postStartup` hook never gates dispatch.** The core **MUST** run each enabled role's
`postStartup` concurrently with the others, **MUST NOT** wait for any of them before it starts its
producers or its first dispatch pass, and **MUST NOT** hold any role's dispatch behind that role's
own hook or bound the hook with a timeout; a hook that is slow, fails or never returns delays no
dispatch. The outcome is logged with the role and the elapsed time. A handler that needs boot-time
work **MUST** do it without making a dispatch wait for it (the ccpool handler starts one janitor
run and replies at once, `DEC-WIRE-3`'s amendment of 2026-10-30). An earlier rule, not documented
in this set, held a role's first dispatch behind its hook for up to five minutes; it is removed
(`phillipgreenii-nix-agent-support` ADR 0117).

```mermaid
sequenceDiagram
    participant Core as core
    participant H as event handler (INTF-HANDLER)
    Note over Core,H: once per process lifetime, never per event
    Core->>H: postStartup { id }
    H-->>Core: { id, outcome }
    Note over Core,H: ... normal dispatch traffic ...
    Core->>H: preShutdown { id }
    H-->>Core: { id, outcome }
    Note over Core,H: no deferred form on either hook - nothing to hand back later
```

## `INTF-MON` — monitoring sink <!-- uuid: 11c08936-42df-4fd6-a912-70fe88244012 -->

- **Counterparty:** `ACTOR-MON`, a pluggable monitoring sink. **Initiator:** either — the sink
  **declares** push or pull. **Multiplicity:** optional; may be absent or several.
- **Purpose:** expose the core's metrics. The **core owns the metric catalog** — a declared set of
  metrics, each with `name`, `kind` (`counter | gauge | histogram`), `unit`, and label shape
  (`INV-OBS-1`). An **observer** (`ACTOR-OBS`) reads the sink's surface, never the core directly.
- **The catalog.** Because an enumerated catalog belongs to the interface that carries it, the
  members are named here and `INV-OBS-1` states only the obligation to declare them. The catalog
  **MUST** declare at least:
  - **queue depth** — gauge, per `type`: the events the queue still **retains** of that type,
    **including events every listener has already handled**, which stay until their time to live
    ends. It is **not** a backlog and **MUST NOT** be read as one; the per-listener pending gauges
    below say what a listener still owes (`DEC-OBS-12`);
  - **failure rate** — counter, per **delivery-side** failure class, of which there are exactly two: a
    **pre-accept decline** (an `unavailable` self-report, or a **busy** decline from a handler at
    capacity, `INV-CONC-1`) and a **dispatch failure** where the core could not hand the event over at
    all. **Every** delivery-side failure class carries a bounded `role` label (the handler role
    name, config-bounded: one value per configured role), so a single starved or failing role is
    visible rather than averaged away (`DEC-OBS-5`); a handler-reported error (`handler-error`)
    carrying the **budget-stop sentinel** below is additionally labelled `reason="budget-exceeded"`,
    and one carrying the **upstream-killed sentinel** below `reason="upstream-killed"`, and one
    carrying the **usage-limit sentinel** below `reason="usage-limit"`
    (`DEC-OBS-3`). The other post-accept classes are
    **not** counted here — after acceptance the handler owns the work (`INV-FAIL-1`), so classifying
    its outcomes is the handler's own concern on the handler's own surface;
  - **dispatch_failed** — counter, per `type` and `role`: a **dispatch that ended failed**, once per
    dispatch: a handler error that the core does **not** re-run (a deterministic failure, or a
    transient one whose bounded re-runs are spent or whose retry window has closed), or a panic
    recovered from a listener's offer. A transient attempt the core re-runs is **not** counted here
    (it counts under `dispatch_retries`), nor is a failure for which the core enqueued a redrive
    (it counts under `dispatch_redrives`; only the **last generation's** terminal failure counts
    here, `INV-EVT-9`), and the **failure rate** member above keeps its own labels
    and still counts every failed attempt. `type` is bounded by the configured bindings and `role`
    by the configured roles (`DEC-OBS-5`). It is the per-event source for an alert on a failed run
    that nothing will re-run until the entity changes again (`DEC-OBS-3`, amended);
  - **dispatch_redrives** — counter, per `role` and transient `class` (`killed`, `deadline`,
    `unavailable`): a **redrive** the core enqueued for an event whose dispatch ended failed on a
    transient class (`INV-EVT-9`). At most `max_redrives` (hard cap 2) per original event. `role` is
    bounded by the configured roles (`DEC-OBS-5`);
  - **unconsumed-expired** — counter, per `type`: events that expired with no handler accepting them,
    which under `INV-EVT-4` is a **genuine miss** and is the concrete "no event misses" signal
    (`INV-DISP-3`, its **declared but inactive this run** case together with the ordinary miss);
  - **unknown-type-rejected** — counter, per `type`: events **rejected** at ingest because **no
    configured binding declares** their `type`, which is the metrics half of "recorded to logs and
    metrics" (`INV-DISP-3`, its **unknown to the configuration** case). It is a **separate** member
    from **unconsumed-expired** above and never a relabelling of it: this one counts an event the core
    **refused** and named as rejected to the caller, that one counts an event the core **accepted** and
    later dropped, so neither member ever stands for both of `INV-DISP-3`'s cases;
  - **source_failures** — counter, per source and **reason**: a pull source's **query failure**
    (`INV-FAIL-3`), so that failure is visible to an observer watching the catalog and not only to a
    reader of logs. **Every failed attempt counts once**, including the final give-up attempt of a
    source with no retries configured — so a source that fails fast on every tick (the default) is
    counted on every tick. The `reason` label is one of a closed set: `rate-limited` (the backend
    reported an exhausted upstream API budget, including a `claude -p` account spend or
    usage limit), `unavailable` and `unauthenticated`
    (the backend's own wire-level failure classes, rate limiting excluded), `timeout` (the attempt ran out
    its time budget and its child was killed), `interrupted` (a cancellation reported from inside the
    backend, not the daemon's own), and `error` (anything else). An attempt cut short because **the
    daemon itself is shutting down** is **not a source failure**: it is not counted, has no reason, and
    does not fail the pass (`DEC-OBS-8`). A watcher that only needs "is this source failing"
    aggregates `reason` away, so no reason is invisible to it. The one exception is a backend's
    deliberate **reserve-guard back-off** (its API budget is below the configured reserve): that is not
    a failure and is counted on **source_backoff** instead;
  - **source_backoff** — counter, per source: a pull-source attempt a backend's own reserve guard
    deliberately refused (the upstream API budget is below the configured reserve). It is **not** a
    **query failure**: it is never counted in **source_failures**, so it does not feed the failure-ratio
    alert, and it has its own **warning**-severity alert (3 or more in 1 hour, sustained 30 minutes);
  - **deduped** — counter, per `type`: a duplicate `id` the core **accepted** only because
    de-duplication already covers it (`INV-EVT-3`), never a fresh append. It is a **separate**
    member from `ingest-event`'s own `accepted` count below, which counts both together and
    carries no field distinguishing them ("The manager→core callback" below) — this catalog member
    is where that distinction becomes visible, without changing what `ingest-event`'s reply itself
    carries;
  - **source_last_success_timestamp** — gauge, per source: the time of a **pull source's** most
    recent **successful pass** (`INV-FAIL-3`), in seconds. Exported only for a source that is enabled,
    not excluded from this run, and has a period; a push source, a disabled source and an excluded
    source have no series. A **failed** pass never advances it, but a pass the core **deliberately
    skipped** — an unmet level requirement blocking the source, or the log-size limit halting the polled emitters
    (`INV-EVT-1`) — advances it exactly like a success, because a pause is not a failure. It is restored on start from a file in the state dir, written on every success or pause, so a restart
    continues it (`pg2-yagdb2`); a source with no persisted success starts at **process start**, never at zero (`DEC-OBS-4`). It is a **wall-clock**
    reading, so it is the member for "when did this last succeed", never for "for how long has it
    not": a host that sleeps leaves the wall clock far ahead of the core's own clock;
  - **source_last_success_age** — gauge, per source (same set as above), in seconds: how long ago that
    last successful pass (or deliberate pause) was, **measured by the core, when the gauge is read, on
    its own monotonic clock** — the clock the core paces its pull sources on, which does **not**
    advance while the host sleeps. It is therefore time the core was **awake** without a success, so
    a watcher's "this source has gone quiet" threshold means periods of **awake** time, and a host
    that slept through several periods does not make every source look silent when it wakes (the
    watcher would otherwise compute the age from the timestamp above and its own wall clock,
    `DEC-OBS-4`'s host-sleep amendment). It resets to **0** on a success or a deliberate pause, keeps
    growing on a failure, and continues across a restart from the persisted success time (a source with none starts at **0** at process start);
  - **source_expected_interval** — gauge, per source (same set as above): the source's configured
    period, in seconds — the base a watcher scales its "this source has gone quiet" threshold by.
    The age and this interval together let an observer tell a source that is **persistently**
    failing (no success for far longer than its period) from one that merely hit transient failures
    with a success always intervening, which `source_failures` alone cannot (`DEC-OBS-4`);
  - **producer_load_backoff** — gauge: **1** while the core's most recent **producer tick** was
    **skipped because host load was above the load-backoff threshold** (`PG_ROUTER_LOAD_BACKOFF_THRESHOLD`),
    else **0**; it starts at 0. The gate **MAY** be disabled by configuration (a threshold of 0 or
    less); with it disabled no tick is ever skipped for load and the gauge is a constant **0**. On a skipped tick **no pull source is polled**, so a **load-backoff skip
    is neither a success nor a deliberate pause**: every source's **source_last_success_age** grows
    together though nothing failed. This gauge is how an observer tells that single cause from per-source
    failure: a watcher of the persistent-failure signal **MUST** stand aside for a source while the gauge
    was set recently (the shipped rule uses the last 10 minutes), because the stall is not that source's
    fault, and the cause is reported **once**, by a watcher of this gauge, instead of once per source;
  - **producer_ticks_skipped** — counter: producer ticks skipped for host load (the count behind
    **producer_load_backoff**). Both are exported whether or not any source is polled, and neither
    carries a label;
  - **source_duration** — histogram, in seconds, per source: how long one **pull-source query
    attempt** ran, recorded for every attempt that ran to its own end (success or failure, so a
    timeout kill lands at the timeout's bucket) and **not** for an attempt cut short by the daemon's
    shutdown (`DEC-OBS-8`). Bucket boundaries: 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 20, 30, 45, 60, 120 and
    300;
  - **source_inflight_children** — gauge, per source: how many query attempts (child processes) of
    that source are running right now; a series held at 1 for longer than the source's timeout is a
    hung child (`DEC-OBS-8`);

  and, alongside those catalog members, the **throughput**, **backlog**, **liveness** and **dispatch-latency**
  metrics an observer watches to tell a busy system from a stalled one (`STORY-OBS-1`):
  **throughput** is a counter per `type` **and** `role` (the accepting handler role) of REAL
  completions; a completion the handler marks skipped (below) is NOT counted in it but in
  **skipped**, a counter per `type`, `role` and `reason`, so a stream of no-op completions cannot
  read as progress; **enqueued** is
  a counter per `type`: the events admitted to the queue (a duplicate id, a restored event, a refused
  admission and a level record, which is not a queue event, are not arrivals), the arrivals that throughput's
  completions are weighed against, less the events the queue retired without any handler accepting
  them (**unconsumed_expired**), so an event that was retired and re-emitted counts once
  (`DEC-OBS-10`); **dispatch
  latency** is a histogram, in milliseconds from the event's enqueue to its accept, per `outcome`,
  `role` **and** entity `type`, with the bucket boundaries 100, 250, 500, 1000, 2500, 5000, 10000, 30000, 60000,
  120000, 300000, 600000, 1200000, 1800000 and 3600000 (an event re-offered for longer than an hour
  falls in the overflow bucket). `role` is config-bounded on both (`DEC-OBS-5`); dispatch
  latency's `type` is the **entity** type (the event type's prefix before the first `.`, so
  `pr.changed` is `pr`), bounded by configuration, with one fallback value `other` for a type that
  cannot be reduced (`DEC-OBS-6`). Dispatch latency is **deprecated**: it is wait plus run with no
  split, so it cannot say whether a listener is slow or its queue is long. The following four members
  replace it (`DEC-OBS-9`), and it stays in the catalog, unchanged, until its consumers have moved:
  - **queue_wait** and **run** — histograms, in seconds, per `role` **and** the **full** event
    `type` (`pr.changed` and `pr.reconcile` are separate series), one sample per accepted dispatch.
    **queue_wait** is the time from the event's enqueue to the instant the accepting handler's offer
    became in-flight; **run** is that offer's own synchronous run. A run that ended in a handler error is
    still a sample (the core counts it as accepted, `INV-FAIL-1`). For a dispatch a handler **adopted**
    — work an earlier core's offer started and left running (`INTF-HANDLER`'s `stopping` state) — the
    wait **MUST** end, and the run **MUST** begin, at the dispatch's own start as the adopting handler
    reports it in its reply's optional `startedAt` (see `INTF-HANDLER`), not at the later re-offer, so a
    restart neither lengthens the wait nor shortens the run; a reply that reports no start leaves the
    offer's own instant (`DEC-EVENT-5`). Both use the bucket boundaries 0.1,
    0.5, 1, 2.5, 5, 10, 20, 30, 45, 60, 120, 300, 600, 1200, 1800, 3600 and 7200 seconds;
  - **queue_oldest_age** — gauge, per event `type`, in seconds: the age of the oldest retained event
    of that type that a bound handler has not yet settled, `0` when nothing of that type is owed. A
    histogram learns of a wait only when it ends; this shows a stuck head while it is still growing;
  - **listener_in_flight** — gauge, per `role`: `1` while that handler has an offer outstanding, else
    `0`, for **every** registered handler. `INV-CONC-1` caps it at one, so its time-average is the
    handler's utilisation. An offer is outstanding until it settles, whatever its outcome, so a
    **declined** offer counts for the second or two the decline takes to decide: a reader tells a
    running dispatch from declines by how many consecutive scrapes read `1` (`DEC-OBS-10`). A core
    that has just started holds no offer until its first offer pass, so it reads `0` for every role,
    including one whose session an earlier core left running, until that pass; the pass runs before
    the first source query (`INV-LIFE-3`), so the reading is `0` for the start-up only, and it is
    never pre-set from restored events (`DEC-OBS-2`);
  - **role progress** (`INV-OBS-3`) — three gauges, per `role`, the **only** progress the core
    exports. All three **start at daemon start**, as `source_last_success_age` does, so a restart
    resets them. They are counted per offer, where the core holds the outcome and the decline's
    kind (`INV-FAIL-1`), and **never from a decline's `reason`**:
    - **role_last_progress_age** — in seconds: **0 while an offer to that role is in flight**, and
      otherwise the time since the role last made progress. An offer that is accepted with **no
      handler error**, or with a **routine sentinel error** (budget-stop, usage-limit or
      triager-failure, which a role that ran produces), resets the age and **both counters**. An
      accepted offer that ends in **any other handler error** does **not** reset the age;
    - **role_unsuccessful_since_progress** — a count: incremented by an accepted offer that ends in
      any other handler error, and by a decline of kind **`fault`**;
    - **role_busy_since_progress** — a count: incremented by a decline of kind **`busy`**. A decline
      of kind **`neutral`** counts toward **neither** count, and an offer handed back because the
      core is shutting down is **not counted**; a hand-back for a dispatch retry (`DEC-RETRY-2`) is
      counted once.

  and one more gauge, which is **not** a progress gauge and feeds no alert:
  - **busy** (`INV-OBS-3`) — per `kind` (`role` or `source`) and `name`: `1` while that role or pull
    source is **busy**, else `0`, one series for every enabled role and every pull source. A **role is
    busy** while an offer to it is **in flight**, or while **busy declines** have been counted since it
    last made progress (`role_busy_since_progress` above is at least one); a **source is busy** while
    a fetch of it is in flight. A `[[query]]` is a pull source under the same name, so a query has no
    series of its own. The state comes from the decline's **kind** and the in-flight state only, **never
    from a decline's reason**. `status` and the TUI show the same state (`INTF-CLI`).

  and two more gauges, per **registered** `role`, which are **not** progress gauges and feed **no
  alert** (`DEC-OBS-12`):
  - **listener_pending** — a count: the retained events that role's handler matches and has not
    **settled** (accepted, or given up on at its post-expiry attempt, `INV-FAIL-1`), **whatever
    their expiry**, and whose notBefore has arrived (a redrive still waiting out its delay is not counted, because it cannot be offered yet). A listener that is caught up reads `0` while the per-`type` queue depth still
    shows the events it handled; a listener registered after `N` matching events were retained reads
    `N` at once and falls as it settles them;
  - **listener_oldest_pending_age** — in seconds: the age, from the event's own stamped time, of the
    oldest of those pending events, `0` when none is pending. It is the indicator of a listener
    **falling behind**, because a count alone cannot tell a listener that normally holds one event
    from one stuck on its first.

  **listener_expired_pending** is a counter per `role` and `type`: one for each event whose
  retention ended while that handler matched it and never accepted it (a post-expiry decline, or a
  requirement drop), counted once per event and handler, so a handler that declines for the whole time to
  live shows it where the gauges show a sawtooth (`DEC-OBS-13`; no alert).
  An event held by a deferred-ack lane is not retired at its expiry (the next poll re-opens its attempt window), so
  it counts only if the hold limit abandons it.

  Both gauges read the queue and are derived from it, so a restart does **not** reset them, and a scrape
  before the core has built its queue reads no series for them, not a zero (`DEC-OBS-12`).

  **Two alert levels** read the three progress gauges and nothing else (`INV-OBS-3`). Both require a **recent
  offer** to the role, so an idle role never fires, and both read the age as its **maximum over a
  recent window**, because the in-flight `0` would otherwise reset a hold; their thresholds are
  plain values in the alert rules file, not core configuration:
  - **role stalled** (the higher severity): the age is above a long threshold **and** the
    unsuccessful count is at or above a small count;
  - **role busy a long time** (the lower severity): the age is above a longer threshold **and**
    the busy count was at least one throughout the longer threshold (its minimum over that
    window, so a role offered work rarely and declined busy only just now does not fire).

  `role` is config-bounded on all four (`DEC-OBS-5`). On the two histograms `type` is the **full**
  event type, bounded by configuration the way `DEC-OBS-6` bounds the entity type: a lowercase
  identifier of at most 64 bytes, at most 64 distinct values, every other value `other`.

- **Emission.** Observability covers **metrics and logs** (traces are a later concern). Both the
  **emission transport** and the concrete backend behind it (a scrape target, a log store) are
  deployment bindings the core is unaware of; which transport is the default is a realization decision
  (`phillipgreenii-nix-agent-support · packages/pg-router/docs/decisions · DEC-OBS-1`).
- A sink **declares which mode it uses and which subset of the metric catalog it handles**:
  - **pull** — the sink reads current values from the core on its own schedule, over `read`
    (shown below);
  - **push** — the core sends the named metric updates to the sink as they change.
- **This declaration is configuration**, resolved before the sink ever calls the common manager
  contract's `register` — the same way a source's declared event types are the source's own
  configuration rather than a field on any registration message. `register`'s request is one
  shape common to every kind (`{ schemaVersion, id, kind, self }`, above); it is what makes a
  sink's callback reachable, not where its mode or subset travel. Which mode and which catalog
  subset apply to a given registered id is looked up from that sink's own configured entry.
- The sink's own external surface (e.g. serving a scrape endpoint, writing a dashboard feed) is
  entirely the sink's concern and invisible to the core.

```mermaid
sequenceDiagram
    participant Core as core
    participant M as monitoring sink (INTF-MON)
    Note over Core,M: pull (sink-initiated, on its own schedule)
    M->>Core: read { schemaVersion, id, metrics: [names] }
    Core-->>M: { id, values: [ { name, value, labels } ] }
    Note over Core,M: push (core-initiated, on change)
    Core->>M: update { schemaVersion, id, name, value, labels }
    M-->>Core: { id, accepted }
```

## `INTF-STORE` — storage <!-- uuid: aa658dfb-7631-4f16-87aa-6c17d9abc097 -->

- **Counterparty:** `ACTOR-STO`, an optional pluggable storage. **Initiator:** core.
  **Multiplicity:** optional; a **default in-memory** store applies when none is configured.
- **Purpose:** a general **key/value scratch for core state** — **explicitly not event delivery**.
- **Operations:** `get(key) → value?`, `put(key, value)`, `delete(key)`; `key` is a string, `value`
  is a JSON string; each request/reply carries `schemaVersion`. The operation set is identical
  whether the backing is in-memory, local, or remote — the core codes to the interface, never the
  backing.
- **Guarantees.** Best-effort like any participant: the core MUST function if storage is absent or
  down, and MUST NOT rely on it to back any delivery guarantee. The default store's contents do not
  survive a restart.

```mermaid
sequenceDiagram
    participant Core as core
    participant S as storage (INTF-STORE)
    Core->>S: put { schemaVersion, id, key, value }
    S-->>Core: { id, ok: true }
    Core->>S: get { schemaVersion, id, key }
    S-->>Core: { id, value }   (or { id, value: null } when absent)
```

## `INTF-CLI` — operator commands (and the manager callbacks) <!-- uuid: 746dd5a6-34c4-4294-b727-e442c2afa723 -->

- **Counterparty:** `ACTOR-OP`, the operator — an **actor**, not an implementer, which is what makes
  this the set's one **driving port**: nobody on the far side implements a contract, so there is no
  conformance suite here and every obligation below is the **core's own**. **Initiator:** operator.
  The same binary **also** carries the **manager→core callback** `ingest-event`; it belongs to
  `INTF-SOURCE`'s manager-initiated direction and is invoked through the callback the core hands out,
  not by the operator.
- **What the operator can do.** The boundary offers exactly these affordances: run the core in its
  **long-running** mode or its **drain-and-exit** mode (`INV-LIFE-1`); **set and clear levels** — pause
  and resume the pool via the `router` resource, or set and clear the level of any other resource — a
  global **level** that halts the registrations that require it while accepted work finishes and
  expiry continues (`INV-LIFE-2`); **smoke-test one handler**
  against one explicitly named event, and **smoke-test one pull source's query** once and
  **read-only**, both under a **test-mode signal** so the participant knows a test is in flight and
  neither running any discovery of its own; **inject** an operator-supplied event into the live core;
  **inspect** a running core for its resolved configuration, its live **deliveries** and its per-`type`
  queue depths — and, as a **MAY** rather than a fourth obligation, for **which configured bindings
  have matched no event this run**, the one signal available against a mistyped narrowing payload path
  while `OQ-EVT-CATALOG` stands (`INV-DISP-1`, `USECASE-DEBUG-RUN`); **resolve** the
  configuration, both as authored and as built-in defaults; and **check** the configuration and
  **diagnose** a running system on demand (`config check` and `doctor`, below). The
  concrete command surface that spells these is a realization decision
  (`phillipgreenii-nix-agent-support · packages/pg-router/docs/decisions · DEC-CLI-2`). _"role"_ is the
  operator-facing name for a configured **event handler** (its concrete kind); the core dispatches it
  as a **handler session**. _"query"_ names one pull **event source**'s query.
- **`tui` is not a sixth affordance:** it is the **continuous-interactive** realization of exactly
  two already named above — **inspect** and **pause/resume** — run together in one polling view
  (concrete spelling: `phillipgreenii-nix-agent-support · packages/pg-router/docs/decisions ·
DEC-CLI-2`).
- **Operator push-inject.** The **push-inject** affordance is the **operator-facing front door to the
  push-ingest path**: it performs the **same core-side enqueue** as the `ingest-event` manager
  callback, but is **operator-initiated** (not invoked through a core-issued callback). The injected
  event is durable via the queue and delivered at-least-once and deduped like any push event
  (`INV-EVT-*`); no new delivery semantics. It is **distinct from** `ingest-event` (a manager→core
  callback) and from the one-shot handler smoke test, which tears down.
- **Operator pause/resume and levels.** `pause` / `resume` set or clear the `router` resource's
  `PAUSED` **level** (`INV-LIFE-2`, `INV-LVL-5`), recording the operator as its owner; a bare `resume`
  clears only the `router` operator record, and clearing **every** operator level requires an
  explicit `resume --all`, so a level another system owns is never cleared by accident.
  `level set <resource> <LEVEL>` (with a duration or `--until-cleared`), `level clear <resource>`,
  `level refresh [resource...]` and `level list` do the same for any resource (`INV-SEN-6`,
  `INV-SEN-7`), `explain <role>` prints the current admission decision of one registration, and
  `doctor --clauses` prints which registrations the current readings pause and why. A level is a
  record in the core's durable log, so these commands are ordinary socket clients: they **MUST fail
  with a "no running core" error** (non-zero exit) when none is reachable, exactly like every other
  operator command. A sensor pushes a level over the same socket (level ingest, `INV-LVL-3`); there
  is no separate file-based path. (Concrete spelling:
  `phillipgreenii-nix-agent-support · packages/pg-router/docs/decisions · DEC-CLI-2`.)
- **Operator log compaction.** The durable queue log accumulates history a restart never needs
  (every evicted event leaves its records behind). The core compacts it itself — at startup, and
  when it outgrows a configured size — and the operator **MAY** also ask for it, or ask what it
  would do: **`log compact`** compacts the log down to live state now, and **`log compact
--dry-run`** reports what that would do (size and record counts before and after, events kept
  versus dropped, levels kept, the share of the configured maximum afterwards, and whether a real
  run would be refused) **without changing anything**. Compaction **MUST NOT** change what a
  restart rebuilds: the retained events and their order, who accepted them, the current levels.
  Against a running core the request goes to that core, which does the work; with none running the
  command compacts the log itself. The log has **one owner at a time**: a second process **MUST NOT**
  open it while another holds it — a second start, or an offline `log compact` beside a live core,
  is refused with a clear message rather than allowed to rewrite the log under its owner (which
  would silently lose every later record). A compaction that finds the log already holds live state
  only changes nothing and says so. Inspection reports the most recent compaction (when, what
  started it, what it reclaimed). Output is a human summary or, with `--json`, one object; the
  exit code is `0` on success (including "nothing to do"), `1` on a refusal or failure, `2` on a
  usage error. `log compact` reclaims dead history only — it never discards a queued event. (Concrete
  spelling: `phillipgreenii-nix-agent-support · packages/pg-router/docs/decisions · DEC-EVENT-4`.)
- **Operator dispatch history.** The operator **MAY** read what the router dispatched without a
  core (`INV-OBS-5`): **`dispatches`** lists the dispatch records the router retains, filtered by
  role (repeatable), by a time window (`--since`, `--until`, each a duration back from now or an
  instant) and by outcome (`ok`, `retried` for a failed attempt handed back for a re-run, `failed`
  for a failed attempt with none left), and **`dispatches --summary`** reports per role the number of
  dispatches, the errors by failure class, the re-runs and the count of each result verb the handlers
  reported. Both read the retained rotations of the log, never contact or start a core, and print a
  human listing or, with `--json`, one object. The exit code is `0` on success (including no
  records), `2` on a usage error and `3` when the log cannot be read. (Concrete spelling:
  `phillipgreenii-nix-agent-support · packages/pg-router/docs/decisions · DEC-CLI-2`.)
- **Test-mode signal.** The signal "What the operator can do" names above is **advisory only**: it
  tells a participant that _a test is in flight_, and the participant **MAY** use it to alter its
  own side-effectful behavior for the duration (e.g. skip a real write) — the core neither requires
  nor inspects how, or whether, a participant responds to it. Its concrete spelling (an
  environment variable, and its name) is a realization decision, not restated here:
  `phillipgreenii-nix-agent-support · packages/pg-router/docs/decisions · DEC-CLI-2`.
- **The command and the environment caveat.** Resolving the configuration (`config --show`, and its
  machine-readable form `config --show --json`) **MUST** print each `[[query]]`'s **command**
  (`INV-ROLE-4`), so an operator reads what a producer will run
  without reconstructing it. A **role's** command follows when the handler split lands, since a
  role's command lives with its adapter. **Caveat:** the one-event
  handler smoke test (`run-role`) runs under the **operator's own shell environment**, not the
  daemon's. The payload's own environment is the base environment either way (`INV-ENV-2`), but the
  handler's and the router's own process still read the operator's shell, so a smoke test that
  passes there does not prove the daemon's own environment. (Concrete spelling:
  `phillipgreenii-nix-agent-support · packages/pg-router/docs/decisions · DEC-CLI-2`.)
- **`config check` and `doctor`.** **`config check`** runs, on demand, the checks the core runs
  at startup (`INV-WORKFLOW-1`): the six pre-runtime conditions, and the role validation
  (`INV-ROLE-5`) through each enabled role's adapter, and reports every problem with its
  reason, so a configuration is judged without starting the daemon. **`doctor`** runs `config
check` and adds **quick probes** of the system as it stands: the state directory is writable,
  the core's socket is reachable, which levels are held, which roles are **unavailable** and why,
  each role's **progress** (`INV-OBS-3`) and the result of each handler's own `validate`
  (`INTF-HANDLER`). A handler without `validate` is reported **not supported**, and one that does
  not answer within a short timeout is reported as not answering, so a hung handler never hangs
  the report. **`doctor`** also gives a **warning** verdict, which never changes its exit code, when
  it loaded **no config file** (the line names the path it looked at and `PG_ROUTER_CONFIG`; the
  validate probe then says it validated nothing) and when the running core's **enabled roles differ**
  from the loaded config's (the line names the roles on each side and says to run with the core's
  environment), so a run without the core's environment never reads as a clean pass. Both only read
  and change nothing. (Concrete spelling:
  `phillipgreenii-nix-agent-support · packages/pg-router/docs/decisions · DEC-CLI-2`.)
  For each **calendar query** (`INV-EVT-6`) `config check` also prints its **resolved schedule** (the
  weekdays, the time and the zone) and its **next fire**; a calendar configuration whose schedule
  cannot be evaluated, or that names a fixed offset, fails the check.
- **Calendar queries in `status`, and the query smoke test.** `status` shows **one line per calendar
  query**: its schedule, its zone, the last handled slot with its outcome and reason, and its next fire
  (`INV-OBS-1`, `INV-EVT-7`). The **query smoke test** (`run-query query:<name>`) prints the smoke tick
  **including its metadata** (in the text and the machine-readable form), a line saying the smoke
  tick's slot is **now**, and the **next three fire times**; it enqueues nothing and writes no state.
- **Run-scoped selectors.** The operator MAY restrict the **active** set of sources and handlers for a
  single run — as an allow-list, a deny-list, or both — **without editing the configuration**
  (`STORY-OP-3`). The restriction scopes which participants that run activates and which a smoke test
  may reach, and it **MUST NOT** outlive the run it was given for; the configuration itself is left
  untouched, which is what makes "isolate or pause part of the system" a reversible act.
- **Locating the core.** When the CLI cannot reach a **running** core it **MUST fail with a "no
  running core" error** and a **non-zero exit code**; it **MUST NOT start one**. Locating means being
  able to **reach** a core, not merely finding a trace that one once existed — a trace left behind by a
  core that has died is the same outcome as no trace at all. This holds on every locate path: the
  manager callbacks and the operator commands alike, **including** pause/resume and the level commands
  ("Operator pause/resume and levels" above)
  (`phillipgreenii-nix-agent-support · packages/pg-router/docs/decisions · DEC-WIRE-2`).
- **Protocol-level failure.** A **socket verb** — any message that reaches the core over its held
  socket connection, an operator command or a manager callback alike — MAY fail at the **protocol**
  level before the verb's own reply schema could even be composed: an unsupported `schemaVersion`, a
  request too malformed to answer with that verb's own shape, or any other rejection short of
  attempting the requested operation. The core reports that failure through a fixed **failure
  envelope** — `{ schemaVersion, error }` — carried **instead of** the verb's own reply, never
  alongside it: the envelope and every verb's own reply schema are **disjoint** shapes on the wire, so
  a reply is always exactly one or the other, never both. A client **MUST discriminate on the presence
  of `error` before attempting to validate the reply against the verb's own reply schema** — skip that
  check and every one of these protocol failures reads as a malformed reply instead of the failure it
  is. Recorded as a wire-level decision
  (`phillipgreenii-nix-agent-support · packages/pg-router/docs/decisions · DEC-WIRE-2`).
- **Output.** Every operator command emits **human-readable text by default** and a
  **machine-readable form on request**, so an operator and a script read the same state without a
  second surface. A **usage** error is distinct from a **runtime** error: on the default CLI transport
  a usage error exits `2` and an unexpected one exits `1`, under the **one** convention every
  subcommand follows — the callback subcommands included, because `busy` no longer occupies `2`
  (the common contract above,
  `phillipgreenii-nix-agent-support · packages/pg-router/docs/decisions · DEC-WIRE-1`).

### The manager→core callback

There are exactly **two** callback targets: the core takes **event ingest** and **self-status** back
over the callback channel, and nothing else. In particular a handler pushes back **no run status at
all** — the core's delivery responsibility ends at acceptance (`INV-EVT-1`, `INV-FAIL-1`), so there is
nothing for it to report about one dispatched item. Self-status is different: it reports on the
**participant itself**, not on any item, and every kind gets that callback (the common contract
above, "Self-status"). The callback the core hands out arrives ready to run, already addressed and
authenticated; a manager appends its own arguments (the common contract above).

**`ingest-event`** — a **push source**, or a **deferred pull** reply, delivers **one or more** events
under one tracking id. The reply reports how many the core **accepted** and lists the ones it
**rejected**, each with a reason.

`accepted` counts the events the core **took**, which is broader than "freshly appended": a
still-retained **duplicate** `id` is accepted too, because de-duplication is the core doing its job
(`INV-EVT-3`). The reply carries **no field** separating a fresh append from an absorbed re-emit, so
`accepted` is not a fresh-append count and a caller cannot distinguish the two over this interface.

An event whose `type` **no configured binding declares** is **rejected**, not accepted: it never
enters the queue and it is named in `rejected` with a reason, because a `type` unknown to the
configuration is an error rather than a silent drop (`INV-DISP-3`) — and the same condition already
blocks startup at **pre-runtime validation** (`USECASE-VALIDATE-CONFIG`). An event whose binding **is**
declared but merely **disabled for this run** by a **run-scoped selector** is the other case: it **is**
counted as accepted and enqueued, offered to nobody, then left to **expire unconsumed**, and
visibility there comes from the drop being **counted in the metric catalog** `INTF-MON` carries
(`INV-OBS-1`). The `rejected` list therefore carries **malformed** events — bad schema, or a missing
required field — and events whose `type` is **unknown to the configuration**, each with a reason.

The `rejected` list also carries, never silently, the events the core **refused because its durable
queue is full or cannot be written** (`INV-EVT-1`'s one sanctioned ingest refusal): the reason
begins with the fixed prefix **`log_full:`** (the queue is at its configured maximum size) or
**`log_unwritable:`** (the core could not write it), says the event was **not** queued, and says
retrying later is safe — delivery is idempotent (`INV-EVT-2`). Nothing else in the reply separates a
retry-later refusal from a permanent one, so **the prefix is the contract**: the exit code stays `1`
and the reply shape is unchanged. A still-retained duplicate `id` is **not** refused at the limit —
it writes nothing and is accepted as ever (`INV-EVT-3`).

**`self-status`** — any registered participant, of any kind, pushes a report about **itself** —
`healthy` / `degraded` / `unavailable` — under one tracking id, naming its own registered id. The
reply reports whether the core **accepted** the push. Unlike `ingest-event`'s tracking id (which a
push source mints itself and the core never needs to have issued), the named participant id **MUST**
resolve to a registration the core currently holds: self-status describes an existing participant
rather than minting one, so a push naming an id the core does not recognize (never registered, or
already deregistered) is an error — not the "unknown tracking id ⇒ acknowledged and ignored" no-op
"Event delivery" (above) states, which governs a **correlated** reply to an earlier core-issued call
rather than a self-report's own identity claim.

**Inspecting a running core is read-only.** Three readings were this contract's original closed
**MUST** set — **deliveries**, **queue depths**, and **resolved configuration** — and this section
has since **widened** that set, never narrowing or removing any of the three; a field discovered
after this widening is itself an additive schema change requiring the same explicit operator note
this widening carries. **Deliveries** are **delivery
provenance** — which event the core handed to which handler, keyed by that dispatch's tracking id —
and the core legitimately knows it, because it already marks acceptance per `(event, handler)`
(`INV-EVT-1`). It is **not** a window into a handler session, so it carries no per-run progress:
that is the accepting handler's own, on the handler's own surface. The **queue depths** are the
per-`type` depth `INV-OBS-1` obliges, and the **resolved configuration** is pg-router's own
source/handler count, together with an **opaque, per-participant-kind breakdown** whose shape is
role/kind-specific and deliberately not enumerated here — each kind's own fields are optional and
MAY narrow as extraction proceeds, without this contract itself changing shape.

Inspection's **MUST** set has widened to also offer:

- The core's own **identity and lifecycle facts**: its own lifecycle **state** (the state diagram
  above), its run **mode** (**long-running** or **drain-and-exit**, `INV-LIFE-1`), its **build
  version**, its process id, when it **started**, and its resolved **configuration path**. Carrying
  **mode** alongside **state** is what makes `INV-LIFE-1`'s two run modes — and a non-started,
  non-failing lifecycle state such as a drain-and-exit run winding toward exit — observable from
  outside the process, rather than indistinguishable from a poll failure (see the glossary's
  **quiescing** entry).
- Every **resource**: its level, the source of that level (sensor, operator or grace fallback), its
  owner, its age, when an override was **set** and its **lease remaining** (or that it has none),
  plus the instant the rest of this reading is current **as of**; and every registration **paused
  by levels** with the clauses that pause it. An empty paused list means nothing is held. Together
  with the lifecycle facts above, these are what lets inspection **distinguish** _paused by levels_
  (some requirement unmet) from _quiescent_ (nothing unsettled remains in flight) —
  the distinction `INV-LIFE-2` already requires of inspection.
- Every configured **listener**'s own role, its binds, **enabled** and **excluded** as two
  **independent** booleans computed over the **full configured participant set** — before any
  **run-scoped selector** (`STORY-OP-3`) narrows it, never from the already-filtered active set,
  which is what makes a selector-excluded participant observable at all — its delivered count, its
  declined count, and its backoff state (or absent, when none is running). The declined count is
  now also offered broken down by reason — a pre-accept **busy** decline, an **unavailable**
  self-report, or an **other** bucket that also absorbs any non-canonical override string a handler
  supplies in place of a reason (a `DeclineDetail` override) — and the three always sum to the flat
  declined count, so the breakdown decodes the same figure rather than counting a second, divergent
  one. A **resource-limit** hard-stop is never part of this count at all: it is a post-accept class
  the core already treats as an accept, not a decline ("Failure class" above). See the glossary's
  **excluded** vs **disabled** entry for the distinction the two booleans draw.
- Every configured **listener**'s own **handler-failure** count (`HandlerFailureObserver`): a
  genuine business-logic rejection the handler itself reports, tracked per listener and rendered on
  the `tui` subcommand's Listeners display as its own `FAIL` column — kept separate from both the
  declined-count breakdown above and a **dispatch failure** (the core's own inability to hand the
  event over at all); the three are counted independently and never folded into one another.
- Every configured **source**'s own name and type, the same independent enabled/excluded booleans
  over the same full configured set, its mode (**pull** or **push**), its last tick, and its failure
  state (or absent). A source's staleness/health reading is judged against **that source's own**
  resolved expected interval — an explicit `expected_interval` override, or a `kind: "period"`
  query's own resolved trigger interval — **never** the pool's own tick cadence applied uniformly to
  every source, which is the behavior this corrects. A source whose interval cannot be resolved this
  way reads **N/A**, distinct from **stale**; a source that has never ticked (`LastTick` unset) reads
  **idle**, which outranks both — `idle > N/A > stale/ok`.
- The core's own **delivery-side counters**, per `type` — the unconsumed-expired count, the
  unknown-type-rejected count, and the deduped count — the same members `INTF-MON`'s metric catalog
  declares (`INV-OBS-1`); inspection offers them as a **point-in-time reading of the same facts** the
  catalog exposes continuously, never a second, divergently-counted set, and this widening adds
  **no** member to that catalog.
- The **registry**: every registered participant's own id, kind, lifecycle state, last self-reported
  status, and when it registered and was last updated — the same registry the common manager
  contract's "Registry & lifecycle" describes above, now readable through inspection; usually empty,
  since production participants do not yet self-report through it.
- **Dispatch concurrency** — how many delivery sessions are currently in a handler's custody
  (**busy**) against how many listeners are currently registered to receive one (**total**): the
  real-time fan-out signal a bounded-concurrency dispatch pass makes meaningful, once a single pass
  may hold more than one session in custody at a time (a pass that offers one listener at a time,
  synchronously, legitimately saturates busy at 0 or 1). This is distinct from the **queue depths**
  reading above, which counts undelivered work rather than work currently in a handler's custody,
  and from the pinned TUI banner's own, unchanged **"N in flight"** wording. This reading is itself
  an additive schema change discovered **after** the widening above, and carries the explicit
  operator note this section's own rule requires: **operator-approved** as part of
  `phillipgreenii-nix-agent-support` bead `pg2-3brwx.5` (2026-09-16).
- The **event-log size-limit state** (`INV-EVT-1`): the durable queue's current size, its configured
  maximum and the percentage used; the single most severe **state** — `ok`, `emitters_halted`
  (past the soft threshold, polled emitters not being polled), `log_full` (at the maximum, new
  events refused) or `log_unwritable` (the queue cannot be written, new events refused) — whether
  polled emitters are halted; and how many events have been refused so far, by reason. Because the
  soft step is **not** a level, no level line says it is in force: inspection (and the
  `tui` subcommand) **MUST** say plainly what is **halted** (polled command-source emitters; and,
  at `log_full` / `log_unwritable`, every new event), what **still runs** (listener dispatch and the
  drain; the timer emitter and pushed events until the maximum), why, and the operator's remedies.
  This reading adds a metric for the state but no member to `INTF-MON`'s catalog (then ten members; the per-source liveness gauges of `DEC-OBS-4` later made it twelve and its host-sleep amendment's last-success age gauge thirteen, before `DEC-OBS-8` and `DEC-OBS-9` added their own), and is
  itself an additive schema change discovered **after** the widening above, carrying the explicit
  operator note this section's own rule requires: **operator-approved** as part of
  `phillipgreenii-nix-agent-support` bead `pg2-5d3ui` (2026-10-02).
- **Per-participant recent history and in-flight status** (`INV-OBS-2`): drilling into ONE
  configured listener or source, rather than reading the pool-wide readings above, offers that
  participant's own bounded window of recent delivery/fetch attempts (a timestamp and an outcome
  each) and whether it currently has an attempt in flight — naming the event type where available
  for a listener, though not for a source (a pull source's own pass may emit several event types,
  so no single one is named). This is **inspection only** (`INV-OBS-2`'s own clause): it adds no
  member to the metric catalog and no new participant obligation. This reading is itself an
  additive schema change discovered **after** the widenings above, and carries the explicit
  operator note this section's own rule requires: **operator-approved** as part of
  `phillipgreenii-nix-agent-support` bead `pg2-ugcrb` (2026-09-23).
- **Busy roles and sources** (`INV-OBS-3`, `INTF-MON`'s **busy** gauge): the `status` reply marks
  each role and each source **busy** or not and names the busy ones in one top-level `busy` object (a
  list of roles and a list of sources), the text form lists them in a **BUSY** section with what makes
  each busy, and the TUI shows the same state beside each role's and source's health. The state is
  the core's own (an offer or fetch in flight, or busy declines since a role's last progress, by the
  decline kind), so the three places cannot disagree. This is **inspection only**: it adds no new
  participant obligation. This reading is itself an additive schema change, **operator-approved**
  as part of `phillipgreenii-nix-agent-support` bead `pg2-8ij5o` (operator ruling 30 of docket
  `pg2-12gr4`, 2026-10-21).
- **Gated roles and sources** (`INV-OBS-4`): the `status` reply marks each **source** that a level
  requirement holds, as it already does for each role (a role's holds are its paused-role entry and
  its registration's requires clauses). A source carries the failing requirement clauses that hold
  it, each with the resource, the level or the reason it is unknown or stale, and the owner and
  start time where known; a source with none is not gated. A source is gated only while **every**
  enabled consumer of it is held, the same rule that stops it being polled. The TUI shows a **gated** marker beside each
  listener's and source's health (ranked above cooling and `ok`, and kept as a trailing tag when a
  participant is also disabled, excluded or unavailable), a **Gates** summary of every resource now
  holding anything, and, on the detail page of one participant, each requirement that applies to
  it with its verdict. This is **inspection only**: it adds no new participant obligation. This
  reading is itself an additive schema change, **operator-approved** (Phillip, 2026-12-16).
- **The TUI is organised in tabs.** Its screen is split into three tabs, **Overview** (the header,
  attention and error lines, the **Gates** summary, queues and activity), **Listeners** and
  **Sources**; the last two each give their one table the whole body. The operator switches tabs
  by number or by stepping, selects a row with a row cursor, and opens that row's detail page; the
  tab is unchanged on return. Within a screen, the **focused** pane has priority for space: when
  space runs short, unfocused panes shrink or drop **before** the focused pane does, and the
  focused pane is never shown shorter than an unfocused one that holds no more rows than it does.
  The Queues and Activity panes say dispatch is **halted** only while **every** role that could
  dispatch (enabled and not excluded) is held by a gate; one held role among others leaves them
  showing, and its own row carries the gated marker.

A **fourth** reading beyond this now-wider **MUST** set is still a **MAY**: a core **MAY** also
report **which configured bindings have matched no event this run**, which is a debugging
convenience against a path no config-time check can validate today — and, like the MUSTs above, it
is core-side routing knowledge rather than a window into any handler (`INV-DISP-1`,
`OQ-EVT-CATALOG`, `USECASE-DEBUG-RUN`).

**Deliveries, watched over time, are a bounded activity ring.** A one-shot snapshot is enough for a
single `status` call, but a client that keeps watching — the `tui` subcommand's basis, above — needs
to ask for only what is **new** since it last looked, not re-read the whole snapshot each time.
The same delivery-provenance content above is therefore also offered as a **bounded,
metadata-only** ring: a request names a **since** cursor (absent or empty on a client's first
call) and gets back only the entries newer than it, together with a **dropped** count — entries the
bounded ring evicted before this client's cursor caught up to them, so a gap is visible rather than
silent — and an **epoch**, bumped whenever the ring itself is reset (a core restart chief among
causes), so a cursor minted against a prior epoch is recognized as stale rather than silently
misread against the wrong generation. The ring carries **no more** than the flat form does — the
same per-dispatch provenance, still no window into a handler session — so this is a **delivery
mechanism** for the existing MUST, not a fourth thing the core must offer.

```mermaid
sequenceDiagram
    actor Op as operator
    participant Core as core
    participant Src as event source
    participant H as event handler
    Op->>Core: run in drain-and-exit mode
    activate Core
    Core->>Src: query { id, callback }
    Src-->>Core: { id, events: [Event] }
    Core->>H: offer { id, event }
    H-->>Core: { id, deferred: true }  (accept = ack, nothing further owed)
    Note over Core: queue drained and no offer outstanding → exit (INV-LIFE-1)
    Core-->>Op: success
    deactivate Core
```

## Configuration (an interface the operator authors)

The **configuration structure** is itself a first-class interface — the operator authors it, and
the CLI resolves it on request. It declares: the participants (each with its command, mode and
— for a monitoring sink — its selected metrics); the sources, each as **one invocation** plus the
event types it emits and, for a pull source, its query trigger — never a per-tool source kind
(`GOAL-MIN-1`); the handlers and their event-type **bindings** (including any **payload path a
binding names** for narrowing); and the workflow wiring the core validates (`INV-WORKFLOW-1`). Expiry is **not** declared here — it
rides on each event as `at` / `expiresAt` (`INV-EVT-1`, `INV-EVT-4`). The **run-scoped selectors**
above restrict the _active_ subset of this config per run without editing it.

A **role** declares, beside its bindings, the **command of the adapter** that runs it, an opaque
**configuration table** and an optional **survives-shutdown** property (`INV-ROLE-1` to
`INV-ROLE-4`); a **query** declares its command. **Neither a role nor a query declares a prefix list
or any other way to run its command**: whatever a command begins with is part of the command, which
is opaque to the core (`INV-ROLE-4`). The core reads those keys strictly and passes the table through
unread (`INV-ROLE-2`). The inspection and smoke-test commands (`INTF-CLI`) resolve a role's adapter
the same way the running core does, and show each role's resolved adapter command, survives-shutdown
property and the table exactly as it is sent, plus each `[[query]]`'s command, so what a role will run is readable without reading the adapter's own files
(`phillipgreenii-nix-agent-support · packages/pg-router/docs/decisions · DEC-ROLE-1`).

**The base environment in the configuration.** A `[[query]]` producer always starts from the base
environment (`INV-ENV-2`, `INV-ENV-4`), plus the names its optional `env_allow` list adds; there is no
switch, and the key `strict_base_env` is no longer accepted (an unknown `[[query]]` key refuses to
load). A role's payload starts from the base environment the same way, under its adapter's own
rules.

**Timer queries: metadata and the calendar trigger.** A `[[query]]` of `type = "timer"` MAY carry
**`metadata`**, a table of string keys to string values, at most 16 keys; it is copied unchanged into
every item the timer emits, and `metadata = {}` equals absent (`INV-EVT-5`). `metadata` is supported
only on timer queries, a value that is not a string is refused naming the key and the type found, and
the keys `scheduled_for` and `on_missed` are reserved because the core sets them itself. A timer's
`[query.trigger]` of `kind = "calendar"` (`INV-EVT-6`, `INV-EVT-7`) takes these keys:

- **`at`** — required; 24-hour `HH:MM`, exactly two digits each (`03:30:00`, `24:00` and `9:5` are refused).
- **`days`** — optional list of the lowercase three-letter weekdays `mon tue wed thu fri sat sun`;
  absent means every day; an empty list, an unknown weekday or a repeated weekday is refused.
- **`tz`** — optional IANA zone name; absent means the host zone read once at process start. A fixed
  offset (`+02:00`), the empty string, `Local` and a path-like string are refused, because a fixed
  offset cannot follow daylight saving.
- **`on_missed`** — required, no default: `run-now` (one catch-up tick when the router was not running
  or the host was asleep at the slot) or `next-slot` (wait for the following slot).
- **`expires_in`** — optional duration greater than 0; absent means the tick expires at the next slot.

The keys `every` and `at` (and `every` and `days`) are mutually exclusive: `every` belongs to
`kind = "period"` and `at` to `kind = "calendar"`; `at`, `days`, `tz`, `on_missed` and `expires_in` are
valid only for `kind = "calendar"`; a calendar trigger requires `type = "timer"`; an unknown `kind` is
refused listing period, threshold, manual and calendar. Every mistake fails `config check` (one line
per problem, each prefixed with the query's index and name) and the run refuses to start; none is
discovered at fire time (`INV-EVT-6`, `INV-WORKFLOW-1`). A calendar tick carries the declared metadata
plus `scheduled_for` and `on_missed` (`INV-EVT-5`).

The **full configuration schema** is not yet pinned; it is tracked as an open question
(`OQ-CONFIG`), with pg-router's existing TOML as prior art.

## Notes / forward references

- **Inter-consistency (method `INV-18`) binds here in its _implementer_ form.** Every counterparty
  above is either a pluggable implementation with no behavior-docs set of its own or a downstream
  deployment set that **implements** these interfaces. In both cases
  agreement is reconciled by the **conformance suite** (`INV-INTF-2`) each implementation runs, not
  by a verbatim peer cross-check: an implementer **cites** this contract and states only its own
  side, and a counterparty with no set leans on the same suite as its sole reconciliation. Each
  interface here **is** the authoritative contract its implementations adhere to.
- **Open questions** (tracked in [journeys](journeys.md)): `OQ-CONFIG` (the full configuration
  schema) and `OQ-EVT-CATALOG` (a declared per-`type` payload shape — what a binding's narrowing path
  would be validated against at config time, and what would make two sources' events on one `type`
  comparable at all). Pre-runtime validation of the wiring is **not** among them — it is settled and
  stated as a rule (`INV-WORKFLOW-1`, `USECASE-VALIDATE-CONFIG`).
