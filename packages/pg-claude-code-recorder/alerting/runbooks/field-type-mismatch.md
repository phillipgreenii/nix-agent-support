# pg-claude-code-recorder field value of the wrong type

## What it means

A catalogued field arrived with a value of the wrong type in the last hour (`pg-ccrec-field-type-mismatch`, warning); the `source`, `type` and `field` labels name it.

## Where to check

- The labels of the alert name the source, the expected type and the field.
- The recorder log: `launchd-stderr.log` in the launch agent log directory (in Loki: `{service_name="pg-claude-code-recorder"} | json`).

## Possible causes

- Claude Code changed the type of a field the catalogue pins.
- A one-off corrupted record.

## Resolution

Update the field catalogue for the new type and release the recorder. A single occurrence from one corrupted record needs no change; the alert clears an hour later.
