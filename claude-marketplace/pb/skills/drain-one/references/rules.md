# drain-one reference: per-bead rules

Read in full BEFORE step 4 (DELEGATE) of `SKILL.md`. These are the per-bead rules moved verbatim from /drain-beads; the loop-only rules (claim sourcing, epic drill-down, the freshness SELF-CHECK, `--monitor-if-empty`) stay in that command. `ID`, `<work-branch>`, the release policy, session mode and tracker section are defined in `SKILL.md`.

- Orchestrator vs subagent: CLAIM, GATE, CLEANUP, CLOSE stay in THIS session;
  each bead's IMPLEMENTATION goes to one subagent and its LANDING to another
  (both dispatched serially — never fan out claiming, landing, gating, or
  closing across concurrent subagents). The orchestrator reads the BEAD, never
  the docs the bead references; briefs carry pointers (ids + absolute paths),
  never transcribed content.
- Subagent dispatch (step 4/6) is ASYNC. Do NOT call `ScheduleWakeup` to wait
  on it — end the turn instead; the task notification resumes you
  automatically. Ending the turn here only means "waiting for this subagent": it
  never means the drain is finished, and a finished bead is never a reason to end the
  turn (`drain-beads.md`, DL-1 to DL-5). `ScheduleWakeup` is `/loop`-only and needs a
  `prompt` this command never has. This is orthogonal to, and MUST NOT be confused with, a
  DISPATCHED subagent's own backgrounded Bash/Monitor calls (e.g. an
  implementer's backgrounded `nix build .#checks.<system>.<name>`) — the
  notification-resumes-you mechanism covers an agent waiting on its own Agent-tool dispatch, which
  for the implementation and lander subagents you dispatch means YOU, the top-level orchestrator;
  a subagent gets no such notification for its own backgrounded Bash/Monitor work and MUST block
  on that itself in the same turn: a `bgrun` job via ONE blocking `bgwait NAME --timeout 540` call with Bash
  `timeout: 600000` (repeat it while it exits 2; never call `bgcheck` more than once between
  `bgwait` calls, and never poll with `sleep`, `date`, `tail` or repeated `bgcheck`), anything else via `Monitor`
  (the worked example is in the `pb:drain-implementer` and `pb:drain-lander` agent definitions). A subagent that
  dispatches Agent children of its own (e.g. the plan-decompose decomposer agents) is the
  exception: it waits for them by ending its turn, and each child's hand-back resumes it.
- All changes start in a worktree/workforest keyed to the bead id — never a
  primary branch.
- Land-then-teardown is ORDERED for a workforest set: every member repo MUST land
  before the set is retired, and the bead MUST NOT be closed while any member is
  un-landed. `pn-workspace-rules:cleanup-workforest` keeps un-landed members by
  design, so its force flags (`--force-unlanded-branch-removal`,
  `--force-dirty-worktree-removal`) and `pn workspace workforest remove --force` MUST
  NOT be used to force teardown past one — that discards work no other copy holds,
  and only an operator MAY authorize it. A member that cannot land leaves the set IN
  PLACE and routes to STUCK.
- Post-deploy-only verification uses a `pn:applied` gate on a verification child
  bead, NOT the `human` label on the IMPLEMENTATION bead. Reserve `human` for work that
  genuinely needs a person — which, where no gate could ever resolve, is exactly that
  verification child itself (see the gating-scope rule below).
- A bead an agent cannot finish is ESCALATED (`escalated` plus a findings comment, claim
  released in the same update), never labeled `human` by the agent: the escalation-triager
  decides, and only a bead it cannot resolve reaches the operator as `human` + `attention`
  (`beads-lifecycle` LV-1..LV-4, `docs/guides/bead-label-vocabulary.md`). `human` means A
  PERSON IS THE BLOCKER, never "not workable right now". All escalating, mooting, and
  dependency conversion goes through the
  `pb:drain-stuck` skill, which enforces the freshness probes (F-1..F-10), the
  blocker classification (D-1..D-10), outcome-shaped preconditions (P-1..P-5),
  bounded re-escalations, and edges-and-label-before-release ordering (D-5, D-6,
  B-2/B-3).
- A curated packet's stamp refusal is released WITHOUT `pb:drain-stuck`: the packet is not
  implemented by any path that pass (the UNCURATED fallback covers only an
  unavailable agent or an unusable report), is released DEFERRED with the assignee cleared in
  the same call (`bd update <id> --status deferred --assignee "" --actor "ID"`, B-2/B-3/B-4 —
  never `--status open`) after `pb drain reclaim` has removed an empty worktree, and gets no `human` label: a `plan-decompose` reconcile (or its
  stamp catch-up) clears it. See step 4's STAMP REFUSAL (`pg2-wceuh`).
- An OVERSIZE or UNDER-SCOPED packet (the implementer committed green partial work and reports
  it cannot fit the budget, or the packet's scope is wrong) is NOT a question for a person.
  Route it through `pb:drain-stuck` ESCALATE with `NEEDS: SCOPE: <what must be split or
re-curated and where the seam is>`, preserving the work branch: the triager routes it to
  the existing split disposition, and a person is asked only for `NEEDS: DECISION:`. When two
  or more packets of one docket escalate this way, the worker states that docket-wide pattern
  in the `SCOPE:` comment so a `plan-decompose` reconcile can be considered (its trigger is in
  `references/reconcile.md`). Operator ruling (Phillip, 2026-11-02): "why was the question of
  splitting waited for me? there is an explicit triager whose job is to handle these
  situations, isn't there? is there missing instructions for agents on how to do that
  escalation?"
- A handoff bead is dispositioned at UNDERSTAND via
  `beads-lifecycle:handoff-bead` — never isolated, delegated, or executed as an
  instruction.
- Gate ordering is enforced by `pb gate attach-verified-child` (deferred-first,
  confirm-by-READINESS, all-gates-then-un-defer). Exit 5 leaves the child
  safely deferred; exit 21 means the child may be workable — in both cases the
  impl bead MUST NOT be closed.
- A leftover-isolation follow-up (filed inside `pb:drain-stuck`'s
  CLOSE-AS-MOOT) is planned operator work (LV-2): it is born with BOTH `human` and
  `worktree-review` (never `attention`) plus the
  entry marker; this command never adjudicates such a bead and MUST NOT be
  given `/unblock-human-beads`' provably-lossless teardown carve-out (an
  unattended session cannot re-prove losslessness — F-1).
- The orchestrator MUST NOT persistent-`cd` into a bead worktree
  (`.worktrees/<id>`, `.claude/worktrees/<name>`) or a workforest set root: the
  harness rewrites the environment block to pin the session there
  (`pg2-u4r7t`). Use `git -C <abs>`, absolute paths, or a `( cd ... )`
  subshell; the orchestrator's own cwd stays the canonical root. The
  `pb:drain-implementer` and `pb:drain-lander` agent definitions bind subagents
  the same way (the lander more strictly: literal absolute paths only, no subshell).
- Before dispatching a LAND-step (step 6) lander, check whether YOUR OWN
  session is pinned in a way that blocks canonical-clone access. A pin is
  proven ONLY by an OBSERVED harness refusal or a failed probe of the needed
  operation — environment-block text or a worktree `pwd` alone MUST NOT cause
  an abort. If you self-pinned, recover per step 6's "Self-pinned recovery"
  (plain `cd <abs-canonical>`, re-probe) and proceed. Where the resolved
  strategy needs canonical-clone access (`ff-merge-to-main`) and the pin IS
  proven, a pinned session MUST NOT
  dispatch a lander for that repo — it fails by construction — and MUST
  instead report to the operator and release the claim (open, unassigned,
  no `human` label — a session-shaped blocker, not a person-shaped one),
  leaving the worktree/branch exactly as committed. Does not apply to
  `pull-request`, which needs no canonical-clone access. Under release policy `park`, ESCALATE the bead through `pb:drain-stuck` (CONTAINER PARK / step 7a) instead of releasing it plainly.
- If a skill reports the canonical clone is off its primary branch or dirty, HALT and
  report — EXCEPT under a strategy that never touches the canonical clone, where the
  handler surfaces the anomaly and proceeds (the `pull-request` handler's PR-0, R-8's
  carve-out): there it MUST be reported but MUST NOT halt the land. Either way, do not
  reset/stash/work around it.
- Transient infra failures (bd/dolt server blip, git `index.lock` contention, a
  lost ff-race) are NOT "stuck": back off briefly and retry. Only a genuine,
  repeatable failure routes to STUCK.
- **Persistent bd failure is not a blip.** A `bd` write that refuses with "refusing to
  auto-apply N pending schema migrations", or a `beads_<tracker>` pg-router resource at level
  `DOWN` (`pg-router level list`), is a migration state that retrying cannot clear, and a loop
  that retries it spins forever. STOP the loop (do not start or restart dolt), report, as the
  final summary `drain-beads.md` requires (DL-4), that the operator must run the schema
  migration, and leave claims released per B-1/B-2.
  Runbook: the operator's own bd schema-migration runbook (ask the operator where it lives).
- A `bd` claim lease (the `Lease:` line of `bd show`, a TTL of about 5 minutes that nothing
  renews) is ADVISORY for drain and pool claims: an expired lease MUST NOT be read as proof the
  holder is dead, and nothing here heartbeats it (pool budgets run up to 2 hours per bead). Nobody
  MAY enable `bd reclaim`, or any reaper keyed on lease expiry, against drain or pool claims until
  worker heartbeats or pg-router heartbeats have first been chosen, implemented and recorded: a
  reaper would rob live workers and let a peer claim the same bead. A worker MAY run
  `bd heartbeat <id>` for its own claim but MUST NOT rely on it. ADR 0097, `pg2-7gtae`.
- Never use `--no-verify`; fix hook violations instead.
- Mutation testing (`pg-go-mutate`, `pg-go-mutate-tui`, the `go-test-gaps` skill) is NOT part
  of a drain (V-5; operator ruling, Phillip, 2026-10-26: "typical development flows must not
  invoke mutation tests"). Neither the orchestrator nor a brief runs or asks for it, and a bead
  whose acceptance criterion requires a mutation run is not drainable as written: strike the
  criterion in the bead (S-1/S-2) unless the bead is work on the mutation tooling itself, and
  even then the tool runs only against a small synthetic fixture project, never a workspace
  package and never to confirm a closed gap. A `go-test-gaps` triage bead is worked by analyzing
  the results it records into `discovered-from` fix beads (its body carries the steps), never by
  re-running the tool; a fix bead's gaps are closed by writing tests (its acceptance criteria name
  each missed path and the tests that must exist), even when the package sits inside the tool's
  own source.
  A report that says a subagent ran it is a brief violation to flag.
- Landing MUST go through the `integrate-branch:integrate-branch` dispatcher with NO
  handler named, so every repo lands by the strategy IT declares in
  `pgii-integrate-branch.strategy`. Where that resolves to `ff-merge-to-main`, do NOT
  push to origin and do NOT open PRs — landing is local only. Where it resolves to
  `pull-request`, pushing `<work-branch>` and creating or updating its DRAFT PR
  (`gh pr create --draft`) IS the landing, is AUTHORIZED without per-bead operator
  confirmation, and MUST NOT prompt; a created-or-updated PR is the landed state, and
  the pushed head SHA plus the PR number MUST be recorded. Merging that PR MUST NOT be
  done (the handler's PR-3), nor MAY any primary branch be pushed, and the worktree and
  branch MUST be KEPT rather than retired (PR-4). With a tracker section this
  permission is the DEFAULT policy only: push and draft-PR authority come ONLY from that
  section, and where it grants none the drain does not push (a drain-policy default, not a U-5 prohibition).
- Post-deploy `pn:applied` gating applies ONLY to a pn-workspace member repo landed via
  `ff-merge-to-main` WHOSE CHANGED FILES are actually applied by the terminal host's own
  `pn workspace apply` (nixos-rebuild) — repo/strategy alone is necessary but NOT
  sufficient (see the POST-DEPLOY VERIFICATION GATE SCOPE note above). `pb gate create`
  cannot resolve `--repo` outside a workspace and a squash-merged PR rewrites the
  patch-id. Outside either case — including a same-repo change whose real deployment
  mechanism is a k8s cluster `just deploy <cluster>` or a `just deploy-remote` to a
  non-terminal machine — a `done-pending-apply-verification` outcome MUST take the
  documented `human`-child fallback — it MUST NOT create an unresolvable gate (or, worse,
  one that resolves on an unrelated apply and proves nothing about the real deployment),
  and MUST NOT route to STUCK.
- Landing locally leaves commits unpushed. That is expected and MUST NOT be reported —
  no heading, no probe output, no counts, no remediation path. In a `pn` workspace it never
  blocks a bead (build/apply use local-clone overrides) and MUST NOT park, defer, or
  `human`-label one. Never push to clear it (read-only probes only,
  never `--fix`), and never file or update a standing push bead to track it: the debt is
  DERIVED STATE and a bead describes one instant while it regenerates on every land. Full
  contract: the `session-wrapup:wrap-up-session` skill's `references/unpushed-landing-debt.md`
  (U-1..U-4, U-6). U-5 alone remains in the core agent rules (operator-run `pn workspace update`/`apply`).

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
