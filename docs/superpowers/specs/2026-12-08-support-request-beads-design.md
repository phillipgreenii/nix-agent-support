# Support-request beads: a stop on a work bead becomes its own blocking bead

**Status**: Draft, awaiting operator approval
**Date**: 2026-12-08
**Scope**: the beads lifecycle rules, the drain skills, the escalation triager, one new helper command, a first part of the connector's dependency capability, and a one-time conversion of existing beads

The key words MUST, MUST NOT, SHOULD, SHOULD NOT and MAY are to be read as in RFC 2119.

## Intent

Today, when an agent cannot finish a bead, the reason lands on that bead. The agent writes a
`stuck:` comment, adds the `escalated` label and releases the claim; the triager answers in another
comment or hands the bead to the operator, which adds `human` and `attention`. Two problems follow.

- **The work bead stops describing the work.** After a few rounds it holds the original intent, the
  questions, the answers and the escalation history, mixed together.
- **The operator must read the whole work bead to answer one question.** The bead also looks blocked
  on the operator when only a single question is open.

This design moves every stop off the work bead. An agent that cannot continue files one
**support-request** bead per thing it needs, each blocking the work bead, and releases the work bead
with no label. Whoever responds closes the support-request with the response. The next agent to claim
the work bead folds the responses in and continues.

## Terms

| Term            | Meaning                                                                                                |
| --------------- | ------------------------------------------------------------------------------------------------------ |
| Work bead       | The bead an agent was working when it had to stop                                                      |
| Support-request | A bead of the new type `support-request` that blocks a work bead (or another support-request)          |
| Kind            | What the filer needs: `question`, `action` or `fault`                                                  |
| Filer           | The agent (or responder) that files a support-request                                                  |
| Responder       | Whoever resolves it: another agent, the escalation triager, or the operator                            |
| Rung            | Where a support-request waits: no label (any agent), `escalated` (the triager), `human` (the operator) |

The kind is stated from the filer's point of view. It says what the filer needs, not who responds.

## Goals

- A work bead MUST keep its original intent and MUST NOT carry `escalated`, `human` or `attention`
  because an agent got stuck on it.
- A support-request MUST be answerable from its own text, without opening the work bead.
- Each support-request MUST hold exactly one question, action or fault.
- An agent MUST be able to find a work bead's support-requests, and the responses it has not yet
  folded in, with one query.
- An agent MUST NOT file the same request twice unless the context has changed.

## Non-goals

- An operator command-line tool and an operator web page for reviewing support-requests. Each is a
  follow-up bead with its own planning. This design only has to leave room for them (see
  "Room for the operator interfaces").
- Aligning the router's drain role with the `/drain-beads` command. The router role claims only
  beads labeled as having acceptance criteria, so it will not claim an unlabeled support-request;
  `/drain-beads` will. That gap stays as it is: `/drain-beads` is run regularly, so an unlabeled
  request does not wait long (operator, 2026-12-08), and no staleness guard is added for it. Bead
  grooming MUST skip the type, so a request never gains the acceptance-criteria label that would
  hand it to the router as work.
- The rest of the connector's dependency capability. This design builds only the part it needs
  (see "The connector's dependency write"); the remainder is a follow-up bead with its own
  planning.
- Changing post-deploy verification beads, handoff beads or alert beads. None of them is a stop on
  a work bead.
- Stops that router code writes onto a work bead with no agent involved. The operator ruled
  (2026-12-08) that these MUST move to the same model, as a separate follow-up bead. They are: a
  budget stop that reaches its threshold (`escalated`, or `human` and `attention` for a triage
  role); a session that died or failed; a second consecutive stall on input; a second consecutive
  unclaimed end; a second consecutive eviction (each `human`); and the split role's "cannot be
  split" outcome (`human` and `attention`). Until that bead lands, the triager and the operator
  still receive these as labeled work beads, and the paths that handle a labeled work bead MUST
  stay.

## Anti-goals

- A support-request that needs the work bead open to make sense. That recreates the problem.
- A second place where the same state is stored as a label somebody must remember to remove.
  Readiness MUST stay derived from the dependency graph.
- A conversion that loses or rewrites history. Existing comments stay where they are.

## Constraints found in the current system

1. **A parent blocked by its own child deadlocks.** bd hides the children of a blocked parent, so a
   support-request MUST be joined to its work bead by a plain `blocks` edge and MUST NOT be its
   parent-child child. The blocker-modeling rules already say this for landing beads.
2. **Edges before release.** `bd dep add` and `bd update` are separate commands. Every blocking edge
   MUST exist before the work bead's claim is released, or a peer can claim a bead that is blocked.
3. **bd cannot filter on a missing metadata key.** It has `--metadata-field key=value` and
   `--has-metadata-key` only. "Not yet folded in" MUST therefore be a stored value.
4. **A custom type is a per-tracker config row.** Nothing in nix provisions it, and
   `bd config set types.custom` replaces the whole list. Today registering a type is a manual
   step in every tracker, following `docs/runbooks/beads-custom-issue-types.md`; this design adds a
   declarative path (see "Declaring custom types").
5. **The triager reaches beads through the connector, not `bd`.** Whatever the triager must do to a
   support-request has to work through that path, as `hand-to-human --backend` does today. The
   connector can read a bead's dependencies and cannot write one, and it can clear a deferral and
   cannot set one, so two responder verbs (ask for context, not now) have no connector path today.
6. **The pool handler's completion check treats an open, unassigned bead carrying `escalated` as the
   worker's own release.** After this change a worker releases the work bead with no label and an
   open support-request blocking it. The check MUST accept that as a legitimate release. The
   triage roles' completion check has the matching gap: a triager that asks for context leaves its
   support-request open and blocked, and one that answers "not now" leaves it deferred. Each MUST
   count as a finished dispatch, or the handler reads the session's end as a death.
7. **Claims in the operator's name are refused.** An operator response MUST NOT need a claim; closing
   a support-request is enough.
8. **This repository is public.** The triager prompts and queue definitions live in the private
   deployment repository and change there.

## Approaches

| Approach                                                               | Trade-off                                                                                                                                                              |
| ---------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| A. One new type, the kind in metadata                                  | One type to register per tracker and one branch in the drain protocol; a new kind touches no queue. The kind does not show in `bd list` output                         |
| B. Three types: bd's built-in `decision` plus new `action` and `fault` | The kind is visible everywhere. `decision` already holds beads that block nothing, so it needs a second marker anyway, and every queue and tracker carries three types |
| C. No new type: an ordinary task with labels                           | Nothing to register. Labels already carry both routing sets, and the operator asked for a type so agents can identify these beads quickly                              |

**Picked: A** (operator, 2026-12-08). One type gives agents one cheap test for "is this a
support-request" and "does this work bead have responses to fold in", and fewer types means fewer
manual tracker steps.

## Design

### The bead

- **Type**: `support-request`.
- **Title**: the ask itself, in one short line.
- **Labels**: the work bead's labels that say where it belongs (its repository and project), plus
  the routing labels of its rung (see "Routing"): none, `escalated`, `human`, or `human` with
  `attention` after a hand-off. It MUST NOT carry the work bead's state or queue-selection labels
  (for example the acceptance-criteria label, the split and budget-stop labels); the helper owns
  that exclusion list.
- **Priority**: the work bead's priority.
- **Edge**: each bead that waits on the support-request is blocked by it (`blocks`, the default edge
  type). The edges are the only link between a request and the beads it blocks; no metadata repeats
  it. One request MAY block several beads: one operator action that unblocks several beads, one
  decision that affects several packets, one fault they share.
- **Metadata on the support-request**:

  | Key          | Values                                      | Purpose                                                      |
  | ------------ | ------------------------------------------- | ------------------------------------------------------------ |
  | `kind`       | `question`, `action`, `fault`               | What the filer needs                                         |
  | `resolution` | `answered`, `done`, `declined`, `withdrawn` | Set at close; tells an agent or a page how the request ended |

  The helper MUST accept further metadata keys from a filer and store them unchanged. The follow-up
  for stops filed by router code uses three: `filed_by`, `stop_cause` and `stop_session`.

- **Metadata on the blocked bead**: one key listing the ids of the support-requests whose responses
  have been folded into it. The record sits on the blocked bead because folding happens once per
  blocked bead, and one request can block several.
- **Response**: the close reason. A responder closes the request when the question is answered or
  the action is done (operator, 2026-12-08). One response per support-request. The field is
  unbounded text, so an action's reported output fits. A support-request has no required comments.
  A response is given through the helper, and later through the operator's own tooling.
  `bd human respond` and a bare `bd close` are not response paths: the first records the response
  in a comment, and neither sets `resolution`. The operator will not use them (2026-12-08), so the
  fold rule does not allow for them.

### The body

The skill states what a body must contain. The helper owns how it is laid out, and because one
tool writes every body the layout stays consistent without the skill fixing headings. The ask comes
first.

- A `question` SHOULD list options with pros and cons and SHOULD carry a recommendation when the
  filer can give one.
- An `action` MUST give exact steps, where to run them, what success looks like and what to report.
- A `fault` MUST carry the evidence the current escalation comment carries: what was tried, the
  freshness-probe line, any precondition and its key, and where the work is preserved.

**Context is scoped to the ask, not to the work bead** (operator, 2026-12-08).

- A responder MUST be able to answer the question, make the decision, understand the fault or
  perform the action without opening or understanding any other bead.
- The context MUST NOT duplicate the work bead. It holds the part of the situation the response
  depends on, and names the work bead only as a reference.
- The context MAY include information from outside the work bead (code, logs, other beads, earlier
  rulings) when the response depends on it. The filer copies in the relevant part; a pointer alone
  is not enough.
- When unsure whether something is needed, the filer SHOULD include it.
- The body MUST NOT assume the responder is the operator, and MUST NOT refer to "the comments
  above" or to an earlier turn.

### Lifecycle

```mermaid
flowchart TD
  W["agent holds a work bead and cannot continue"] --> P["freshness probes and mechanical exits, as today"]
  P -->|"moot, bead blocker, landing obstacle, external event"| X["existing exits: close, edge, landing bead, defer"]
  P -->|"needs an answer, an action, or a diagnosis"| L["list earlier support-requests for this work bead"]
  L --> F["file one support-request per ask, each blocking the work bead"]
  F --> R["release the work bead: open, no assignee, no label"]
  R --> Q["support-request waits on its rung"]
  Q --> A["responder closes it with the response"]
  A --> U["work bead becomes ready when its last blocker closes"]
  U --> C["next agent claims the work bead"]
  C --> I["fold in each closed, not-yet-incorporated response, mark it incorporated"]
  I --> G["continue the work"]
```

**Filing (the stuck agent).**

1. The agent MUST first run the freshness probes and take the existing mechanical exits where they
   apply. A moot premise closes; a blocker that is another bead becomes an edge; finished work that
   will not land becomes a landing bead; a live external event becomes a defer. Only what remains
   becomes a support-request.
2. The agent MUST list every support-request ever filed for the work bead, open and closed, before
   filing. It MUST NOT file a request that an earlier one already asked, unless the context has
   changed; in that case the new request's body MUST say what the earlier one asked, what the
   response was and what changed.
3. The agent MUST file one support-request per ask. Several asks are several beads. When an open
   support-request already asks the same thing for another bead, the agent SHOULD add its work bead
   as one more bead that request blocks, and add to the request's context only what its own
   situation adds, instead of filing a duplicate.
4. The agent MUST preserve unfinished work as it does today.
5. The agent MUST release the work bead in one update (`open`, assignee cleared) after every edge
   exists and has been read back. It MUST NOT add `escalated`, `human` or `attention` to the work
   bead, and it MUST NOT write the stop into the work bead's comments or description.
6. When filing fails, the agent MUST NOT end its work holding the claim, and MUST NOT release the
   work bead unlabeled and unblocked. It takes the helper's failure exit (see "The helper
   command").

**Responding.** A responder does one of the following, each a helper verb:

| Verb            | Effect                                                                                                                                           |
| --------------- | ------------------------------------------------------------------------------------------------------------------------------------------------ |
| Respond         | Close with the answer, or with "done" and anything reported back (`resolution` `answered` or `done`)                                             |
| Decline         | Close with a refusal and the reason (`declined`); the work bead's next agent must find another way                                               |
| Ask for context | File a new support-request that blocks this one, stating what is missing (see "Missing context")                                                 |
| Hand up         | Move it to the next rung: an agent adds `escalated`; the triager runs `hand-to-human`                                                            |
| Send back       | Remove the routing label, with a note in the body, when the responder judges an agent can handle it. Rarely needed: the normal end is a response |
| Cancel the work | Close the work bead with the reason; its open requests that block no other open bead close as `withdrawn`                                        |
| Not now         | Defer it to a date                                                                                                                               |

An agent that claims an unlabeled support-request responds; it does not implement. It answers the
question, performs the action or diagnoses the fault, then closes the request with the response.
An agent responder that cannot respond MUST hand it up and release its claim in one update.

**Resuming (the next agent on the work bead).** The agent that claims the work bead folds, then
continues with the work in the same session. Before any other work it MUST list the bead's closed
support-requests that are not in the bead's folded list, fold each response into the bead, and add
each id to the folded list. Folding in means changing the part of the work bead the response changes
(acceptance criteria or design), and adding one line to the bead's notes that names the
support-request and states the decision. The agent MUST NOT rewrite the description's statement of
intent unless the response changes the intent itself.

**Where the fold check lives.** Folding is part of the bead lifecycle, so the rule is written once,
in the `beads-lifecycle` skill, as part of what an agent does when it claims a bead (operator,
2026-12-08). The always-on agent rules already require that skill before any claim, so every flow
that claims a bead reaches the rule without restating it. The drain skills, the packet implementer
and `/pb:unblock-human-beads` MUST NOT carry their own copy.

One mechanical aid backs the rule, in code and not in instructions: `pb drain show --probe`, the
first command every drain caller runs on a claimed bead, reports in its first output line how many
responses wait to be folded (operator, 2026-12-08). `pb drain claim-next` prints the same line for a
bead it claims. The count is on the probe and not only on the claim, because a router drain worker
claims with a plain `bd update --claim` and never runs `pb drain claim-next`. A skipped fold means
work done without the answer, and the drain flows are where most claims happen.

**A response that does not settle the matter.** The agent files a new support-request with
the earlier response and the reason it did not apply in its body. The triager MUST NOT answer the
same matter twice: a request that follows up a triager response goes to the operator.

**Closing a work bead with open requests.** Whoever closes a work bead MUST close as `withdrawn`
each open support-request that blocks no other open bead. A request that still blocks another bead
stays open. The periodic unstick sweep MUST catch any that were missed. The requests are withdrawn
first and the work bead is closed second, because bd refuses to close a bead that an open blocker
still blocks. A work bead still blocked by a request that stays open is closed with bd's force
option, which leaves that request untouched. The helper's cancel verb does both, in that order.

### Routing

The rungs form a Chain of Responsibility on the support-request itself.

```mermaid
stateDiagram-v2
  [*] --> NoLabel: filer judges another agent can respond
  [*] --> Escalated: the default
  [*] --> Human: filer knows a person is required
  NoLabel --> Escalated: agent responder cannot respond
  Escalated --> Human: triager cannot resolve (hand-to-human)
  Human --> NoLabel: operator sends it back (optional)
  Escalated --> NoLabel: triager sends it back (optional)
  NoLabel --> [*]: closed with a response
  Escalated --> [*]: closed with a response
  Human --> [*]: closed with a response
```

- The filer chooses the rung by judgment. It SHOULD prefer `escalated`. It MAY go straight to `human`
  when it knows a person is required, and MAY file with no label when another agent with fresh
  context, time or access could respond. The choice is deliberately not strict (operator,
  2026-12-08).
- This relaxes one existing rule, on the support-request only: a stuck agent MAY write `human` on a
  support-request it files. A stuck agent still MUST NOT write `human`, `attention` or `escalated`
  on a work bead.
- `attention` is written only by a hand-off to the operator: `hand-to-human`, which the triager
  runs, or the handler's equivalent when router code hands a request up. A request an agent files
  straight to the operator carries `human` alone.
- A labeled support-request that is waiting on a context request keeps its label. bd already keeps a
  labeled bead with an open blocker out of every ready queue until the blocker closes.

### A bead with open children

A support-request MAY be filed against a bead that has open parent-child children; there is no
special case (operator, 2026-12-08). The drain skill's container exit files a `fault`
support-request like any other stop.

One effect follows, and it is accepted. bd was recorded (2026-08-19) to hide the children of a
blocked parent, so while the request is open the children are not offered. This is a pause, not the
deadlock the blocker-modeling rules warn about: that deadlock needs the parent to be blocked by its
own child, and a support-request is never a child of the bead it blocks. The pause ends when the
request closes. The behavior was not re-checked on the current bd version; an integration test of
the helper MUST pin it, and the blocker-modeling rule about holding a parent out of the queue MUST
gain this exception.

The case is rare by measurement. The container exit has fired on two beads in the tracker's
history, both now closed, and no epic with children has ever been labeled `escalated`. Every open
parent with open children is an epic, which the work queues exclude by type. The router needs no
change for this: it offers each ready child as its own item, so it has nothing to drill into.

### Missing context

A responder who cannot respond for lack of context files a new support-request (kind `question`)
that blocks the first one and states exactly what is missing. By default it carries no label, so an
ordinary agent claims it; the responder MAY choose another rung.

The agent that responds to the context request MUST rewrite the first request's body to include the
context, so the first request again stands alone, and MUST add its own request's id to the first
request's folded list before closing its own. The responder who asked then sees the first request
reappear, complete, in its queue. No separate "needs context" flag exists.

### Queries

The queries follow the edges, not metadata.

```bash
# every blocker of a bead, open and closed, with its type and status;
# the support-requests among them are the repeat check
bd dep list <bead-id> --json

# the beads a support-request blocks
bd dep list <support-request-id> --direction=up --json

# what waits on each rung
bd ready --type support-request --label human
bd ready --type support-request --label escalated --exclude-label human
```

The responses waiting to be folded into a bead are its closed support-request blockers, minus the
ids in its folded list. That takes the first query plus one read of the bead, so the helper offers
it as one subcommand. The first query was verified against existing beads: it returns closed
blockers with their type. The second was run against the current bd (1.3.4) during review and
returns the dependents. An integration test MUST pin both.

### The helper command

One command is the Facade over these mechanics, so agents spend no context on ordering and the
operator interfaces have one thing to call. It follows the existing `hand-to-human` and
`handoff-create` commands.

- It MUST create a support-request and its blocking edge in ONE write (`bd create` with a `blocks`
  dependency), and read both back. A request that exists without its edge reaches a responder but
  its response never reaches the work bead, because folding follows edges.
- Filing MUST NOT release the work bead. A stop can have several asks, so one release step runs
  after the last one, and it MUST refuse unless every request filed for this stop is among the work
  bead's open blockers.
- On any filing failure (the create, the edge or the read-back) it MUST close as `withdrawn`
  whatever it created for that ask and report the failure. The agent then takes the degraded exit
  below. This is the only failure exit; the helper defines no other.
- It MUST write the body from structured input, in one layout of its own choosing with the ask
  first, and set the metadata.
- A support-request is filed in the tracker of the bead it blocks, because an edge cannot cross
  trackers. This is the one exception to filing a bead where its fix lands.
- The not-now verb MUST take an absolute UTC time (bd reads a relative value such as `+40m` as
  months), and an agent's deferral keeps to the existing limits on automated deferrals.
- It MUST provide every responder verb in the table above, the listings (a bead's support-requests,
  the responses waiting to be folded, the beads a request blocks), adding a bead to an existing
  request, and recording a fold.
- It MUST print JSON on request for every subcommand.
- It MUST work through the connector as well as through `bd`, for the verbs the triager uses (see
  "The connector's dependency write").
- It MUST refuse to run in a tracker where the `support-request` type is not registered, naming the
  runbook. It MUST NOT fall back to an ordinary task, because every query keys on the type.
- Its tests have two tiers (operator, 2026-12-08). Its own logic (the order of writes, the
  refusals, the body layout, the failure exit) MUST be covered by unit tests against a fake `bd`.
  The `bd` behavior it relies on MUST be covered by integration tests that run the real `bd` in a
  hermetic fixture, including which bead types a support-request can block (task, bug, feature,
  chore, epic and another support-request). A test that needs a real `bd` is an integration test
  and MUST NOT run in the commit-time unit gate.

**When the type is not registered, or filing fails.** These skills ship to machines and trackers
where the operator step may not have happened, and a `bd` write can fail or a session can be stopped
between two writes. A stuck agent whose helper call is refused because the type is not registered,
or whose filing failed, MUST take today's exit instead: one comment with the findings (and, for an
unregistered type, the runbook's name), then one update that adds `escalated` to the work bead and
releases the claim. This degraded mode is the only case in which an agent labels a work bead, and
it MUST stay in the skills after the rollout; it is not dead code.

### The connector's dependency write

The triager reaches beads only through the connector (constraint 5). The connector has two issue
implementations, beads and Jira. Both answer the dependency read (`issue deps`), but only beads has
dependencies: the Jira backend checks that the issue exists and answers an empty set. Nothing in
the connector writes a dependency.

**Direction** (operator, 2026-12-08). The connector gains a general dependency capability, not a
flag that serves this project alone. A dependency has a type, and the types are not limited to
parent and child or to blocking. The operator accepted building part of the capability now and
deferring the rest, in preference to building a narrower mechanism that would be replaced.

The model:

- A dependency names an issue, the issue it relates to, and a type. Both issues belong to one
  backend.
- Each backend declares the types it accepts in its capabilities, as it does for states and
  priorities. The beads backend declares bd's dependency types.
- The write is an optional operation, as `children` is. A backend without dependencies does not
  advertise it, and the connector refuses the write there with an error. The read's convention of
  answering an empty result MUST NOT apply to a write: a silently dropped edge leaves a request that
  blocks nothing.

Built in this project, as the part the triager's verbs need:

- `issue create` accepts typed dependencies, so a request and its edge are one write through the
  connector too. The beads backend implements it and declares its type vocabulary.
- `issue update` can set a deferral to an absolute time, for the not-now verb. This is not a
  dependency matter; it is listed here because it is the connector's other gap.

Deferred to a follow-up bead, filed when this design is approved: adding and removing a dependency
on an existing issue; reading dependencies by type and direction; mapping Jira's issue links;
bringing the existing parent field under the same model; and any other consumer of typed
dependencies.

The connector's behavior docs change before its code, as that package requires.

### Declaring custom types

Today a custom type is registered by hand, once per tracker database, by following the runbook;
`handoff` was added that way and no script does it. The operator asked (2026-12-08) for a
declarative path that serves any custom type, not only this one.

```mermaid
flowchart LR
  M1["a module that needs a type<br/>(handoff tooling, this project)"] -->|"appends a type name"| O["beads module: list of custom types"]
  D["deployment"] -->|"fills in"| T["beads module: list of tracker roots"]
  O --> A["home-manager activation"]
  T --> A
  A -->|"once per tracker root"| R["reconcile command"]
  R -->|"reads"| C["types in the tracker: config value and bd's own table"]
  R -->|"writes only if a declared type is missing"| S["config value = union of both, plus the declared types"]
  R -->|"server unreachable"| W["warn and exit successfully"]
```

- **Declaring.** The beads home module gains a list option of custom type names. Any module that
  needs a type appends its name next to the code that uses it. This project appends
  `support-request`; the handoff tooling SHOULD append `handoff` in the same change, so the option
  has a second user from the start.
- **Trackers.** A second list option holds the tracker roots. The deployment fills it in; it already
  runs an activation step per tracker to provision the client configuration.
- **Reconciling.** One small command reconciles one tracker. It reads the registered types from both
  places the runbook names, forms the union with the declared types, writes only when a declared
  type is missing, and then checks that every type registered before is still listed. It only ever
  adds. A type that is registered but not declared stays.
- **When it runs.** At home-manager activation, once per tracker root, and by hand for a database
  created between applies. Activation is the operator's apply; an agent never runs it.
- **What it never does.** It MUST NOT start a dolt server. When it cannot reconcile, for any reason
  (the shared server is unreachable, a tracker root is missing, `bd` refuses the write because a
  schema migration is pending), it MUST print a warning and exit successfully, so an apply never
  fails on it; the next apply reconciles.
- **Tests.** The same two tiers as the helper. The command's own logic (forming the union, writing
  only when a declared type is missing, warning and succeeding) MUST be covered by unit tests
  against a fake `bd`. Integration tests against the real `bd` in a hermetic fixture MUST pin the
  `bd` behavior it relies on, including the runbook's case where the config value and bd's table
  differ. The runbook records that `bd config set` replaces the whole list and that this was last
  verified on an older bd; an integration test MUST pin it on the current one.
- **The runbook** changes to describe the declarative path first and keeps the manual procedure as
  the fallback. Its guidance that a creator of typed beads falls back to an ordinary task does not
  apply to this type, and the runbook MUST say so.

The degraded mode above remains, for a machine or tracker this path does not reach.

### What replaces what

| Today                                                                   | After                                                                                                                                   |
| ----------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------- |
| `stuck:` comment with a `NEEDS: DECISION:` line on the work bead        | A `question` or `action` support-request                                                                                                |
| `NEEDS: SCOPE:` and `NEEDS: unknown`                                    | A `fault` support-request; the triager's split acts on the work bead and closes the request with what it did                            |
| `escalated` on the work bead                                            | `escalated` on the support-request                                                                                                      |
| `TRIAGER-ANSWER:` comment, bead re-queued once                          | The support-request's close reason; the work bead becomes ready by itself                                                               |
| `ANSWER-DOES-NOT-APPLY:` line                                           | A new support-request whose body says why the earlier response did not apply                                                            |
| Precondition block, precondition key and the `stale-precondition` label | The fault's Evidence section; a second fault on the same key is filed as a suspected stale precondition, with that label on the request |
| `hand-to-human` on the work bead                                        | `hand-to-human` on the support-request                                                                                                  |
| The "own decision already recorded" probe over comments                 | The "responses waiting to be folded in" query                                                                                           |
| A separate `human` decision bead as the mixed-blocker exception         | The general rule                                                                                                                        |

### What changes, by place

In this repository:

- **`beads-lifecycle` skill**: a new reference for support-requests, which holds the filing,
  responding and fold rules; the escalation-labels, blocker-modeling and premise-freshness
  references; the trigger table.
- **`pb` drain skills**: `drain-stuck`'s escalate exit becomes "file support-requests"; `drain-one`
  gains the respond branch for a claimed support-request. Neither restates the fold rule.
- **`pb drain show --probe`**, and the same line where `pb drain claim-next` prints it: reports the
  count of responses waiting to be folded.
- **`pg-connector`**: typed dependencies on `issue create` and a deferral time on `issue update`,
  in the beads backend, with the type vocabulary declared. Its behavior docs change first.
- **The beads home module**: the two list options and the activation step for declared custom
  types, plus the reconcile command and its tests.
- **Other producers of stuck beads**: bead grooming, and the phase-plan verifier's open-question bead.
- **Bead grooming's sweep**: skips the type. This is one type exclusion in its query; bd accepts a
  type name it has not registered in such a filter, so grooming gains no dependency on another
  plugin or on the type being registered.
- **`/pb:unblock-human-beads`**: the smallest change that lets it present a `human` support-request,
  take the operator's response and close it. This is the operator's interface until the follow-up
  beads land.
- **The unstick sweep**: its label logic, and the withdrawn-request cleanup.
- **The pool handler's completion checks** (constraint 6): the release check for work roles, and
  the "asked for context" and "not now" outcomes for triage roles. Its behavior docs change first.
- **The escalation conformance tests**, the label vocabulary guide, the drain operations guide, the
  custom-types runbook, and a new ADR that extends the two existing escalation ADRs and supersedes
  the parts of them this design reverses (the escalate exit's label and comment, and the earlier
  rejection of a stuck agent going straight to a person).

In the deployment repository:

- The escalation-triager prompts (one per tracker) and the split-triager prompt.
- The queue definitions, if any needs the new type named.
- Putting the helper on the path of the roles that need it.
- Filling in the list of tracker roots for the declared custom types.

### Conversion of existing beads

At design time 97 open beads carried `human` and 17 carried `escalated` in the old style. The
operator chose to convert them instead of letting them drain out (2026-12-08), using a cheaper-model
subagent.

The sweep is a one-time, batch-wise run. For each open bead that carries `human` or `escalated` and
is not itself a support-request, it decides one of:

1. **Leave it.** The bead is entirely the operator's or the triager's own work (a verification, a
   standalone decision, a handoff, an alert). It blocks no agent work.
2. **Fold in.** The answer is already recorded in the bead's comments or acceptance criteria. The
   sweep folds it in and removes the label; it files nothing.
3. **Convert.** It reconstructs each open question, action or fault from the description and
   comments, files one support-request per item on the rung the bead was on, and then removes the
   labels from the work bead.
4. **Cannot tell.** It leaves the bead and lists it in the report.

Rules for the sweep:

- It MUST start with a dry run over a small batch that writes nothing and reports the proposed
  result per bead. The operator checks that report before any write.
- The support-requests and their edges MUST exist before the work bead's labels are removed, so the
  work bead is never visible to a work queue unlabeled and unblocked.
- It MUST NOT delete or edit existing comments.
- It MUST be safe to re-run, including after an interruption. A converted bead carries no label and
  so is no longer a candidate. For a bead that still carries its label, the sweep MUST first look
  among the bead's blockers for requests marked as coming from the conversion, and MUST NOT file
  those again.
- Each support-request it files MUST record in metadata that it came from the conversion.

### Rollout order

1. Land the declarative type registration with `support-request` and `handoff` declared. The
   operator's next apply registers the types in every listed tracker.
2. Land the connector's dependency write, then the helper command, each with its tests.
3. Land the rule, skill and prompt changes together, in both repositories, so no agent files a
   support-request before responders know how to handle one. They take effect at the next apply.
4. Run the conversion dry run; after the operator's check, convert in batches.
5. Remove only the paths that nothing can reach any more. The handling of a labeled work bead stays
   until the follow-up bead for code-written stops lands, and the degraded mode for an unregistered
   type stays permanently. The conversion MAY be run again after that follow-up lands.

### Room for the operator interfaces

Both follow-up interfaces fit without further design changes:

- "Blocked on me" is `bd ready --type support-request --label human`, which already hides a request
  waiting on context.
- The operator's verbs (list, view, answer, ask for more information, confirm an action with its
  output, decline, send back, cancel the work, not now) are the helper's responder verbs.
- One response field matches one text input; `kind` tells a page which buttons to show; the fixed
  body layout lets it show the ask first and turn lettered options into buttons.

## Decided by the operator

- Every stop becomes a separate blocking bead, including faults.
- The three kinds, stated from the filer's point of view; the responder need not be the operator.
- The escalation path to the operator stays, on the support-request.
- A support-request MAY carry no routing label, in which case an agent picks it up.
- The filer judges the rung, prefers `escalated`, and goes straight to `human` when a person is
  required.
- One type with the kind in metadata; the name `support-request`.
- Missing context is a support-request on the support-request, not a flag.
- A single response, in the close reason.
- A helper command.
- Existing beads are converted, by a cheaper-model subagent.
- The operator command-line tool and web page are out of scope.
- Stops written by router code move to this model too, in a separate follow-up bead.
- No special case for a bead with open children.
- Context is scoped to the ask: enough to respond without opening another bead, not a copy of the
  work bead, and free to include material from outside it.
- The skill states what a body must contain; the layout is the helper's.
- No `follows` key.
- A support-request is closed when the question is answered or the action is done. Folding is not a
  separate phase that keeps it open.
- The fold rule is written once, in the lifecycle skill; other skills do not restate it.
- Custom types are registered declaratively, for any type.
- Stops filed by router code start on `escalated`.
- When you respond, the request ends and the work bead returns to the work queue.
- An unlabeled request is left to `/drain-beads`, which is run regularly; no staleness guard is
  added for it.
- Bead grooming skips the type.
- The count of responses waiting to be folded is printed by `pb drain show --probe`.
- Responses go through the helper and, later, the operator's own tooling. `bd human respond` and a
  bare `bd close` are not supported response paths.
- The helper's four rules: one write for a request and its edge; filing never releases; one failure
  exit; the conversion looks for its own earlier requests before it files.
- A test that needs a real `bd` is an integration test; unit tests use a fake.
- The connector gains a general dependency capability whose dependencies have types. This project
  builds the part it needs, and the rest is deferred.

## Calls made by the author, for the operator to check

- The metadata keys and the `resolution` values.
- The edges are the only link, so one request can block several beads, and an agent adds its bead
  to an open request that already asks the same thing.
- The fold record is a list on the blocked bead.
- The agent that claims the work bead folds and then continues in the same session; it does not
  fold and release.
- Where a response is folded in: the affected field plus one line in the notes, leaving the intent
  untouched.
- An agent files straight to the operator with `human` alone; `attention` stays with `hand-to-human`.
- The triager does not answer the same matter twice; the follow-up goes to the operator.
- The agent answering a context request rewrites the first request's body.
- Closing a work bead withdraws its open requests.
- The extra responder verbs: decline, send back, cancel the work, not now.
- No fallback to an ordinary task where the type is not registered; the stuck agent falls back to
  today's `escalated` label on the work bead instead.
- The sweep's four outcomes and its dry run.
- `/pb:unblock-human-beads` gets only a minimal change.
- A support-request on a bead with children pauses the children until it closes; this is treated as
  acceptable and pinned by an integration test.
- The split role's "cannot be split" outcome moves with the other code-written stops, not in this
  project.
- Which part of the connector's dependency capability is built now: typed dependencies when an
  issue is created, and a deferral time on an update.
- The order when work is cancelled: the requests are withdrawn before the work bead is closed, and
  a bead still blocked by a request that stays open is closed with bd's force option.
- The reconcile command warns and succeeds on every failure, not only an unreachable server.
- The not-now verb takes an absolute UTC time.
- A request is filed in the tracker of the bead it blocks.
- The new ADR supersedes parts of the earlier escalation ADRs, and does not only extend them.

## Left to the builder

- The helper's name, language and package home, following the two existing helper commands.
- The connector's wire and flag names for a typed dependency, settled in its behavior docs.
- How the pool handler recognises a release that left an open support-request behind.
- How a claimed unlabeled support-request is isolated, since most responses need no worktree.
- Rule identifiers and wording in the skill references.
- The test design, within the two tiers: unit tests against a fake `bd`, and integration tests
  against the real one.
- The batch size and report format of the conversion.
