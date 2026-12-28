---
name: wrap-up-session
description: >-
  Use when the user wants to close out a coding session — "wrap up this session", "session
  wrapup", "wrap up the session", "land the plane", "let's call it / call it here", "finish up
  before I go", "clean up and stop". Autonomously lands the work this session touched: commits
  outstanding changes, closes completed beads and files beads for discovered + unfinished work,
  runs the repo's test/lint/build gates, integrates each touched repo via the integrate-branch
  skill (local ff-merge, or push + open/update PR — detected per repo), removes spent branches and worktrees,
  syncs beads to the remote, and — if any work carries over, including work deferred to next
  session — writes a single P0 next-session handoff bead (type `handoff`; or, in repos without
  beads, records the same in a committed markdown handoff doc) so the next session can resume cold. pn-workspace aware; acts only on what THIS session worked on and
  leaves everything else untouched. Do NOT use for mid-session commits, for grooming the
  backlog (that's bead-grooming), or for merging someone else's PR.
---

# Wrap up this session

End-of-session ritual that takes a working session from "I'm done for now" to a clean,
durable state: nothing uncommitted, nothing un-tracked, finished work integrated, spent
branches gone, and — if anything's left — a single P0 handoff bead holding the prompt to resume.

This is the thing you'd otherwise re-type by hand every time you stop. It runs
**autonomously**: gather state, do the whole sequence, report what happened. You don't pause
for per-step approval. Two things keep autonomy safe, and they are the heart of this skill:

1. **Strict session scope.** You touch only the repos, branches, worktrees, and beads that
   _this session_ worked on. Anything else — a dirty file you didn't create, a branch from
   another effort, a stash that predates the session — you leave exactly as you found it and
   note it in the summary. When you can't tell whether something belongs to this session,
   treat it as out of scope. The cost of skipping is a line in the report; the cost of
   guessing wrong is clobbering unrelated work.

2. **Gate before you integrate.** Merging or pushing broken work is the one mistake that's
   expensive to walk back. So quality gates run _before_ any irreversible step, and a failure
   stops integration cold (the branch stays, a bead gets filed, the next-session prompt
   explains it) rather than landing red code on main.

## Why "scope to the session" is the whole game

A wrapup that operates on "the repo" is easy and wrong. Real workspaces are messy: a
half-finished experiment on another branch, a teammate's worktree, a stash you forgot. The
value of this skill is that the user can say "wrap up" and trust that _their session's_ work
lands and _nothing else moves_. So before doing anything destructive, build an explicit
picture of what this session is, and let that set drive every later step.

Signals that something is in-session (gather these first, read-only):

- **The branch/worktree you're in.** The cwd's repo, its current branch, and whether it's a
  git worktree or a `pn` coordinated workforest set. This is almost always the spine of the
  session.
- **Beads you moved.** Anything you `--claim`ed or created this conversation. This workspace's
  beads tracker is shared across every repo and every concurrent session, so an unscoped
  `bd list --status in_progress` also returns other sessions' claims — narrow it with the
  `--assignee` filter (a claim's `--actor` becomes its assignee, per the Beads Claim Hygiene
  rules — `--actor` itself only affects writes, has no effect on `list`) or this repo's label
  before using it as a signal, and never let the raw unscoped list stand in for "beads you
  moved."
- **Dirty + ahead state.** `git status` (uncommitted changes) and `git log @{u}..` /
  `git log main..` (commits not yet on main) in the repos you've been editing.
- **The conversation itself.** What files did you edit, what did the user ask for? You have
  this context — use it. If you implemented feature X on branch `feat-x`, that branch is
  in scope; the unrelated `fix-y` branch is not.

If after this you're still unsure whether a given branch/repo/change belongs to the session,
**exclude it** and say so.

## Reading the terrain

Session hygiene has to work in two workspace shapes. Detect which you're in, don't assume:

- **Standalone repo** — cwd is (or is under) a single git repo, no `pn-workspace.toml`
  upward. Operate on that one repo.
- **pn workspace** — a `pn-workspace.toml` exists at/above cwd (or `PN_WORKSPACE_ROOT` is
  set). Multiple repos share a root and may share coordinated workforest _sets_. Scope still
  applies: act only on the repos this session changed, but be aware that a `pn` workforest set
  spans repos and is torn down as a unit — that cross-repo teardown is wrap-up's to coordinate
  (see `references/cleanup.md`).

**Integration is not wrap-up's to decide or hand-roll.** How a repo's finished work lands —
local ff-merge, a pull request, or an org-declared method — is chosen and executed by the
**`integrate-branch`** skill, which wrap-up invokes per in-scope repo in phase 5.
`integrate-branch` runs its own advisory detector, picks the method, does the rebase / merge /
push / PR, and (for a local ff-merge) retires the standalone worktree + branch; it never
auto-merges a PR. wrap-up does none of that itself — it gates first (phase 3), invokes
`integrate-branch`, and reads back each repo's outcome to drive capture and cleanup. Keeping the
integration flow in one place is deliberate: a wrap-up-triggered landing and a direct
`integrate-branch` invocation must not diverge.

## Where captured work goes: beads, or a markdown handoff

Recording what's done, discovered, and unfinished is the memory that survives the session — but
_where_ it's recorded is detected, not assumed. Two backends:

- **Beads-backed repo** — beads is available and scoped to this repo (a `.beads/` directory, or
  `bd list` returns this repo's issues). Work is captured as bd issues and the next-session
  pointer is a single P0 handoff bead (type `handoff`). This is the default path throughout the
  phases below.
- **No-beads repo** — no beads for this repo (`bd` is unconfigured/unavailable and there's no
  `.beads/`). Work is captured in a **markdown handoff doc committed to the repo** — a TODO/handoff
  file that plays the exact role a bead would. Everything else — commit, gates, per-repo
  integration, branch/worktree retirement — is **identical**; only the work-capture medium changes.

Detect this per repo (a `pn` workspace can mix both). Wherever the phases below say "file a
bead," "close a bead," or "leave a P0 bead," a no-beads repo does the markdown-handoff equivalent
described in **"Markdown handoff doc (no-beads repos)."**

## Auto-trigger mode (bead tc-m08w3)

This skill is normally invoked interactively ("wrap up this session"), but it also has an
**unattended entry point**: `args` starting with `auto-trigger`. That is how
`pa-monitor`'s `AutoSessionWrapUpProducer` nudges an idle-but-live session before its prompt
cache expires — the nudge, delivered as literal typed input into the session's own pane, is
`[auto-nudge: pa-monitor, idle Nm]` followed by an instruction to invoke this skill with
`args: "auto-trigger"` if there is genuine pending work (see `packages/pa-monitor/README.md`
§ "AutoSessionWrapUp"). No human is present to react to a surprise, so three places below are
tightened specifically when `args` starts with `auto-trigger` — each is marked **(auto-trigger
only)**. Everywhere else, an auto-trigger run behaves exactly like a manual one.

These are prose-only additions with no compiled/unit-test gate of their own (bead tc-m08w3
verification item 3). Decided explicitly, not left implicit: this repo's grep-based
content-assertion checks (`checks.<system>.test-agent-rules-tripwire-citations` in the
repo-root `flake.nix`) are NOT extended to assert these sections exist — that check's existing scope
is the always-on-core tripwire citations, a different concern from one skill's own prose. Manual
dry-run coverage (verification items 4-8) is accepted as sufficient for these prose changes.

## The sequence

Run these in order. Earlier phases are read-only or reversible; the irreversible ones come
last and only after the gates pass.

### Preamble: mark this session's mode (bead pg2-gzrn2)

Deliberately NOT inside phase 1 itself — that phase's own text says "Produce nothing
destructive here," and a file create/overwrite would contradict that documented read-only
contract even though it is harmless in practice.

**(auto-trigger only)** Use kind `auto-session-wrap-up` in place of `wrap-up-session` below —
a distinct, open-string `session-mode` kind (no library change needed: kind is deliberately not
a closed enum) so `session-mode show` makes it unambiguous that an unattended
AutoSessionWrapUp run happened here, not a manual one.

Attempt `session-mode start wrap-up-session` (or, auto-trigger only, `session-mode start
auto-session-wrap-up`) (no `--force`), best-effort end-to-end (its exit
code is branched on when it succeeds, but a failure of ANY kind must never block or alter the
actual wrapup), and branch on its exit code:

- **0** → no other kind was active for this session; proceed normally.
- **3 (conflict)** → a drain-beads/unblock-human-beads record is already active for this
  session: do NOT create a separate record — instead run `session-mode set-status stopping`
  on it. This is exactly how a session running `/pb:unblock-human-beads` (which has no stop
  command of its own) gets a stop signal, via wrap-up-session.
- **anything else** (missing tool, exit 127, a corrupted existing record, etc.) → treat
  session-mode as unavailable for this run: proceed with wrap-up-session normally, and do not
  attempt to create or touch any record for the rest of the run.

### Preamble: cancel any live `--monitor-if-empty` monitor (bead pg2-dfdlt)

Unconditionally, regardless of which branch the session-mode step above took — this is a
DIFFERENT mechanism (a real pending wakeup, not a status record), so a session-mode
failure or unavailability above must never skip it: cancel any recurring check armed by a
`/pb:drain-beads --monitor-if-empty` or `/pb:unblock-human-beads --monitor-if-empty`
invocation running in THIS session — `ScheduleWakeup({stop: true})`, best-effort (a
harmless no-op when nothing is armed).

Wrap-up-session is the close-out path for BOTH commands: `/pb:stop-draining-beads` already
makes this same call for `/pb:drain-beads` before handing off here, so this repeats it as a
backstop (expected, not a sign anything upstream was skipped); `/pb:unblock-human-beads`
has no dedicated stop command of its own, so THIS is its ONLY cancellation path. Confirm
nothing is left armed via the ScheduleWakeup/Monitor task listing (not by waiting out a
real delay) before reporting the session closed — a monitor MUST NOT survive past the
session that armed it.

### 1. Take stock (read-only)

Build the in-scope set per "Why scope is the whole game" above. For each in-scope repo,
capture: current branch, worktree kind, dirty state, and commits ahead of `main` (i.e.
whether there's anything to integrate). Method detection — ff-merge vs PR vs a declared
handler — is `integrate-branch`'s job in phase 5, not wrap-up's; don't pre-decide it here.
Identify the repo's quality-gate commands (see phase 3). Produce nothing destructive here —
this is the picture everything else acts on.

### 2. Capture the work: close what's done, record what isn't

Your work-tracker — beads, or a markdown handoff doc in a no-beads repo — is the memory that
survives the session, so get it accurate before tearing anything down. In a **beads-backed repo**
this means the `bd` commands below; a **no-beads repo** does the same three things in the markdown
handoff doc instead (see the note at the end of this phase).

- **Close completed work.** For each in-scope bead whose work is actually finished and
  committed: `bd close <id> [<id>...] --reason="..." --actor "<session-id>"`. Don't close a bead
  whose code didn't pass gates or didn't land.
- **File discovered work.** Anything you found this session that isn't done — a follow-up, a
  TODO, a bug you noticed, a deferred cleanup — gets a bead so it isn't lost:
  `bd create --title="..." --description="why this exists + what to do" --type=task|bug|feature -p <0-4>`.
- **File unfinished work.** If an in-scope task is partially done, leave a bead describing
  what's left (or update the existing one's notes), so the next session starts from truth.
- **Person-steps get their own bead.** Every carry-over item that needs a person lives in its own
  self-contained bead, per **H-1** in `beads-lifecycle:handoff-bead` (invoke `beads-lifecycle`
  before applying `human`, as the always-on rule requires). This applies to auto-trigger runs too;
  only the handoff's own `human` label (H-2) is attended-only.

This phase only closes and creates beads; it never CLAIMS one (a bead merely created in the
operator's name is acceptable). If a wrap-up step ever does claim or re-claim a bead
(`--claim`, `bd ready --claim`, `--status in_progress`, or a non-empty `--assignee`), it MUST pass
`--actor "<session-id>"` (B-5) — an actor-less claim lands in the operator's name and strands the
bead if it is never released.

Keep this lightweight — you're recording reality, not grooming the backlog (that's the
`bead-grooming` skill). Don't write acceptance criteria here; just capture enough that the
work is findable and the intent is clear.

**No-beads repos** do the same three things in the repo's markdown handoff doc instead of bd
issues. Completed work needs no issue to close — it's just committed. Discovered and unfinished
work each become a checklist entry under the doc's "Outstanding / next" section (see "Markdown
handoff doc (no-beads repos)"). The doc is committed with the session's changes in phase 4, so it
lands with the work it describes.

### 3. Quality gates

Run the repo's tests, linters, and build/check before integrating. Discover the commands from
the repo, in this rough order of authority:

- A `justfile` / `Makefile` target (`just check`, `just test`, `make check`).
- Repo convention from `CLAUDE.md` / `AGENTS.md`. (For the `nix-*` repos here that's the
  pre-commit hooks SCOPED to the session's changed files — `pg-hooks run pre-commit <the files this
session changed>` (`prek run --files …` only when `pg-hooks` is absent), NOT `--all-files` (which re-runs every
  hook over the whole repo and can false-block on a pre-existing violation this session never
  touched; the commit's own hook run is the real gate) — then the targeted
  `nix build --no-link .#checks.<system>.<name>` checks relevant to the session's changes, in the
  background. A full `nix flake check` is NOT a per-change or land-time gate. Reserve
  `--all-files` for a deliberate full-repo sweep, never as the per-change gate.)
- Language defaults (`go test ./...`, `pytest`, `npm test`, `cargo test`).

**If a gate fails, stop before integrating.** Don't merge or push code that doesn't pass.
Instead: leave the branch and worktree intact, file a P-high bead capturing the failure
(command + the relevant output), and route this into the next-session handoff (phase 7) so
the resume prompt explains exactly what's red. A failed gate turns a "done" wrapup into a
"paused" one — that's the correct outcome, not a reason to push anyway.

### 4. Commit; leave the tree clean

**(auto-trigger only) Canonical-clone safety check, before committing.** Manual runs skip this
— a human is present to react if `integrate-branch`'s own FF-0a halt (phase 5) catches an
off-primary/dirty canonical clone after the fact. An unattended run has no one to react, and a
commit would otherwise land in place on a canonical clone that is unexpectedly off-primary or
dirty (an R-3 violation that shouldn't normally happen) before FF-0a ever runs. So, per in-scope
repo — including each repo in a `pn` coordinated workforest set, using `pn`'s
workforest-aware worktree creation there rather than a plain `git worktree add`, so the new
worktree doesn't fall outside the set phase 6 later tears down as a unit — replicate FF-0a's own
two checks proactively against the **canonical clone** _before_ committing:

- `git -C <repo> rev-parse --abbrev-ref HEAD` MUST equal the primary branch.
- `git -C <repo> status --porcelain` MUST be empty.

If either fails: do NOT commit in place. `git stash -u` in the canonical clone, `git checkout`
the primary branch there, create a new worktree (`pn`-workforce-aware when the repo is a
workforest member, otherwise a plain `git worktree add`), `git stash pop` in the new worktree,
and commit there instead — then continue the sequence from that worktree for this repo. (Known,
pre-existing, out-of-scope gap either way: neither this check nor FF-0a catches a commit made
directly onto the canonical clone's own primary branch — clean-and-on-primary passes both even
though R-2 says the work should have been in a worktree to begin with. Not introduced or fixed
by this addition.)

For each in-scope repo, commit the session's outstanding changes with a clear message. The
end state is a clean working tree for everything in scope. If there are changes you can't
confidently attribute to this session, don't sweep them into a commit — leave them and report
them (scope rule).

End git commit messages with the trailer:

```
Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>
```

### 5. Integrate: invoke `integrate-branch:integrate-branch` per in-scope repo

Integration is delegated **in full** to the **`integrate-branch`** skill — wrap-up does not
rebase, merge, or open/update PRs itself (its one push is the plain post-landing `git push` below). For each in-scope repo that has work to land,
`cd` into that repo (or its worktree) and invoke the `integrate-branch:integrate-branch` skill. It runs its own
advisory detector, picks the method (local ff-merge, pull request, or an org-declared handler),
and executes it end to end: a local ff-merge lands on that repo's local `main` (no push) and
retires the standalone worktree + branch; a PR flow pushes the one branch and opens/updates the
PR without merging. A repo already on `main` with nothing ahead is a no-op — `integrate-branch`
reports that and does nothing.

Read back each repo's outcome; it drives capture (phases 2/7) and cleanup (phase 6):

- **`landed`** — local ff-merge completed; that repo's merged branch + standalone worktree are
  already retired. The commits sit on that repo's LOCAL `main`; pushing is allowed by default
  (operator ruling, Phillip, 2026-12-27: "local only land can push."), so run a plain
  `git -C <repo> push` for THAT repo (a primary branch takes plain push only, never
  `--force-with-lease`), unless the repo's `CLAUDE.md`/`AGENTS.md` withholds pushes or its hook
  rejects the push, in which case stop, report the rejection, and never use `--no-verify`. The
  wrapup does not report the push outcome unless it failed (phase 7).
- **`pr-opened` / `pr-updated`** — the branch was pushed and the PR opened/updated (never
  merged); branch + worktree are kept.
- **`stopped:<reason>`** — integration did not complete (e.g. a rebase conflict, or a canonical
  off-primary/dirty anomaly halt); branch + worktree are intact. Don't force it — roll the reason
  into the handoff (phase 7).

Invoke `integrate-branch:integrate-branch` once per in-scope repo, and push per repo with `git -C <repo> push` —
MUST NOT use `pn workspace push` here (it hits untouched repos and violates scope). Keeping the whole integration flow inside `integrate-branch`
is precisely what guarantees a wrap-up-triggered landing and a direct `integrate-branch`
invocation never diverge.

### 6. Clean up — only what's spent

`integrate-branch` already retired each repo's own worktree + branch as its phase-5 outcome
dictated (`landed` → the standalone worktree and merged branch were removed; `pr-opened` /
`pr-updated` / `stopped:*` → kept by design). Do **not** repeat that per-repo retirement here.
What's left for wrap-up is the cleanup `integrate-branch` doesn't own — still the most
destructive work, so it's gated on "this work is truly done and landed":

- **`pn` coordinated workforest set:** a set is one branch materialized across _every_ workspace
  repo at once, so `integrate-branch` (which acts one repo at a time) can't tear it down —
  wrap-up coordinates that. Remove the set only once **every** repo in it reported `landed`; if
  any repo is `pr-opened` / `pr-updated` / `stopped:*`, keep the whole set and note which repo
  blocks teardown (removing it would strand that work).
- **Stashes:** clear only stashes this session created. Pre-existing stashes are out of scope;
  leave them and list them.

Exact commands and the outcome-to-cleanup mapping are in `references/cleanup.md`.

### 7. Decide done vs. more-work, and hand off

The session is "done" only if the workspace is genuinely at rest. Decide it with one question:
**when someone sits down next, is there anything to pick up?** If yes — for any reason — leave a
single P0 "continue here" handoff bead pointing at it. If there's truly nothing, don't.

There's something to pick up when either holds:

- **Interrupted or blocked state:** gates failed, a rebase/merge was stopped, a PR is open but
  unmerged, or an in-scope task is unfinished or blocked.
- **Deferred or discovered work you mean to continue:** follow-ups you consciously pushed to
  "next session," or things you found in phase 2 that carry this thread forward. This counts
  _even when everything you committed landed clean and green_ — a tidy tree is not the same as no
  next work, and missing it is the easy mistake: the session ends green, the follow-ups are real,
  and nobody writes the pointer, so the next session starts cold. The test is intent, not
  inventory — phase 2 files _every_ loose end, but the P0 is for what you actually mean to resume.
  A genuinely separate tangent you don't plan to pick up next stays a standalone backlog bead at
  its own priority; it doesn't by itself become the continuation pointer. When in doubt, write
  the pointer.

When there's something to pick up:

- Keep the relevant branch(es) and worktree(s) (phase 6 already did, for PR/blocked cases).
- Write **one P0 handoff bead** (type `handoff`) — the single next-session entry point. A cold-start brief: where the
  work stands, which branch/worktree to resume in, what's red/unmerged/deferred, and the first
  concrete step. The discovered/deferred beads from phase 2 keep their own (non-P0) identities;
  this P0 _links_ them and names the one place to start. One pointer, not many — its job is to
  resume fast and keep the next session from fanning out into parallel threads. Format in
  "Next-session handoff bead" below.
- If a prior wrapup already left a P0 "continue here" handoff bead for this thread, update it
  instead of filing a second (see "Safety and idempotency").
- The P0 is a **one-shot pointer, not a standing record**: whoever consumes it closes it. The
  contract is `beads-lifecycle:handoff-bead` — see "Lifecycle: the P0 is one-shot".

**Truly done** — and only then skip the P0 — means all in-scope work is committed, gated green,
integrated (merged locally or PR opened with nothing else pending), branches/worktrees retired,
_and_ nothing deferred or discovered that you mean to continue. Note completion in the summary.
When you can't tell which side of the line you're on, write the pointer: a redundant P0 costs one
line to close, a missing one costs the next session a cold restart.

**No-beads repos:** the continuation pointer is the markdown handoff doc, not a P0 bead. When work
carries over, write (or refresh) the doc's top "Resume here" section as the single next-session
entry point, exactly as the P0 bead would be — one front door, updated in place on a re-run rather
than duplicated. Its "Outstanding / next" checklist holds the discovered/deferred items that would
otherwise be non-P0 beads. See "Markdown handoff doc (no-beads repos)." Skip writing it only when
nothing carries over at all.

**Unpushed landing debt is neither reported nor carried by the handoff.** Every repo that reported
`landed` held commits on local `main` that nothing had published until the step 5 push. Any that
remain unpushed (a withheld or rejected push) are DERIVED STATE and NOT worth the operator's
attention beyond the one-line failure report:

- The end-of-run summary MUST NOT mention it — no block, no probe output, no counts, no remediation
  path — and there is no probe to run for reporting's sake. There is NO exception in a `pn`
  workspace: build/apply/flake-check use local-clone `--override-input`s, so being unpublished (or a
  consumer `flake.lock` pinning an older rev) never blocks the work, and a relock is the
  operator's own later step (`references/unpushed-landing-debt.md`, U-6).
- **Pushing is a plain step, not a debt-clearing sweep.** Push only the repos this wrapup landed,
  one `git -C <repo> push` each. Probes, if you need one at all, are READ-ONLY — never
  `pn workspace doctor --fix`, which ff-merges in the canonical clone and cannot publish an
  ahead-only divergence anyway.
- MUST NOT put the debt in the P0 handoff bead, the handoff doc, or a standing push bead as the
  thing that REMEMBERS it. `pg2-5subz` was exactly a phase-7 P0 pointer bead and became the
  accidental handle for a whole batch push — closing it would have orphaned 11 unrelated commits.
  Its replacement `pg2-dawg2` pushed all 12 and closed correctly, and the debt was back within a
  day. A bead describes one instant; the probe describes now. Full contract:
  `references/unpushed-landing-debt.md` (U-1..U-4, U-6). U-5 alone remains in the core rules
  (push allowed by default; `pn workspace update`/`apply` stay operator-run).

(There's no separate beads "sync" step: in server mode `bd create`/`bd close` write straight
to the shared remote, so the housekeeping in phase 2 is already persisted.)

Run `session-mode set-status finished` unconditionally (best-effort): this finishes
whichever kind ended up active for this session — wrap-up-session's own record, or one it
took over in the Preamble above. A no-op (silently) when the Preamble never got a record
started in the first place. If this run created or updated a P0 next-session handoff bead
above, pass its id along on the SAME call: `session-mode set-status finished --handoff-bead
<id>` — `session-mode show` on this session then becomes the one consistent place to find the
bead id, alongside the id already visible in this run's own output. Echo the id plainly in the
end-of-run summary either way (bead or no bead — see "End-of-run summary").

### 8. Session-owned background work: check, and decide keep vs. stop (bead tc-k59lp)

A wrapup can walk through phases 1-7 while a stray background job or monitor loop from
earlier mid-session work keeps running unnoticed — or, in the other direction, an overzealous
cleanup pass can kill something that's genuinely still needed, just because nobody wrote down
why it had to stay. Make the check-and-decide explicit here rather than leaving it to whether
the operator happens to ask.

This is a DIFFERENT inventory from the Preamble's `--monitor-if-empty` cancellation above —
that Preamble step covers exactly one mechanism (the drain-beads/unblock-human-beads recurring
wakeup) and already ran unconditionally regardless of what this phase finds. Cross-reference it,
don't duplicate it: don't re-cancel that same wakeup here, and don't skip this phase because the
Preamble already ran — this phase covers everything else the session left running.

Enumerate, read-only, everything this session itself still has outstanding:

- **Background Bash jobs** — any `run_in_background` invocation this session started (a build,
  a long test run, a deploy watch) that hasn't been reaped.
- **Active Monitor until-loops** — any `Monitor` call this session armed that's still polling
  (the same "ScheduleWakeup/Monitor task listing" used to confirm the Preamble step above is
  the source for this too).
- **Other armed wakeups** — any `ScheduleWakeup` or `/loop` recurrence this session set up for a
  reason OTHER than the drain/unblock check the Preamble already handles.

For each one found, decide, and act:

- **Stop it** when it's serving no further purpose this session: a build/check that already
  completed and whose output you already read, a poll loop whose target condition already
  resolved, a monitor watching a task that already finished. Cancel it (`TaskStop`, stop the
  Monitor, kill the backgrounded job) — the same "nothing stays armed past the session that
  started it" principle the Preamble step already applies to its own mechanism.
- **Keep it** only when there's a concrete, statable reason it must outlive this session: it's
  watching something that finishes AFTER this session closes and something else still needs the
  result (another session, the operator, an artifact watch); or it's a genuinely external
  long-lived resource this session never owned in the first place (a system daemon like
  `pa-monitor`, another session's own background job) — not this session's to stop at all.
- When you genuinely can't tell which side a job is on, apply the same scope discipline as
  elsewhere in this skill: leave it, and say so explicitly in the summary rather than silently
  killing something that might matter. That's not a reason to skip checking in the first place.

Record the outcome in the end-of-run summary (see below): name what's left running and why it
still needs to be, and what was stopped and why that was safe. Say nothing when there's nothing
to report — mirroring how the summary already stays silent on unpushed-landing-debt unless it's
actually relevant (see "Unpushed landing debt is neither reported nor carried by the handoff"
above).

## Next-session handoff bead

When work remains, capture a resume brief as a single P0 **handoff bead** (type `handoff`). The
contract for what a handoff bead is, how it is handled, and how it is created lives in ONE place,
the **`beads-lifecycle:handoff-bead`** skill — invoke it before creating or refreshing one and
follow its "Creating a handoff" section. This skill MUST NOT restate that contract. The bead is
created with the **`handoff-create`** script, never a hand-built `bd create`. The body should let a
fresh session pick up cold without re-deriving context; write it to a fresh file (a unique name),
WITHOUT the `Handoff from session ...` line (the script adds it):

```markdown
## Where this stands

<1-3 sentences: what got done this session, what's left>

## Resume here

- Repo / worktree: <path or branch to check out>
- State: <branch ahead of main by N, PR #NN open, gates red, etc.>
- First step: <the concrete next action>
- Person-steps: <bead ids>

## Watch out for

<gate failures, stopped rebase/conflict, decisions still open>
```

Then create the bead, choosing the mode:

```bash
# a human is in this session and asked for or approved the wrap-up
handoff-create --attended --session-id "<this-session-id>" --title "<short description of the work>" --body-file "<body-file>"
# the same, when the operator must resume it personally and that cannot stand alone as a bead (H-2)
handoff-create --attended --needs-human --session-id "<this-session-id>" --title "<short description of the work>" --body-file "<body-file>"
# no human present (auto-trigger run, ran out of context, any agent-initiated wrap-up)
handoff-create --unattended --session-id "<this-session-id>" --title "<short description of the work>" --body-file "<body-file>"
```

- **Mode.** Pass `--attended` when a human is in the session and asked for or approved the wrap-up,
  `--unattended` otherwise; an **auto-trigger** run is always `--unattended`. The mode records
  whether a human is present and gates `--needs-human`; it adds no label. Whether the handoff
  carries `human` follows H-1..H-3 in the `beads-lifecycle:handoff-bead` skill, which also holds
  the rulings and their provenance.
- `<this-session-id>` is this run's real, observed session id (the same id used for `--actor`) —
  never fabricated. The script verifies, per **BF-4**, that the type, `Handoff:` title prefix,
  first body line, and `handed_off_from_session` metadata (and `human` iff `--needs-human`) landed, and
  falls back to type `task` ONCE if the database does not register `handoff`. It prints the new id
  on stdout (use it for `session-mode set-status finished --handoff-bead <id>`); a non-zero exit
  MUST be reported, not worked around with a hand-built `bd create`.

One P0 bead, not many — it's the single entry point for the next session, created whenever any
work carries over (interrupted, deferred, or discovered). The other follow-ups from phase 2 keep
their own (non-P0) beads; this P0 doesn't replace them — it points at the one place to start and
links them, so the next session sees a single front door instead of a scattered backlog. Where a
label already indexes a cluster, cite the label (`bd list --label <label>`) instead of
hand-copying member ids.

**(auto-trigger only) provenance label + two extra description lines, on BOTH the create and
update path.** A directive delivered as literal typed input becomes an ordinary user turn in the
session's own transcript, permanently, in the user's voice-slot but not their words — so the
bead this run files or updates needs its own provenance markers, not just the nudge text's tag:

- **Label.** An auto-trigger run is unattended, so it runs `handoff-create --unattended --label
auto-session-wrapped ...` and the bead carries **no** `human` label (a drain agent MAY pick it
  up). When updating an already-open handoff from a prior run, re-apply the provenance label
  idempotently with `bd update <id> --add-label auto-session-wrapped`, and leave its `human`
  label exactly as found. `auto-session-wrapped` is applied at bead creation (or that idempotent
  re-application) only — never retrofitted onto a bead this skill did not itself create as an
  auto-trigger run. Before applying the label, invoke `beads-lifecycle` and follow its trigger table for
  `auto-session-wrapped` (**AW-1**..**AW-3**) (if the skill has that table).
- **Two extra description lines**, put at the top of the body file (the script writes the
  `Handoff from session ...` line above them), built from THIS run's real, observed session id and
  transcript path — never fabricated:
  ```
  Prior session: claude --resume <session_id>
  Transcript: <absolute path to this session's transcript, e.g. /home/tcadmin/.claude/projects/<project>/<session_id>.jsonl>
  ```
  A raw transcript path alone is not directly actionable for a human; the ready-to-run
  `claude --resume` command is.
- **On update, append — never overwrite.** When this run is refreshing an already-open handoff
  (see "Safety and idempotency" below), append a new dated line to the description (`bd update
<id> --description="$(existing)\n\n## <today's date> update\n<what changed>"` or equivalent)
  rather than replacing the prior brief outright — mirroring `beads-lifecycle`'s dated-entry-marker
  convention for `worktree-review`. Losing the prior brief on a second auto-nudge for the same
  thread would silently produce a bead that looks freshly labeled but has forgotten what the
  first nudge already recorded.

### Lifecycle: the P0 is one-shot

The handoff bead is a **one-shot pointer, not a standing record**: whoever consumes it closes it
without asking the operator (operator ruling, 2026-11-01, recorded in `beads-lifecycle:handoff-bead`),
and it MUST NOT record a push obligation (**U-1**/**U-2**; see phase 7). The retirement condition
and the absorb-and-close procedure are the contract of `beads-lifecycle:handoff-bead`, not
restated here.

## Markdown handoff doc (no-beads repos)

When a repo doesn't use beads, the same recording happens in a markdown file committed to the
repo — one doc that captures both the loose ends (phase 2) and the single next-session entry point
(phase 7). It plays the role beads would: durable, findable, version-controlled memory that
survives the session.

**Where it lives.** Reuse the repo's existing handoff/TODO doc if it has one (e.g. `HANDOFF.md`,
`TODO.md`, `docs/handoff.md`); otherwise create `HANDOFF.md` at the repo root. One doc per repo —
don't scatter. Commit it in phase 4 with the session's changes so it lands with the work it
describes.

**Shape.** Keep it scannable and dated so a fresh session can resume cold. Add a new dated section
for this session's carry-over rather than overwriting prior history (unless that history is now
stale):

```markdown
# Session handoff

## <YYYY-MM-DD> — <short description of the work>

### Where this stands

<1-3 sentences: what got done this session, what's left>

### Resume here

- Repo / worktree: <path or branch to check out>
- State: <branch ahead of main by N, PR #NN open, gates red, etc.>
- First step: <the concrete next action>

### Outstanding / next

- [ ] <discovered follow-up, deferred cleanup, or unfinished task>
- [ ] <bug you noticed>

### Watch out for

<gate failures, stopped rebase/conflict, decisions still open>
```

This mirrors the P0 handoff bead: "Where this stands" + "Resume here" + "Watch out for" are the
cold-start brief, and the "Outstanding / next" checklist holds the discovered/unfinished items
that would otherwise be their own non-P0 beads. One doc, not many — it's the single front door.

When a re-run finds an existing handoff doc for still-open work, **update its top section** rather
than appending a duplicate — the next session needs one front door, same as the "update the P0
rather than file a second" rule for beads.

The one-shot rule applies here too (see "Lifecycle: the P0 is one-shot"): the session that RESUMES
from a "Resume here" brief MUST replace it with the current state (or delete it, when nothing
carries over) in the same commit, rather than leaving a spent brief at the top. The doc MUST
likewise cite an indexing label instead of hand-copying cluster membership, and MUST NOT record a
push obligation (**U-1**/**U-2**).

## Safety and idempotency

- **Re-running is safe.** A second wrapup with nothing new to do should find a clean tree,
  no in-scope unmerged work, and simply report "nothing to wrap up." If a prior wrapup already
  left a P0 "continue here" handoff bead for work that's still open, update that bead rather than
  filing a duplicate — the next session needs one front door, not a stack of them. Find it the way
  you would find any handoff pointer: an open bead of type `handoff`, or — for pointers filed
  before the `handoff` type existed — an open `Handoff:`- or `Resume:`-titled task. On a refresh,
  point it at THIS session: `bd update <id> --set-metadata
handed_off_from_session=<this-session-id>` and the first body line `Handoff from session
<this-session-id>`, keeping the prior brief as a dated entry. An attended refresh sets `human`
  per H-2: it adds it (`bd update <id> --add-label human`) when an H-2 item exists, and it MAY
  remove a `human` label when no H-2 item remains. Removal is one `bd update <id> --remove-label
human` with a comment quoting the evidence (the operator's H-3 answer, or the statement that no
  H-2 item remains) and citing the 2026-12-04 rulings; invoke `beads-lifecycle` first. It MUST NOT
  remove `human` when the body or comments record an operator ruling that the operator will resume
  it, and MUST NOT touch `human-focus` or `human-focus-required`. An unattended refresh leaves
  `human` as found. A refresh never removes other labels.
- **Leave a P0 whenever work carries over.** Deferred, blocked, or unfinished in-scope work — or
  discovered work you mean to resume next — means there's a next session; capture it as the
  single P0 handoff bead (linking the rest). Skip the P0 only when nothing carries over at all. When
  unsure, write it.
- **Retire the P0 you consumed.** A handoff bead is one-shot: when you consume one, follow
  `beads-lifecycle:handoff-bead` (it owns the absorb-and-close procedure and its trace) and close it
  without asking the operator, rather than leaving it at P0 or demoting it. Absorb and close,
  BEFORE creating a new handoff, every handoff from an EARLIER session that this session consumed.
  A handoff this thread's own earlier wrap-up created is REFRESHED (the "Re-running is safe" rule
  above), not closed. See "Lifecycle: the P0 is one-shot".
- **No-beads repos use the markdown handoff doc.** Everywhere these rules say "file/close/update a
  bead" or "leave a P0," a no-beads repo does the markdown-handoff-doc equivalent (see "Markdown
  handoff doc (no-beads repos)"). The intent — one durable, committed front door, updated in place
  rather than duplicated — is identical.
- **Never touch out-of-scope work** — unrelated branches, others' worktrees, pre-existing
  stashes, dirty files you didn't create. Skip and report.
- **Integration is `integrate-branch`'s job.** wrap-up never rebases, merges, or
  opens/merges PRs itself — it gates first, invokes `integrate-branch` per in-scope repo, and
  acts on the outcome, then runs the plain per-repo push of step 5 after a `landed` outcome.
  (That's also why a PR is never auto-merged — merging is the handlers' contract, not a step
  wrap-up re-implements.)
- **Never land red code.** A failed gate stops integration for that repo — don't invoke
  `integrate-branch` on a repo whose gates are red.
- **A stopped integration stays stopped.** When `integrate-branch` returns `stopped:<reason>`
  (e.g. a rebase conflict or canonical anomaly), don't force-resolve or blindly retry — keep the
  branch/worktree and roll the reason into the handoff.
- **Never `pn workspace push`/`rebase`** for a scoped wrapup — they hit every repo. Integrate
  per repo via `integrate-branch:integrate-branch` and push per repo with `git -C <repo> push`.
- **Landed commits get a plain push, and a withheld push is not news.** A local ff-merge leaves
  commits on local `main`; wrapup pushes them per repo (step 5). If the push is withheld by the repo
  or rejected by its hook, wrapup reports at most one line, does not block (in a `pn` workspace
  unpublished state never blocks the work), and never records it in the P0 handoff bead, the handoff doc, or a standing push bead — a
  bead duplicating computable state is the defect this replaced (`references/unpushed-landing-debt.md`,
  U-1..U-4, U-6).
- **Don't reconfigure beads to local.** Beads writes go to the shared remote automatically in
  server mode; if beads access fails, stop and surface it rather than switching to local
  (project rule).

## End-of-run summary

Close with a compact report the user can scan without opening anything:

```
Session wrapup — <standalone | pn workspace>

Integrated (via `integrate-branch`):
| repo      | outcome      | result                                  |
|-----------|--------------|-----------------------------------------|
| homelab   | landed       | feat-x → main (ff-merge); worktree removed |
| nix-personal | pr-updated | branch pushed, PR #42 updated (unmerged) |

Beads: closed 3 (tc-12, tc-13, tc-15); filed 2 (tc-88 follow-up, tc-89 bug).
Next session: P0 handoff tc-90 — resume nix-personal PR #42 after review.

Background: stopped stray `go test ./...` watch (output already read); left the artifact watch
on tc-88's tracking doc running (operator still reviewing it).

Left untouched (out of scope):
- homelab branch fix-y (not this session)
- 1 pre-existing stash in nix-overlay
```

For a no-beads repo, replace the Beads / Next-session lines with the handoff doc, e.g.
`Handoff: HANDOFF.md updated — 2 outstanding items; resume brief for feat-x.`

There is deliberately NO unpushed-debt block: commits landed locally and not pushed are expected,
and are never mentioned: in a `pn` workspace unpublished state does not block the work.

The `Background:` line (phase 8) follows the same silent-unless-relevant pattern: include it only
when something was actually stopped or is genuinely still needed. When phase 8 found nothing
outstanding, omit the line entirely — don't manufacture a "no background jobs" line just to show
the check happened.

There is likewise no "in-progress elsewhere" block. `bd list --status in_progress` with no
filter spans every repo and every concurrent session sharing this tracker, so its raw output
MUST NOT appear in the report — the summary covers only beads THIS session closed, filed, or
left as the next-session pointer.

If nothing was in scope, say so plainly rather than inventing work.

## Command quick reference

| need                                                   | command                                                                                                                                                                     |
| ------------------------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| in-progress beads (scope check)                        | `bd list --status in_progress --assignee <you>` or `--label <repo-label>` (tracker is shared)                                                                               |
| PR-tracker beads                                       | `bd list --type=merge-request`                                                                                                                                              |
| close finished work                                    | `bd close <id> [<id>...] --reason="..."`                                                                                                                                    |
| file discovered/unfinished                             | `bd create --title=... --description=... --type=... -p <0-4>`                                                                                                               |
| dirty state                                            | `git status` ; ahead of main: `git log main..`                                                                                                                              |
| unpushed state (never a blocker)                       | `pn workspace doctor` (read-only, never `--fix`) ; standalone: `git rev-list --count @{u}..HEAD`                                                                            |
| run gates (nix-\* repos)                               | `pg-hooks run pre-commit <changed files>` (`prek run --files …` only when `pg-hooks` is absent), NOT `--all-files`; targeted `nix build --no-link .#checks.<system>.<name>` |
| integrate a repo's work                                | invoke the `integrate-branch:integrate-branch` skill (detects method, lands, retires branch/worktree)                                                                       |
| set teardown / stash cleanup                           | see `references/cleanup.md`                                                                                                                                                 |
| remove pn workforest set                               | `pn workspace workforest remove <branch>` (only when every repo reported `landed`)                                                                                          |
| prune stale worktree admin                             | `pn workspace workforest prune`                                                                                                                                             |
| next-session handoff                                   | one P0 via `handoff-create` (see "Next-session handoff bead")                                                                                                               |
| retire a spent P0 pointer                              | follow `beads-lifecycle:handoff-bead` (see "Lifecycle")                                                                                                                     |
| record work (no-beads repo)                            | append to the repo's handoff doc (see "Markdown handoff doc (no-beads repos)")                                                                                              |
| next-session handoff (no-beads)                        | update the handoff doc's top "Resume here" section                                                                                                                          |
| this session's mode record                             | `session-mode show` (see "Preamble: mark this session's mode")                                                                                                              |
| record this run's handoff bead on the mode record      | `session-mode set-status finished --handoff-bead <id>` (see end of phase 7)                                                                                                 |
| cancel a live --monitor-if-empty monitor               | `ScheduleWakeup({stop: true})`, best-effort (see "Preamble: cancel any live `--monitor-if-empty` monitor")                                                                  |
| inventory session background jobs/monitors/wakeups     | review the ScheduleWakeup/Monitor task listing plus any `run_in_background` jobs this session started, then keep-or-stop each (see phase 8)                                 |
| stop a session background job/monitor no longer needed | `TaskStop`, or kill the backgrounded job, or stop the Monitor loop (see phase 8)                                                                                            |
