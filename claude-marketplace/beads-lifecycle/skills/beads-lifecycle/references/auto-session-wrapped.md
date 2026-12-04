# Auto-Session-Wrapped Label (AW-1 to AW-3)

> `auto-session-wrapped` marks a P0 next-session handoff bead (a bead of type `handoff` where the
> database knows the type; the definition, handling, and creation rules live in the
> `beads-lifecycle:handoff-bead` skill, not here) that
> `session-wrapup:wrap-up-session` created or updated in its **auto-trigger** mode — an
> unattended run kicked off by `pa-monitor`'s AutoSessionWrapUp nudge , not a
> human typing "wrap up this session". (Because that run is unattended, the bead is NOT labelled
> `human`; see AW-1.) It exists because the bead's body is, permanently, the
> record of an unattended action taken in the user's voice-slot but not their words — a later
> reader (the user, a future agent) needs to be able to tell that apart from a manually-invoked
> wrapup at a glance, the same way a nudge's own delivered text opens with
> `[auto-nudge: pa-monitor, idle Nm]`. Modeled on `worktree-review` above but deliberately
> LIGHTER: there is no isolation artifact to rule on, no promoted priority to restore, and no
> separate release step — the bead already has its own one-shot close lifecycle (wrap-up-session's
> "Lifecycle: the P0 is one-shot"), so this label rides along for as long as that bead exists and
> is never independently removed.

- **AW-1** `auto-session-wrapped` MUST be applied in the SAME call that creates the P0 handoff bead
  (`handoff-create --unattended --label auto-session-wrapped ...`; type `handoff`, a `task` only
  under the creation fallback described in `beads-lifecycle:handoff-bead`) or refreshes it, and ONLY
  when this skill run is itself an auto-trigger run (`args` starting with `auto-trigger`) — never on
  a manually invoked wrapup's P0, and never added to a bead this skill did not itself create as an
  auto-trigger run. An auto-trigger run is UNATTENDED, so the label MUST NOT be applied together with
  `human`: `human` on a handoff means the operator must resume it personally (**H-2** in
  `beads-lifecycle:handoff-bead`, the 2026-12-04 rulings), which an unattended run cannot assert. An
  unattended handoff carries NO `human` label (a drain agent MAY pick it up). This INVERTS the
  earlier rule, which required `human` here.
- **AW-2** The label MUST be applied at CREATION (the first `handoff-create` call) or, on a later
  auto-trigger run for the SAME still-open P0, RE-applied idempotently via `bd update <id>
--add-label auto-session-wrapped` — it MUST NOT be retrofitted onto a P0 that a prior MANUAL
  wrapup created (doing so would misattribute a human-authored bead as machine-authored). A refresh
  MUST leave the bead's `human` label exactly as it found it: an auto-trigger refresh MUST NOT add
  `human`, and MUST NOT remove `human` from a handoff (only an attended refresh may, per the
  wrap-up refresh rule).
- **AW-3** There is no exit condition or release step of its own: `auto-session-wrapped` is a
  permanent provenance marker, not a working-state marker like `worktree-review`. It is removed
  only as a side effect of the bead itself being closed (per wrap-up-session's one-shot P0
  lifecycle) — never by an explicit `--remove-label` call on its own. It says nothing about
  `human`, which is governed by H-2 in `beads-lifecycle:handoff-bead`.
