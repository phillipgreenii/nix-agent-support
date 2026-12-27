# /drain-beads operations

Operator notes for running `/pb:drain-beads`. No session loads this guide; it records what a person starting or supervising a drain should know.

## Running several at once

Open N Claude Code sessions, each with its working directory inside this
pn-workspace, and run `/drain-beads` in each. Every session self-assigns a
distinct actor id; the preview-then-claim sequence's per-id `bd update --claim` is atomic per
bead, so a lost race just means one session's list step picked a candidate a peer claimed
first — a transient failure to retry, never two sessions holding the same bead. Each session
stops on its own when a successful
`bd ready --exclude-label escalated,attention,human-focus,human-focus-required,human,refactor-campaign,no-drain -n 10` is empty of
non-template entries (zr-refactor
campaign beads carry their own protocol; excluded here by design (zr-refactor spec
§3)). An escalated bead (`escalated`; `human` + `attention` once the escalation-triager
hands it to the operator), or a stale-converted gate (`human`), stays out of the queue until
the triager or a human reviews it. A bead
whose blockers were converted to dependencies (via `pb:drain-stuck`) is different
in kind: it needs NO review, and re-enters this queue by itself as soon as its
last blocker closes.

## Support-requests and labeled work beads

A drain agent that stops on a bead files a `support-request` bead that blocks it (ADR
[0139](../adr/0139-a-stop-on-a-work-bead-becomes-a-support-request-bead.md)), so the work bead
drops out of `bd ready` until the request closes. A request with no routing label is an ordinary
ready bead that a drain session answers; one labeled `escalated` goes to the escalation-triager;
one labeled `human` waits for the operator. Once the request closes, the work bead is ready again
and the next session folds the response into it. `pb drain show --probe` prints `fold=<n>`, the
count of responses waiting to be folded.

A person supervising a drain still meets the older shape: a work bead labeled `escalated` with a
comment, left by the degraded exit (the `support-request` helper unavailable, or a router tracker
without the type). A stop the router's own code decides files a support-request for a role whose
failure action is `support-request` (ADR
[0141](../adr/0141-code-written-stops-file-support-requests-and-add-human-is-removed.md)): the work
bead is blocked by one open request and carries none of `escalated`, `human` or `attention`, and
the value `add-human` no longer exists. Both shapes are handled as described in
[bead-label-vocabulary.md](bead-label-vocabulary.md).

## Known limitations (accepted trade-offs)

- **Stranded orphans.** If a session crashes mid-work, its bead stays
  `in_progress` owned by a now-dead id; no peer recovers it. A human should
  check `bd list --status in_progress --json` and re-open stale beads.
  The release note MUST state the SCOPE actually
  checked, MUST NOT claim the release is lossless, and MUST say "dormant
  since <t>, may resume" unless the exit is positively proven.
- **Unscoped claims.** The drain claims any ready non-`human` bead, including
  housekeeping/meta beads that can mutate the shared worktree substrate.
  Review `bd ready --json` before a large unattended run and hand-label
  anything substrate-mutating `human` first. Follow-ups filed via
  `pb:drain-stuck`'s CLOSE-AS-MOOT are covered by construction; the residual
  exposure is a pre-existing bead labeled `worktree-review` WITHOUT `human`,
  which drain does not filter on.
- **Impl closed before live-verify.** A `done-pending-apply-verification` bead
  closes once landed + gated, so dependents unblock immediately — safe for a
  code dependency, but one needing the change VERIFIED LIVE could proceed
  early with no auto-re-block if live-verify later fails. Accepted trade-off.
- **Escalated-bead accumulation.** Every escalated bead deliberately leaves a
  worktree/branch behind. The escalation-triager's queue (`bd ready --label escalated`)
  and, for what it hands on, periodic human review of `bd ready --label human`
  reclaim them and their worktrees.
- **Retained isolation in `pull-request` repos.** A `pull-request` land KEEPS the
  worktree and branch by design (PR-4), so a drain over such a repo accumulates one
  `.worktrees/<id>` per closed bead until someone merges the PRs. Retiring them is the
  merger's job, not this command's.
