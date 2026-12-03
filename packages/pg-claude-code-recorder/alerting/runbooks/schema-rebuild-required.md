# pg-claude-code-recorder needs a schema rebuild

## What it means

The daemon logged `schema_rebuild_required` in the last hour and exited with status 8: `index.db` has an older schema than the binary needs, so the recorder is not running and nothing is being recorded (`pg-ccrec-schema-rebuild-required`, warning, evaluated by the Loki ruler).

## Where to check

- `{service_name="pg-claude-code-recorder"} | json | event="schema_rebuild_required"`; the fields `found` and `known` name the two schema versions.
- `pg-claude-code-recorder status`.

## Possible causes

- A new release raised the index schema version; the launch agent does not restart a daemon that exits 8.

## Resolution

Run `pg-claude-code-recorder rebuild` (it takes hours and sets the old `index.db` aside as `index.db.pre-rebuild`), then start the launch agent again.
