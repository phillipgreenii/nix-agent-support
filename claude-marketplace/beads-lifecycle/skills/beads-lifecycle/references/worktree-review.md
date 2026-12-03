# Worktree-Review Label Lifecycle (W-1 to W-8)

> `worktree-review` is a MARKER, not a property: it says "an isolation artifact exists whose
> disposition only a person may rule on". It is also `/unblock-human-beads`' triage class-1
> trigger, so while it is attached the bead is substrate-class and is never released to
> `/drain-beads`. Observed 2026-07-27: NOTHING ever removed it. Three beads had it stripped BY
> HAND after the operator ruled, precisely so the next sweep would not re-park them, and four
> more were CLOSED still carrying it. The label also has a priority side effect (those beads'
> notes read `Promoted P2->P0` / `Promoted P3->P0`) and nothing undid that either, so one bead
> held P0 for a single dirty file. A marker with no exit condition guarantees both a
> repeat operator prompt and a re-park on every later pass. There is NO committed sweep that
> applies this label; every application so far came from an ad-hoc agent session, which is why
> its contract lives in this skill, reached through the trigger table in the core `SKILL.md`.

- **W-1** `worktree-review` MUST be applied only when an ISOLATION ARTIFACT exists whose
  keep-vs-discard a person must rule on: a dirty worktree, unlanded commits on a
  `drain/<id>` branch, or a workforest set / `.worktrees/*` entry of unknown disposition. It
  MUST NOT be used as a generic "needs a human" marker — `human` is that marker. It MUST be
  applied TOGETHER with `human` in the same update: `/drain-beads` excludes only `human` from
  its claim query, so a `worktree-review`-only bead is drain-claimable and
  the class-1 substrate guard never sees it.
- **W-2** Applying the label MUST, in the SAME `bd update` (or `bd create`), record an ENTRY MARKER in `notes`
  naming the isolation, its location, and the question a person must answer — and MUST state
  the priority effect in exactly one of two parseable forms: `Promoted P<prior>->P<new>.` or
  `No promotion (priority left at P<n>).` An unrecorded promotion is unrestorable (W-7), and
  an unrecorded absence is indistinguishable from a forgotten record.

  ```bash
  # compute the date first (for example `date +%F`) and pass the literal: a command
  # substitution inside the command is denied by the tool approver
  bd create "<follow-up title>" --labels human,worktree-review --priority <n> \
    --notes "[worktree-review <YYYY-MM-DD>] <what isolation, where, and what a person must decide>. No promotion (priority left at P<n>)." \
    --actor "ID"
  ```

  The real callers create a NEW follow-up bead for the operator (planned operator work, LV-2).
  No agent writes `human` on the bead it holds and could not finish: that bead is escalated
  (LV-7). `Promoted P<prior>->P<new>.` applies only where a person re-prioritises an existing
  bead.

- **W-3** A bead that ALREADY carries `worktree-review` MUST NOT be re-labeled or re-promoted
  — so at most one unresolved promotion record ever exists and this read-back is unambiguous
  (verified: it prints `Promoted P3->P0` or `Promoted P2->P0`, whichever was recorded):

  ```bash
  bd show <id> --json | jq -r '(if type=="object" and has("data") then .data else . end)[0].notes // ""' | rg -o 'Promoted P[0-9]->P[0-9]' | tail -1
  ```

- **W-4** The label's EXIT CONDITION is a RECORDED VERDICT on the isolation — which of
  keep / fix-forward / discard / tear-down applies, plus what was done and what remains. "A
  person looked at it" is not a verdict; it MUST be written on the bead. Until a verdict is
  recorded the label MUST stay.
- **W-5** Once the verdict is recorded, the label MUST be removed AND the recorded priority
  restored in the SAME update that releases the bead. `bd update` accepts `--remove-label`,
  `--priority`, `--status`, `--assignee` and `--append-notes` together, so a RELEASE is ONE
  call and leaves no window:

  ```bash
  bd update <id> --remove-label human,worktree-review --priority <prior> --status open --assignee "" \
    --append-notes "[worktree-review-resolved <YYYY-MM-DD>] <verdict>. Restored P0->P<prior>." --actor "ID"
  ```

- **W-6** `bd close` accepts NEITHER `--remove-label` NOR `--priority`, so a CLOSE cannot be
  atomic. The cleanup MUST be written FIRST, as its own `bd update`, and that write MUST NOT
  drop `human`:

  ```bash
  bd update <id> --remove-label worktree-review --priority <prior> \
    --append-notes "[worktree-review-resolved <YYYY-MM-DD>] <verdict>. Restored P0->P<prior>." --actor "ID"
  bd close <id> --reason "<verdict + isolation disposition>" --actor "ID"
  ```

  The order is load-bearing. Interrupted after the first write, the bead is clean, correctly
  prioritised, still open and still `human` — it returns to the human queue and the next pass
  simply closes it. Interrupted in the reverse order it becomes exactly the observed defect: a
  CLOSED bead carrying the label at a promoted priority, which no queue ever revisits, so the
  residue is permanent.

- **W-7** If the W-3 read-back finds NO `Promoted` token, the pre-promotion priority is
  unrecoverable from the bead. The agent MUST NOT guess a value, MUST NOT silently leave the
  promoted value unremarked, and MUST NOT withhold the label removal (withholding it re-creates
  the very defect). It MUST remove the label, leave the priority UNCHANGED, record the gap in
  that same update — `NO promotion record; priority left at P<n> — unverified.` Where an
  operator is present in the exchange, ASK for the correct priority and use their answer; an
  operator who declines leaves it at P<n>. In an unattended session there is no one to ask: do
  not ask, leave the priority at P<n> with that record, and continue. A
  narrow provably-lossless-close exception exists — see
  `references/worktree-review-exceptions.md`.
- **W-8** Clearing the label MUST NOT be used to make a bead drain-eligible while substrate
  work REMAINS. The class-1 guard triggers on the label OR on the work itself, so the label is
  a SUFFICIENT trigger and never a necessary one — removing the marker cannot let a genuinely
  substrate-mutating bead escape the guard. If the verdict is that isolation must still be torn
  down or pruned, the label MUST stay and the terminal action MUST be an in-session CLOSE with
  the operator, or a LEAVE — never a RELEASE that makes the bead drain-eligible. A LEAVE
  (releases the claim and keeps EVERY label and the promoted priority, with no defer) is the
  terminal action when the operator cannot answer now; operator unavailability MUST NOT select a
  DEFER (operator ruling, Phillip, 2026-10-27: "DEFER is for the situation that nothing can be
  done right now, regardless of my availability."). A DEFER is limited to the D-10 case (a live
  external event) and MUST keep BOTH the label and the promoted priority: the question is still
  open. A narrow provably-lossless-close exception exists — see
  `references/worktree-review-exceptions.md`; it MUST NOT be extended to a RELEASE under any
  circumstances.
