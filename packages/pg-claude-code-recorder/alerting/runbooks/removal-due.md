# pg-claude-code-recorder removal is due

## What it means

`removal_due` is above 0: enough archived data has aged past `remove.after` that removal is due (`pg-ccrec-removal-due`, warning). Removal is an operator-run command; the recorder never removes on its own.

## Where to check

- `pg-claude-code-recorder remove --dry-run` lists what is eligible.
- `pg-claude-code-recorder status`.

## Possible causes

- The scheduled removal interval (`remove.dueEvery`, 30 days) elapsed with eligible data present.
- `remove.dueShare` of the data is eligible.

## Resolution

Run `pg-claude-code-recorder remove --dry-run`, then `pg-claude-code-recorder remove --all-eligible --yes`. The alert resolves when `removal_due` returns to 0.
