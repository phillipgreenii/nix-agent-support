# drain-one reference: per-bead rules

Read in full BEFORE step 4 (DELEGATE) of `SKILL.md`. This file holds the per-bead rules every drain applies; the loop-only rules (claim sourcing, epic drill-down, the freshness SELF-CHECK, `--monitor-if-empty`) stay in that command. `ID`, `<work-branch>`, the release policy, session mode and tracker section are defined in `SKILL.md`.

- Orchestrator vs subagent: CLAIM, GATE, CLEANUP, CLOSE stay in THIS session;
  each bead's IMPLEMENTATION goes to one subagent and its LANDING to another
  (both dispatched serially — never fan out claiming, landing, gating, or
  closing across concurrent subagents). The orchestrator reads the BEAD, never
  the docs the bead references; briefs carry pointers (ids + absolute paths),
  never transcribed content.
- Subagent dispatch (step 4/6) is ASYNC. Do NOT call `ScheduleWakeup`: end the turn; the task
  notification resumes you. Ending the turn means only "waiting for this subagent", never that
  the drain is finished (`drain-beads.md`, DL-1 to DL-5). A DISPATCHED subagent gets no such
  notification for its own backgrounded work and MUST block on it in the same turn (`bgwait`,
  `Monitor`; the worked example is in the `pb:drain-implementer` and `pb:drain-lander` agent
  definitions), except one that dispatches Agent children, which waits by ending its turn.
- All changes start in a worktree/workforest keyed to the bead id — never a
  primary branch.
- Post-deploy-only verification uses a `pn:applied` gate on a verification child
  bead, NOT the `human` label on the IMPLEMENTATION bead. Reserve `human` for work that
  genuinely needs a person — which, where no gate could ever resolve, is exactly that
  verification child itself (see the gating-scope rule below).
- A bead an agent cannot finish is ESCALATED (`escalated` plus a findings comment, claim
  released in the same update), never labeled `human` by the agent: the escalation-triager
  decides, and only a bead it cannot resolve reaches the operator as `human` + `attention`
  (`beads-lifecycle` LV-1..LV-4, `beads-lifecycle` `references/escalation-labels.md`). `human` means A
  PERSON IS THE BLOCKER, never "not workable right now". All escalating, mooting, and
  dependency conversion goes through the
  `pb:drain-stuck` skill, which enforces the freshness probes (F-1..F-10, `beads-lifecycle` `references/premise-freshness.md` and `beads-lifecycle` `references/premise-freshness-probes.md` of `beads-lifecycle`), the
  blocker classification (D-1..D-10, `beads-lifecycle` `references/blocker-modeling.md`), outcome-shaped preconditions (P-1..P-5, `beads-lifecycle` `references/handoff-preconditions.md`),
  bounded re-escalations, and edges-and-label-before-release ordering (D-5, D-6 in `blocker-modeling.md`,
  B-2/B-3).
- A handoff bead is dispositioned at UNDERSTAND via
  `beads-lifecycle:handoff-bead` — never isolated, delegated, or executed as an
  instruction.
- Gate ordering is enforced by `pb gate attach-verified-child` (deferred-first,
  confirm-by-READINESS, all-gates-then-un-defer). Exit 5 leaves the child
  safely deferred; exit 21 means the child may be workable — in both cases the
  impl bead MUST NOT be closed.
- The orchestrator MUST NOT persistent-`cd` into a bead worktree
  (`.worktrees/<id>`, `.claude/worktrees/<name>`) or a workforest set root: the
  harness rewrites the environment block to pin the session there
  Use `git -C <abs>`, absolute paths, or a `( cd ... )`
  subshell; the orchestrator's own cwd stays the canonical root. The
  `pb:drain-implementer` and `pb:drain-lander` agent definitions bind subagents
  the same way (the lander more strictly: literal absolute paths only, no subshell).
- Transient infra failures (bd/dolt server blip, git `index.lock` contention, a
  lost ff-race) are NOT "stuck": back off briefly and retry. Only a genuine,
  repeatable failure routes to STUCK.
- Never use `--no-verify`; fix hook violations instead.

### Situational rules (Read the named file in full when its topic applies)

- teardown ordering for a workforest set, or any wish to force its removal: `references/finish.md`;
- a curated packet's stamp refusal: `references/delegate-curated.md`;
- an OVERSIZE or UNDER-SCOPED packet, or a leftover-isolation follow-up: `references/hazards.md`;
- your own session possibly pinned: `references/land-pinned.md`;
- the canonical clone off its primary branch or dirty, a persistent `bd` failure (schema-migration
  refusal, a `DOWN` router resource), the `bd` claim lease or `bd reclaim`, or a brief or bead that
  mentions mutation testing: `references/hazards.md`;
- the landing strategy's push, draft-PR and local-only limits: `references/land.md`;
- `pn:applied` gating scope for a `done-pending-apply-verification` outcome: `references/post-deploy-gate.md`;
- unpushed commits after a local land: `references/finish.md`.

### Which agent receives a drain dispatch

Every drain dispatch names its agent, so a drain session's own model and effort never decide its
subagents' (ADR 0113, decision D4 of the pg-router role model change). The agents' frontmatter
fixes model and effort.

- Every UNCURATED-PATH implementation dispatch and every re-dispatch of it goes to
  `subagent_type: "pb:drain-implementer"`.
- Every lander dispatch and every lander re-dispatch goes to `subagent_type: "pb:drain-lander"`.
- No dispatch passes `model` or `effort`.
- An unavailable agent type fails the dispatch: route the bead to `pb:drain-stuck`. There is no
  fallback to `general-purpose` (fix forward, D9).
- A class of work that needs a stronger model or effort gets its own agent definition plus a rule
  in this section naming when to use it, never a per-dispatch override.
- The CURATED PATH (`plan-decompose:packet-implementer`) is unchanged.
