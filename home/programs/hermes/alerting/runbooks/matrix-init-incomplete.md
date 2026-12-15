# Hermes Matrix first-run init incomplete

## What it means

The most recent apply-triggered init run (`hermes-matrix-apply-init`) logged `RESULT incomplete=1` to `matrix-init-apply.log` (rule `hermes-matrix-init-incomplete`, warning, runbook_id `hermes/matrix-init-incomplete`). The rule reads the LAST result line over a 7 day look-back, so it keeps firing until a later run logs `incomplete=0`, however long ago the incomplete run was. A host that never ran the init has no result line and does not alert.

## Where to check

- Run `hermes-matrix-init --check` as the operator (read-only, no values printed): exit 0 healthy, 3 incomplete with one `reason=` line per cause, 4 homeserver not answering.
- Read the result line: `{service_name="hermes-matrix-init-apply"} |= "RESULT"` in Loki, or `matrix-init-apply.log` under the Hermes log directory. Its `reasons=` field names each cause.
- `$XDG_STATE_HOME/hermes-matrix-init/state.json` holds `status`, `reasons` and the last successful `inputs_hash` (no secret).

## Possible causes

- Conduit was not answering when the apply ran (`homeserver-not-answering`).
- An account, a password file, the bot token, a derived file, the room or a membership is missing (`account-missing:<name>`, `password-file-missing:<name>`, `token-invalid`, `derived-file-missing:<name>`, `room-missing`, `member-missing:<name>`).
- A registration file left by a killed manual run (`leftover-registration-file`).

## Not caused by

A sleeping host or a missing heartbeat: the init runs only on an apply that changed its inputs or followed an unsuccessful run, so the alert never expects periodic lines.

## Resolution

1. Run `hermes-matrix-init` to repair: it registers missing accounts, mints the bot token, creates the room and restarts the gateway.
2. `hermes-matrix-init --check` must now exit 0.
3. The alert clears when a later run logs `incomplete=0`: run `pn workspace apply` again (an unsuccessful last run makes the init run even with unchanged inputs).

Other recovery commands: `matrix-conduit-init --reset <admin>` for the operator's login password, `hermes-dashboard-init-auth --rotate` for the dashboard password.
