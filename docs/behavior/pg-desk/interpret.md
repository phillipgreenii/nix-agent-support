# pg-desk — interpret

Interpret is stage 2 of the pipeline (see [`pipeline-run.md`](pipeline-run.md)). Every
interpretation MUST be a deterministic function of store rows, computed with an injectable clock,
and MUST NOT use an LLM for any step below.

## When an interpretation is recomputed

A stored interpretation MUST be recomputed whenever its entity's facts change (a hydration that
finds a change interprets what it stored) AND whenever its stamp differs from the running stamp (a
re-interpretation from the stored facts, with no read of any source, after a rule or an
interpretation-relevant configuration changed). Both paths derive the row through the same
derivation, so the same facts give the same interpretation whichever path computed it; the stamp,
the command and the heartbeat catch-up are in [`reinterpret.md`](reinterpret.md). A re-interpretation
is deterministic like every other run of interpret: with the same stored facts, configuration and clock it
gives the same row.

## Steps this phase implements

- **Ownership** — classifies a PR as mine, co-owned, or team, from config and the commit-author
  logins `pr commits` reported.
- **Enrichment** — derives kind, languages, and size from `pr files` and `pr commits`, and carries
  three display facts copied verbatim from the PR facts: its title, its URL, and its `author` (the
  PR author's login, bot logins included; the empty string when the PR facts are absent). The
  `author` fact is the PR's author, not its ownership class — a PR classified as co-owned still
  reports one author. The dashboard payload served per [`serve.md`](serve.md) carries these on each
  row, so a human-facing view can show who owns a team PR.
- **Urgency (base + layered Jira half)** — the base signal (labels, keywords, checks rollup, and
  bugfix commits) is always computed first, unchanged since Phase 9. Starting Phase 13 (docket
  `pg2-2j5ac.40`), it is layered with ONE additional signal read from the PR's own
  cross-referenced Jira issue(s) (gathered by [`gather.md`](gather.md)'s ticket-key scan): a
  match against the configured `jira.high_priority_values`, `jira.incident_labels`, or
  `jira.incident_issue_types` raises the level exactly as a matched urgency label would. A PR with
  no cross-referenced Jira issue, or an unconfigured `jira` section, degrades to the base signal
  unchanged — the layered signal is additive only, never a replacement that could silently score a
  PR as "no urgency." The Slack incident signal is deliberately NOT carried yet (tracked
  separately) — only the Jira half is in scope this phase.
- **Category** — a ranked classification over a configured vocabulary.
- **Feedback dispositions** — evaluated over every comment and thread of the PR on every run (a
  live, idempotent recompute, never cached). Each submitted review with a non-blank body is also
  its own item, keyed by the review id, open until dispositioned, in addition to one item per
  inline comment; so a body-only review is never invisible. A PENDING (unsubmitted) review, a
  review with an empty or whitespace-only body (e.g. a plain approval), and a review by the PR's
  own author produce no item; a DISMISSED review's body is `no-action`. A disposition an operator or agent recorded through
  `feedback set` (see [`feedback.md`](feedback.md)) is an override this step MUST honor over its
  own verdict, on every later run.
- **Approvals, gate state, and waiting-on-me** — the last computed from the bead facts gather
  already collected through `issue deps --full`, so the human-facing views never read beads
  directly.
- **Match reasons** — recomputed from facts each run, never from which named query returned the
  PR: author in the team-members list, a review requested of self, a self review already exists,
  a self review is started but still pending (unsubmitted), or the PR's labels intersect the
  configured watch labels.
- **Ready-to-promote** — a stored flag (own PR, not co-owned, draft, not WIP, checks green — judged
  by the same review-exempt rule as the owner-side "blocked" below, and NOT softened by the
  reviewer-only cancelled-run and no-CI-data rules, so an own draft whose only run was cancelled
  or that has no CI data is never ready — no bot disapproval, no merge conflict). It is recorded,
  not acted on — see "Out of scope" below.
- **Panel placement** — eight named panels (`team_awaiting_owner`, `team_awaiting_team`,
  `team_awaiting_me`, `other_awaiting_owner`, `other_awaiting_team`, `other_awaiting_me`,
  `mine_awaiting_me`, `mine_awaiting_team`), or no panel at all for a PR that is not open, a draft
  team or other PR, or a team or other PR with zero match reasons. The `other_*` panels exist
  because the team-specific waiting-on rules do not describe a PR by someone outside the team: the
  operator may be waiting on that author without the author knowing (operator ruling, Phillip,
  2026-12-02). Operator ruling, 2026-09-25
  (superseding the earlier act-now/blocked taxonomy): "Act Now" conflated "nothing is stopping you
  from looking at this" with "this needs YOUR action."

  A PR is **blocked** when CI is failing or absent (`failure` or `none` — `success` and
  `pending` do not block; a PR still waiting on CI falls through to the approval checks below,
  operator ruling 2026-10-01), the bot verdict is disapproved, a non-bot reviewer currently carries a
  `CHANGES_REQUESTED` review, or there is a merge conflict. For an **own** PR, blocked always wins
  over every assignment/approval check below. For a **team** PR, the blocked test differs in three
  ways (operator ruling 2026-10-05, reversing parts of 2026-10-01): a cancelled run that masks no
  real failure does not block; no CI data (`none`) does not block (it reads as `pending`); and a
  bot disapproval does not block a PR the operator was asked to review. These reviewer-only
  softenings never apply to the own-PR panels or to ready-to-promote.
  - **Review-exempt checks.** The configuration key `review_exempt_checks` (default empty) lists
    CI job names whose failure alone does not make a PR unreviewable (operator ruling 2026-10-02).
    A failed run is _exempt_ only when pg-desk can prove it: the run's per-job results were
    gathered, at least one job failed, and every failed job's name is in the list. When every failed
    run on the head commit is exempt, the PR is NOT blocked by CI: it is treated as `pending` when
    other runs are still in flight and as `success` otherwise, so it falls through to the approval
    checks below (and, for an own draft, can be ready-to-promote). The CI rollup itself is
    unchanged: the PR's CI state, its CI display, its `ci-failing` urgency signal, and its `build`
    links (see [`links.md`](links.md)) still report the failure. Matching is exact and
    case-sensitive against a **job** name: no patterns, no substrings, and a run (workflow) name is
    never matched. Job results are optional in the gathered CI facts (only a completed, non-passing
    run on the head commit carries them, and fetching can fail), so a failed run with no job data
    is _not provably exempt_ and keeps the PR blocked; so does a failed run that reports no failed
    job. Any other failed run, or any other blocker (bot disapproval, requested changes, merge
    conflict), still blocks. With an empty list the behavior is exactly the one described above.
  - **Cancelled runs (team PRs only).** A run whose conclusion is `cancelled` is a cancellation,
    not a verdict about the code: it usually comes from a concurrency supersession or someone
    stopping the run, and the PR owner has nothing to fix. For a team PR it does not make the PR
    unreviewable, with one guard: if the run's gathered job results show a job that really failed
    (neither cancelled nor exempt) before the cancel, the run is a real failure and blocks. A
    cancelled run whose jobs were not gathered is treated as harmless — the one case where absent job
    data softens a failure, because a cancellation is a distinct category. Because only the newest
    run of each workflow counts, a newest cancelled run also supersedes an older real failure of the
    same workflow. When every failed run on the head commit is exempt or harmlessly cancelled, the
    team PR is treated as `pending` when other runs are in flight and as `success` otherwise. The CI
    rollup itself is unchanged: the CI state still reads `failure`, the `ci-failing` urgency signal
    fires, and the `build` link ([`links.md`](links.md)) is still produced.
  - **No CI data.** When no run on the head commit is counted, the rollup is split by the PR's
    stored `checks_rollup` (the folded check state from `pr show`; operator ruling 2026-10-27,
    option B, bead pg2-kwxcb):
    - `none` means the PR has no checks at all (`checks_rollup` is `none` or absent). It is not a
      failure and does not block a team PR. The own-PR panels keep treating it as not green.
    - `unknown` means no run was counted although `checks_rollup` says checks exist (`success`,
      `failure` or `pending`): pg-desk is missing data the PR actually has (for example Actions
      runs the branch-keyed lookup did not return). `unknown` is never green and blocks exactly
      like `pending`: it is not a failure, so it does not make a team PR `team_awaiting_owner` and
      does not block an own PR's panel, but an own draft with it is not ready-to-promote, and an
      approved team PR whose merge state is `BLOCKED` stays with the owner as it does while CI is
      in flight. It is shown as `unknown` wherever the CI state is displayed (`open`'s CI column,
      `pr show`'s `ci=`) and is not a `ci-failing` signal.
  - **CI green** is judged only from the PR's current head commit. Workflow runs from earlier
    pushed commits are ignored — GitHub cancels a superseded commit's in-flight runs, and those
    cancellations are not failures of the current state. Within the head commit only the newest
    run of each workflow (highest attempt, then highest run id) counts. A run with no commit SHA,
    or a PR whose head commit is unknown, is counted as before.
  - **Bot disapproval** from a comment verdict requires Findings `Problems`. Clean + Approved is a
    bot approval; Clean + Withheld (e.g. "No issues found" with auto-approval blocked because an
    app is not opted in) is a policy limit, not a review finding, and contributes no verdict. The
    most recent definite verdict comment wins.
  - **Human approval** (`human_approvers` / `human_approved`) and the non-bot
    `CHANGES_REQUESTED` check never include any bot (operator ruling 2026-10-02): a bot-only
    approval leaves `human_approved` false, and when a bot and a person both approve,
    `human_approvers` counts only the person. Stored review data carries only the reviewer's
    login (no account type), so a login is a bot when it is in `approver_allowlist` (even if it
    does not look like a bot), ends in `[bot]`, or is one of a small set of known bots GitHub
    reports without that suffix on reviews (`github-actions`, `dependabot`,
    `copilot-pull-request-reviewer`). A bot's approval is carried by the bot verdict instead.
  - **Team**, evaluated in this order:
    1. **Hard-blocked** — CI failing (judged as described under the cancelled-run and no-CI-data
       rules above), a non-bot reviewer's `CHANGES_REQUESTED`, or a merge conflict (the PR's own,
       or a **stacked-parent conflict**, below) → `team_awaiting_owner`, even when the operator is a requested reviewer: fixing those is the PR
       owner's job, not the reviewer's. (A reviewer's own `CHANGES_REQUESTED` therefore still beats a
       later re-request; that is existing behavior, not part of the 2026-10-05 ruling.)
       **Stacked-parent conflict.** A PR stacked on another PR (its base branch is the head branch of
       an open PR in the same repository) can read clean against that base while the parent
       conflicts, and the stack cannot land. A conflict (`CONFLICTING` or `DIRTY`) on any OPEN PR up
       the chain counts as a merge conflict for the child. The chain comes from the facts' stack
       parents, which gather reads from the stored PR rows (so a parent's mergeability is as current
       as its own stored row), is followed with a depth cap and a visited set (a cycle ends the
       walk), and stops at a parent that is merged, closed or not stored: such a parent is never a
       blocker. Decision (pg2-7ew2bj, default taken): ONLY a conflict on the parent blocks the
       child; a parent whose own CI fails does not (that is the parent owner's problem, and the
       child's own CI already reflects what runs against it). Applies to the team branch only.
    2. **Requested of the operator, or the operator is the acting reviewer** →
       `team_awaiting_me`, whether or not they already approved
       (GitHub drops a reviewer from the requested list once they submit any review, so a
       requested-and-already-approved operator means the PR author re-requested a look, usually after
       new commits; a live re-request wins over the prior approval). A bot disapproval does not
       override a live request: the review bot's own comment states that its review does not satisfy
       code-owner requirements and human review is still required, so its verdict is advice to a
       human reviewer, not a gate (operator ruling 2026-10-05).

       The operator is the **acting reviewer** when they have a submitted comment-only review of their
       own and no approval of their own stands (`self_review_in_progress`; operator ruling
       2026-10-12, bead `pg2-tgq8o`). A pending (started, unsubmitted) review is NOT an acting
       review: the PR owner is not waiting on a draft nobody has seen, so it routes nothing, and a
       PR that is neither requested of the operator nor commented on by them falls through to the
       rules below (operator ruling, Phillip, 2026-11-02: "the owner is not waiting on that. i don't
       think a pending review is a good signal"; it supersedes the pending half of the 2026-10-12
       ruling). A pending review still admits the PR to the team panels as a match reason.
       The originally requested reviewer will likely not review once the operator has, so the PR
       stays with the operator for re-review exactly as if they were requested. A teammate's
       approval does NOT end it: the operator still needs to see what to re-review. The operator's
       own standing approval DOES end it (nothing is left to do), and a later comment-only review
       does not revive it. A dismissed review never counts, because GitHub does not report what it
       originally was. An own `CHANGES_REQUESTED` review is a hard blocker (rule 1), not an acting
       review. This applies in the same position as a live request, so a bot disapproval does not
       override it either, and the hard blockers above still do.

    3. **Bot disapproved** (operator not requested) → `team_awaiting_owner`.
    4. **A human approval exists** → decided by GitHub's merge state, because an approval count says
       nothing about whether the PR is ready (operator ruling 2026-10-05): `BLOCKED` →
       `team_awaiting_team` (merge requirements are still unmet, normally outstanding required
       reviews), except while any CI run is still in flight, when `BLOCKED` is plausibly just the
       pending check (or an `unknown` CI rollup) and the PR stays `team_awaiting_owner`, and except when the CI rollup is a
       failure (including a failure set aside as review-exempt or as a harmless cancelled run),
       when `BLOCKED` is plausibly the failing required check, which is the owner's to fix, so the
       PR is `team_awaiting_owner` (operator ruling 2026-10-12 (Phillip), bead pg2-407y2); `UNKNOWN`
       or absent → fall back to the
       weaker proxy "a review request is still outstanding" → `team_awaiting_team`, otherwise
       `team_awaiting_owner`; any other state (`CLEAN`, `HAS_HOOKS`, `UNSTABLE`, `BEHIND`) →
       `team_awaiting_owner` (nothing is left but the owner merging or updating the branch). A
       conflict (`DIRTY`) is already a hard blocker above.
    5. **An unanswered review thread** → `team_awaiting_owner`: a reviewer already reviewed and the
       PR author owes a response (operator ruling 2026-10-12 (Phillip), bead pg2-407y2). A thread is
       unanswered when it is unresolved, not outdated, was written by someone other than the PR
       author, and has no comment from the PR author. Stored comments carry no timestamps, so a
       reply counts regardless of order (a reviewer's later follow-up is not seen), and a push that
       leaves the commented lines untouched is not seen either (only an outdated thread is set
       aside); both limits fall toward `team_awaiting_team`. A top-level comment is never a thread.
    6. **Otherwise** → `team_awaiting_team`: the team is the outcome only when nobody has reviewed
       yet or the owner owes nothing.

  - **Mine**, once not blocked: any unresolved review-thread comment → `mine_awaiting_me` (no
    author qualifier — an open thread is on the operator regardless of who left it). Otherwise, an
    existing human approval → `mine_awaiting_me` (nothing left to do but merge). Otherwise, an own
    draft → `mine_awaiting_me` (operator ruling 2026-10-09: nobody else will flip a draft out of
    draft, so it is never waiting on the team). Otherwise → `mine_awaiting_team`. Blocked → `mine_awaiting_me` (it's the operator's own PR to fix). The
    own-PR panels are unchanged by the 2026-10-05 team rulings: they use only the review-exempt
    softening, never the cancelled-run or no-CI-data softening, never the merge-state rule, and a
    bot disapproval still blocks.

  **Known data gap:** "approved" in the predicates above means "a currently `APPROVED` review
  exists," not "a non-stale one": a teammate's approval from before the PR's latest push still reads
  as satisfied. The operator's own review is the exception: the stored approvals record whether it
  has gone stale behind a push (`self_review_stale`), derived from the commit each review was
  submitted against, and a stale one routes a team PR to the operator (`stale-review`, "Waiting-on:
  the single decision", below) unless the operator has an unanswered review thread of their own,
  which keeps the PR with the author (`unanswered-thread`). The stored `human_approval_standing` records whether a teammate's
  approval of the current head stands; it no longer decides anything.

  **Known scope gap:** pg-desk gathers no required-approver count or CODEOWNERS data. The team side
  works around that with GitHub's own merge state (above); the own-PR side has no such signal, so
  it cannot distinguish "fully approved" from "partially approved" and has only two panels rather
  than a third "waiting on more approvals" bucket.

  **Merge-state limits.** The merge state is a snapshot from the PR's last full hydration, not a
  live read: it is not a change signal (the entity change flow deliberately ignores it), GitHub
  computes it lazily so it can read `UNKNOWN` right after an event, and a settled value can lag by
  up to the sweep interval. The error is benign — both `team_awaiting_owner` and
  `team_awaiting_team` are outside the default `open` view. `BLOCKED` can also come from required
  conversation resolution, which is the author's job; the taxonomy does not distinguish that from
  outstanding reviews (the failing-CI cause is distinguished, rule 4 above). Whether GitHub reports `BLOCKED` or `BEHIND` when a branch is both behind and
  unreviewed is not verified; both are best-effort.

### Waiting-on: the single decision

Approved by the operator (Phillip, 2026-11-05, "approve it"). Operator rulings (Phillip, 2026-11-02 and 2026-11-03): classification decides ownership once;
a second, single decision names who owes the next step; the panels and the attention items are
downstream of those two and MUST NOT recompute either. This section states that decision. The
"Panel placement" text above gives the rulings behind each predicate; this section is the one
decision, and where the two disagree, this section wins.

**The decision.** Interpret MUST compute, for every open PR, a pair `(waiting_on, reason)`
exactly once, from `ownership` and the stored facts. `waiting_on` is one of:

- `me`: the operator owes the next step.
- `author`: the PR author owes it (team PRs only; on an own PR the author is the operator, so
  `author` collapses into `me`).
- `others`: other reviewers or the team owe it.
- `none`: no one owes a step pg-desk tracks (not open, a draft team PR, or a team PR with no
  match reason).

Interpret MUST store both fields on the interpretation row (an additive change: they ride in the
stored approvals document as `waiting_on` and `reason`, and a row stored before them carries
neither until the entity is interpreted again). Evaluation
stops at the first predicate that matches, in the order below, so one reason code names the
PR's one cause.

**CI rollup state.** Interpret MUST also store the CI rollup state of every PR it interprets, one
of `none`, `unknown`, `pending`, `success` or `failure`, together with the as-of time it was
computed for. It is the rollup the attention CI rule reads: computed after the `check_interpreters`
exclusions and never softened by `review_exempt_checks`, so it is the same value the build links
report. A row stored before this field carries none until the entity is interpreted again, and a
reader MUST NOT trust the stored state unless its as-of time equals the row's own as-of time.

**Panel = lookup over `(ownership, waiting_on)`.**

| Ownership        | `me`                | `author`               | `others`              | `none`   |
| ---------------- | ------------------- | ---------------------- | --------------------- | -------- |
| mine or co-owned | `mine_awaiting_me`  | (not reachable)        | `mine_awaiting_team`  | no panel |
| team             | `team_awaiting_me`  | `team_awaiting_owner`  | `team_awaiting_team`  | no panel |
| other            | `other_awaiting_me` | `other_awaiting_owner` | `other_awaiting_team` | no panel |

**Predicate order, own PR (mine or co-owned).**

| #   | Reason code         | Matches when                                                                   | `waiting_on` |
| --- | ------------------- | ------------------------------------------------------------------------------ | ------------ |
| 1   | `ci-failing`        | CI is failing or absent, judged with the `review_exempt_checks` softening only | `me`         |
| 2   | `bot-disapproved`   | the bot verdict is disapproved                                                 | `me`         |
| 3   | `changes-requested` | a non-bot reviewer currently carries `CHANGES_REQUESTED`                       | `me`         |
| 4   | `conflict`          | a merge conflict                                                               | `me`         |
| 5   | `open-thread`       | any unresolved review-thread comment                                           | `me`         |
| 6   | `approved-ready`    | a human approval exists                                                        | `me`         |
| 7   | `own-draft`         | the PR is a draft                                                              | `me`         |
| 8   | `awaiting-review`   | none of the above                                                              | `others`     |

**Predicate order, team PR.** A PR that is not open, a draft, or has no match reason yields
`none` before any row below.

| #   | Reason code         | Matches when                                                                                                                                                                                                                                                                                                                                        | `waiting_on` |
| --- | ------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------ |
| 1   | `ci-failing`        | CI fails, judged with the reviewer-side softenings (cancelled runs, no CI data, review-exempt checks)                                                                                                                                                                                                                                               | `author`     |
| 2   | `conflict`          | a merge conflict, the PR's own or a stacked-parent conflict                                                                                                                                                                                                                                                                                         | `author`     |
| 3   | `changes-requested` | a non-bot reviewer other than the operator carries `CHANGES_REQUESTED`, or the operator's own `CHANGES_REQUESTED` is fresh (made against the current head)                                                                                                                                                                                          | `author`     |
| 4   | `unanswered-thread` | an unresolved, non-outdated review thread the operator took part in (at least one sent comment of theirs) holds no comment by the PR author; pending, unsent comments do not count, and it is not gated on the operator's review being stale                                                                                                        | `author`     |
| 5   | `stale-review`      | any review of the operator's own has gone stale behind a push, including a stale `CHANGES_REQUESTED`, the PR passed rows 1 to 3 (it is approvable) and row 4 did not match                                                                                                                                                                          | `me`         |
| 6   | `review-requested`  | a live review request on the operator                                                                                                                                                                                                                                                                                                               | `me`         |
| 7   | `acting-reviewer`   | a submitted comment-only review of the operator's own, and no approval of their own stands                                                                                                                                                                                                                                                          | `me`         |
| 8   | `bot-disapproved`   | the bot verdict is disapproved                                                                                                                                                                                                                                                                                                                      | `author`     |
| 9   | `approved-*`        | a human approval exists; the merge-state rule above picks the code: `approved-merge-blocked` (`others`), `approved-ci-unsettled` (`author`: BLOCKED while CI is in flight, unknown or failing), `approved-awaiting-requested` (`others`: merge state unknown and a request is outstanding), `approved-ready-to-merge` (`author`: every other state) | per code     |
| 10  | `unanswered-thread` | an unanswered review thread of another reviewer (the operator's own is caught earlier, by row 4)                                                                                                                                                                                                                                                    | `author`     |
| 11  | `awaiting-review`   | none of the above                                                                                                                                                                                                                                                                                                                                   | `others`     |

Rules the table encodes:

- **Stale review (rulings 2026-11-02 and 2026-11-03).** If the operator submitted a review and a
  later push made it stale, the PR is waiting on the operator, provided the PR is approvable:
  not hard-blocked (rows 1 to 3), and the operator has no unanswered thread of their own
  (row 4). A teammate's approval of the current head does NOT silence
  it; the earlier carve-out in `pr.review-stale-after-push` is dropped. Unknown is not stale
  (INV-ATTNEVAL-6): a review whose commit was not reported never raises `stale-review`.
- **The operator's own `CHANGES_REQUESTED`.** A fresh one stays with the author (row 3). A stale
  one is not a hard blocker; it routes to the operator as `stale-review` (row 5), once rows 1,
  2 and 4 pass. Another reviewer's `CHANGES_REQUESTED` still blocks.
- **A bot disapproval** never overrides rows 4 to 7, as today for a live request. Side effect:
  with an operator thread open and a bot disapproval, the owner is the author either way, so
  only the reason code changes (`unanswered-thread` instead of `bot-disapproved`).
- **A pending, unsent review** routes nothing (unchanged, ruling 2026-11-02). Its comments never
  make row 4 match.
- **The operator's unanswered thread (ruling 2026-11-06, Phillip: "i would not have considered
  this awaiting on me because my comments/questions haven't been addressed. i think this would
  still be awaiting on the owner.").** A review thread that is unresolved, not outdated, holds at
  least one sent comment by the operator and no comment by the PR author routes the PR to the
  author (row 4), whatever else stands: a stale review, a live request, a comment-only review of
  the operator's or a teammate approval does not make it the operator's. "Took part in" is
  deliberate: the operator's reply inside a teammate's unanswered thread counts too, because the
  author owes a reply there as well; comments carry no timestamps, so "the operator started it"
  cannot be told. Likewise "answered" is order-blind: an author comment anywhere in the thread
  counts. An author reply, a resolved thread or an outdated thread clears it, and the PR falls
  through to `stale-review`. An unknown operator or PR author never asserts it. Another
  reviewer's unanswered thread keeps row 10. Own PRs are unchanged.

**Downstream.**

- The panel MUST be the lookup above and MUST NOT run a second decision tree.
- Attention rules MUST read `waiting_on` and `reason` and MUST NOT recompute them. The rule
  `pr.review-requested` raises for a team PR with `waiting_on = me`, and its summary names the
  reason (`review-requested`, `acting-reviewer`, `stale-review`). The kind
  `pr.review-stale-after-push` folds into it as the `stale-review` summary variant and is then
  removed, after every consumer keyed on it is migrated. The rule `pr.own-needs-action` raises
  for an own PR with `waiting_on = me` for a reason other than `ci-failing` and `own-draft`.
- `pr.own-ci-failing` stays a small independent fact rule (ruling 2026-11-03). It reports the
  raw CI rollup without the `review_exempt_checks` softening, so it does not read the reason
  code. Revisit folding it in only after this design lands.
- A test MUST enumerate every reason code and assert that the panel and the attention output
  both follow from the stored `(waiting_on, reason)` pair, so they cannot disagree.

**Hidden and WIP are explicitly NOT interpreted.** `serve` and `open` join the `annotation` table
at read time, so a `hide` or `wip` call takes effect on the very next request, never waiting for
the next pipeline run. A hidden PR MUST be excluded from the five panel arrays and exposed only in
its own `hidden` array.

**The daily-focus rank is NOT an interpret step.** The rank of `pg-desk focus` (tiers, due-date
horizon, unblocks, priority and age keys, correlation groups) is a read-time view over the stored
facts, computed on demand with an injected clock; it writes no interpretation row, is never cached
and is never part of a `run`. It reads what interpret stored (a PR's ownership) and the entity rows,
and decides nothing that creates, changes or closes work (ADR 0087, "The daily-focus rank is a
read-time pg-desk view; minting stays in a decider"). Its behavior is specified in
[`focus.md`](focus.md), "The rank". A hidden entity is not a focus candidate: the rank reads the
`hidden` annotation exactly as `serve` does and leaves a hidden entity out of the candidate set.

**Partial review reads.** When the stored `pr show` carries `connections.<threads|comments|reviews>.truncated:
true`, the comments, threads and reviews interpret reads are partial. Interpret MUST mark the
interpretation `degraded` (naming `pr show truncated: <connections>`, unless gather already named an
earlier failing input) and MUST NOT present the absence of an unresolved thread in that set as a clean
conclusion; see [`gather.md`](gather.md), "Degradation".

## Exit codes, telemetry, and logs

Interpret has no exit code of its own; like gather, it contributes to `run`'s exit code (`0` on
success or a degraded run, `1` only on a triggering-entity fetch or store failure — interpret
itself never introduces a new failure exit). It emits nothing over OpenTelemetry or Prometheus
through Phase 13 (D24; resolved by the observability review `pg2-7kizi`). Its activity is part of
`run`'s structured JSON stderr log and, under `--verbose`, the three-stage timeline.

## Out of scope

The project-health half of layered urgency, and everything Slack/thread-shaped (the Slack
incident signal, permalink cross-references) stay deferred — the Slack incident signal is today a
nil-disabled, LLM-assessed hook with no deterministic variant, so it carries no phase assignment
yet; project health has none assigned either. Draft auto-promotion, `wip on`'s upstream draft
conversion, and pending reply posting are accepted, recorded losses for this whole window —
`ready_to_promote` and `open --promotable` exist precisely so the operator can act on them by hand
instead.
