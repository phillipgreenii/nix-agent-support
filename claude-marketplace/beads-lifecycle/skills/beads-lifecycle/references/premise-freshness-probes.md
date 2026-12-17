# Premise Freshness — probe reference

Full probe table for **F-3** and the runnable scripts for **F-9**'s `decided-against?` probe and
**F-10**'s `own-decision-recorded?` probe. Moved out of the main skill body to keep it within
budget (tc-ql0o Stage C, C.1/C.2); the main `SKILL.md`'s Premise Freshness section points here.

## F-3 probe table

For each external referent the premise NAMES — a commit, an external ticket, a
file/module/path, a code symbol, a sibling bead, a derived identifier — the agent MUST run
the matching NAMED PROBE below and MUST record its decisive output verbatim. `main` means
the repo's primary branch; run each from the repo in question.

| Probe                        | Command                                                                                                                                                                                                                         | ⇒ STALE (premise moot / recorded value wrong)                                                                                                                                                                                                                                         | ⇒ STILL LIVE (as recorded)                                                                                                                                          |
| ---------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **`landed?`**                | `git merge-base --is-ancestor <sha> main; echo $?`                                                                                                                                                                              | `0` — the commit IS on main, so "maybe still unlanded" is already answered                                                                                                                                                                                                            | `1` — genuinely not on main                                                                                                                                         |
| **`pushed?`**                | `git fetch --quiet origin && git branch -r --contains <sha>`                                                                                                                                                                    | any output (e.g. `origin/main`) — already pushed, so "close once the push happens" is satisfied                                                                                                                                                                                       | EMPTY output. Read the OUTPUT, not `$?` — the exit status is `0` either way                                                                                         |
| **`patch-identical?`**       | `git cherry -v main <branch>`                                                                                                                                                                                                   | no output, or every line starts with `-` — an equivalent patch is already upstream under a DIFFERENT sha, so the branch is spent                                                                                                                                                      | any line starting with `+` — that commit is genuinely not upstream                                                                                                  |
| **`path-exists?`**           | `git ls-tree -r --name-only main -- <path> [<path>…]`                                                                                                                                                                           | a path the plan edits is ABSENT from the output — but ABSENT is AMBIGUOUS (**F-9**): only once `decided-against?` finds NO ruling does it mean that module is GONE and a design prescribing edits to it void                                                                          | every named path echoes back. Read the OUTPUT, not `$?`                                                                                                             |
| **`decided-against?`**       | `bd list --desc-contains '<artifact>' --status all -n 0 --json`, then `rg -in 'operator ruled\|not to be committed\|superseded'` over those beads AND over the artifact's own untracked on-disk copy (full runnable form below) | any recorded operator ruling forbidding the work — the ABSENCE IS the executed decision, so re-proposing the work is the defect                                                                                                                                                       | no ruling in the artifact and none in ANY citing bead — absence means not-done-yet                                                                                  |
| **`own-decision-recorded?`** | `bd show <id> --json --include-comments \| jq -r '(if type=="object" and has("data") then .data else . end)[0] \| .acceptance_criteria, ((.comments // [])[].text)'` (full runnable form below)                                 | `acceptance_criteria` or a comment states the decision plainly (e.g. "OPERATOR DECISION", "implement BOTH", a ruling naming which option of the description's own framing was chosen) — the description's question-framing is STALE even though its raw text still poses the question | `acceptance_criteria` is absent/empty AND every comment is silent on the decision — the description's framing is accurate; a person genuinely still needs to decide |
| **`symbol-shape?`**          | `git grep -c -- '<symbol>' main -- <path>`                                                                                                                                                                                      | exit `1`, no output — the option/function/field the steps operate on no longer exists at that path                                                                                                                                                                                    | exit `0` with `main:<path>:<n>` — still present                                                                                                                     |
| **`ticket-open?`**           | `pjira issue <KEY> \| jq -r '.status'`                                                                                                                                                                                          | `Closed` / `Done` / `Resolved` — the external work finished, so "continue `<KEY>`" is moot                                                                                                                                                                                            | anything else. `pjira`'s JSON is FLAT: `.status`, never `.fields.status`                                                                                            |
| **`sibling-open?`**          | `bd show <sib-id> --json \| jq -r '(if type=="object" and has("data") then .data else . end)[0].status'`                                                                                                                        | `closed` — the bead this one waits on, duplicates, or defers to is done                                                                                                                                                                                                               | `open` / `in_progress` / `blocked`                                                                                                                                  |
| **`next-free-id?`**          | `printf '%04d\n' "$(( 10#$(git ls-tree -r --name-only main -- docs/adr \| rg -o '/(\d{4})-' -r '$1' \| sort -n \| tail -1) + 1 ))"`                                                                                             | DIFFERS from the number the draft recorded — that id is TAKEN by someone else; renumber before landing                                                                                                                                                                                | equals the recorded number                                                                                                                                          |
| **`alert-active?`**          | the alert's current state, read from Grafana, the ruler or Alertmanager (for an alert-derived bead, AV-2, `references/alert-close-verdict.md`)                                                                                  | NEVER decisive for STALE: "inactive", "not firing" or "resolved" proves nothing about the cause, and the rule fires again at the next episode                                                                                                                                         | any reading, including a firing alert or an unreadable one (F-4): the premise stays LIVE                                                                            |

- The surrounding rules F-4 to F-8 (ambiguity and the pruned-id exception, recording "no external
  referent", review quality is not staleness, close-as-superseded with extraction, and
  derived-identifier recomputation) are numbered rules in `premise-freshness.md`.

## F-9 `decided-against?` runnable form

ABSENCE IS AMBIGUOUS. An ABSENT `path-exists?` reading means EITHER "not done yet" OR "RULED
AGAINST — the absence IS the executed decision", and the two demand OPPOSITE actions. Before
treating any absence as work to do — and specifically BEFORE briefing a subagent to create,
restore, or commit the missing artifact — the agent MUST run this probe and MUST record its
output. Absent from `git` is NOT absent from DISK: an artifact deliberately left uncommitted
still exists untracked, and its own header is the usual place the ruling is written (see the
Superseding Rulings rule in core, which requires the ruling be recorded verbatim there).

```bash
A='<artifact-name>'; R='operator ruled|not to be committed|do not commit|decided against|superseded'
fd -HI "$A" "${PN_WORKSPACE_ROOT:-.}"                # EXISTS untracked? that alone is a signal
rg -uu -in "$R" -g "*$A*" "${PN_WORKSPACE_ROOT:-.}"  # the artifact's OWN header usually carries it
bd list --desc-contains "$A" --status all -n 0 --json |
  jq -r '(if type=="object" and has("data") then .data else . end)[] | "== \(.id) ==\n\(.description)\n\(.notes)"' | rg -in "$R"
```

`bd search` matches TITLE and ID only, so it MUST NOT be used here; `bd list --desc-contains`
is the description search, and `--status all -n 0` is load-bearing — the bead holding the
ruling is usually CLOSED and the default both excludes closed and caps at 50 rows (verified
`pg2-xx1y5`: without `--status all`, 3 of the 6 citing beads are missed, the incident's own
among them). A hit is DECISIVE: the work MUST NOT be re-proposed, and the close-as-superseded
rule above applies. An UNRUN probe MUST NOT be read as "no ruling exists".

## F-10 `own-decision-recorded?` runnable form

Distinct from every other probe in this table: the newer record is not an external system, a
sibling bead, or a derived id — it is a LATER PART OF THIS SAME BEAD, in its `acceptance_criteria`
field (`bd update <id> --acceptance "..."`, JSON key `acceptance_criteria` — probed 2026-08-27,
see `plan-decompose-beads`'s "Field placement") or in a comment. Before treating a description that
reads as an open question ("DECISION NEEDED", "a person must choose", "operator: pick (a) or (b)")
as still live — and specifically BEFORE parking or re-parking the bead on that framing — the agent
MUST run this probe and MUST record its output:

```bash
bd show <id> --json --include-comments | jq -r '(if type=="object" and has("data") then .data else . end)[0] |
  "ACCEPTANCE: \(.acceptance_criteria // "none")\n---\n" +
  ((.comments // []) | map("[\(.author) \(.created_at)] \(.text)") | join("\n---\n"))'
```

(`bd comments <id>` — not `bd comment list` — is the equivalent standalone command for the comment
half, if `--include-comments` is unavailable on the installed `bd`.) Read the output for decision
language: "OPERATOR DECISION", "decided", "implement BOTH" / "implement (a)", or any ruling that
names which of the description's own options was chosen. A hit is DECISIVE (**F-10**): the
description's own question-framing is STALE, the bead reads as ORDINARY WORK, and it MUST NOT be
parked or re-parked on that already-answered question — no matter how the raw description text is
still worded. Silence in BOTH `acceptance_criteria` and every comment means the description's
framing is accurate: proceed to classify the bead as a genuine human question as normal.

This probe is for a labeled work bead. For a bead with support-request blockers, run
`support-request pending --bead <id>` (the responses waiting to be folded, SR-1) instead.

Live worked case (`tc-uqw6s`, 2026-09-15): `tc-oyp6` and `tc-ts8f` already stated the decision in
`acceptance_criteria`; `tc-ldoz` and `tc-a8f8s` had it only in a comment. All four were re-parked
as `human` anyway because the triage step ran no probe over either field — this probe closes
exactly that gap.
