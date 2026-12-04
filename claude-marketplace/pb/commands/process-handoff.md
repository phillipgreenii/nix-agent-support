---
description: >-
  Walk every ready handoff bead (`human`-labelled first), one `pb:handoff-triager` subagent at a
  time, which closes each handoff whose items all live in beads (filing each unhomed person-step
  as its own bead) and keeps one open only for an item that must stay in it. Collects the
  person-steps, fact-checks what the triager could not read, then works the collected steps with
  the operator.
argument-hint: "[a handoff bead id, and/or hints such as which beads or topics to skip]"
---

# /process-handoff

You are the OUTER session, and the operator is present. The loop below walks EVERY ready handoff,
one triage subagent at a time, clearing each one into beads and closing it where it can. It
collects the person-steps the subagents return, fact-checks the ones they could not read, and
then works the collected steps with the operator.

**Nobody here works the beads.** Neither this session nor the triage subagent implements an item.
The subagent only researches and updates beads (comment, create, label, rewrite, close). This
session fact-checks and guides the operator through the collected person-steps once the walk ends.
Everything an agent could do is filed as a bead for `/drain-beads` or another mechanism.

The contract for handoff beads is the `beads-lifecycle:handoff-bead` skill. **Fit with that
skill:** its rule that a `human`-labelled handoff is left alone exists to keep drain and other
unattended claim loops from picking one up. This command is not that. It never works what needs a
person, it hands those steps to this operator session, and it treats a `human` label on a handoff
as a claim to verify (it may be there by error). Closing is the default: the subagent files each
person-step that has no home as its own self-contained bead and closes the handoff; it keeps a
handoff open (rewritten to list only those items) only for an item the operator must resume
personally (H-2 in the skill) or one whose bead it could not file.

## Command arguments

The command arguments are free text and MAY be empty (the value substituted here is:
`$ARGUMENTS`). When that is empty there are no arguments: walk as usual. Read them for intent:

- A bead id the operator wants processed: process exactly that handoff, with no walk before or
  after it.
- Hints about the walk, such as beads to skip or topics to prefer or avoid: apply them as extra
  client-side filters or ordering on the selection below. A bead the hints say to skip goes in
  `processed` at startup.
- Hints MUST NOT override a rule in this file or in the skills it names (claim hygiene, the
  triage subagent's checks, no working beads here).

## Startup / resume (survives compaction)

1. Mark this session's mode (best-effort, `|| true`; a missing or broken `session-mode` tool
   MUST NOT block the work): when the command arguments are empty, run
   `session-mode start process-handoff --force`; when they are 24 characters or fewer, run
   `session-mode start process-handoff --force --detail "<the arguments>"`; otherwise pass a
   few-word summary of them as `--detail`.
2. Invoke the `beads-lifecycle` skill before any `bd` command that writes, then run `bd prime`.
3. Your actor id: `pb actor --role handoff --scratchpad <your session's own scratchpad dir>`.
   Keep the printed value as ID and pass `--actor "ID"` on every claim, comment, close and
   release (B-5). If `pb actor` rejects the role, STOP and tell the operator; do not substitute
   another role, because another command's resume query would then recover this command's claim.
4. Resolve the tracker root: the directory part of the first line `bd where` prints, as an
   ABSOLUTE path. Print it once so the operator can correct it (A-1). Call it TRACKER_ROOT.
5. Recover a handoff you already hold (a session that ended mid-way leaves it `in_progress` and
   invisible to `bd ready`):

   ```bash
   bd -C "$TRACKER_ROOT" list --status in_progress --assignee "ID" --json -n 0
   ```

   Apply the selection test below to the result. Each one that matches is a kept-open handoff
   whose steps go to "Work the steps"; re-read its body there.

6. **The collected file.** Everything the walk collects persists in a JSONL file in this
   session's own scratchpad directory, `<scratchpad>/process-handoff-collected.jsonl`, so it
   survives compaction. Its first line is a header `{"run": "<ISO time>", "args": "<arguments>"}`.
   Create the file only if it is absent. Truncate it and rewrite the header ONLY when the
   conversation shows a `/process-handoff` invocation newer than the header's `run` (the operator
   started a new run); a resume after compaction never truncates it. If the file exists and is
   current, read it back: rebuild the collected list and the `processed` set (every handoff id in
   it, plus any ids the hints said to skip) from it. Step 5's query still recovers handoffs kept
   open. One line per entry, appended as it arrives:
   - `{"handoff": "<id>", "kind": "pre-claim", "archived_before": true|false}` (see the gate
     below);
   - `{"handoff": "<id>", "kind": "verdict", "verdict": "<VERDICT>"}`;
   - `{"handoff": "<id>", "verdict": "<VERDICT>", "kind": "step" | "filed_human" | "unverified", "entry": <the returned entry, with its id@tracker-root>}`
     for every `STEPS_FOR_HUMAN`, `FILED_HUMAN` and `UNVERIFIED` entry.

   Entries go stale once "Fact-check" or "Work the steps" closes their beads, so every bead is
   re-probed (`bd show`, in its own tracker) before it is presented.

## Selection (the ordering is the point)

A handoff is a bead of type `handoff` OR one whose title starts with `Handoff` (case-insensitive,
optional hyphen). Select client-side: the `handoff` type is not registered in every tracker, and
`bd ... --type handoff` then errors with `invalid issue type`. Older title forms (`Resume:`,
`NEXT SESSION`, `Continue`) are deliberately not selected: those beads are ordinary work beads.
To recognize another form, extend the pattern below; the subagent still refuses a bead that is
not unmistakably a handoff.

Tier 1 is `human` handoffs and tier 2 the rest (excluding the other person-routed labels). Within
a tier keep `bd`'s returned (priority) order, with ties broken however `bd` breaks them.

```bash
SEL='(if type=="object" and has("data") then .data else . end) | .[] | select((.is_template // false) != true and (.issue_type=="handoff" or (.title|test("^hand-?off\\b";"i")))) | "\(.id)\t\(.status)\t\(.assignee // "")\t\(.title)"'
bd -C "$TRACKER_ROOT" ready --label human --json -n 0 | jq -r "$SEL"
bd -C "$TRACKER_ROOT" ready --exclude-label human,attention,human-focus,human-focus-required --json -n 0 | jq -r "$SEL"
```

Walk tier 1 fully before tier 2 and skip ids in `processed`. The first survivor is the next
handoff. Keep walking until no unprocessed handoff remains; a handoff kept open does NOT stop the
walk. An id the operator named replaces the walk.

**Gate before claiming**, for a walked or a named candidate: `bd -C "$TRACKER_ROOT" show <id>
--json` MUST show status `open`, an empty assignee, and a match for the selection test. A closed
bead, a non-handoff or a bead someone else holds is reported in one line and skipped (or, for a
named id, the run ends); it is NOT claimed. From that same `bd show`, record whether the
description ALREADY has a line matching the triager's rewrite-line regex
`^Rewritten [0-9]{4}-[0-9]{2}-[0-9]{2} by /(pb:)?process-handoff; original body archived` (an
earlier run archived it), and append that as the `pre-claim` entry to the collected file BEFORE
dispatching triage, so a compaction between claim and verification does not lose it. Then claim
it:

```bash
bd -C "$TRACKER_ROOT" update <id> --claim --actor "ID" --json
```

A failed claim means pick again; never retry the same claim unchanged. Add the id to `processed`
the moment you dispatch triage on it, whatever the outcome.

## Triage (one subagent per handoff)

Dispatch ONE subagent per handoff as `subagent_type: pb:handoff-triager`, with a pointer prompt:
the handoff id, TRACKER_ROOT as an absolute path (stated once, A-3) and ID as its actor. It reads
and writes beads only and runs no build. You MUST NOT dispatch two at once (they write to the
tracker) and MUST NOT do its deep check yourself.

You own the claim. After EVERY result, including a malformed one, a crash or a timeout, verify the
tracker rather than trusting the verdict. Resolve every id in its own tracker: the
`id@tracker-root` form the subagent returns names it (split at the FIRST `@`); otherwise the
tracker the id's prefix belongs to, as the subagent's own step 3 does.

```bash
bd -C "$TRACKER_ROOT" show <id> --json
bd -C "$TRACKER_ROOT" comments <id> --json
```

- `CLOSED`: status MUST be `closed`, an `ABSORBED` trace comment (the skill's format) MUST exist,
  and every `FILED_HUMAN` id MUST resolve. A close without that trace, or a filed id that does not
  resolve, is reported to the operator with the id, and the walk continues.
- `HUMAN_NEEDED`: status MUST be `in_progress` assigned to ID, and the description MUST contain
  `## Remaining for the operator`. The archive check reads the `pre-claim` entry: if the
  description did NOT match the rewrite-line regex before the claim (a first rewrite), an
  `ORIGINAL BODY:` comment MUST now exist; if it did (an earlier run archived it), no new archive
  is required. Recording the pre-claim state keeps this check from being vacuous, since every
  rewrite writes the line. Otherwise treat it as `ERROR`.
- Every other outcome: status MUST be `closed`, or `open` with an empty assignee. If neither,
  release it in ONE call: `bd -C "$TRACKER_ROOT" update <id> --status open --assignee "" --actor
"ID"`.

Act on the `VERDICT`:

| VERDICT         | You do                                                                                                                                                                                    |
| --------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `CLOSED`        | One line: `<id> closed: <summary>; filed for drain: <ids>; person-step beads: <ids>`, plus `DELABELED` and `OBSERVED` if not none. Append the entries to the collected file and continue. |
| `HUMAN_NEEDED`  | Append the entries to the collected file, KEEP the claim, and CONTINUE walking.                                                                                                           |
| `NOT_A_HANDOFF` | One line with `REASON`. Do NOT retype it.                                                                                                                                                 |
| `ERROR`         | Show `REASON`. The handoff stays open and released; remember it for Finish.                                                                                                               |

After every verdict, append the `verdict` entry and select the next handoff, unless the operator
named this one, in which case go to "Fact-check". A result that does not match the subagent's
return contract (including a filed or tracked id returned without `@tracker-root`) is an `ERROR`;
never guess what it meant.

## Fact-check (after the walk)

For each `unverified` entry in the collected file, this session answers the exact question with
whatever read-only tools it has for that system (a chat, an issue tracker, email). It MAY
dispatch read-only subagents for this, at most two at once. When the answer settles it, close the
bead with the evidence, or remove `human` with quotable evidence (**D-8**); when it does not, the
bead is presented under "Work the steps" as "verify first". When this session has no tool for that
system, leave the bead as it is and say so.

## Work the steps (the only interactive phase)

Re-probe every collected bead (`bd show`, in its own tracker) and drop the ones now closed. Present
the remaining person-step beads (`step` and `filed_human` entries) grouped by topic, each with why
only a person can do it and the first step. Add one line each for `PARKED_HUMAN` (not actionable
now, so not worked) and `OBSERVED` (outside the handoffs: offer it, never act on it unasked).

**Guide the operator; do not perform the steps.** For each one, state what to do and why only a
person can. The operator performs it. You MAY run read-only checks, or a command the operator
explicitly asks you to run. You MUST NOT run `pn workspace apply` or `update`, `sudo`, a
production deploy or a credential action yourself. Work each person-step bead directly: close or
update THAT bead per the outcome, so it is not re-presented later. If the operator's answer
creates agent-doable work, file it as a bead.

A handoff kept open (`HUMAN_NEEDED`) keeps the earlier handling: its body lists only the items that
had to stay in it, and you hold its claim. Record each outcome on it (strike or remove a finished
item in its body). When every item is done, close the handoff with a reason naming what was done.
If the operator stops with items unfinished, then BEFORE closing or releasing, each unfinished item
MUST live in its own bead (file one if it has none: self-contained, `human` when a person is the
blocker, with `discovered-from` this handoff) and the handoff body MUST be updated to point at
them. Then either close the handoff, or, if the operator wants to keep it as the work list, release
it (`--status open --assignee "" --actor "ID"`, keeping `human`). A released handoff is picked up
again, first, by the next run; that is intended, and the triage is cheap the second time.

Every claim this session still holds is released or closed before Finish.

## Finish

Report only what this session did, as one table: handoff id, outcome (closed / worked with the
operator / not a handoff / could not triage), beads filed for drain, person-step beads filed, steps
done, steps left. List any handoff that could not be triaged (`ERROR`, including a handoff too
large to triage) under "needs your attention", with its reason. Run
`session-mode set-status finished` (best-effort) and stop.
