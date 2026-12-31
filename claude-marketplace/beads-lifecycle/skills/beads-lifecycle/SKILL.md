---
name: beads-lifecycle
user-invocable: false
description: >-
  Use before any `bd` command that creates, updates, closes, or adds a dependency to an
  issue; before parking, re-parking, escalating, releasing, or accepting a bead whose
  premise was recorded earlier than now; and before applying, checking, or removing the
  `worktree-review`, `human`, or `auto-session-wrapped` labels. Carries claim/release hygiene
  (a claim MUST be released or closed, never abandoned), the CR-1 commit-reference rule (a
  `bd create`/`update`/`close`/`comment` or gate citing a commit or change MUST name it by
  `git patch-id --stable`, never a commit SHA), and a trigger table to the blocker-modeling,
  premise-freshness, escalation, worktree-review and handoff-precondition rule packs.
  Handoff BEADS (type `handoff`) have their own skill, `beads-lifecycle:handoff-bead`. Do NOT
  use for read-only `bd list`/`bd show` queries, or for the beads-as-issue-tracker BINDING
  question (that's `wayfinder-beads`).
---

# Beads lifecycle: claim hygiene, commit references, and the rule-pack trigger table

BF-1, BF-2 (file in the tracker of the repo where the fix lands) and CR-2 (no bead id in a repository) stay in the always-on rules.

## What to Read before you act

This core carries the rules every `bd` write needs. The other rule packs are in `references/` next to this
file. When the situation in the left column applies, you MUST Read the named file in full before acting;
the rule ids in the right column are the ones it carries.

<!-- prettier-ignore -->
| Before you... | Read | Rules |
| --- | --- | --- |
| claim, release, close or update a bead you hold, when it does NOT carry `worktree-review` and the update adds no `human`, `--defer` or dependency edge | this file | B-1 to B-7, J-1, J-2 |
| apply, check or remove the `worktree-review` label, or close, release or update a bead that carries it (W-6: a cleanup update MUST come before `bd close`) | `references/worktree-review.md` (and `references/worktree-review-exceptions.md` for W-7 and W-8) | W-1 to W-8 |
| write a bead or comment that cites a commit or change | this file (CR-1) | CR-1 |
| create a bead or add dependency edges, or find a bead filed in the wrong tracker (read back what you created: BF-4) | this file (BF-3, BF-4) | BF-3, BF-4 |
| any `--defer` or `--status deferred`, any `--add-label human`, a park or re-park, or wiring or removing a `bd dep` edge | `references/blocker-modeling.md` | D-1 to D-10 |
| write a precondition or verification step for a later reader | `references/handoff-preconditions.md` | P-1 to P-5 |
| escalate a bead, or write or read the `escalated`, `human` or `attention` labels, or run `hand-to-human` | `references/escalation-labels.md` | LV-1 to LV-7 |
| park, re-park, escalate, close on a "landed" claim you did NOT verify this session, or accept work whose premise predates now (exempt from F-1: a release that ONLY clears the claim, and a close covered by the verified-landing line below) | `references/premise-freshness.md`, then run the probes in `references/premise-freshness-probes.md` | F-1 to F-8, F-10 |
| close, supersede, duplicate or release a bead whose metadata has a `grafana_alert_fingerprint`, `pg_router_escalation_fingerprint` or `alert_owner_rule_uids` key | `references/alert-close-verdict.md` | AV-1 to AV-6 |
| brief a subagent to create, restore or commit a missing artifact (an absence MAY be a ruling) | `references/premise-freshness.md` AND `references/premise-freshness-probes.md` (the F-9 rule text and the `decided-against?` section) | F-9 |
| claim or start grooming a bead, file, claim or respond to a support-request, or close a bead that has an open support-request blocker | `references/support-requests.md` | SR-1 to SR-14 |
| apply, read or remove `auto-session-wrapped` | `references/auto-session-wrapped.md` | AW-1 to AW-3 |
| read, claim, work, close or create a bead of type `handoff` | the `beads-lifecycle:handoff-bead` skill | its own contract |

Verified-landing close: a close whose landing you verified THIS session (`git merge-base --is-ancestor <sha> <primary>`)
satisfies F-1 for that close; record the check in the close
reason. No reference Read is needed for it.

If the text you hold ends with `skill content truncated for compaction`, or you cannot quote the rule you need,
Read this file again in full and then the reference your situation names.

## `bd --json` Output Shape

> `bd --json` emits one of two envelopes, selected by `BD_JSON_ENVELOPE`: with `1` (exported by home-manager in the pg2 workspace shells) `{"schema_version": …, "data": [...]}`; unset or `0` the bare array. A session that does not inherit the variable sees the bare array.

- **J-1** A `jq` filter over `bd … --json` output MUST NOT assume either envelope. Unwrap
  first with the shape-agnostic prelude, then index:
  `(if type=="object" and has("data") then .data else . end)` — followed by `[0]` for a
  single-bead command (`bd show`, `bd dep list`) or `[]` for a list command (`bd list`,
  `bd ready`, `bd search`, `bd children`). Every probe in this skill and in
  `references/premise-freshness-probes.md` is written in that form; copy them as written.
- **J-2** A parse failure on `bd`'s OWN output is never a reason to re-run a MUTATING `bd`
  command (see **B-7** below): capture the raw output once, then parse it in a separate step.

## Beads Claim Hygiene

> `bd` has NO `unclaim` verb, so a release is synthesised. A bead left `status=open` with a
> non-empty `assignee` is **stranded**: `bd ready --claim` and `bd update <id> --claim` both
> skip or reject it.

- **B-1** Whatever claims a bead MUST release it. Every exit path — success, hand-back, park,
  escalate, defer, give up, out of context — MUST end with the bead either `closed` or
  released. MUST NOT end a session still holding a claim. A release that only clears the claim
  (`--status open --assignee ""`, no label, no park, no defer) is exempt from F-1.
- **B-2** A release MUST clear the assignee, not just the status:
  `bd update <id> --status open --assignee ""`. `--status open` alone is NOT a release.
- **B-3** The status change and the assignee clear MUST be a SINGLE `bd update` call. Two
  calls leave a window in which the bead is `open` but still claimed.
- **B-4** Any transition out of `in_progress` that is not a `bd close` MUST clear the assignee.
  Agents never write `blocked`. A release is `open`, except a defer (D-10, a stamp refusal),
  which is `deferred` with the assignee cleared in the same call. A `bd close` MAY leave the
  assignee (it records who did the work), so anything that later RE-OPENS a closed bead MUST
  clear it then.
- **B-5** MUST pass an explicit agent identity on every claim: `--actor "<session-id>[-<role>]"`
  (or `BEADS_ACTOR`), where `<session-id>` is the Claude session id and `-<role>` an optional
  suffix such as `-drain` or `-unblock`. Without it the assignee resolves (`--actor` >
  `$BEADS_ACTOR` > git `user.name` > `$USER`) to the human's display name, which makes an
  abandoned claim look like the operator deliberately took the bead and strands it (operator
  ruling, Phillip, 2026-09-29: claims in the operator's name are the primary concern; beads
  merely CREATED in the operator's name are acceptable). A claim, for this rule, is `--claim`,
  `bd ready --claim`, `--status in_progress`, or a non-empty `--assignee`. The rule covers
  agents AND daemons. A machine `bd` wrapper MAY refuse a claim whose resolved actor is the
  operator's git `user.name` when the caller is non-interactive or `CLAUDECODE` is set; on such a
  refusal, re-run with `--actor` rather than working around the wrapper.
- **B-6** On finding a bead that is `open` with a non-empty assignee, an agent MUST report it
  rather than silently steal or clear it — it is this defect, and the operator decides. Continue other work. A
  release note MUST state the SCOPE actually checked, MUST NOT claim the release is lossless,
  and MUST say `dormant since <t>, may resume` unless the exit is positively proven.
- **B-7** `bd ready --claim` (or any other MUTATING `bd`/git command) MUST NOT appear on
  either side of a shell `||`, in a retry loop keyed on parse success, or in any construct
  whose exit code depends on downstream parsing. A parse failure on the command's OWN output
  (e.g. a `jq` filter erroring on an unexpected shape) still counts as non-zero and re-triggers
  the `||` branch even though the claim already succeeded and mutated state — re-running it
  claims a SECOND bead, stranding the first. Run the mutating command ONCE, alone, capturing
  raw output; parse it in a separate step.

## Alert-Derived Bead Close Verdict (AV-1 to AV-6)

- **AV-1** to **AV-6**: a bead with a fingerprint or rule-owner metadata key is alert-derived. "The
  alert is inactive now" is not a freshness probe (it reads LIVE), and before any close an agent
  records `alert_close_verdict` in its own `bd update`. Read `references/alert-close-verdict.md` first.

## Escalating a bead you cannot finish (LV-7)

- **LV-7** An agent that cannot finish a claimed bead files support-requests (SR-9 to SR-12) and
  MUST NOT label it `human` or `attention`; the one-update `escalated` release is only the
  degraded exit (SR-13). Read the support-requests row's reference, then `references/escalation-labels.md`.

## Misfiled Beads: Recreate and Verify (BF-3, BF-4)

- **BF-3** A bead found already filed in the wrong tracker MUST be RECREATED in the correct
  tracker, with provenance in the new body (original id, source tracker, date, reason), and the
  original MUST be closed with a reason that names the new id. The agent MUST NOT leave the
  original open, and MUST NOT move it by editing rows in place.
- **BF-4** After creating a bead (or its dependency edges) the agent MUST verify with a read-back
  run from the intended tracker root (`bd show <id>`, and `bd dep list <id>` if edges were
  added) and confirm the id, title and labels landed where intended, before reporting it filed.

## Commit References In Beads (CR-1)

- **CR-1** A bead (body, comment, close reason, acceptance criteria, gate) MUST identify a commit
  or change by its `git patch-id --stable`, never by a commit SHA, because rebases rewrite SHAs.
  Operator ruling (Phillip, 2026-11-02, verbatim): "a bead must not rely on a specific commit sha
  because rebases are common."
  - Compute: `git -C <repo> show --no-ext-diff <commit> | git patch-id --stable` (first field).
  - Look a patch-id up later:
    `git -C <repo> log -p --no-ext-diff -n 400 <primary> | git patch-id --stable | rg <patch-id prefix>`
    (the second field of the match is the CURRENT sha, valid only for that lookup; do not record it).
  - A SHA MAY appear only as transient command output in the current session, never as the
    durable reference in the bead.
