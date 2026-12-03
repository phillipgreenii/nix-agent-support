# drain-one reference: FINISH rules (step 7)

Read in full when a workforest set is being retired, when anything wants to force a teardown, or when a land left commits unpushed. `ID`, `<work-branch>` and the release policy are defined in `SKILL.md`.

- Land-then-teardown is ORDERED for a workforest set: every member repo MUST land
  before the set is retired, and the bead MUST NOT be closed while any member is
  un-landed. `pn-workspace-rules:cleanup-workforest` keeps un-landed members by
  design, so its force flags (`--force-unlanded-branch-removal`,
  `--force-dirty-worktree-removal`) and `pn workspace workforest remove --force` MUST
  NOT be used to force teardown past one: that discards work no other copy holds,
  and only an operator MAY authorize it. A member that cannot land leaves the set IN
  PLACE and routes to STUCK.
- Landing locally leaves commits unpushed. That is expected and MUST NOT be reported:
  no heading, no probe output, no counts, no remediation path. In a `pn` workspace it never
  blocks a bead (build/apply use local-clone overrides) and MUST NOT park, defer, or
  `human`-label one. Never push to clear it (read-only probes only,
  never `--fix`), and never file or update a standing push bead to track it: the debt is
  DERIVED STATE and a bead describes one instant while it regenerates on every land. Full
  contract: the `session-wrapup:wrap-up-session` skill's `references/unpushed-landing-debt.md`
  (U-1..U-4, U-6). U-5 alone remains in the core agent rules (operator-run `pn workspace update`/`apply`).
