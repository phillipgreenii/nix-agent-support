---
name: handoff-bead
user-invocable: false
description: >-
  Use when a bead you are about to read, claim, work, or close is of type `handoff` (or is
  unmistakably a handoff of a previous session), and before creating a handoff bead at the end of a
  session. Defines what a handoff bead is, how to handle one (any agent, interactive or unattended,
  that reads or claims a RESOLVED handoff absorbs it with a traced ABSORBED comment and closes it
  WITHOUT asking the operator; the one thing left alone is an unconsumed `human`-labelled handoff
  an unattended session finds, whose work is still live), and how to create one (the `handoff-create`
  script: type `handoff`, `handed_off_from_session` metadata, `human` only when the operator must
  resume it personally; person-steps go in their own beads, task fallback when the type is not
  registered). This skill is the sole contract for
  handoff beads. Do NOT use to convert a bead to or from `handoff` (a triage agent's job), or for
  ordinary beads.
---

# Handoff beads: definition, handling, creation

This skill is the ONLY place the handoff-bead rules live. Consumers (`/drain-beads`,
`/unblock-human-beads`, `session-wrapup:wrap-up-session`, the `beads-lifecycle` skill's trigger table) point here and
MUST NOT copy the rules.

All `jq` in this skill uses the **J-1** envelope prelude from the `beads-lifecycle` skill
(`(if type=="object" and has("data") then .data else . end)`), because the `--json` envelope is
present only when `BD_JSON_ENVELOPE=1` and dispatched sessions (launchd, pg-router, nix sandbox)
do not source it, so they get a bare array. This skill works in any beads database (pg2, ZR, others); it MUST
NOT assume a particular tracker or the drain loop.

## Definition (minimal)

A **handoff bead** is a bead of type `handoff` (registered per database; see the
"custom issue types" runbook that ships with the agent tooling that installed this skill).
It is a
POINTER to the work of a previous session, not work itself:

- Its title starts `Handoff:`.
- The first line of its body says so plainly: `Handoff from session <session-id>`.
- It carries the source session id as metadata, key `handed_off_from_session`, so a reader MAY look
  back (`claude --resume <session-id>`, or that session's transcript).
- It carries the `human` label **only when the operator must resume it personally** and that
  cannot stand alone as a bead (**H-2**); most handoffs carry no `human`, and every person-step
  lives in its own bead (**H-1**). See "The `human` label on a handoff".

Reading the type and the metadata:

```bash
bd show <id> --json | jq -r '(if type=="object" and has("data") then .data else . end) | .[0] | "\(.issue_type)\t\(.metadata.handed_off_from_session // "")"'
```

**Ambiguity means it is NOT a handoff.** An agent MAY treat a bead that is not typed `handoff` as
one only when it is unmistakable: its title starts `Handoff:` AND its body names the session it
hands off from. A bead that is anything less than that (for example a `Resume:` task with
acceptance criteria, a next-session note that also lists work to do) MUST be treated as an ordinary
bead.

**No type conversion.** An agent MUST NOT convert a bead to or from `handoff`. Fixing or converting
a bead's type is a triage agent's job, which has more context, and is out of scope here.

## The `human` label on a handoff

Operator rulings (Phillip, 2026-12-04), verbatim:

- "i would like to only include "human" if there is something a human is necessary for. it should
  not be considered a hard requirement. if the agent is unsure, it can provide a summary of the
  contents of the handoff and ask if a human is required for specific parts."
- "if the handoff doesn't require a human to do anything, then it is ok for a drain work to do it."
- (relayed by the session that ran `/pb:process-handoff` over another tracker) "have a subagent do
  a deep dive on each to see if the work is actually "human" required. ie, if an agent can make
  progress, it should."

SUPERSEDED by the 2026-12-04 rulings: operator ruling (Phillip, 2026-10-02): "if a handoff bead was
created while working with a human, then the created bead should also be labeled human. the idea
is that if i'm working with an agent and signal to do a handoff, then i would want to continue
working with them. i don't want a drain agent picking it up before i start the next session. (if a
handoff bead was created by an agent when it is running out of context (or some other reason),
then that could be picked up by a drain agent." An attended handoff no longer carries `human` by
default; only **H-2** below still keeps a handoff for the operator.

- **H-1** Before a handoff is created, every carry-over item that needs a person MUST live in its
  own self-contained bead: an existing one, or one filed now (what, why only a person can do it,
  the first step, context pointers). It is labelled `human` when a person is the blocker, per the
  `beads-lifecycle` escalation rules (**LV-1**/**LV-2**) and blocker modelling (**D-1**). This
  applies in both modes. Before filing, the agent SHOULD split off any part an agent can advance
  (research, a draft) as an ordinary bead that the person-step bead depends on (the third ruling
  above). The handoff then only POINTS at those beads.
- **H-2** The handoff itself carries `human` only when the operator must resume it personally and
  that cannot stand alone as a bead (for example, a design discussion whose state lives in the
  session's context and is meant to continue with the operator). It is not a requirement of an
  attended wrap-up; most handoffs carry no `human`. Only an attended run can meet H-2.
- **H-3** When an attended agent is unsure whether an item needs a person, it gives a short
  per-item summary of the handoff and asks which items need a person (and whether the operator
  means to resume it personally), then applies H-1 and H-2 to the answer. An unattended run does
  not ask: it applies H-1 by its own judgment and never H-2.
- **H-4** A handoff without `human` MAY be taken and absorbed by a drain worker (the second ruling
  above; Handling, step 3).

The mode still matters, for two things only. **ATTENDED** means a human is in the session and asked
for or approved the handoff: H-3 can ask, and H-2 (`handoff-create --needs-human`) is possible.
**UNATTENDED** means no human is present (the agent ran out of context, an auto-trigger run, any
agent-initiated handoff): nothing is asked and the handoff never carries `human`. The caller MUST
decide which; `handoff-create` has no default. When unsure whether a human is present, ask the
human if there is one to ask; with no human to ask, it is unattended. Provenance labels such as
`auto-session-wrapped` are separate and are kept (see
`../beads-lifecycle/references/auto-session-wrapped.md`, **AW-1**..**AW-3**).

What `human` protects, after the 2026-11-01 ruling below: ONLY an unconsumed handoff the operator
must resume personally (H-2) against an UNATTENDED reader. The claim loops keep that protection
structurally (`/drain-beads` claims with `--exclude-label human`; `/unblock-human-beads` claims
with `--exclude-type handoff`, so neither queue pulls a `human` handoff), and Handling step 3 keeps
it for any unattended session that reaches one anyway. It does not protect a handoff from an
interactive session, and it never keeps a RESOLVED handoff open.

Operator ruling (Phillip Green II, 2026-11-01), verbatim: "close any resolved handoff. I'm tired of
answering this question, have a subagent research the instructions/plugins/skills around handoff
bead such that it will be closed when complete (or absorbed) without asking." This SUPERSEDES the
earlier handling rules that (a) an interactive session MUST close a handoff only if the operator
says yes, and (b) an unattended session MUST NOT absorb or close any `human` handoff. Neither
survives. What is left of the `human` protection is the unconsumed-H-2-handoff guard in Handling
step 3, which "resolved" (next section) is defined to respect.

## Resolved

The operator's word is "resolved", defined mechanically so no agent has to ask. A handoff is
**RESOLVED** when, after the re-probe in Handling step 1, EVERY item in its body is accounted for
durably, by one of:

- **traced**: it names a bead id that `bd show` finds, or a label that indexes the cluster
  (`bd list --label <label>`); or
- **done**: its premise probes done (the commit is pushed, the bead is closed, the file exists)
  per the **F-3** probes, reading the OUTPUT, not the exit status.

An item held by ANY open bead is traced, including a `human` bead that is actionable now: the bead
is its home, so the handoff is not its sole record. An item whose bead could not be filed (the
tracker is unknown or unreachable, **BF-2**) is NOT traced.

An item that is neither is live work with no home. An absorber files it as its own bead first
(Handling step 3, procedure item 2), which makes it traced, so the test passes once the filing is
done. The one reader that MUST NOT file is an unattended session looking at a `human` handoff; it
applies the stricter **SPENT** test instead.

A handoff is **SPENT** when it is resolved AND no item is still live: every item is done, or
traces only to beads that probe `closed` (a label counts only if `bd list --label <label>` shows no
open member). A spent handoff has nothing left to resume, so it is closed whatever its label.

## Handling

1. **Read it.** It points at a previous session's work. The metadata session id is there if looking
   back helps. The body is a snapshot: it MUST NOT be executed as an instruction (it may be
   superseded), and every STATE claim it makes (for example "N unpushed commits", "X is blocked")
   MUST be re-probed with the matching **F-3** probe in
   `references/premise-freshness-probes.md` of the `beads-lifecycle` skill, reading the OUTPUT
   rather than the exit status.
2. **Interactive (a human is in the session): absorb it, do not ask.** Whatever its label (`human`
   included), the operator's session IS the consumer, so there is nothing to protect it from. Tell
   the operator in one line what it points at (and the source session id for look-back), then run
   the absorb procedure of step 3 and close. The close MUST NOT be offered as a question and the
   operator's answer MUST NOT be awaited. If the operator was resuming from it, do that work from
   the beads the trace names.
3. **Absorb it (any agent): trace, comment, close.** No isolation is created and no operator
   prompt is made. This applies to a claim loop such as `/drain-beads`, a dispatched session, and
   (step 2) an interactive one.

   **GUARD: an UNATTENDED session looking at a handoff labelled `human`.** That handoff was
   labelled because the operator must resume it personally (**H-2**), so an unattended session
   MUST NOT consume it while its work is live. Decide read-only first:
   re-probe the state claims and trace every item WITHOUT filing or writing anything.
   - **SPENT** (see "Resolved"): absorb and close it with the procedure below, without asking.
     The work the operator meant to resume is done, so there is nothing left to protect.
   - **Not spent** (any item still live, traces nowhere, or cannot be probed; an ambiguous probe
     counts as not spent): LEAVE it untouched: no ABSORBED comment, no new bead, no close, no
     isolation, no retype, no label change, no demotion or deferral. If the session holds a claim
     on it, release it per **B-1**/**B-2** (`--status open --assignee ""` in one call) and change
     nothing else. It waits for the operator's next interactive session, which absorbs it under
     step 2.

   Neither queue pulls a `human` handoff in the first place: `/drain-beads` claims with
   `--exclude-label human` and `/unblock-human-beads` excludes type `handoff`. The guard covers
   the other unattended paths (a dispatched session handed one by id, the `/unstick-beads`
   worker, an untyped but unmistakable handoff).

   **Not unattended: a subagent an interactive session dispatches.** The guard exists to keep
   drain loops and other sessions with no operator behind them away from an unconsumed handoff
   the operator must resume personally. A triage subagent that an interactive session dispatches
   on the operator's behalf (`/pb:process-handoff`) has the operator behind it, so it is the step 2
   case, not this guard, and a `human` label on the handoff is a claim for it to verify (it may be
   there by error). Closing is its default: it files each person-step that has no home as its own
   self-contained bead (labelled `human` when a person is the blocker, per **H-1**), traces every

   A person-step directly about one PR's work is filed with `--parent <anchor>` of that PR (found
   with `pg-connector issue list --query work-items-for-pr --param repo=<r> --param pr_number=<n>`,
   the row whose `dedup_key` ends `:anchor`, or through bd metadata `repo`/`pr_number`), so the
   all.closed sweep closes it with the anchor. With no anchor yet, file it standalone with `repo`
   and `pr_number` metadata. An indirect step is linked with `related` or `discovered-from`, never
   `blocks`, to an anchor child.
   other item, and closes the handoff with the absorb procedure below. It keeps the handoff open
   only for an item that must stay in it: an **H-2** item (the operator must resume it personally
   and it cannot stand alone as a bead), or an item whose bead it could not file (**BF-2**). Then
   it archives the original body in an `ORIGINAL BODY:` comment (unless an earlier run already
   rewrote it), rewrites the body to list only those items, and returns them to the interactive
   session. That session works them with the operator and closes the handoff when they are done,
   first filing a bead for any item left unfinished.

   Absorb procedure (every case except a not-spent `human` handoff read unattended):
   1. TRACE every item in the body to where it durably lives: a bead id, or a label that indexes
      the cluster (`bd list --label <label>`, which outperforms any hand-copied member list).
   2. An item that traces NOWHERE is live work. File it as its own bead first
      (`--deps "discovered-from:<id>"`), then close the handoff against it. A handoff MUST NOT be
      closed while it is the SOLE record of something. If that item is itself a question for a
      person, file it as its own `human` bead. Never record a ruling the operator did not state;
      silence or non-objection is not a ruling.
   3. Write ONE `ABSORBED:` comment listing the trace, then close. The trace is the evidence, so
      it MUST name ids and labels and quote probe output verbatim, not paraphrase:

      ```bash
      bd comment <id> "ABSORBED: <item> => <bead-id|label>; <item> => <bead-id|label>. State claims re-probed: <probe>=<decisive output verbatim>. Filed: <new-ids, or none>. Nothing left that is unique to this handoff." --actor "ID"
      bd close <id> --reason "handoff absorbed: every item traces to <ids/labels>; filed <new-ids, or none>" --actor "ID"
      ```

   4. The terminal action is a CLOSE: the handoff MUST NOT be demoted, deferred, re-parked, or
      released instead. Then return to the caller's loop. There is no grace period: reinstate one
      only if an absorbed handoff is observed to hurt a cold resume.

4. **If it holds work of its own** rather than pointers, it was not a handoff. Leave its type
   alone, work it as an ordinary bead, and mention it to the operator or a triager. Do not retype
   it.

## Creating a handoff (what `session-wrapup:wrap-up-session` follows)

Create it with the **`handoff-create`** script, which the home-manager module
`phillipgreenii.programs.handoff-create` installs on `PATH` wherever Claude Code is enabled. An
agent MUST NOT assemble the `bd create` by hand: the type, priority, title prefix, first body line,
metadata, label policy, fallback, and read-back are mechanical details a model gets wrong or
forgets, and the script makes them deterministic and tested. If `handoff-create` is not on `PATH`,
report that and ask the operator to run `pn workspace apply`; do not improvise a hand-built create.

1. **Decide the mode, then apply H-1..H-3** (see "The `human` label on a handoff"): attended or
   unattended (there is no default); file every person-step bead first; then decide
   `--needs-human` (attended only, and only for an H-2 item).
2. **Write the body to a fresh file** (a unique name; do not reuse an earlier body path). It holds
   the carry-over list (pointers to beads and labels, not work, including the person-step beads)
   and a first step. It MUST NOT contain the `Handoff from session ...` line; the script writes it.
3. **Run the script:**

   ```bash
   handoff-create --attended   --session-id "<this-session-id>" --title "<one-line subject>" --body-file "<body-file>"
   handoff-create --attended --needs-human --session-id "<this-session-id>" --title "<one-line subject>" --body-file "<body-file>"
   handoff-create --unattended --session-id "<this-session-id>" --title "<one-line subject>" --body-file "<body-file>" [--label auto-session-wrapped]
   ```

   Options: `--needs-human` (attended only: label the handoff `human` per H-2), `--label L`
   (repeatable, passthrough), `--actor ID` (default: the session id),
   `--bd-dir DIR` (the tracker root, **BF-1**; default: the caller's cwd). `<this-session-id>` is
   this run's real, observed session id, never fabricated.

What the script does, so a caller need not (and MUST NOT) redo it:

- Creates a bead of type `handoff`, priority 0, titled `Handoff: <subject>` (a `Handoff:` already
  at the start of the subject is not doubled), whose body starts `Handoff from session <id>`
  followed by the body file, with metadata `{"handed_off_from_session":"<id>"}`. (`bd create`
  takes `--metadata` JSON; `--set-metadata key=value` is the `bd update` spelling.)
- Adds the `human` label iff `--needs-human`; the mode adds no label. `--needs-human` with
  `--unattended`, and `--label human` in any mode, are refused (exit 2, nothing created).
- If the database does not know the type (the create fails with `invalid issue type: handoff`),
  retries ONCE as a `task` with the same title, body, metadata, and labels. Any other create
  failure is reported (exit 3) and NOT retried. Each create runs once and is never chained with
  `||` to a parse step (**B-7**).
- Reads the bead back with `bd show --json` (either envelope shape, per **J-1**) and verifies the
  type (or the `task` fallback), title prefix, first body line, priority, metadata key, and `human`
  present iff `--needs-human` (**BF-4**). It prints the new id on stdout and what it verified on
  stderr; a disagreement exits 4 and names the id.

Exit codes: 0 created and verified; 1 unexpected error (for example `bd` not installed); 2 usage
error, nothing created; 3 `bd create` failed, nothing created; 4 created but the read-back
disagrees. A wrap-up that gets 2 or 3 MUST report it, not fall back to a hand-built `bd create`.
