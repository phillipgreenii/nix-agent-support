# drain-one reference: pg-router worker variants

Read in full when you are a pg-router drain worker (one bead, then return to the supervisor), before step 2. `ID`, `<work-branch>` and the other inputs are defined in `SKILL.md`.

## Session mode `unattended`

No operator is present: every "report to the operator" line becomes a bead comment plus your final message, and you MUST NOT end your turn while any subagent or background task is outstanding. Await it inside the turn: a `Monitor` until-loop (loaded first with `ToolSearch select:Monitor`), because a session that ends its turn reads as idle while an async subagent still runs. A `bgrun` job is awaited with `bgwait NAME --timeout 540` and an explicit Bash `timeout: 600000` (blocking, at most 540 seconds per call; exit 2 means still running, so call it again). Never call `bgcheck` more than once between `bgwait` calls, and never poll with `sleep`, `date`, `tail` or repeated `bgcheck`.

## Release policy `park`

NO path may leave the bead `open`, unclaimed and ready, because the router would re-offer it within a minute. A container hit takes `pb:drain-stuck`'s CONTAINER PARK entry. A pinned lander (the pinned-session check in `land-pinned.md`) takes `pb:drain-stuck`'s ESCALATE exit: the bead is left labeled `escalated` (never `human`), which every drain queue excludes, with the claim released in the same update.

## Tracker section

A per-tracker addendum from the caller giving the isolation, the work branch, the worktree (`WT`) and the push and draft-PR authority. With one, push and draft-PR authority come ONLY from it (pass it to `pb drain brief --role lander --push-authority`), and where it grants none the drain does not push (a drain-policy default, not a U-5 prohibition): ESCALATE the bead through `pb:drain-stuck` instead of landing it.
