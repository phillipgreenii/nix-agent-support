# drain-one reference: per-bead rules

Read in full BEFORE step 4 (DELEGATE) of `SKILL.md`. This file holds the per-bead rules every drain applies; the loop-only rules (claim sourcing, epic drill-down, `--monitor-if-empty`) stay in that command. `ID`, `<work-branch>`, the release policy, session mode and tracker section are defined in `SKILL.md`.

- Orchestrator vs subagent: CLAIM, GATE, CLEANUP, CLOSE stay in THIS session; each bead's IMPLEMENTATION goes to one subagent and its LANDING to another (both dispatched serially — never fan out claiming, landing, gating, or closing across concurrent subagents). Briefs carry pointers (ids + absolute paths), never transcribed content.
- Subagent dispatch (step 4/6) is ASYNC. Do NOT call `ScheduleWakeup`: end the turn; the task notification resumes you (`loop` mode only; see `worker-mode.md`). Ending the turn means only "waiting for this subagent", never that the drain is finished (`drain-beads.md`, DL-1 to DL-5). A DISPATCHED subagent gets no such notification for its own backgrounded work and MUST block on it in the same turn (`bgwait`, `Monitor`; see the agent definitions), except one that dispatches Agent children, which waits by ending its turn.
- Step 5 tests each `RULINGS:` line of the implementer's report against DEC-1: a line that records a MAJOR decision voids `done` and is a DEC-4 stop (STUCK), before anything lands. If your loaded rules have no DEC section, report stuck as before.
- All changes start in a worktree/workforest keyed to the bead id — never a primary branch.
- Post-deploy-only verification uses a `pn:applied` gate on a verification child bead, NOT the `human` label on the IMPLEMENTATION bead. Reserve `human` for work that genuinely needs a person.
- A bead an agent cannot finish is ESCALATED (`escalated` plus a findings comment, claim released in the same update), never labeled `human` by the agent: the escalation-triager decides, and only a bead it cannot resolve reaches the operator as `human` + `attention` (`beads-lifecycle` LV-1..LV-4, `references/escalation-labels.md` of `beads-lifecycle`). `human` means A PERSON IS THE BLOCKER, never "not workable right now". All escalating, mooting and dependency conversion goes through `pb:drain-stuck`, which enforces the freshness probes (F-1..F-10, `references/premise-freshness.md` of `beads-lifecycle`), the blocker classification (D-1..D-10, `references/blocker-modeling.md`), outcome-shaped preconditions (P-1..P-5) and edges-and-label-before-release ordering (D-5, D-6, B-2/B-3).
- A handoff bead is dispositioned at UNDERSTAND via `beads-lifecycle:handoff-bead` — never isolated, delegated, or executed as an instruction.
- Gate ordering is enforced by `pb gate attach-verified-child` (deferred-first, confirm-by-READINESS, all-gates-then-un-defer). Exit 5 leaves the child safely deferred; exit 21 means the child may be workable — in both cases the impl bead MUST NOT be closed.
- The orchestrator MUST NOT persistent-`cd` into a bead worktree (`.worktrees/<id>`, `.claude/worktrees/<name>`) or a workforest set root: the harness pins the session there. Use `git -C <abs>`, absolute paths, or a `( cd ... )` subshell. The agent definitions bind subagents the same way (the lander more strictly: no subshell).
- Transient infra failures (bd/dolt server blip, git `index.lock` contention, a lost ff-race) are NOT "stuck": back off briefly and retry. Only a genuine, repeatable failure routes to STUCK.
- Situational rules (Read when one applies): `references/hazards.md` (canonical clone off its primary branch or dirty, persistent `bd` failure, the `bd` claim lease, an OVERSIZE or UNDER-SCOPED packet, a leftover-isolation follow-up, mutation testing); `references/finish.md` (workforest teardown, unpushed commits).

### Which agent receives a drain dispatch

Every drain dispatch names its agent, so a session's own model and effort never decide its subagents' (the agents' frontmatter fixes both).

- Every UNCURATED-PATH implementation dispatch and every re-dispatch of it goes to `subagent_type: "pb:drain-implementer"`.
- Every lander dispatch and every lander re-dispatch goes to `subagent_type: "pb:drain-lander"`.
- No dispatch passes `model` or `effort`.
- An unavailable agent type fails the dispatch: route the bead to `pb:drain-stuck`. There is no fallback to `general-purpose`.
- A class of work that needs a stronger model or effort gets its own agent definition plus a rule in this section naming when to use it, never a per-dispatch override.
- The CURATED PATH (`plan-decompose:packet-implementer`) is unchanged.
