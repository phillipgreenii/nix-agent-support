# Epic drill-down (manual sequence)

Read this when the CLAIMED bead genuinely IS type `epic` (reached only through the id-targeted path or a resumed `in_progress` claim) and the command's Epic drill-down section sends you here. The command keeps the rules; this file is the full four-step sequence for a session without a helper verb. The release call named below is the one the command's Container guard section shows.

bead this actor id already held `in_progress` from an earlier turn. Every
epic in this workspace is a container with no deliverable of its own (see
"`--exclude-type epic` is load-bearing" above), and **D-9** (`beads-lifecycle`
skill) forbids expressing "this epic still has open work" as a
`--blocked-by` edge onto its own child or as a `--defer` on the epic — both
would hide the whole subtree from `bd ready`, the epic and its descendants
alike. So a claimed epic MUST NOT be dispatched for direct implementation,
and it MUST NOT simply be released and re-claimed forever either — a
container epic that outranks its own children on priority would just win
that race again next pass, starving them exactly as this bead reported:

1. Run the children-existence probe (the query `pb:drain-one`'s container probe
   also uses; this command keeps its own copy of it) to see
   whether this epic has ever been decomposed at all:
   `bd list --parent <id> --status all -n 0 --json`. An EMPTY result array (`.data` or the bare `[]`, J-1) means
   this epic was never decomposed — it is the rare, deliberately-reached
   exception the id-targeted safe path exists for (see
   "`--exclude-type epic` is load-bearing" above), not a container instance
   — apply `pb:drain-one` (step 2) to it directly, with the container
   probe settled, exactly like any other claimed bead. A NON-EMPTY result array (`.data` or the bare `[]`, J-1) means it genuinely is a container with
   decomposed children: continue to step 2.
2. Find the first claimable descendant via the SAME preview-then-claim sequence as the
   top-level CLAIM step ("Template/formula exclusion" above) — this reuses `bd ready`'s own
   priority-sorted, blocker-aware descendant search instead of hand-rolling a walk.
   `--parent` is TRANSITIVE (verified against `bd` 1.0.4: it returns descendants at every
   depth, not only direct children), so a NESTED epic-with-no-deliverable is skipped over
   on its own — `bd ready` recurses past it to whichever of ITS OWN descendants is
   actually workable, never surfacing the nested epic itself for direct claim
   (`--exclude-type epic` again). List WITHOUT `--claim`:

   ```bash
   bd ready --parent <id> --exclude-type epic --exclude-label escalated,attention,human-focus,human-focus-required,human,refactor-campaign,no-drain --json
   ```

   Apply the SAME label filters this session's own top-level CLAIM step above uses (drain's
   `--exclude-label escalated,attention,human-focus,human-focus-required,human,refactor-campaign,no-drain`; a sibling command
   sourcing work the same way, e.g. `/unblock-human-beads`, substitutes its own mirrored
   filters here instead — see the bead's DESIRED BEHAVIOR for the mapping). Filter the result array (`.data[]` under the `{"data":[…]}` envelope, the bare top-level `[]` when `BD_JSON_ENVELOPE` is unset — J-1)
   client-side, skipping any `is_template=true` entry, then claim the first surviving
   candidate:

   ```bash
   bd update <id> --claim --actor "ID" --json
   ```

3. Claim SUCCEEDED (a descendant is now claimed under ID). Release the
   epic in the SAME call shape the Container guard uses
   (B-2/B-3 — status and assignee together, no label change), then apply `pb:drain-one`
   (step 2) to the NEWLY claimed descendant, telling it the container probe is
   already settled — do NOT re-run the top-level CLAIM sequence, which would just pull
   whatever else is next in queue and abandon this one.
4. The list came back EMPTY, or every candidate was a template → every
   descendant under this epic is blocked/deferred/`in_progress`/closed/
   template-only: there is nothing claimable here right now. Release the
   epic plainly — the SAME call — and
   move to the next ready item. Do NOT loop on the same epic again within
   this pass; a re-claim of the SAME epic id belongs to a later pass, once
   something under it has changed.

This is a PROCEDURAL fix to the CLAIM step only, never a graph edge:
nothing here wires the epic `--blocked-by` its own child or defers it
(D-9), and the epic's own status/assignee never leaves open/unassigned for
longer than this one drill-down attempt.
