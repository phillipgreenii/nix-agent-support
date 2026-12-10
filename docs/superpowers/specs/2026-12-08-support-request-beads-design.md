# Support-request beads: a stop on a work bead becomes its own blocking bead

**Status**: Approved by the operator on 2026-12-10; not yet implemented
**Date**: 2026-12-08
**Scope**: the beads lifecycle rules, the drain skills, the escalation triager, one new helper command, and a one-time conversion of existing beads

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
  because an agent got stuck on it. The one exception is the degraded exit (see "The helper
  command").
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
  grooming skips the type (see "What changes, by place"), so a request never gains the
  acceptance-criteria label that would hand it to the router as work.
- A dependency write in the connector. The connector can read a bead's dependencies and cannot
  write one. The helper does not need it, because it runs `bd` in every session, a triager's
  included (constraint 5). A general dependency capability for the connector, whose dependencies
  have types, is wanted and is a separate piece of work with its own design (operator, 2026-12-08
  and 2026-12-09).
- Changing post-deploy verification beads, handoff beads or alert beads. None of them is a stop on
  a work bead.
- Stops that router code writes onto a work bead with no agent involved. The operator ruled
  (2026-12-08) that these MUST move to the same model, as a separate follow-up bead. They are: a
  budget stop that reaches its threshold (`escalated`, or `human` and `attention` for a triage
  role); a session that died or failed; a second consecutive stall on input; a second consecutive
  unclaimed end; a second consecutive eviction (each `human`); and the split role's "cannot be
  split" outcome (`human` and `attention`). Until that bead lands, the triager and the operator
  still receive these as labeled work beads, and the paths that handle a labeled work bead MUST
  stay. The handling of an `escalated` work bead stays after that as well, because the degraded
  exit writes one (see "The helper command").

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
   `--has-metadata-key` only, so "not yet folded in" cannot be asked of bd directly. The blocked
   bead therefore stores the list of folded requests, and the helper computes what is not yet
   folded from that list and the bead's blockers.
4. **A custom type is a per-tracker config row.** Nothing in nix provisions it, and
   `bd config set types.custom` replaces the whole list. Today registering a type is a manual
   step in every tracker, following `docs/runbooks/beads-custom-issue-types.md`; this design adds a
   declarative path (see "Declaring custom types").
5. **A triager session can run `bd`, but not always from inside its tracker.** The triager roles
   are granted `bd`, and the pool handler sets the tracker for every session it starts (the role's
   configured tracker directory, or the handler's own), whatever directory the session runs in.
   That is read from the handler's behavior docs and the deployed role settings (2026-12-09); it
   has not been watched live. The workspace tracker's triager prompt already runs `bd dep add`,
   because the connector has no dependency write; the other tracker's prompt uses only the
   connector today, and its session runs in a directory that belongs to a different tracker
   whenever it finds no worktree. The helper therefore runs `bd` and MUST take the tracker root
   explicitly, as `hand-to-human` does, and the pre-land smoke test of each changed triager role
   (see "Verification") MUST show the helper reaching that role's tracker. The hand-up verb keeps
   `hand-to-human` and its connector option.
6. **One triager finds preserved work by the id of the bead it was dispatched on.** The second
   tracker's triager runs in the worktree of the branch named after the dispatched bead, and in
   the workspace root when there is none. A dispatched support-request has no such worktree; the
   work is on the branch of the bead it blocks. The handler's lookup is left as it is. A `fault`
   body already names the repository and branch that preserve the work, and that triager reads
   the branch by repository path with read-only git commands, as the workspace tracker's triager
   does today; the deployment grants them (see "What changes, by place").
7. **The pool handler's completion checks.** The check for work roles already counts an open,
   unassigned bead with an open blocker as the worker's own release, so a worker that released the
   work bead with no label and a support-request blocking it is handled today; a test MUST pin it.
   The check for triage roles is not ready: it counts a dispatch as finished only when the bead is
   closed, loses `escalated`, or gains a comment. A triager that asks for context leaves its
   support-request open and blocked, and one that answers "not now" leaves it deferred. Each MUST
   count as a finished dispatch, or the handler reads the session's end as a failure and writes
   `human` on the request.
8. **Claims in the operator's name are refused.** An operator response MUST NOT need a claim; closing
   a support-request is enough.
9. **This repository is public.** The triager prompts and queue definitions live in the private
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
- **Labels**: the routing labels of its rung (see "Routing"): none, `escalated`, `human`, or `human`
  with `attention` after a hand-off; plus any labels the filer names. The helper copies NO label
  from the work bead (operator, 2026-12-09), so a state or queue-selection label on the work bead
  cannot reach a request. The filer MUST name the labels the tracker's rules require of any new
  bead, such as its repository and project labels. The helper cannot know those rules and does not
  check them. A request that router code files has no agent to name labels; the follow-up for
  router code decides whether a role's configuration may name them.
- **Priority**: the work bead's priority. When one request blocks several beads, the highest of their
  priorities (the lowest number); adding a bead to an existing request raises the request's priority
  to that bead's when it is higher.
- **Edge**: each bead that waits on the support-request is blocked by it (`blocks`, the default edge
  type). The edges are the only link between a request and the beads it blocks; no metadata repeats
  it. One request MAY block several beads: one operator action that unblocks several beads, one
  decision that affects several packets, one fault they share.
- **Metadata on the support-request**:

  | Key          | Values                                      | Purpose                                                                              |
  | ------------ | ------------------------------------------- | ------------------------------------------------------------------------------------ |
  | `kind`       | `question`, `action`, `fault`               | What the filer needs                                                                 |
  | `resolution` | `answered`, `done`, `declined`, `withdrawn` | Set at close; tells an agent or a page how the request ended                         |
  | `responder`  | `agent`, `triager`, `operator`              | Set with `resolution`; tells who responded, whatever the rung label (see "Resuming") |

  `bd close` sets no metadata, so the helper MUST write `resolution` and `responder` before it
  closes the request, and MUST NOT close a request whose metadata write failed.

  A request filed by something other than a stuck agent also carries `filed_by`: `conversion` for
  the one-time conversion, and the value the follow-up for router code defines for its stops. The
  helper MUST accept further metadata keys from a filer and store them unchanged; that follow-up
  adds `stop_cause` and `stop_session`.

- **Metadata on the blocked bead**: one key, `folded_requests`, a JSON array of the ids
  (strings) of the support-requests whose responses have been folded into it; absent means empty. The record sits on the blocked bead
  because folding happens once per blocked bead, and one request can block several. The helper and
  `pb drain show --probe` both read this key, so its name is part of the design.
- **Response**: the close reason. A responder closes the request when the question is answered or
  the action is done (operator, 2026-12-08). One response per support-request. The field is
  unbounded text, so an action's reported output fits. A support-request has no required comments.
  A response is given through the helper, and later through the operator's own tooling.
  `bd human respond` and a bare `bd close` are not response paths: the first records the response
  in a comment, and neither sets `resolution`. The operator will not use them (2026-12-08), so the
  design supports neither. A request that nonetheless closes with no `resolution` is not lost: the
  fold rule reads it as `answered` and folds its close reason (see "Resuming").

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
  F -->|"filing fails, or the helper is absent"| D["degraded exit: one comment, then escalated on the work bead and release"]
  F -->|"every request already closed before release"| N["no release: the agent keeps the claim, folds and continues"]
  N --> I
  R --> Q["support-request waits on its rung"]
  Q --> A["responder closes it with the response"]
  A --> U["work bead becomes ready when its last blocker closes"]
  U --> C["next agent claims the work bead"]
  C --> I["fold in each closed, not-yet-folded response, record it as folded"]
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
   exists and has been read back, and only when the work bead has at least one open blocking edge
   (see "The helper command"). It MUST NOT add `escalated`, `human` or `attention` to the work
   bead, and it MUST NOT write the stop into the work bead's comments or description.
6. When filing fails, the agent MUST NOT end its work holding the claim, and MUST NOT release the
   work bead unlabeled and unblocked. It withdraws what it filed for the stop as far as it can, and takes the
   degraded exit (see "The helper command"), which
   is the one case where step 5's label rule does not hold.
7. A session MUST NOT claim a request it filed itself. bd offers the newest bead first among equal
   priorities, so a `/drain-beads` session that files an unlabeled request would otherwise take it
   on its next pass, with no fresh context; it skips the ids it filed for the rest of the session,
   by passing each to its claim step's existing skip option.

**Responding.** A responder does one of the following, each a helper verb:

| Verb            | Effect                                                                                                                                                           |
| --------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Respond         | Close with the answer, or with "done" and anything reported back (`resolution` `answered` or `done`)                                                             |
| Decline         | Close with a refusal and the reason (`declined`); the work bead's next agent must find another way                                                               |
| Ask for context | File a new support-request that blocks this one, stating what is missing (see "Missing context")                                                                 |
| Hand up         | Move it to the next rung. An agent adds `escalated` and clears its claim in one update. The triager amends the body with its findings, then runs `hand-to-human` |
| Send back       | Remove the routing label, with a note amended to the body, when the responder judges an agent can handle it. Rarely needed: the normal end is a response         |
| Cancel the work | Close the work bead with the reason; its open requests that block no other open bead close as `withdrawn`                                                        |
| Not now         | Defer it to a date                                                                                                                                               |

Who may use which verb:

| Verb            | Agent responder                             | Triager                                                         | Operator      |
| --------------- | ------------------------------------------- | --------------------------------------------------------------- | ------------- |
| Respond         | Yes                                         | Yes                                                             | Yes           |
| Ask for context | Yes                                         | Yes                                                             | Yes           |
| Hand up         | Yes                                         | Yes                                                             | No rung above |
| Decline         | No: it hands up                             | No: it hands up                                                 | Yes           |
| Send back       | No                                          | Yes                                                             | Yes           |
| Not now         | No: it hands up                             | Yes, within the existing limits on automated deferrals          | Yes           |
| Cancel the work | Only for a moot premise (the existing exit) | Only when the evidence shows the work is moot or done, as today | Yes           |

A refusal is the operator's to give. A triager that would refuse an action hands the request up
with its reasoning; one that knows the answer is "do it differently" gives that as a response.

A request is sent back at most once. One whose body already carries a send-back note MUST NOT be
sent back again: the responder responds or hands it up, so a request cannot circle between the
agent rung and the triager.

An agent that claims an unlabeled support-request MUST respond and MUST NOT implement. It answers
the question, performs the action or diagnoses the fault, then closes the request with the
response, with `responder` `agent`. An agent responder that lacks context asks for it (see "Missing context"). One that
cannot respond for any other reason MUST hand the request up.

**Resuming (the next agent on the work bead).** The agent that claims the work bead folds, then
continues with the work in the same session. Before any other work it MUST list the bead's closed
support-requests that are not in the bead's folded list, fold each response into the bead, and add
each id to the folded list.

**A fold is an agent's work, because it takes judgment** (operator, 2026-12-09). A response is not
always something to copy in. It can change the bead's acceptance criteria or design, call for the
bead to be rewritten, split or closed, or leave it as it was. The agent makes whatever change the
response calls for, and adds one line to the bead's notes that names the support-request and states
the decision. The requests were moved off the bead so that it would not fill with other material,
so the agent MUST NOT paste the exchange into it: after a fold the bead states the work as it now
stands. The agent rewrites the description's statement of intent only when the response changes
the intent itself. The helper records that a fold happened and never performs one.

What is folded depends on how the request ended:

- `answered` and `done` are folded as above. A closed request with no `resolution` (a bare close,
  which the design does not support) is read as `answered`, and its close reason is folded.
- `declined` is folded as a decision: the notes line records the refusal and its reason, and the
  agent looks for another way. When there is none, the agent cannot make progress, and it does what
  any agent that cannot make progress does: it files a new support-request (operator, 2026-12-09).
  That request is not the refused ask again. It describes the situation: what was asked, why it was
  refused, and that the agent sees no way forward. The response may be to cancel the work, to take
  a different direction, or something else. There is no special case and no limit on such requests,
  and an agent never closes a work bead because a request was refused.
- `withdrawn` carries no response. It is not counted as waiting, and nothing is folded.

**Where the fold check lives.** Folding is part of the bead lifecycle, so the rule is written once,
in the `beads-lifecycle` skill, as part of what an agent does when it takes a bead up: when it
claims one, and when bead grooming, which never claims, starts on one (operator, 2026-12-08, for
the claim). The always-on agent rules already require that skill before any claim, so every flow
that claims a bead reaches the rule without restating it. The drain skills, the packet implementer,
bead grooming and `/pb:unblock-human-beads` MUST NOT carry their own copy.

One mechanical aid backs the rule, in code and not in instructions: `pb drain show --probe`, the
first command every drain caller runs on a claimed bead, reports in its first output line how many
responses wait to be folded (operator, 2026-12-08). `pb drain claim-next` prints the same line for a
bead it claims. The count is on the probe and not only on the claim, because a router drain worker
claims with a plain `bd update --claim` and never runs `pb drain claim-next`. A skipped fold means
work done without the answer, and the drain flows are where most claims happen.

**A response that does not settle the matter.** The agent files a new support-request with
the earlier response and the reason it did not apply in its body. The triager MUST NOT answer the
same matter twice: a request that follows up a triager response goes to the operator. The filer
tells who responded from the closed request's `responder` value, not from its rung label: the
operator may answer a request that never carried `human`.

**Closing a work bead with open requests.** Whoever closes a work bead MUST close as `withdrawn`
each open support-request that blocks no other open bead. A request that still blocks another bead
stays open. The periodic unstick sweep MUST catch any that were missed. The requests are withdrawn
first and the work bead is closed second, because bd refuses to close a bead that an open blocker
still blocks. A work bead still blocked by a request that stays open is closed with bd's force
option, which leaves that request untouched. The helper's cancel verb does both, in that order.
The same refusal applies one level down: a request that is itself waiting on a context request
cannot close while that context request is open. Every site that withdraws a request therefore
withdraws first, deepest first, the request's own open context requests that block no other open
bead.

The owner of this rule is the helper's cancel verb, and every place that closes a work bead
without finishing it MUST close through it when the bead has an open support-request blocker:
`drain-stuck`'s close of a moot bead, the closing action of `/pb:unblock-human-beads`, the unstick
sweep's close of a stale bead, and a triager's close. A site that forgets fails loudly, because bd
refuses the plain close.

**A fault that says the work is too large.** The triager judges whether the work can be split, as
today. When it can, the triager adds `needs-split-review` to the WORK bead first and closes the
request second, with the seam it proposes as the response. The order matters: closing the request
makes the work bead ready, and the label is what keeps it out of the work queues. That label is a
routing label the triager writes, not a stop an agent left, so it stays on the work bead. The split
triager reads the closed request, which it finds among the work bead's blockers, where it reads
the `stuck:` comment today. The agent that later claims the work bead folds that request like any
other. A child of the split has no edge to the request and does not fold it; the split triager
writes what a child needs into the child, as it does today.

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
  support-request it files. A stuck agent still MUST NOT write `human` or `attention` on a work
  bead, and writes `escalated` on one only in the degraded exit.
- `attention` is written only by a hand-off to the operator: `hand-to-human`, which the triager
  runs and which the escalation watchdog runs for a request left on `escalated` too long, or the
  handler's equivalent when router code hands a request up. A request an agent files straight to
  the operator carries `human` alone.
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

The context request is answered like any other, by whoever its rung reaches: an agent, the triager
or the operator. Its answer reaches the first request by the same fold that brings any response to
the bead it unblocked (see "Resuming"), and an agent does it, for the same reason: the answer may
change the ask, split it or make it moot, not only add a paragraph to it (operator, 2026-12-09).
The helper carries nothing across.

The agent that next takes up the first request folds before it does anything else:

- an agent responder, when it claims the request;
- the triager, when it is dispatched on the request;
- the `/pb:unblock-human-beads` session, before it puts the request to the operator.

Folding into a request means rewriting its body so that it again stands alone, and recording the
fold on it. It can equally end with the request withdrawn, or handed up. What is folded depends on
how the context request ended, as in "Resuming": an answer is folded in; a refusal is folded as a
decision, and the agent responds with what it has or hands the first request up; a withdrawn
context request carries nothing.

The operator is therefore never shown a request with an unfolded answer by this project's own
interface, which is an agent session. No separate "needs context" flag exists.

### Queries

The queries follow the edges, not metadata.

```bash
# every blocker of a bead, open and closed, with its type, status and labels;
# the support-requests among them are the repeat check
bd dep list <bead-id> --type blocks --json

# the beads a support-request blocks
bd dep list <support-request-id> --type blocks --direction=up --json

# what waits on each rung
bd ready --type support-request --label human --limit 0
bd ready --type support-request --label escalated --exclude-label human --limit 0

# every open request in the tracker, to find one that already asks the same thing
bd list --type support-request --status open --limit 0 --json
```

`bd list` returns at most 50 rows unless given `--limit 0`, so the helper MUST pass `--limit 0` on
every list and ready query it runs, including the two rung queries above.

The responses waiting to be folded into a bead are its closed support-request blockers whose
`resolution` is not `withdrawn`, minus the ids in its folded list. The listing carries each
blocker's type, status and labels but not its metadata, so the helper reads `kind` and `resolution`
from each request with one more read. That is several commands, so the helper offers the result as
one subcommand. Without `--type blocks` the listing also returns dependencies that do not block,
such as provenance edges. The first two queries were run against the current bd (1.3.4) during
review. An integration test MUST pin both.

### The helper command

One command is the Facade over these mechanics, so agents spend no context on ordering and the
operator interfaces have one thing to call. It follows the existing `hand-to-human` and
`handoff-create` commands, except in where its real-`bd` tests run (see the tests rule below).

- It MUST create a support-request and its blocking edge in ONE write (`bd create` with a `blocks`
  dependency), and read both back. A request that exists without its edge reaches a responder but
  its response never reaches the work bead, because folding follows edges.
- Filing MUST NOT release the work bead. A stop can have several asks, so one release step runs
  after the last one. The helper keeps no record of which requests belong to a stop; the agent
  passes the ids it filed to any verb that needs them. The release step MUST release when the work
  bead has at least one open blocking edge of any origin (a request filed now, a request the bead
  was added to, or a bead-blocker edge the agent added), and MUST NOT release when it has none,
  because every request has already closed (a responder was quick) or none was filed: the agent
  keeps the claim, folds the responses and continues. The release is one update.
- A stop is filed whole where it can be. On any filing failure (the create, the edge or the
  read-back) the helper MUST, for the ids the agent passes, close as `withdrawn` each request the
  stop created and remove the edge from the work bead to each existing request the stop added it
  to, and report the failure. Rollback is best-effort, because the closes can fail for the reason
  the filing failed: the helper MUST report each request it could not withdraw or unlink, and the
  agent's degraded-exit comment MUST name each of them and carry every ask, so the unstick sweep and
  the operator can find them. The repeat check MUST NOT count a `withdrawn` request as asked, so an
  ask can be filed again after a transient failure. The degraded exit is the only exit on a
  failure.
- It runs `bd`, and MUST take the tracker root explicitly (constraint 5).
- It is a command of its own and not a set of `pb drain` verbs, because the triager, bead grooming
  and the operator's command call it outside a drain session. It adopts the two conventions that
  ADR 0135 of this repository sets for drain verbs. The first stdout line of every subcommand is
  `key=value` pairs starting `outcome=<word>`, printed before any non-zero exit, and callers
  branch on it. Free text never rides a flag: a title, the parts of a body, a response, a reason
  and an amendment are read from a file or from stdin, and a flag takes a plain token, a word from
  a closed vocabulary or a path.
- Its release step releases the bead's CLAIM. It does not replace `pb drain release`, which gives
  back a worktree lease after a landing, or `pb drain reclaim`, which cleans up the worktree of a
  bead that did not land. A drain session that stops runs the helper's release for the claim,
  where `drain-stuck` runs a plain update today, and `pb drain reclaim` for the worktree as before.
- It MUST write the body from structured input, in one layout of its own choosing with the ask
  first, and set the metadata.
- It MUST provide an amend verb with two forms. One appends a dated section to a request's body
  and names who added it; it serves a second filer's added context (filing step 3), the triager's
  findings before a hand-up, and the note of a send-back. The other replaces the body with one the
  caller supplies, in the helper's layout; it serves an agent folding a context answer into a
  request (see "Missing context"). The helper writes what it is given and decides nothing about a
  body's content.
- A support-request is filed in the tracker of the bead it blocks, because an edge cannot cross
  trackers. This is the one exception to filing a bead where its fix lands.
- The not-now verb MUST take an absolute UTC time (bd reads a relative value such as `+40m` as
  months), and a triager's deferral keeps to the existing limits on automated deferrals.
- It MUST provide every responder verb in the table above, the listings (a bead's support-requests,
  the responses waiting to be folded, the beads a request blocks, the open requests in the
  tracker), adding a bead to an existing request, and recording a fold. The listing of a bead's
  support-requests MUST be able to select by `filed_by`, which is how the conversion finds its own
  earlier requests.
- It MUST print JSON on request for every subcommand.
- It MUST refuse to run in a tracker where the `support-request` type is not registered, naming the
  runbook. It MUST NOT fall back to an ordinary task, because every query keys on the type.
- Its tests have two tiers (operator, 2026-12-08). Its own logic (the order of writes, the
  refusals, the body layout, the degraded exit) MUST be covered by unit tests against a fake `bd`.
  The `bd` behavior it relies on MUST be covered by integration tests that run the real `bd` in a
  hermetic fixture, including which bead types a support-request can block (task, bug, feature,
  chore, epic and another support-request). A test that needs a real `bd` is an integration test.
  It MUST NOT run in the commit-time unit gate, and its check MUST be an opt-in
  `integration-checks` attribute, not an attribute of the flake's `checks`, where the two existing
  helpers keep theirs.

**The degraded exit.** These skills ship to machines and trackers where the operator step may not
have happened, and a `bd` write can fail or a session can be stopped between two writes. The
degraded exit applies in three cases: the helper refuses because the type is not registered; the
filing failed; or the helper is absent from the session or the session is denied it. The stuck
agent MUST then take today's exit instead: one comment with the findings (and, for an unregistered
type, the runbook's name), then one update that adds `escalated` to the work bead and releases the
claim. This is the only case in which an agent labels a work bead, and it MUST stay in the skills
after the rollout; it is not dead code.

The degraded exit covers filing. A session without the helper also cannot respond or record a
fold, so two more rules apply to it, and both leave the bead exactly as it was:

- It MUST NOT claim a support-request. One it claimed is released at once (`open`, assignee
  cleared) and skipped for the rest of the session.
- A work bead it claimed that has a closed support-request blocker whose `resolution` is not
  `withdrawn` and whose id is not in the bead's `folded_requests` is released the same way and
  skipped. `bd` alone answers that check. Working the bead would be working without the answer.

The skip holds only inside one `/drain-beads` session. A router drain worker is a new session on
every dispatch and remembers nothing, so it makes both checks before it claims and ends without
claiming. The handler already counts consecutive unclaimed ends and stops redispatching at its
limit, which bounds the repeat.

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
  R -->|"any reason it cannot reconcile"| W["warn and exit successfully"]
```

- **Declaring.** The beads home module gains a list option of custom type names. Any module that
  needs a type appends its name next to the code that uses it. This project appends
  `support-request`; the handoff tooling MUST append `handoff` in the same change, so the option
  has a second user from the start.
- **Trackers.** A second list option holds the tracker roots. The deployment fills it in; it already
  runs an activation step per tracker to provision the client configuration.
- **Reconciling.** One small command reconciles one tracker. It reads the registered types from both
  places the runbook names, forms the union with the declared types, writes only when a declared
  type is missing, and then checks that every type registered before is still listed. It only ever
  adds. A type that is registered but not declared stays.
- **Which `bd`.** It runs the machine's wrapped `bd`, the one that sets
  `BEADS_DOLT_AUTO_START=0`, never a bare unmanaged one.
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
  verified on an older bd; an integration test MUST pin it on the current one. These integration
  tests live in an opt-in `integration-checks` attribute, as the helper's do.
- **The runbook** changes to describe the declarative path first and keeps the manual procedure as
  the fallback. Its guidance that a creator of typed beads falls back to an ordinary task does not
  apply to this type, and the runbook MUST say so.

The degraded exit above remains, for a machine or tracker this path does not reach.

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

Each row describes a stop that an agent files after the rollout. Nothing in the left column is
removed by this project: the skills, prompts and commands keep every one of those mechanisms for a
work bead that still carries a label. Two things go on writing such a bead. The degraded exit
writes a findings comment and `escalated` on a work bead, permanently, so the triager's handling
of an `escalated` work bead stays permanently too, including the `TRIAGER-ANSWER:` comment, the
`ANSWER-DOES-NOT-APPLY:` line and the "own decision already recorded" probe. Router code writes
`human` and `attention` on a work bead until its follow-up lands (see "Non-goals"); only the paths
that router code alone reaches may be removed after that.

### What changes, by place

In this repository:

- **`beads-lifecycle` skill**: a new reference for support-requests, which holds the filing,
  responding and fold rules; the escalation-labels, blocker-modeling and premise-freshness
  references; the trigger table.
- **`pb` drain skills**: `drain-stuck`'s escalate exit becomes "file support-requests", and its
  close of a moot bead goes through the helper's cancel verb when the bead has an open request;
  `drain-one` gains the respond branch for a claimed support-request. Neither restates the fold
  rule.
- **The `/pb:drain-beads` command**: its claim loop passes the ids of the requests the session
  filed to the claim step's existing skip option, for the rest of the session (filing step 7).
- **`pb drain show --probe`**, and the same line where `pb drain claim-next` prints it: reports the
  count of responses waiting to be folded.
- **The helper's delivery**: a home module with its own enable flag, the command's entry in the
  plugin binary-ownership check, a `uses` entry in each plugin whose skills call it, and its tldr
  page. It is `uses` and not `requires`, so the lifecycle skill still loads on a machine without
  the helper, where the degraded exit applies.
- **The beads home module**: the two list options and the activation step for declared custom
  types, plus the reconcile command and its tests.
- **Other producers of stuck beads**: bead grooming, and the phase-plan verifier's open-question bead.
- **Bead grooming's sweep**: skips the type, and skips a bead that has an open support-request
  blocker, so a bead it asked about is not picked up again on every sweep. When it starts on a bead
  whose request has closed, it folds the response first, under the lifecycle rule. The type skip is
  one type exclusion in its query; bd accepts a type name it has not registered in such a filter,
  so grooming gains no dependency on another plugin or on the type being registered.
- **`/pb:unblock-human-beads`**: the smallest change that lets it present a `human` support-request,
  take the operator's response and close it through the helper. That command already has a closing action
  among its terminal actions, so the change is one new class in its triage whose closing action goes
  through the helper, so that `resolution` and `responder` are set, and not only a query change. This is the operator's interface until the follow-up beads land.
  The class is recognised by the bead's type alone and is the FIRST class of the first-match
  rubric, ahead of the class for work that tears down worktrees, which reads a bead's text and
  would otherwise take a request whose action is such a teardown and close it with a plain close.
  The command presents the request's body and maps the operator's verb to its existing terminal
  actions: a response, a decline or a cancellation is its CLOSE; a send-back is its RELEASE; "not
  now" is its DEFER, which already needs the operator's explicit instruction; asking for context
  files the context request through the helper and is its LEAVE, with the label kept and the claim
  released; and an operator who cannot act now is its LEAVE too. Before it presents a request it
  folds any context answer that is waiting, under the lifecycle rule. Every close of a support-request
  by this command goes through the helper, including the close its freshness check makes, before
  the rubric, of a request whose blocked beads have all closed (`withdrawn`).
- **The unstick sweep**: its label logic; a bead whose open blockers include a support-request is
  validly blocked and is left alone; an open request that blocks no open bead is closed as
  `withdrawn`; and its close of a stale bead goes through the helper's cancel verb.
- **The conversion** (see "Conversion of existing beads"): a one-time command in the `pb` plugin,
  built like the unstick sweep, where `pb` lists the candidates deterministically and cheaper-model
  subagents judge each one. It is removed after its last run, which rollout step 5 allows to follow
  the follow-up for code-written stops.
- **The reference split-triager prompt** kept beside the handler's behavior docs: it reads the
  closed request where it reads the `stuck:` comment (see "A fault that says the work is too
  large").
- **The pool handler's completion check for triage roles** (constraint 7): the "asked for context"
  and "not now" outcomes, and a test that pins the work-role release it already accepts. Its
  behavior docs change first.
- **The escalation conformance tests** (see "Verification"), the label vocabulary guide, the drain
  operations guide, the custom-types runbook, and a new ADR that extends ADR 0105 (the label
  vocabulary) and ADR 0107 (escalating instead of parking) and supersedes the parts of them this
  design reverses: the escalate exit's label and comment, and the earlier rejection of a stuck
  agent going straight to a person.

In the deployment repository:

- The escalation-triager prompts (one per tracker) and the split-triager prompt, which pass the
  tracker root to the helper. The escalation prompts gain the order for a splittable fault (label
  the work bead, then close the request) and a first step that folds any context answer waiting on
  the dispatched request, pointing at the lifecycle rule without restating it. The split prompt
  reads the closed request.
- For the second tracker's triager, the read-only git commands on its repository (constraint 6),
  and a prompt line that the preserved work is on the branch the request names, not in the
  session's directory. Its isolation setting does not change.
- The queue definitions, if any needs the new type named.
- Putting the helper on the path of the roles that need it, and granting those roles the command.
- Filling in the list of tracker roots for the declared custom types, in the same apply as rollout
  step 1.

### Verification

Each required behavior is covered at the tier that can prove it.

| Behavior                                                                                                                                                                                                                                            | Tier                                                                                                                                                                                                                            |
| --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| The helper's own logic: one write per request, filing never releases, the release check, the degraded exit, the body layout, the refusals, the cancel order                                                                                         | Unit tests against a fake `bd`                                                                                                                                                                                                  |
| The count on `pb drain show --probe`, including that a `withdrawn` request is not counted                                                                                                                                                           | Unit tests against a fake `bd`                                                                                                                                                                                                  |
| The reconcile command's own logic                                                                                                                                                                                                                   | Unit tests against a fake `bd`                                                                                                                                                                                                  |
| The pool handler: the work-role release with an open blocker, and the two new triage outcomes                                                                                                                                                       | The handler's unit tests against its fake; the cases that need a real `bd` go in the handler's existing opt-in integration suite, not in its real-`bd` contract check, which is an attribute of the flake's `checks`            |
| `pb unstick`: a bead blocked by an open request is left alone; an open request that blocks no open bead is withdrawn                                                                                                                                | Unit tests against a fake `bd`                                                                                                                                                                                                  |
| The responses waiting to be folded, computed by the helper and by `pb`                                                                                                                                                                              | One shared table of cases that both unit suites read, so the two cannot drift                                                                                                                                                   |
| The helper is the only writer of `human` on a request an agent files, and writes it without `attention`                                                                                                                                             | The helper's unit tests (the conformance test scans label flags and cannot see a helper option)                                                                                                                                 |
| The drain guards still hold with the new skill text: the context budget, the pinned phrases, the release paths, the registered verbs                                                                                                                | The existing guard suites, updated in the same change as the text they pin                                                                                                                                                      |
| The `bd` behavior relied on: a request and its edge in one create; the blocker and dependent listings; which types a request can block; the forced close                                                                                            | Integration tests against the real `bd`, in an opt-in `integration-checks` attribute                                                                                                                                            |
| The `bd` behavior relied on: a blocked parent hides its children; a type filter accepts an unregistered type; `bd config set` replaces the custom-type list                                                                                         | The same integration tests                                                                                                                                                                                                      |
| The home module's options and activation step                                                                                                                                                                                                       | A module evaluation check, as the other home modules have                                                                                                                                                                       |
| Skill text: no skill but the lifecycle skill states the fold rule; the stop exit releases with no label; grooming's query excludes the type                                                                                                         | The escalation conformance test, each assertion with a negative control                                                                                                                                                         |
| Skill text: `escalated` is written on a work bead only inside the degraded exit; no skill writes `human` or `attention` with a label flag outside the paths kept for a labeled work bead                                                            | The same conformance test, replacing the assertion that pins today's escalate line                                                                                                                                              |
| Skill text: the drain command skips the requests its session filed; grooming's query skips a bead with an open request                                                                                                                              | The same conformance test, each assertion with a negative control                                                                                                                                                               |
| The conversion                                                                                                                                                                                                                                      | The operator's check of the dry run; its re-run check is unit-tested where a helper verb does it                                                                                                                                |
| Each changed router role produces its intended effect, and the helper reaches that role's tracker: the two escalation triagers dispatched on a support-request, and the split triager dispatched on a work bead whose closed request names the seam | An isolated smoke test before landing: the role is run once against a scratch router configuration, scratch state and a scratch tracker, with a negative control, as the repository's wiring rule for a changed role prescribes |
| A changed router role produces its intended effect; the type is registered in each listed tracker; the helper is on the path and granted in the role sessions                                                                                       | One live exercise after the operator's apply, which a test cannot prove                                                                                                                                                         |

The repository requires a changed router role to be smoke-tested in isolation before it lands and
exercised live once after the apply, so the last two rows are part of this work and not a later
check. The handler's real-`bd` contract check stays where it is; moving it out of the flake's
`checks` is not part of this project.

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
- Each support-request it files MUST carry `filed_by` set to `conversion`.

### Rollout order

1. Land the beads home module's two list options and the reconcile command first, then, in the same
   change or after it, the appends of `support-request` and `handoff` by the modules that need
   them, together with the deployment's list of tracker roots. The operator's next apply registers the types in
   every listed tracker.
2. Land the helper command, the fold count on `pb drain show --probe`, and the pool handler's
   completion change for triage roles, each with its tests. Build the integration checks once
   here, and stop if one fails: they confirm the `bd` behavior the rules in step 3 rely on. The
   handler change MUST be applied before step 3, or a triager that asks for context or defers has
   `human` written on its request.
3. Run the isolated smoke test of each changed triager role (see "Verification"). Then land the
   rule, skill and prompt changes together, in both repositories, so no agent files a
   support-request before responders know how to handle one. They take effect at the next apply,
   after which the live exercise in "Verification" runs.
4. Run the conversion dry run; after the operator's check, convert in batches.
5. Remove only the paths that nothing can reach any more. The degraded exit stays permanently, and
   so does the handling of an `escalated` work bead, which it writes. The handling of a work bead
   that router code labels `human` or `attention` stays until the follow-up bead for code-written
   stops lands.
   The conversion MAY be run again after that follow-up lands.

### Room for the operator interfaces

Both follow-up interfaces fit without further design changes:

- "Blocked on me" is `bd ready --type support-request --label human`, which already hides a request
  waiting on context.
- A request whose context request has been answered needs an agent's fold before it reads
  complete. An interface that is not an agent session MUST either have an agent fold first or show
  the answers still waiting beside the body; the helper's listing of responses waiting to be folded
  works on a request as it does on a work bead.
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
- A request copies no label from the work bead; the filer names any labels to add.
- The count of responses waiting to be folded is printed by `pb drain show --probe`.
- Responses go through the helper and, later, the operator's own tooling. `bd human respond` and a
  bare `bd close` are not supported response paths.
- The helper's four rules: one write for a request and its edge; filing never releases; one exit on
  a failure; the conversion looks for its own earlier requests before it files.
- A test that needs a real `bd` is an integration test; unit tests use a fake.
- A general dependency capability for the connector, whose dependencies have types, is wanted but
  is not part of this work. The helper runs `bd` in a triager's session.
- A fold is an agent's work and takes judgment: it may rewrite the bead, split it, close it or
  change nothing, and it keeps the exchange out of the bead. The helper records a fold and never
  performs one. This holds for a context answer folded into a request as well (2026-12-09).
- Only the operator refuses a request; an agent or a triager that would refuse hands it up
  (2026-12-09).
- An agent left with no way forward after a refusal files a new request that describes the
  situation, as any stuck agent does. It is not the refused ask again, and the response may be to
  cancel the work, to take a different direction, or something else (2026-12-09).
- The second tracker's triager reads preserved work from the branch the request names, with
  read-only git commands; the handler's worktree lookup is not changed (2026-12-09).
- A session without the helper does not claim a support-request, and releases unchanged a work bead
  that has a response it has not folded (2026-12-09).
- A failed ask triggers a best-effort rollback of the asks already filed for that stop; the agent
  passes the ids, and the repeat check ignores withdrawn requests (2026-12-09).

## Calls made by the author, for the operator to check

- The metadata keys and the `resolution` values.
- The edges are the only link, so one request can block several beads, and an agent adds its bead
  to an open request that already asks the same thing.
- The fold record is a list on the blocked bead.
- The agent that claims the work bead folds and then continues in the same session; it does not
  fold and release.
- A fold adds one line to the bead's notes naming the request and the decision, and leaves the
  statement of intent alone unless the response changes the intent.
- An agent files straight to the operator with `human` alone; `attention` stays with `hand-to-human`.
- The triager does not answer the same matter twice; the follow-up goes to the operator.
- Who folds a context answer into a request: the agent that next takes it up (an agent responder
  at its claim, the triager at its dispatch, the `/pb:unblock-human-beads` session before it
  presents the request).
- The helper's amend verb has an append form and a replace form.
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
- The names `folded_requests` (a JSON array of ids), `filed_by` and `responder`.
- What is folded for each `resolution`.
- The release step releases when the work bead has any open blocking edge, and does not otherwise.
- A session does not claim a request it filed itself.
- Bead grooming folds when it starts on a bead, and skips a bead with an open request.
- The helper is a `uses` dependency of the plugins that call it, and its absence is a third case of
  the degraded exit.
- The `responder` value written with `resolution` tells who responded; the rung label does not.
- The priority of a request that blocks several beads is the highest of theirs.
- The order when work is cancelled: the requests are withdrawn before the work bead is closed, and
  a bead still blocked by a request that stays open is closed with bd's force option.
- The reconcile command warns and succeeds on every failure, not only an unreachable server.
- The not-now verb takes an absolute UTC time.
- A request is filed in the tracker of the bead it blocks.
- The new ADR supersedes parts of the earlier escalation ADRs, and does not only extend them.
- Who may use the other verbs: an agent responder responds, asks for context or hands up; the
  triager may also send back and defer; an agent or the triager cancels work only on the evidence
  named in the table.
- The helper is its own command and follows ADR 0135's two conventions for drain verbs (the
  `outcome=` first line, and no free text on a flag).
- A splittable fault: the triager labels the work bead for split review before it closes the
  request.
- The filer MUST name the labels its tracker requires, and the helper does not check them.
- `/pb:unblock-human-beads` places the new class first in its rubric, and closes a request only
  through the helper.
- A request is sent back at most once.
- A router drain worker without the helper checks before it claims and ends unclaimed.
- The conversion is a one-time command in the `pb` plugin.
- New real-`bd` tests for the handler go in its opt-in integration suite; its existing contract
  check under the flake's `checks` is left where it is.

## Left to the builder

- The helper's name, language and package home, following the two existing helper commands.
- How the pool handler's check for triage roles recognises the "asked for context" and "not now"
  outcomes.
- How a claimed unlabeled support-request is isolated, since most responses need no worktree.
- Rule identifiers and wording in the skill references.
- The test design, within the two tiers: unit tests against a fake `bd`, and integration tests
  against the real one.
- The batch size and report format of the conversion.
