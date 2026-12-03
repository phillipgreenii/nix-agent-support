---
name: drain-one
user-invocable: false
description: The shared per-bead protocol for draining ONE already-claimed bead — container probe, understand, isolate, delegate to an implementation subagent, validate, land via a lander subagent, finish, and route a bead that cannot complete to pb:drain-stuck. Applied by /drain-beads and by the pg-router drain workers. Do NOT use to select or claim a bead.
---

# drain-one

Apply this to ONE bead the caller has ALREADY claimed. It does not select a bead,
claim one, drill down into epics, or loop: the caller does
those. It returns to the caller with an outcome (see "Outcomes"). Step numbers
continue from the caller's step 1 (CLAIM).

**Returning an outcome is NOT the end of the drain.** Every outcome (`closed`, `released`,
`container-hit`, `not-mine`, including a STUCK exit) is the end of ONE bead only. Where the
caller is a looping drain (`/drain-beads`), the session MUST go straight back to the caller's
CLAIM step without stopping (same turn, or the resumed turn after a pending subagent
notification), and MUST NOT stop, wait for the operator, or treat a finished bead as a
stopping point; the only things that end that loop are the stop reasons the caller names
(`drain-beads.md`'s "Goal / termination", DL-1 to DL-5). A short per-bead summary (bead id,
outcome, landed commit or release reason) is welcome after the outcome and is never a reason to
stop. A caller that drains exactly one bead by design (a pg-router drain worker) ends after its
one bead and returns the outcome to its supervisor.

If the skill text you hold ends with `skill content truncated for compaction`,
or you cannot quote the step you need, Read this file's path in full (and the
`references/` file the step names) before acting.

## Inputs

The caller states these in prose when it applies the skill. Anything it does not
state takes the default, which is exactly what /drain-beads does.

- **actor** (default: the output of `pb actor --role drain`, i.e. `<session-id>-drain`): the
  actor id passed as `--actor` on every `bd` write. This skill and its references call it `ID`. A caller that
  passes a literal actor overrides the `-drain` suffix rule (ruling `pg2-mcp1j`),
  which makes the subagent-ownership check a no-op, so only the orchestrator-only verb list in
  the `pb:drain-implementer` agent definition (and the CURATED brief's no-re-claim override in
  `references/delegate.md`) protects subagent claims.
- **release policy** (default `release`): `release` — a container hit returns
  `container-hit` still holding the claim, and the pinned-lander case releases the
  bead to `open`. `park` — NO path may leave the bead `open`, unclaimed and ready,
  because the router would re-offer it within a minute: a container hit takes
  `pb:drain-stuck`'s CONTAINER PARK entry and the pinned-lander case PARKs. PARK here
  means `pb:drain-stuck`'s ESCALATE exit: the bead is left labeled `escalated` (never
  `human`), which every drain queue excludes, with the claim released in the same update.
- **session mode** (default `loop`): `loop` — an operator is reachable, and async
  subagents follow the rule in `references/rules.md` (end the turn, the task
  notification resumes you). Ending the turn is allowed ONLY to wait for an outstanding
  subagent, never because a bead finished; when the notification arrives, carry on with the
  bead or, after its outcome, with the caller's next CLAIM. `unattended` — no operator is present: every
  "report to the operator" line becomes a bead comment plus your final message,
  and you MUST NOT end your turn while any subagent or background task is
  outstanding — await it inside the turn (a `Monitor` until-loop, loaded first
  with `ToolSearch select:Monitor`), because a session that ends its turn reads as
  idle while an async subagent still runs. A `bgrun` job is awaited with
  `bgwait NAME --timeout 540` and an explicit Bash `timeout: 600000` (blocking, at
  most 540 seconds per call; exit 2 means still running, so call it again). Never
  call `bgcheck` more than once between `bgwait` calls, and never poll with `sleep`,
  `date`, `tail` or repeated `bgcheck`: each poll re-sends the whole context, and
  polling was about 27% of drain spend.
- **tracker section** (default none): a per-tracker addendum from the caller
  giving the isolation, the work branch, the worktree (`WT`) and the push and
  draft-PR authority. With none: isolate with `pb drain isolate`, `<work-branch>`
  is `drain/<id>`, the worktree is what ISOLATE produced, and push authority is
  the default policy stated at step 6. With one, push and draft-PR authority come
  ONLY from it, and where it grants none the drain does not push (a drain-policy default, not a U-5 prohibition).

`<work-branch>` below is the work branch (default `drain/<id>`). Every
`bd`/`git` command here that names a branch uses it.

**Precondition (first action).** The bead MUST be `in_progress` with the
assignee equal to the actor:

```bash
bd show <id> --json | jq -r '(if type=="object" and has("data") then .data else . end)[0] | "\(.status) \(.assignee)"'
```

If it is not, change NOTHING and return `not-mine`.

## Outcomes

The bead ends CLOSED or released; NEVER left `in_progress`, except `container-hit`.
Return exactly one of:

- `closed` — closed (done, a handoff bead absorbed, or STUCK's CLOSE-AS-MOOT).
- `released` — claim released with the assignee cleared, by `pb:drain-stuck`
  (ESCALATE, CONVERT-TO-DEPENDENCY, DEFER-ON-EVENT), by step 4's STAMP REFUSAL
  <!-- release-site: summary -->
  (`--status deferred --assignee ""`), or by step 6's pinned-session release.
  Every `released` path except step 6's pinned-session release (which has committed work, so
  nothing to reclaim) first runs `pb drain reclaim` through `pb:drain-stuck`'s RECLAIM section,
  so no idle worktree outlives a bead that ended without landing.
- `container-hit` — release policy `release` only: the probe fired and you STILL
  HOLD the claim. Include the evidence the probe collected. The caller owns the
  release, the consecutive-hit budget and the demotion.

## Container probe

**Container guard — defense in depth for a container that is NOT type
`epic`.** After a successful claim, run TWO checks, in this order, before
treating the claimed bead as workable:

1.  **Container-note check.** Does the claimed bead's `notes` contain a
    container-marker pattern (contains "Do NOT claim this container bead for
    direct work", or is prefixed `[container note`)?
2.  **Children-existence probe — fallback for a container that was NEVER
    marked** (provenance: `pg2-59m7i` — a manually-decomposed, non-`epic`
    parent with no marker was claimed and dispatched for direct
    implementation while its own blocked leaf child sat untouched). Run this
    ONLY when check 1 did NOT match:

    ```bash
    bd list --parent <id> --status all -n 0 --json
    ```

    (the same query shape `plan-decompose-beads` uses for its own children
    listing; `--status all` is load-bearing — a closed decompose-plan child
    still proves this bead was decomposed). A NON-EMPTY result array (`.data` or the bare `[]`, J-1) means this
    bead already has children, regardless of what `notes` says, so it is a
    container-shaped non-issue exactly like check 1.

`pb drain claim-next --actor <ID>` runs both checks itself right after its claim: when
the bead came from that verb, its first output line already is the probe result
(`outcome=container-hit check=note|children` with the evidence below it, or
`outcome=claimed`), so do NOT repeat the two checks; treat a `container-hit` line as
the match described below. Run the two checks by hand only for a bead claimed another way.

The probe is READ-ONLY. If neither check matches, continue at step 2. If the
caller says the probe is already settled for this bead (an epic drill-down
descendant, or a resumed claim), skip it. On a match, collect: which check fired,
the note verbatim (check 1) or the child ids, statuses and priorities (check 2),
and the container's own priority, then:

- release policy `release` → return `container-hit` with that evidence, still
  holding the claim.
- release policy `park` → do NOT release it plainly. Invoke `pb:drain-stuck` with
  the evidence and take its CONTAINER PARK entry, then return `released`.

## Steps

2. **UNDERSTAND** (orchestrator reads the BEAD ONLY). When the bead was claimed by
   `pb drain claim-next` with `outcome=claimed`, its output after the first line IS this
   projection (same fields, comments included): skip the read below. Otherwise read it with
   this compact projection, to learn
   the target repo(s), whether the work spans repos, and whether any acceptance
   criterion can only be confirmed once the change is LIVE:

   ```bash
   bd show <id> --json --include-comments | jq -r '(if type=="object" and has("data") then .data else . end)[0] | "\(.id) [\(.issue_type)] \(.status) P\(.priority) \(.title)\nlabels: \(.labels // [] | join(", "))\ndeps: \(.dependencies // [] | map("\(.dependency_type) \(.id)") | join(", "))\ndesign: \(if (.design // "") == "" then "none" else "present, \(.design | length) chars" end)\n\nDESCRIPTION\n\(.description // "")\n\nACCEPTANCE CRITERIA\n\(.acceptance_criteria // "")\n\nNOTES\n\(.notes // "")\n\nCOMMENTS (\(.comments // [] | length))", (.comments // [] | .[] | "--- \(.created_at) \(.author)\n\(.text)")'
   ```

   It prints every comment untruncated and only the LENGTH of the design. When the
   description, acceptance criteria and notes do not settle the target repo(s), single- vs
   multi-repo, or whether an acceptance check needs the change live, read `.design` too (one
   more projected read of the same `--json` output) before ISOLATE. The read MUST include the
   bead's COMMENTS: plain `bd show <id>` prints a COMMENTS section, but `bd show <id> --json`
   omits them (it returns only `comment_count` and `comments_omitted: true`), so with `--json`
   add `--include-comments` (the J-1 unwrap still applies), as the projection does. A comment starting `TRIAGER-ANSWER:`
   is the escalation-triager's resolution of the latest earlier `stuck:` finding on this bead;
   when it is newer than that finding you MUST treat it as binding instructions and follow it
   (its steps are part of the work, and the brief in step 4 MUST point the subagent at the
   bead's comments). You MUST NOT re-escalate on the same finding an answer already resolved
   unless you can state why the answer does not apply (`pb:drain-stuck` step 2 requires that
   statement). You MUST NOT Read any
   file, plan, spec, or doc the bead references — those are the implementation
   subagent's to read (measured: one session read the same referenced plan doc
   eight times to compose briefs, ~20K tokens of pure duplication). Record the
   referenced paths; step 4 passes them through as pointers.
   If the bead is a handoff bead (type `handoff`; the `beads-lifecycle:handoff-bead`
   skill is the sole definition and says what counts) — do NOT ISOLATE or
   DELEGATE it: invoke that skill, follow its handling (absorb and close, no
   operator prompt) with your actor ID, then return to the caller with outcome
   `closed`; only a not-spent `human` handoff is released unchanged (`released`).

3. **ISOLATE** off local main (never work a primary branch directly):
   - Single repo → ONE call:

     ```bash
     pb drain isolate --bead <id> --repo <abs-canonical-clone-path> --actor "ID"
     ```

     It reuses an existing worktree or parked branch, otherwise creates the
     worktree on `<work-branch>` off the repo's primary branch. Which path it
     takes is decided by a guard (`--isolation auto`, the default): the
     **pg-gwm path** when `pg-gwm config check` passes for the repo, the config
     names the repo and its worktree root is writable; otherwise the **legacy
     path** (`.worktrees/<id>`, as before). Do not choose by hand; read
     `isolation=` in the output line (`Result.Isolation` in `--json`).

     In the **pg-gwm path** pb LEASES the worktree from pg-gwm: lease name and
     branch `drain/<id>`, owner `--actor` (so `--actor` is required there),
     TTL 4h, metadata `bead`, `session` (`--session`, default the actor) and
     `role=drain`. The output line adds `lease=<name> lease_id=<id>` and
     `worktree=` is the leased ABSOLUTE path; use exactly that path as `WT` and
     in every brief. A redispatch of the same bead renews the existing lease
     instead of colliding with it. In this path nothing calls `wtdone`, and
     nothing runs `git worktree` removal: pg-gwm owns the worktree.

     **Lease renewal (pg-gwm path).** The 4h TTL is sized above the longest
     single subagent step. The ORCHESTRATOR MUST renew the lease ONCE at each
     step boundary (after ISOLATE, after DELEGATE returns, after VALIDATE and
     before LAND) with
     `pg-gwm renew --name drain/<id> --repo <abs-canonical-clone-path>`;
     subagents MUST NOT renew, lease, release or expire. A renew that reports
     lease-lost (the lease lapsed and the reaper preserved the work) is handled
     like the isolate refusal below: re-run `pb drain isolate`.

     **Refusals (pg-gwm path).** Exit 12 (max-reached: pb already retried once
     with `--wait 10m`) is TRANSIENT: defer or release the bead per the Rules,
     never STUCK, and never remove another session's worktree to free a slot.
     Exit 11 (the lease name is held by another owner, or the branch is checked
     out elsewhere; pb already passes `--or-renew`) is a conflict: route to
     STUCK, force nothing. A lost lease (the lapse preserved the work on a
     `pg-gwm/dirty-reaped-*` branch) is recovered by pb itself: it finds the
     preserved branch with `pg-gwm preserved list` and re-leases it under
     `drain/<id>` only when no commit would be dropped; if it cannot, it exits
     1 with a lease-lost message and the bead goes to STUCK with that message.
     Any other refusal exits 1: route per the Rules. In both paths pb asks
     `pg-hooks status --porcelain` about the hooks (its `hooks=` key first, the
     state name only for an older `pg-hooks`) and writes nothing into the
     worktree: git runs the hooks from the shared common dir. The
     `precommit=` field of the output line (`Result.Precommit` in `--json`)
     is `bundle` when the hooks run and are current, `n/a` when `pg-hooks`
     does not apply to the clone (say nothing about hooks to the subagent, and
     do not suggest a reinstall), and otherwise `stale`, `missing` or `broken`
     (`missing` also covers `pg-hooks` absent). `stale`, `missing` and
     `broken` mean the commit's own hook run will NOT happen
     as the repo intends (the stubs print one `pg-hooks:` notice and exit 0), so tell the
     implementation subagent the commit gate is not in force rather than let
     it report hooks as passed. Exit 0 → proceed
     (the output line names the worktree). Exit 11 → conflicting isolation state
     (someone else's checkout) — do NOT force anything; route to STUCK. Any
     other failure → transient-vs-genuine per the Rules. A git timeout
     (exit 1, message naming fsmonitor/fseventsd contention; pb already removed
     only the worktree/branch that call created) is machine-level contention,
     i.e. transient: retry per the Rules once the load clears — do NOT kill
     processes by pattern or change any git config. A
     `pb: warning: core.worktree set in canonical config …` line on stderr
     (exit still 0) means the canonical clone's `.git/config` carries a stray
     `core.worktree`: git will report a phantom dirty tree there and the lander
     will halt at FF-0a. Proceed with the work, but do NOT clear the key (R-3)
     — surface it to the operator in your report.

   - Multiple repos → a coordinated set via the
     `pn-workspace-rules:fork-workforest` skill, keyed to the bead id. A
     multi-repo set never uses pg-gwm: it is always a workforest.

4. **DELEGATE THE WORK** to a subagent (REQUIRED — this preserves your context).
   Read `references/rules.md` and `references/delegate.md` in full first: they hold
   the per-bead rules, the curated-packet check, the uncurated brief, the four report
   statuses and the stall-phrase check (the CURATED PATH and STAMP REFUSAL are in
   `references/delegate-curated.md`, which `delegate.md` sends you to when they apply). In short:
   the brief is a POINTER (bead id, absolute repo root and worktree path, referenced
   doc paths, and the fixed standing-constraints sentence), never a payload; the
   `pb:drain-implementer` agent definition carries the standing constraints and the
   report block: the subagent commits before it runs standalone
   gates, MUST NOT claim or close the bead, create beads, add dependencies or gates,
   or land anything, and ends with ONE of `done`, `done-pending-apply-verification`,
   `stuck`, `needs-more-repos`. Scan every subagent report for a stall phrase before
   trusting it. The implementer is the agent named by the rule "Which agent receives a drain dispatch" in `references/rules.md` (`pb:drain-implementer`).

5. **VALIDATE** from the report (first applying the stall-phrase check above —
   a stalled report is never validated as-is): the pre-apply gates MUST show a clear PASS for
   either `done` or `done-pending-apply-verification`. If a gate fails, or the
   status is `stuck` → STUCK — EXCEPT a curated packet's stamp refusal, which takes
   step 4's STAMP REFUSAL, never STUCK. If the report itself claims it closed the bead,
   created a bead, or created a dependency/gate, that claim is ITSELF a
   brief-violation to flag (orchestrator-only verbs — the `pb:drain-implementer` agent
   definition's verb list), regardless
   of what else the report says (bead `tc-eidt`, incident `tc-6zps`).
   Validation runs, lander briefs and the lander itself MUST use the shared `GOCACHE` the
   `build-tmp` module exports (agent rule L-5) and MUST NOT set a private one unless the
   documented cache error occurred.

6. **LAND via a dedicated LANDER SUBAGENT.** Read `references/land.md` in full now:
   it holds the pinned-session check, the lander brief, the verdict verification and
   the strategy-specific LANDED rules. In short:
   - Dispatch ONE lander at a time, synchronously, to the agent named by the rule "Which agent receives a drain dispatch" in `references/rules.md` (`pb:drain-lander`). It invokes
     `integrate-branch:integrate-branch` with NO handler named (or
     `pn-workspace-rules:land-workforest` for a set) and reports `landed`,
     `pr-opened`, `pr-updated` or `stopped:<reason>`.
   - Before dispatching, check whether YOUR session is pinned. A pin is proven ONLY
     by an observed harness refusal or a failed probe, never by environment-block
     text alone. Pinned AND the strategy is `ff-merge-to-main` → do NOT dispatch:
     release policy `release` releases the bead to `open` with no `human` label and
     returns `released`; release policy `park` ESCALATES it through `pb:drain-stuck`.
   - Run `pg-git-lander status --json --repo <canonical-root>` before dispatching and after any
     `stopped:<reason>`: a stopped operation for `<work-branch>` MUST be resolved (`--continue`
     or `--abort`) before the bead is released; `references/land.md` has the rule.
   - VERIFY the reported verdict with one observation before recording it.
   - A lost fast-forward race or a rejected non-fast-forward push is TRANSIENT:
     re-dispatch at most once more. A genuine `stopped:` routes to STUCK. When the work is
     finished and committed and the stop is a landing obstacle (a second lost race, a hook
     failure that re-runs green alone, host load), STUCK takes its CONVERT-LANDING-TO-BEAD exit:
     a blocking landing bead, never a defer.
   - PUSH AUTHORITY (default policy, no tracker section): under `pull-request` you
     MAY push `<work-branch>` and create or update its DRAFT PR without asking; you
     MUST NOT merge it, enable automerge, or push a primary branch (drain policy,
     not U-5). Under `ff-merge-to-main` landing is local only and the drain does not push. With a tracker
     section, authority comes ONLY from it (see Inputs).

7. **FINISH** — branch on the report status.

   CLEANUP IS STRATEGY-DEPENDENT: read "CLEANUP the worktree" below as "retire the
   isolation ONLY where the resolved strategy was `ff-merge-to-main`". After a
   `pull-request` land the worktree and branch MUST be KEPT (the handler's PR-4) — the
   work is pushed, not merged, so review feedback still needs that worktree, and
   whoever merges the PR retires them.

   LEGACY path only: both retirement paths this step relies on — `ff-merge-to-main`'s FF-4 for a
   single repo, `pn-workspace-rules:cleanup-workforest` for a set — now teardown
   through the guarded `wtdone` script (bead `pg2-hpurf`) rather than a bare
   `git worktree remove`/`branch -d`. This is a NEW failure mode this command must
   recognize: teardown can now refuse (non-zero, naming PIDs) if a process on `wtdone`'s
   blocking allow-list (`claude`, `git`, shells, `python*`, editors, `go`, `nix`;
   override via `WTDONE_BLOCKING_COMMANDS`) is still anchored inside the isolation
   worktree — e.g. this session's own shell left standing in it, or a peer
   session's — not only for the pre-existing dirty/unmerged reasons. Anchored
   processes under other names (a language server, `caffeinate`) are ignored and
   do not block. Treat that refusal the same as any other CLEANUP
   failure: do not force it; leave the worktree/branch in place and, if it recurs,
   route to STUCK.

   ORDER IS LOAD-BEARING for a workforest SET: every member repo MUST have LANDED
   (step 6) BEFORE the set is retired, and the bead MUST NOT be closed while any
   member is un-landed. `pn-workspace-rules:cleanup-workforest` is safe by default —
   it removes only members whose branch is already an ancestor of their primary, and
   KEEPS plus reports the rest — so the destructive mistake is OVERRIDING it rather
   than calling it early: the agent MUST NOT pass `--force-unlanded-branch-removal`
   or `--force-dirty-worktree-removal` (nor `pn workspace workforest remove --force`)
   to force teardown past a member that did not land, because that discards work no
   other copy holds. Only an operator MAY authorize a force flag. If cleanup KEEPS
   any member, teardown is INCOMPLETE: finish landing that member (re-invoke
   `pn-workspace-rules:land-workforest`), then retire the set; if it cannot land,
   leave the set IN PLACE and route the bead to STUCK, which preserves the isolation.
   **CLEANUP in the pg-gwm path** (`isolation=pg-gwm` from step 3). The
   orchestrator MUST NOT run the legacy teardown for this worktree; pg-gwm owns
   it. After the landing is verified, give the lease back with
   `pb drain release --bead <id> --repo <abs-canonical-clone-path> --landed ff-merge|pull-request`
   (output `outcome=released|none branch=<work-branch> isolation=...`). BOTH
   landing kinds release the lease and KEEP the branch: after a `pull-request`
   land nothing is lost by releasing (the branch is pushed, the worktree clean),
   and a lease held through the review would occupy one of the repo's few
   worktree slots; a later review-fix session runs `pb drain isolate` again and
   re-leases the kept branch. Release itself does not delete the branch
   (the lander already deleted it after an ff-merge; a `pull-request` branch is
   kept). `outcome=none` (no lease)
   means the legacy cleanup applies. A non-zero exit because the worktree holds
   unsaved work is not forced: save the work, or route to STUCK (whose RECLAIM
   expires the lease). The lander leaves a pg-gwm worktree parked on its
   placeholder branch (worktree fate `kept`) and deletes the landed branch, so
   release it with the command above.

   **CLEANUP in the legacy path** (`isolation=legacy`) is everything above this
   paragraph: the guarded `wtdone` retirement.
   - `done`: CLEANUP the worktree (pg-gwm path: `pb drain release`; legacy
     path, and for a set, `pn-workspace-rules:cleanup-workforest`), then
     `bd close <id> --reason "<short note>" --actor "ID"`.
   - `done-pending-apply-verification`: run `pb gate attach-verified-child` per
     **POST-DEPLOY VERIFICATION GATE** (`references/post-deploy-gate.md`); exit 0 → cleanup + close; exit 5/21
     → do NOT close, route to STUCK.

8. Return to the caller with the outcome (see "Outcomes"), then continue as the opening
   paragraph says: a looping caller claims the next bead at once.

## STUCK — cannot complete a claimed bead

Triggers: underspecified / needs a human decision; `pb drain isolate` exited 11
(conflicting isolation state); pre-apply gates that cannot be made to pass; a
GENUINE lander `stopped:<reason>` (not a transient ff-race/rejected push);
`pb gate attach-verified-child` exited 5 or 21; repeated failed attempts.
NOT a trigger: "another bead has to land first" (that is a dependency); a
curated packet's stamp refusal (step 4's STAMP REFUSAL — deferred, claim
released, no label; a different case from a landing obstacle because no work exists
to land, so it keeps its defer unchanged).

Invoke the `pb:drain-stuck` skill with: the bead id, your actor ID, the
worktree/branch location (`<work-branch>`), and what you tried. Follow it exactly — it runs the
freshness probes first, runs its RECLAIM step (`pb drain reclaim`) before every release so an
EMPTY isolation (clean tree, zero commits) is removed and the bead noted while an isolation holding
anything is kept, and exits by exactly one of ESCALATE (labeled `escalated`
with the findings in a comment, claim released in the same update; never `human`,
which only the escalation-triager hands on), CLOSE-AS-MOOT (with extraction), CONVERT-TO-DEPENDENCY
(edges wired, claim released, no label), CONVERT-LANDING-TO-BEAD (finished work that cannot
be landed: ONE separate landing bead joined by a `blocks` edge, claim released open and
unassigned, NO defer), or DEFER-ON-EVENT (deferred, claim
released, no label — a live external event, not a person or a bead, is the
blocker; never for committed-unlanded work). Then return to the caller with outcome `released` (`closed` after CLOSE-AS-MOOT).

## CLOSE-WITH-ABSORPTION-TRACE (a handoff bead)

Reached from UNDERSTAND for a handoff bead: invoke the `beads-lifecycle:handoff-bead` skill,
follow its handling to the close with your actor ID (no operator prompt), then return to the caller with outcome `closed`
(a not-spent `human` handoff is released unchanged instead, outcome `released`). The skill
is the sole contract; this command does not restate it.
