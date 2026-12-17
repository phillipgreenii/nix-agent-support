# Premise Freshness (F-1 to F-10)

> An issue body is a SNAPSHOT of the world at filing time; a park comment is a snapshot at
> parking time. Both keep reading as CURRENT while the world moves. Observed 2026-07-27: in
> one pass over the parked `human` queue, 5 of 9 beads were already resolved or void —
> commits had landed, Jira issues had closed, referenced modules had been deleted. Re-parking
> such a bead inflates the queue and asks the operator to adjudicate a non-question. ACTING on
> one is worse: an ADR draft was one approval away from landing as "Accepted" while
> prescribing edits to two module trees that had already been deleted and unified elsewhere.
> One `git ls-tree` on the two paths it named would have settled it.

- **F-1** Before parking, re-parking, escalating, releasing, CLOSING on a claim that prior work
  landed/shipped, or ACCEPTING work whose premise was recorded EARLIER than now, an agent MUST
  re-verify that premise against CURRENT reality, and MUST record the check where the next
  reader will see it. Work MUST NOT be parked, re-parked, closed on an unverified landed-claim,
  or accepted on an unverified premise. The `landed?` probe (F-3) is the exact check for a
  landed-claim close — run `git merge-base --is-ancestor <sha> main` rather than trusting a
  close reason like "rebased onto main and ff-merged" at face value (incident: a bead was
  closed on that unverified claim while the commit was actually dangling, never merged).
  F-1 applies when a release also parks, defers, escalates or labels the bead. A release that
  only clears the claim (`--status open --assignee ""`, no label, no park, no defer) is exempt
  from F-1. A close whose landing you verified THIS session (`git merge-base --is-ancestor <sha> <primary>`)
  satisfies F-1 for that close; record the
  check in the close reason.
- **F-2** The check MUST be mechanical and cheap — the probes in `references/premise-freshness-probes.md`
  (**F-3**), run verbatim. It MUST NOT be a judgement about whether the recorded text "still looks right".
- **F-3** See `references/premise-freshness-probes.md` for the full probe table (landed?,
  pushed?, patch-identical?, path-exists?, decided-against?, own-decision-recorded?,
  symbol-shape?, ticket-open?, sibling-open?, next-free-id?). For each external referent the
  premise names, run the matching named probe and record its decisive output verbatim.
- **F-4** A probe reading is decisive ONLY when it resolves. A commit this clone does not know
  (`fatal: Not a valid commit name`, exit 128), a missing repo, an unreachable ticket, or a
  referent the premise never names precisely enough to probe all read as STILL LIVE; the agent
  MUST NOT call the premise moot on ambiguity. Exception, not ambiguity: a non-resolving bead
  id of the pruned legacy `tc` prefix (`bd show <id>` returning "no issue found") is decisive.
  It means a completed-bead prune deleted the bead, and anything that mattered was quoted inline
  into the citing bead then (operator ruling, 2026-08-23). Read it as PRUNED, stop probing it,
  and do not re-file or re-derive the sibling. The exception covers that prefix only, not a
  commit sha, a ticket key or a file path.
- **F-5** If the premise names NO external referent, the agent MUST record that fact explicitly
  rather than skip the step silently; an unrecorded check is indistinguishable from a skipped one.
- **F-6** REVIEW QUALITY IS NOT A STALENESS SIGNAL. That a draft or plan was adversarially
  reviewed, had findings fixed, or was verified against live source says only that it was
  accurate WHEN WRITTEN. An agent MUST NOT accept "it was already reviewed", "it looks
  plan-ready", or an approving review verdict in place of running the probes.
- **F-7** A premise proven moot MUST terminate in a CLOSE, not another park, re-park or release,
  and CLOSE-AS-SUPERSEDED MUST EXTRACT, NOT DISCARD. Before closing, the agent MUST read the
  stale work and, if it makes a claim that CURRENT source VIOLATES (a defect it predicted, a
  decision it called load-bearing that the shipped version skipped), MUST file that as its own
  issue linked back to the original (`bd create ... --deps "discovered-from:<id>"`) and MUST
  name the new id in the close reason. A blind close is forbidden.
- **F-8** A DERIVED IDENTIFIER recorded at draft time (next-free ADR number, sequence id,
  "highest accepted is N") MUST be recomputed at land time (the `next-free-id?` probe) and MUST
  NOT be trusted as recorded; between drafting and landing, someone else takes it.
- **F-9** ABSENCE IS AMBIGUOUS. An ABSENT `path-exists?` reading means EITHER "not done yet" OR
  "RULED AGAINST — the absence IS the executed decision", and the two demand OPPOSITE actions.
  Before treating any absence as work to do — and specifically BEFORE briefing a subagent to
  create, restore, or commit the missing artifact — the agent MUST run the `decided-against?`
  probe (full runnable form in `references/premise-freshness-probes.md`) and MUST record its
  output. Absent from `git` is NOT absent from DISK: an artifact deliberately left uncommitted
  still exists untracked, and its own header is the usual place the ruling is written.
- **F-10** A BEAD'S OWN DESCRIPTION IS ALSO A SNAPSHOT, NOT ONLY EXTERNAL REFERENTS. A
  description that reads as an open question ("DECISION NEEDED", "a person must choose",
  "operator: pick (a) or (b)") ages exactly like any other snapshot — except the newer record
  can live INSIDE the same bead, in its `acceptance_criteria` field or a later comment, rather
  than in an external system. Before parking, re-parking, or otherwise treating that
  question-framing as still live, the agent MUST run the `own-decision-recorded?` probe (full
  runnable form in `references/premise-freshness-probes.md`) against THIS bead's own
  `acceptance_criteria` field and its comments, in that order, and MUST record the decisive
  output. A recorded decision found there makes the description's question-framing STALE: the
  bead reads as ORDINARY WORK, not a fresh human question, and MUST NOT be parked or re-parked
  on a question that is already answered — regardless of how the description's own raw text is
  still worded. (Provenance, 2026-09-15: four beads were each released with the decision
  already recorded, then re-parked as `human` within hours on the strength of the stale
  description text alone.) For a bead that has support-request blockers, the "responses waiting
  to be folded" listing (`support-request pending --bead <id>`, SR-1) replaces this probe: the
  decision is recorded in a closed request, not in the bead's own fields.
