# drain-one reference: LAND, worktree-pinned session (step 6)

Read in full ONLY after your own session OBSERVED a harness refusal of a canonical-clone git operation, or a failed read-only probe of the operation a land needs (see the "Worktree-pinning check" in `land.md`). `ID`, `<work-branch>` and the release policy are defined in `SKILL.md`.

**Worktree-pinning check — run BEFORE dispatching the lander.** Your OWN
session, not the bead's isolation worktree, can be environment-pinned: the
harness can refuse a git operation — direct, or via a dispatched subagent —
that targets a path outside that pin, including the repo's own canonical
clone. This is intentional, correct harness behavior (the harness is right to refuse). The pin is **proven ONLY by an OBSERVED refusal**: either a
harness pre-execution refusal message of the shape "This session is
isolated in the worktree `<path>`, but this command redirects git to the
shared checkout via -C. Refusing to run it" (observed in a session LAUNCHED
pinned to a `.claude/worktrees/<name>` worktree — the shape previously recorded), or a FAILED PROBE of the operation a land actually needs (e.g.
a read-only `git -C <abs-canonical> rev-parse --abbrev-ref HEAD` that is
refused or errors). Environment-block text alone — "This is a git
worktree… Do NOT `cd` to the original repository root" — and a `pwd` that
resolves under `.worktrees/<id>` or `.claude/worktrees/<name>` are
ADVISORY: they MUST NOT, alone, be treated as a pin, and an abort MUST NOT
rest on them. The harness rewrites that block whenever the persistent Bash
cwd lands in a worktree, including when YOU put it there (2026-09-30: an orchestrator that had `cd`'d into `.worktrees/<id>` read the
rewritten block as a pin and falsely aborted a land, although a read-only
`git -C <canonical>` probe from that same cwd succeeded). So: PROBE
empirically before concluding anything, and if still unsure, dispatch the
lander and let it report `stopped:` — a wasted dispatch costs less than a
false abort.

**Self-pinned recovery.** If the block says worktree-pinned but YOU
persistent-`cd`'d there (the cwd is under `.worktrees/` or
`.claude/worktrees/` and you did not launch pinned), you pinned yourself
(see the Rules: the orchestrator MUST NOT persistent-`cd` into a worktree
or set root). Recover by running a plain `cd <abs-canonical-clone-root>` as
its OWN Bash call — NO `git` in the same command — then re-run the probe
above. Probe passes → NOT pinned; proceed to land. Do NOT abort the land on
a self-pin. Only a probe that STILL fails after the recovery `cd` counts as
an observed refusal.

That matters only when landing actually NEEDS canonical-clone access.
Check the resolved strategy the same cheap way the lander itself would —
`git config --get pgii-integrate-branch.strategy`, or run the bare
`integrate-branch-support` advisory command yourself and read its
`strategy` field — before deciding:

- NOT pinned (no observed refusal, probes pass), OR the resolved strategy is (or will resolve to)
  `pull-request` (pushing `<work-branch>` needs no canonical-clone access) →
  this check does not apply; proceed to dispatch the lander as below.
- PINNED (per an observed refusal or failed probe, as above) AND the
  resolved strategy is (or will resolve to)
  `ff-merge-to-main` → do NOT dispatch a lander subagent for this repo. It
  would fail by construction — the harness's refusal applies to a
  dispatched subagent exactly as it does to your own direct calls, so the
  dispatch is a wasted call on an outcome already known. Instead, for
  THIS bead: STOP short of landing and report directly to the operator —
  the bead id, the worktree path, the branch (`<work-branch>`), and the
  commit state already known from the implementation report (fully
  committed, gates green; only landing is blocked) — the same shape of
  report a genuine `stopped:` lander outcome produces today, reached
  without spending a subagent dispatch on a call that cannot succeed.
  <!-- release-site: commented -->
  Release the claim in that SAME call, per B-2/B-3
  (`bd update <id> --status open --assignee "" --actor "ID"`) — do NOT
  leave it `in_progress` under an actor id that can never come back to
  finish it (B-1). Do NOT add the `human` label either — no PERSON needs to decide
  anything about this bead; it only needs a session that is not pinned to
  this worktree, same reasoning as the CLAIM-step SELF-CHECK's unattended
  halt above being NOT a `human` park. Leave the worktree/branch exactly
  as committed — nothing here is discarded. Then return to the caller with outcome `released`. Under release policy `park` (see `SKILL.md`), do NOT release to `open` as described above: ESCALATE the bead through `pb:drain-stuck` instead (a comment with the evidence plus `escalated`, released in the same update), because an open, unclaimed bead is re-offered within a minute, and return `released`.
