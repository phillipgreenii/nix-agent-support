# drain-one reference: pg-router worker variants

Read in full when you are a pg-router drain worker (one bead, then return to the supervisor), before step 2. `ID`, `<work-branch>` and the other inputs are defined in `SKILL.md`.

## Session mode `unattended`

No operator is present: every "report to the operator" line becomes a bead comment plus your final message, and you MUST NOT end your turn while any subagent or background task is outstanding. Await it inside the turn: a `Monitor` until-loop (loaded first with `ToolSearch select:Monitor`), because a session that ends its turn reads as idle while an async subagent still runs. A `bgrun` job is awaited with `bgwait NAME --timeout 540` and an explicit Bash `timeout: 600000` (blocking, at most 540 seconds per call; exit 2 means still running, so call it again). Never call `bgcheck` more than once between `bgwait` calls, and never poll with `sleep`, `date`, `tail` or repeated `bgcheck`.

A headless session has no later resumption: ending the turn ends the session, and a task notification that arrives afterwards reaches nobody, so the staged work and the claim are stranded. Therefore, in this mode:

- Launch every long command (a pre-commit hook run, a build, a test suite) with `bgrun NAME -- CMD` and wait ONCE with `bgwait NAME --timeout 540` and Bash `timeout: 600000`. A Bash `run_in_background` call or a hand-rolled `while kill -0 <pid>; do sleep N; done` waiter is NOT a wait: it returns at once, and the turn must not end on it. When you must use `run_in_background`, follow it in the SAME turn with a `Monitor` until-loop on a sentinel the command writes, and keep calling tools until it resolves.
- Never send a final message that says you are waiting ("still running, I will commit when it finishes"). The final message is the Report only after the work is committed or the bead is released through `pb:drain-stuck`.
- Read the job's output before waiting longer: a hook run that already printed `pg-hooks: NOT run` or exited has nothing left to wait for.
- A subagent you dispatched is awaited the same way: an unattended session never relies on a resumed turn, whatever the agent definitions say about ending the turn for a session that dispatches children.

## Release policy `park`

NO path may leave the bead `open`, unclaimed and ready, because the router would re-offer it within a minute. A container hit takes `pb:drain-stuck`'s CONTAINER PARK entry. A pinned lander (the pinned-session check in `land-pinned.md`) takes `pb:drain-stuck`'s ESCALATE exit: the bead is left labeled `escalated` (never `human`), which every drain queue excludes, with the claim released in the same update.

## Without the support-request helper

When `support-request` is not on the session's `PATH`, apply `SR-8` (the `beads-lifecycle` skill's `references/support-requests.md`) before you claim, and end without claiming; a router worker remembers nothing between dispatches. Add each id released under it to the claim step's `--skip` list.

## Tracker section

A per-tracker addendum from the caller giving the isolation, the work branch, the worktree (`WT`) and the push and draft-PR authority. With one, push and draft-PR authority come ONLY from it (pass it to `pb drain brief --role lander --push-authority`), and where it grants none the drain does not push (a drain-policy default, not a U-5 prohibition): ESCALATE the bead through `pb:drain-stuck` instead of landing it.
