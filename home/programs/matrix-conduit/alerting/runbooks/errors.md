# Matrix Conduit errors

## What it means

`matrix-conduit-errors` (warning): Conduit, the local Matrix homeserver, wrote at least one `ERROR` line to its log in the last 10 minutes.

## Where to check

- Inspect the lines with `{service_name="matrix-conduit"} |~ "Z +ERROR "` in Loki, or read the last lines of the Conduit launchd log (the `matrix-conduit-launchd` directory in the state directory).
- Check that the agent is running with `launchctl list com.phillipg.matrix-conduit`.
- The rule is in `home/programs/matrix-conduit/alerting/loki-rules.yaml`.

## Possible causes

- The database could not be loaded or created (a missing or unwritable data directory).
- The resolver had no nameserver at boot (the `no nameservers found in config` lines, usually right after a reboot at login). Conduit's start wrapper waits up to 60 seconds for one, so this now appears only when DNS stays down that long; otherwise it self-heals when launchd restarts Conduit once the network is up.
- An appservice or federation request failed (Conduit logs a refused connection as an `ERROR`).
- A one-off fault in a request handler.

## Resolution

Read the error line and fix the cause it names (restore the data directory, restart the appservice it could not reach). Restart Conduit with `launchctl kickstart -k gui/$UID/com.phillipg.matrix-conduit` if it is wedged. The alert resolves once no `ERROR` line is logged for the 10 minute window.
