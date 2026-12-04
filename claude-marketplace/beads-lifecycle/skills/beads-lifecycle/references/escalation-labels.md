# Escalation and Operator-Attention Labels (LV-1 to LV-7)

> The vocabulary is fixed (operator rulings, Phillip, 2026-10-21 and 2026-10-22). This file is
> the agent-facing rule set. Two label SETS exist: `ESCALATED_LABELS` (`escalated`) and
> `HUMAN_LABELS` (`attention`, `human-focus`, `human-focus-required`, `human`).
> Writes are strict (one label per role); reads are wide (every label of the set), so beads
> labeled by historical habit or by a bug still filter correctly.

- **LV-1** An agent MUST write only the single canonical label per role: `escalated` for "an
  agent or system hit a problem and the escalation triager should look at it", `human` for "a
  person is the blocker" (D-1), and the pair `human` + `attention` for "the escalation path could
  not resolve it and the operator must act". An agent MUST NOT invent or guess another label for
  these roles, and MUST NOT write `human-focus` (a historical spelling that is read, never
  written). `human-focus-required` MAY be added, together with `human`, to mark a bead that
  needs the operator interactively.
- **LV-2** Planned operator work (verify, checkpoint and decision beads, and a handoff bead that
  carries `human` per **H-2** in `beads-lifecycle:handoff-bead`) MUST carry `human` ONLY.
  `attention` MUST be applied only at an escalation hand-off, never to planned work: it is what
  puts a bead on the operator's attention list.
- **LV-3** To hand a bead to the operator because automation could not resolve it, an agent MUST
  use the `hand-to-human` command and MUST NOT hand-write the labels:

  ```bash
  hand-to-human <id> --actor "ID"                       # bd, against the current tracker
  hand-to-human <id> --bd-dir <tracker-root>            # a specific tracker root (BF-1)
  hand-to-human <id> --backend <pg-connector-backend>   # a session that reaches bd through pg-connector
  hand-to-human <id> --also-remove needs-split-review   # more labels dropped in the same call
  ```

  The command adds `human` and `attention`, removes `escalated`, does all of it in ONE update
  call and reads the bead back (exit 4 names a disagreement).
  With `--backend` the write goes through `pg-connector issue update`; when that answers
  `unavailable` (for example the beads backend's `bd` budget had no free slot), the answer is
  retryable, so repeat the same command after a pause.

- **LV-4** ORDER IS LOAD-BEARING (the same reasoning as D-5): a bead carrying neither the
  escalated nor the human labels is visible to the normal work queues, so the human labels MUST be
  on the bead no later than the escalated removal. The one-call form above satisfies it. A path
  that cannot make one call (a different tracker tool) MUST add the human labels first and remove
  `escalated` second, and MUST NOT remove `escalated` first.
- **LV-5** Read filters follow the sets. Normal work queues (drain, workers, pb commands) MUST
  exclude every label of both sets. The escalation handler MUST include `ESCALATED_LABELS` and
  exclude `HUMAN_LABELS`, so a bead carrying both is never handled by the handler. The person
  queue includes the human labels. A dedup lookup keyed on `escalated` MUST read the union of both
  sets, because the hand-off removes `escalated`.
- **LV-6** The word "escalation" in the escalations design names
  a menu-bar reminder item, not the `escalated` label. When both could be meant, say "the
  escalated label" or "the menu-bar escalation".
- **LV-7** An agent that cannot finish a claimed bead MUST ESCALATE it and MUST NOT label that
  bead `human` or `attention` itself (the D-1 classification names who must act, not the
  label the agent writes). Escalating is ONE `bd update` that adds `escalated` AND releases
  the claim (`--add-label escalated --status open --assignee ""`, B-1..B-3), written AFTER a
  comment that carries the findings and the freshness-probe output (F-1), so the findings are
  on the bead when the triager is dispatched. Only the triager hands a bead on, with
  `hand-to-human` (LV-3). A bead that waits on ANOTHER bead is a dependency (D-2) and one that
  waits on a live external event is a defer (D-10); neither is escalated. The exceptions are
  NEW beads an agent files FOR the operator (a verify, checkpoint or decision bead, or a
  leftover-isolation `worktree-review` follow-up), which are planned operator work and carry
  `human` only (LV-2), plus `worktree-review` for a leftover-isolation follow-up (W-1). `pb:drain-stuck` is the operational form of this rule; the triager's
  side is its prompt (one per tracker, in the deployment flake). The escalating agent MUST
  classify its finding in the `NEEDS:` line as `NEEDS: SCOPE:` (too big or under-scoped; agents
  can fix it) or `NEEDS: DECISION:` (a person must choose); a SCOPE finding goes to the
  triager's split disposition (a docket-wide pattern is stated in the comment so a reconcile
  can be considered) and only a DECISION finding can reach the person queue. Splitting is never
  a question for the operator.
