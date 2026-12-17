# A stop on a work bead becomes a support-request bead

**Status**: Accepted (design approved by the operator; the plan's decisions approved with the plan). Extends [0105](0105-bead-label-vocabulary-for-escalation-and-operator-attention.md) and [0107](0107-pb-drain-stuck-escalates-instead-of-parking-for-a-person.md), and supersedes the parts of them named under "Supersedes" below.
**Date**: 2026-12-17
**Deciders**: Phillip Green II (operator rulings recorded in the design spec `docs/superpowers/specs/2026-12-08-support-request-beads-design.md`, 2026-12-08 and 2026-12-09)

The key words MUST, MUST NOT, SHOULD, SHOULD NOT and MAY in this record are to be read as in RFC 2119.

## Context

A drain agent that could not finish a bead escalated the work bead itself: ADR 0107 has it write a
comment and add the label `escalated`. The question, the response and the work then share one
bead, so the bead has to carry an exchange, the label has to say both "stuck" and "waiting for an
answer", and the agent that resumes the work has to read its own history to find the answer. ADR
0107 also rejected a stuck agent going straight to a person, so every stop passed through the
escalation triager first.

## Decision

1. **A stop on a work bead becomes its own blocking bead**, of type `support-request`, joined to
   the work bead by a plain `blocks` edge (never parent-child). This covers every stop, faults
   included. A request and its first edge are created in one `bd create`.
2. **One type, three kinds** held in metadata (`kind`: question, action, fault), stated from the
   filer's point of view. The responder need not be the operator. The response is a single one,
   in the close reason, with `resolution` (answered, done, declined, withdrawn) and `responder`
   (agent, triager, operator) in metadata.
3. **The filer judges the rung.** A request MAY carry no routing label, and an agent
   (`/drain-beads`) picks it up. The filer prefers `escalated` and goes straight to `human` when a
   person is required. A request copies no label from the work bead. Stops written by router code
   start on `escalated`.
4. **The escalation path to the operator stays**, on the support-request: the same two label sets
   and the same `hand-to-human` ordering rule of ADR 0105 apply to a request.
5. **Only the operator refuses a request.** An agent or a triager that would refuse hands it up.
   An agent left with no way forward after a refusal files a new request that describes the
   situation.
6. **A response ends the request and the work bead returns to the work queue.** A fold is an
   agent's work and takes judgment (rewrite, split, close or change nothing); the helper records
   a fold and never performs one. The fold rule is written once, in the `beads-lifecycle` skill,
   and no other skill restates it. `pb drain show --probe` prints the count of responses waiting
   to be folded.
7. **Missing context is a support-request on the support-request**, not a flag. Context is scoped
   to the ask: enough to respond without opening another bead.
8. **A helper command owns the writes.** The skill states what a body must contain; the layout is
   the helper's. The helper's four rules: one write for a request and its edge; filing never
   releases; one exit on a failure; the conversion looks for its own earlier requests before it
   files. A failed ask triggers a best-effort rollback. A session without the helper does not claim
   a support-request. `bd human respond` and a bare `bd close` are not supported response paths.
9. **Custom types are registered declaratively**, for any type, by a reconcile command.
10. **Existing beads are converted** by a cheaper-model subagent. Bead grooming skips the type.
    The operator command-line tool and web page are out of scope. A test that needs a real `bd`
    is an integration test, and unit tests use a fake.

### Decisions the plan makes

- **Helper name and home.** `support-request`, a Go command in its own module under `packages/`,
  following `hand-to-human` and `handoff-create` in delivery and `pb` in language, because it has
  18 verbs and ordering logic.
- **Reconcile command.** `bd-reconcile-types`, bash, in its own package, built like the two
  existing helpers.
- **The fold count.** A `fold=<n>` pair appended to the first line of `pb drain show --probe` and
  of the claimed line of `pb drain claim-next`; `fold=unknown` when `bd` fails.
- **Triage completion.** For `close-or-triage`, a bead that is open with an open `blocks`
  blocker, or deferred to a future time, is a finished dispatch.
- **Isolating a claimed request.** None. The respond branch creates no worktree and no lease; a
  response that needs a repository reads it by path.
- **Rule identifiers.** `SR-1` to `SR-13`, in a new `references/support-requests.md` of the
  `beads-lifecycle` skill.
- **Conversion.** `pb convert-stops prepare` and `report`, the command `/pb:convert-stops` and the
  agent `pb:convert-batch-worker`; batches of 10; the dry run covers the first batch only, and
  reaches the operator as a `question` support-request on the `human` rung.
- **Landing order.** Responder-side changes land first and filer-side changes last, with
  dependency edges between the packets, so any apply in between leaves a consistent system.
- **Operator applies.** Two: one after the responder-side work, one after the filer-side work. The
  filer-side packets are gated on the first.
- **Removals.** Nothing is removed by this work. Every old path stays until the follow-up for
  code-written stops lands; one removal bead is filed, blocked by that follow-up.
- **The shared case table.** Two byte-identical copies, one per Go module, and a check that fails
  when they differ, because each unit suite's nix source is its own package directory.
- **Who may run which verb.** The tool approver is the one policy point: it approves the helper's
  verbs for every session and abstains on `decline`, so an attended session's `decline` goes to
  the operator's permission prompt and an unattended session's is refused. Roles get the helper on
  their `PATH` and no per-role grant.
- **The triagers' fold step.** The two escalation triagers are granted the `Skill` tool for the
  `beads-lifecycle` skill, so their prompts point at the fold rule.
- **The tracker root is optional on the helper.** `--bd-dir` is accepted on every verb, a triager
  prompt MUST pass it, and a skill omits it, as `hand-to-human` does.
- **A converted request keeps `attention`.** A bead that already carries it was handed off, so the
  conversion keeps the label on the request it files. `file` accepts `--label attention` only with
  `--meta filed_by=conversion`, and refuses `human` and `escalated` as labels, because the rung
  flag owns them.

## Supersedes

- **ADR 0107, decision 1 (the ESCALATE exit):** the label `escalated` and the comment written on
  the stuck work bead. The stop is filed as a support-request that blocks the work bead. The
  degraded exit (the helper unavailable) and router code that has not moved yet still label the
  work bead.
- **ADR 0107, the earlier rejection of a stuck agent going straight to a person:** a filer MAY
  file on the `human` rung directly when a person is required.
- **ADR 0105:** the statement that a stuck work bead is what the triager reads. The triager reads
  support-requests, and still reads a labeled work bead.

Everything else in 0105 (the two label sets, strict writes, `hand-to-human` and its ordering) and
in 0107 (CLOSE-AS-MOOT, CONVERT-TO-DEPENDENCY, DEFER-ON-EVENT, the `NEEDS:` vocabulary) stands.

## Consequences

- A triager and the operator meet two shapes: a support-request, and a labeled work bead (from the
  degraded exit and from router code until the follow-up lands). The guides describe both.
- The work bead stays clean: the exchange lives on the request, and a fold records the outcome.
- Rollout is slower by design: two operator applies and responder-side changes first.
