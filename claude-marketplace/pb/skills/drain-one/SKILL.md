---
name: drain-one
user-invocable: false
description: The shared per-bead protocol for draining ONE already-claimed bead — container probe, understand, isolate, delegate to an implementation subagent, validate, land via a lander subagent, finish, and route a bead that cannot complete to pb:drain-stuck. Applied by /drain-beads and by the pg-router drain workers. Do NOT use to select or claim a bead.
---

# drain-one

Apply this to ONE bead the caller has ALREADY claimed. It does not select a bead, claim one, drill down into epics, or loop: the caller does those. It returns to the caller with an outcome (see "Outcomes"). Step numbers continue from the caller's step 1 (CLAIM).

**Returning an outcome is NOT the end of the drain.** Every outcome (`closed`, `released`, `container-hit`, `not-mine`, including a STUCK exit) ends ONE bead only. A looping caller (`/drain-beads`) MUST go straight back to its CLAIM step without stopping or waiting for the operator (same turn, or the resumed turn after a pending subagent notification); only the stop reasons it names (`drain-beads.md`'s "Goal / termination", DL-1 to DL-5) end the loop, and a short per-bead summary is never one. A caller that drains exactly one bead by design (a pg-router drain worker) returns the outcome to its supervisor.

If the skill text you hold ends with `skill content truncated for compaction`, or you cannot quote the step you need, Read this file's path in full (and the `references/` file the step names) before acting.

## Inputs

The caller states these in prose; anything it does not state takes the default, which is what /drain-beads does.

- **actor** (default: `pb actor --role drain`, i.e. `<session-id>-drain`): passed as `--actor` on every `bd` write; this skill calls it `ID`. A caller-passed literal actor makes the subagent-ownership check a no-op, so only the verb list in the `pb:drain-implementer` definition protects subagent claims.
- **release policy** (default `release`): a container hit returns `container-hit` still holding the claim, and a pinned lander releases the bead to `open`. `park`: NO path may leave the bead `open`, unclaimed and ready, because the router would re-offer it within a minute; a pinned lander ESCALATES it through `pb:drain-stuck` (requests filed, the work bead unlabeled; only the degraded exit labels it `escalated`, never `human`).
- **session mode** (default `loop`): an operator is reachable and async subagents follow `references/rules.md` (end the turn; the task notification resumes you), only ever to wait for an outstanding subagent. `unattended`: you MUST never end the turn while a subagent or background task is outstanding; await it inside the turn with `bgwait` or a `Monitor` loop loaded first.
- **tracker section** (default none): the caller's isolation, work branch, worktree (`WT`) and push and draft-PR authority. With none, `<work-branch>` is `drain/<id>` and push authority is step 6's default. pg-router workers: Read `references/worker-mode.md` first.

## Precondition and container probe (first action)

```bash
pb drain show --bead <id> --actor "ID" --probe
```

Its first line is `outcome=claimed|container-hit|not-mine`. A bead claimed by `pb drain claim-next` already printed this line: do not repeat it. `not-mine` (exit 11): change NOTHING and return `not-mine`. `container-hit` (a container note, or children): policy `release` returns `container-hit` still holding the claim with the printed evidence; `park` takes `pb:drain-stuck`'s CONTAINER PARK entry and returns `released`. Skip the probe when the caller says it is settled. By hand: `references/by-hand.md`.

## Outcomes

The bead ends CLOSED or released; NEVER left `in_progress`, except `container-hit`. Return exactly one of:

- `closed` — closed (done, a handoff bead absorbed, or STUCK's CLOSE-AS-MOOT).
- `released` — claim released with the assignee cleared, by `pb:drain-stuck` (FILE REQUESTS, CONVERT-TO-DEPENDENCY, DEFER-ON-EVENT), by step 4's STAMP REFUSAL
  <!-- release-site: summary -->
  (`--status deferred --assignee ""`), or by step 6's pinned-session release. Every `released` path except that last one (committed work) first runs `pb drain reclaim` through `pb:drain-stuck`'s RECLAIM section, so no idle worktree outlives an unlanded bead.
- `container-hit` — release policy `release` only: the probe fired and you STILL HOLD the claim. Include the evidence. The caller owns the release, the consecutive-hit budget and the demotion.

## Step index

| Step                            | Action                                                                                                                                                                                                                                                                                                                       | Command                                                                          | Read before acting                              |
| ------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------- | ----------------------------------------------- |
| 2 UNDERSTAND                    | read the bead, comments included (`--design` adds the design)                                                                                                                                                                                                                                                                | `pb drain show --bead <id> --actor "ID"`                                         | nothing (by hand: `references/by-hand.md`)      |
| 2 UNDERSTAND (handoff)          | a bead of type `handoff` is NOT isolated or delegated: invoke `beads-lifecycle:handoff-bead`, follow it with your actor ID, return `closed` (a not-spent `human` handoff is released unchanged: `released`)                                                                                                                  | none                                                                             | none                                            |
| 2 UNDERSTAND (support-request)  | a bead whose `type=` is `support-request` is answered, NOT isolated, delegated or landed: take `references/respond.md`; a response returns `closed`, a hand-up or a context ask returns `released`                                                                                                                           | none                                                                             | `references/respond.md`                         |
| 3 ISOLATE                       | one call; read `worktree=`, `isolation=`, `precommit=`                                                                                                                                                                                                                                                                       | `pb drain isolate --bead <id> --repo <abs> --actor "ID"`                         | `references/isolate.md` on a non-zero exit      |
| 3 ISOLATE exit 12 (max-reached) | TRANSIENT, never STUCK; it prints `next=release-open`: take the "Exit 12 steps" below                                                                                                                                                                                                                                        | none                                                                             | `references/isolate.md`                         |
| 4 DELEGATE                      | curated check, then a pointer brief. Before dispatch, when the bead names a pinned external source (a commit pin, a fetched plugin), resolve the pin or grant read-only network access to that named host in the brief. One check from a worktree, stale lock: the `pn-workspace-rules` skill's single-repo worktree section | `pb drain stamp-check --bead <id>`, `pb drain brief --role implementer`          | `references/rules.md`, `references/delegate.md` |
| 5 VALIDATE                      | judge the report by its four statuses                                                                                                                                                                                                                                                                                        | none                                                                             | the implementer's Report block                  |
| 6 LAND                          | lander brief, verify the verdict, race rule                                                                                                                                                                                                                                                                                  | `pb drain brief --role lander`, `pb drain verify-landed`, `pb drain land-status` | `references/land.md`                            |
| 7 FINISH                        | cleanup then close, by status                                                                                                                                                                                                                                                                                                | `pb drain release`, `pb gate attach-verified-child`, `bd close`                  | `references/finish.md`                          |
| any                             | canonical clone off its primary branch or dirty, a persistent `bd` failure, the lease-is-advisory tripwire, an OVERSIZE or UNDER-SCOPED packet, a leftover-isolation follow-up, a mutation-testing mention                                                                                                                   | none                                                                             | `references/hazards.md`, when the trigger fires |

- You MUST NOT Read any file, plan, spec or doc the bead references: record the paths and pass them to step 4 as pointers.
- You MUST NOT re-escalate on a finding a newer `TRIAGER-ANSWER:` resolved unless you can state why the answer does not apply (`pb:drain-stuck` step 2 requires that statement).
- Renew the lease at each step boundary (after ISOLATE, after DELEGATE returns, after VALIDATE, before LAND): `pb drain renew --bead <id> --repo <abs> --isolation <value of isolation=>`; subagents never renew.
- Multiple repos: a workforest set via `pn-workspace-rules:fork-workforest`, keyed to the bead id; never pg-gwm.
- `pb drain isolate` writes nothing into the worktree. Pass its `precommit=` value to `pb drain brief --precommit`; `stale`, `missing` or `broken` mean the commit gate is not in force.
- A `core.worktree` warning on stderr (exit 0): proceed, do NOT clear the key (R-3), and report it to the operator.

**Step 2 rule.** The read MUST include the bead's COMMENTS (`--include-comments` when reading by hand). A comment starting `TRIAGER-ANSWER:` newer than the latest earlier `stuck:` finding is the triager's resolution: treat it as binding instructions, follow it, and point the step-4 brief at the bead's comments (`--triager-answer`). Alert-derived beads (`beads-lifecycle` `references/alert-close-verdict.md`): AV-2, an alert's current state ("inactive", "not firing") is not a freshness probe and is no reason to route the bead to STUCK; read and address any `TRIAGE-RESEARCH` comment (AV-6); release a bead you hold with a live `research_hold_until`.

**Exit 12 steps (max-reached).** Reclaim without removing anything, release the claim open, then `--skip` the id for the rest of this pass:

```bash
pb drain reclaim --bead <id> --repo <abs> --actor "ID" --comment-only --reason max-reached
```

<!-- release-site: commented -->

```bash
bd update <id> --status open --assignee "" --actor "ID"
```

**Step 5.** The pre-apply gates MUST show a clear PASS for `done` and for `done-pending-apply-verification`. A failed gate or `stuck` goes to STUCK, EXCEPT a curated packet's stamp refusal (`references/delegate-curated.md`), which is never STUCK. A report that claims it closed the bead or created a bead, dependency or gate is ITSELF a brief violation to flag (the verb list in the `pb:drain-implementer` definition). Validation runs, lander briefs and the lander MUST use the shared `GOCACHE` the `build-tmp` module exports (agent rule L-5) and MUST NOT set a private one unless the documented cache error occurred.

**Step 6.** Dispatch ONE lander at a time, synchronously. It reports `landed`, `pr-opened`, `pr-updated` or `stopped:<reason>`. Your session is pinned only on an OBSERVED refusal or failed probe (`references/land-pinned.md`); pinned AND strategy `ff-merge-to-main` means do NOT dispatch: policy `release` releases the bead to `open` (no `human`) and returns `released`; policy `park` ESCALATES it through `pb:drain-stuck`. Run `pb drain land-status` before dispatching and after any `stopped:<reason>`. A lost fast-forward race or rejected push is TRANSIENT: re-dispatch once more; a genuine `stopped:` goes to STUCK, taking CONVERT-LANDING-TO-BEAD when the work is finished and committed. Push authority and the rest: `references/land.md`.

**Step 7.** `done`: cleanup, then `bd close <id> --reason "<note>" --actor "ID"`. `done-pending-apply-verification`: `pb gate attach-verified-child` per `references/post-deploy-gate.md`. Cleanup is by isolation: pg-gwm `pb drain release`; legacy and sets the guarded `wtdone` retirement. After a `pull-request` land KEEP the worktree and branch. The status table, the `wtdone` refusal note and the workforest ordering are in `references/finish.md`.

8. Return the outcome to the caller, then continue as the opening says: a looping caller claims the next bead at once.

## STUCK — cannot complete a claimed bead

Triggers: a DEC-4 stop (if your loaded rules have no DEC section, report stuck as before); `pb drain isolate` exit 11; pre-apply gates that cannot pass; a GENUINE lander `stopped:<reason>`; `pb gate attach-verified-child` exit 5 or 21; repeated failed attempts. NOT a trigger: "another bead has to land first" (that is a dependency), or a curated packet's stamp refusal (deferred, claim released, no label).

Invoke `pb:drain-stuck` with the bead id, your actor ID, the worktree and `<work-branch>`, and what you tried; follow it exactly. It exits by FILE REQUESTS (one support-request per ask, the work bead unlabeled; its degraded exit alone writes `escalated`, never `human`), CLOSE-AS-MOOT, CONVERT-TO-DEPENDENCY, CONVERT-LANDING-TO-BEAD (finished work that cannot land: a blocking landing bead, never a defer) or DEFER-ON-EVENT. Return `released` (`closed` after CLOSE-AS-MOOT).
