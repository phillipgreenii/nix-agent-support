# pg-claude-code-recorder high bad-line and unknown-key rate

## What it means

Bad lines plus new unknown keys were over 1 percent of the lines parsed in the last day (with at least 100 lines parsed): Claude Code changed its transcript format under the recorder (`pg-ccrec-format-drift`, warning).

## Where to check

- The `bad_lines_total` and `unknown_keys_total` counters on the recorder dashboard.
- The recorder log: `launchd-stderr.log` in the launch agent log directory (in Loki: `{service_name="pg-claude-code-recorder"} | json`).

## Possible causes

- A Claude Code release added or renamed fields the catalogue does not know.
- A truncated or corrupted transcript file.

## Resolution

Read the unknown key names in the log, extend the parser catalogue and the field catalogue, and release the recorder. Single bad lines from a corrupted file need no code change.
