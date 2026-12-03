# drain-one reference: hazards, read from the step that triggers one

Read in full when `rules.md`'s topic map sends you here: an OVERSIZE or UNDER-SCOPED packet, a leftover-isolation follow-up, a canonical clone off its primary branch or dirty, a persistent `bd` failure, a question about the `bd` claim lease or `bd reclaim`, or a brief or bead that mentions mutation testing. `ID`, `<work-branch>` and the release policy are defined in `SKILL.md`.

## OVERSIZE or UNDER-SCOPED packet

- An OVERSIZE or UNDER-SCOPED packet (the implementer committed green partial work and reports
  it cannot fit the budget, or the packet's scope is wrong) is NOT a question for a person.
  Route it through `pb:drain-stuck` ESCALATE with `NEEDS: SCOPE: <what must be split or
re-curated and where the seam is>`, preserving the work branch: the triager routes it to
  the existing split disposition, and a person is asked only for `NEEDS: DECISION:`. When two
  or more packets of one docket escalate this way, the worker states that docket-wide pattern
  in the `SCOPE:` comment so a reconcile can be considered (its trigger is in the
  `plan-decompose` skill's `references/reconcile.md`). Operator ruling (Phillip, 2026-11-02):
  "why was the question of splitting waited for me? there is an explicit triager whose job is
  to handle these situations, isn't there?"

## Leftover-isolation follow-up

- A leftover-isolation follow-up (filed inside `pb:drain-stuck`'s CLOSE-AS-MOOT) is planned
  operator work (LV-2): it is born with BOTH `human` and `worktree-review` (never `attention`)
  plus the entry marker; this command never adjudicates such a bead and MUST NOT be given
  `/unblock-human-beads`' provably-lossless teardown carve-out (an unattended session cannot
  re-prove losslessness, F-1).

## Canonical clone off its primary branch or dirty

- If a skill reports the canonical clone is off its primary branch or dirty, HALT and
  report, EXCEPT under a strategy that never touches the canonical clone, where the
  handler surfaces the anomaly and proceeds (the `pull-request` handler's PR-0, R-8's
  carve-out): there it MUST be reported but MUST NOT halt the land. Either way, do not
  reset, stash or work around it.

## Persistent bd failure

- **Persistent bd failure is not a blip.** A `bd` write that refuses with "refusing to
  auto-apply N pending schema migrations", or a `beads_<tracker>` pg-router resource at level
  `DOWN` (`pg-router level list`), is a migration state that retrying cannot clear, and a loop
  that retries it spins forever. STOP the loop (do not start or restart dolt), report, as the
  final summary `drain-beads.md` requires (DL-4), that the operator must run the schema
  migration, and leave claims released per B-1/B-2.
  Runbook: the operator's own bd schema-migration runbook (ask the operator where it lives).

## The claim lease is advisory

- A `bd` claim lease (the `Lease:` line of `bd show`, a TTL of about 5 minutes that nothing renews)
  is ADVISORY for drain and pool claims: an expired lease MUST NOT be read as proof the
  holder is dead, and nothing here heartbeats it (pool budgets run up to 2 hours per bead).
  Nobody MAY enable `bd reclaim`, or any reaper keyed on lease expiry, against drain or pool claims until
  worker heartbeats or pg-router heartbeats have first been chosen, implemented and recorded: a
  reaper would rob live workers and let a peer claim the same bead. A worker MAY run
  `bd heartbeat <id>` for its own claim but MUST NOT rely on it.

## Mutation testing

- Mutation testing (`pg-go-mutate`, `pg-go-mutate-tui`, the `go-test-gaps` skill) is NOT part
  of a drain (V-5; operator ruling, Phillip, 2026-10-26: "typical development flows must not
  invoke mutation tests"). Neither the orchestrator nor a brief runs or asks for it, and a bead
  whose acceptance criterion requires a mutation run is not drainable as written: strike the
  criterion in the bead (S-1/S-2) unless the bead is work on the mutation tooling itself, and
  even then the tool runs only against a small synthetic fixture project, never a workspace
  package and never to confirm a closed gap. A `go-test-gaps` triage bead is worked by analyzing
  the results it records into `discovered-from` fix beads (its body carries the steps), never by
  re-running the tool; a fix bead's gaps are closed by writing tests (its acceptance criteria name
  each missed path and the tests that must exist), even when the package sits inside the tool's
  own source. A report that says a subagent ran it is a brief violation to flag.
