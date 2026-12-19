# pg-attention-actions

> Show and run the operator-defined actions offered next to an Attention Item.
> Each action is a fixed command in the operator's registry with an agent flag: `allowed` (an agent MAY run it) or `human_only` (a person clicks it).
> The grammar is strict: no abbreviations, no `--flag=value`, no repeated flags; anything else exits 2 and runs nothing.
> More information: `pg-attention-actions list`.

- List every action with its agent flag:

`pg-attention-actions list`

- List every action as JSON (read the agent flag here or in the attention output):

`pg-attention-actions list --json`

- Show one action (its label, flags and timeout):

`pg-attention-actions show {{action-id}}`

- Show several actions as one JSON array:

`pg-attention-actions show --json {{action-id}} {{other-id}}`

- Run an `allowed` action (the only form an agent submits; exit 5 for a `human_only` one):

`pg-attention-actions run {{action-id}}`

- Agent duties:

`Submit exactly "pg-attention-actions run <id>", alone in its Bash call (no compound, prefix, redirection or variable), with a Bash timeout above the entry's timeout_seconds (600 s always suffices).`

- Agent duties, never:

`Never pass --human, --client menubar or --notify, and never run the CLI by any route other than the plain Bash form.`

- Agent duties, a `human_only` offer:

`Ask the operator to click it, naming the action and the item; when unattended, report it or file a support-request, and never prompt.`

- Exit statuses of `run`: the child's status; 2 grammar, unknown id or bad registry; 3 no terminal or confirm action without `--human`; 4 declined; 5 `human_only` without `--human`; 6 `--human` inside Claude Code; 124 timeout. A child may also exit 2 to 6, so read the outcome from the audit log:

`${XDG_STATE_HOME:-$HOME/.local/state}/pg-attention-actions/runs.jsonl`
