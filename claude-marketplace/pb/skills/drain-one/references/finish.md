# drain-one reference: FINISH rules (step 7)

Read in full at step 7 of `SKILL.md`, before cleaning up or closing. `ID`, `<work-branch>` and the release policy are defined in `SKILL.md`.

## What to do by status

| Report status                       | Cleanup                                                                                                                                                                                       | Close or gate                                                                                                                   |
| ----------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------- |
| `done`, strategy `ff-merge-to-main` | pg-gwm path (`isolation=pg-gwm`): `pb drain release --bead <id> --repo <abs> --landed ff-merge`. Legacy path: the guarded `wtdone` retirement; a set: `pn-workspace-rules:cleanup-workforest` | `bd close <id> --reason "<short note>" --actor "ID"`                                                                            |
| `done`, strategy `pull-request`     | KEEP the worktree and branch on the legacy path (the handler's PR-4: review feedback needs them); pg-gwm path: `pb drain release ... --landed pull-request` keeps the (unlanded) branch       | the same `bd close`                                                                                                             |
| `done-pending-apply-verification`   | the same cleanup as `done`                                                                                                                                                                    | `pb gate attach-verified-child` per `references/post-deploy-gate.md`: exit 0 then close; exit 5 or 21 means do NOT close, STUCK |

BEFORE the `bd close`: run `pb drain verify-landed --repo <abs> --sha <sha>` (or `git merge-base --is-ancestor`) for the landed commit in this bead's own span, and record it in the close reason; that verified-landing close needs no reference Read. A close with NO such verification (a "landed" claim you did not check this session, or no landing at all) MUST first Read the `beads-lifecycle` skill's `references/premise-freshness.md` and `references/premise-freshness-probes.md` and run the probes.

Before the close, record each ruling that passed the step-5 check, under SR-14 of `beads-lifecycle`.

An alert-derived bead (`references/alert-close-verdict.md` of `beads-lifecycle`, AV-1 to AV-3): before the `done` or `done-pending-apply-verification` close, record `alert_close_verdict` `fixed` or `alert-tuned` with `alert_close_ref` set to the landed change's `git patch-id --stable`, in its own `bd update`; the bd wrapper refuses a verdict-less agent close.

`pb drain release` prints `outcome=released|none`: `none` (no lease) means the legacy cleanup applies. It passes `--remove-landed-branch` to `pg-gwm release`, so pg-gwm deletes the `drain/<id>` branch when it is landed (an ancestor of the primary branch or patch-equivalent to it) and keeps an unlanded one (for example after a `pull-request` landing) without failing the release; pb does no landed check itself. A pg-gwm that predates the flag is retried without it (lease released, branch kept). A non-zero exit because the worktree holds unsaved work is not forced: save the work, or route to STUCK, whose RECLAIM expires the lease. Never run the legacy teardown for a pg-gwm worktree.

The legacy teardown (`wtdone`, called by `ff-merge-to-main` and by `cleanup-workforest`) refuses, naming PIDs, while a process on its blocking allow-list (`claude`, `git`, shells, `python*`, editors, `go`, `nix`) is anchored in the worktree, such as this session's own shell. Do not force it: leave the worktree and branch in place and, if it recurs, route to STUCK.

Closing a bead that carries the `worktree-review` label (the projection prints `labels:`): the cleanup `bd update ... --remove-label worktree-review` MUST come BEFORE `bd close`, because `bd close` accepts neither `--remove-label` nor `--priority` (W-6, `references/worktree-review.md` of `beads-lifecycle`).

## Workforest teardown order

- Land-then-teardown is ORDERED for a workforest set: every member repo MUST land
  before the set is retired, and the bead MUST NOT be closed while any member is
  un-landed. `pn-workspace-rules:cleanup-workforest` keeps un-landed members by
  design, so its force flags (`--force-unlanded-branch-removal`,
  `--force-dirty-worktree-removal`) and `pn workspace workforest remove --force` MUST
  NOT be used to force teardown past one: that discards work no other copy holds,
  and only an operator MAY authorize it. A member that cannot land leaves the set IN
  PLACE and routes to STUCK.

## Unpushed commits

- Landing locally leaves commits unpushed. That is expected and MUST NOT be reported:
  no heading, no probe output, no counts, no remediation path. In a `pn` workspace it never
  blocks a bead (build/apply use local-clone overrides) and MUST NOT park, defer, or
  `human`-label one. After a local landing the drain session MAY push the landed primary with a
  plain `git -C <repo> push` (never the lander subagent; U-5), probes stay read-only (never
  `--fix`), and never file or update a standing push bead to track it: the debt is
  DERIVED STATE and a bead describes one instant while it regenerates on every land. Full
  contract: the `session-wrapup:wrap-up-session` skill's `references/unpushed-landing-debt.md`
  (U-1..U-4, U-6). U-5 alone remains in the core agent rules (push allowed by default; `pn workspace update`/`apply` operator-run).
