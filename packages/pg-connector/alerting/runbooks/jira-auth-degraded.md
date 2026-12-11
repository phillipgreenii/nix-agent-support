# pg-connector-issue-jira credential guard degraded

## What it means

`pg-conn-jira-auth-degraded` (error): pg_connector_issue_jira_auth_degraded has been above 0 for over 5 minutes: the daemon's credential guard is degraded (the reason label is token_rejected, token_unavailable or token_file), so it refuses Jira calls and every Jira panel it feeds goes stale. token_rejected: Jira rejected the token and the keychain holds the same one; the daemon rechecks with one authenticated probe 5 min, 15 min and 1 h after the latch, then hourly, re-reading the keychain first, and clears itself when a probe succeeds, so rotate the zr-jira keychain item if the token is really bad and wait for the next probe (a restart also works). token_unavailable: the keychain read failed (item missing, locked or timed out); unlock or fix the zr-jira keychain item, then restart the daemon. token_file: the token file could not be written; check the temp directory, then restart the daemon. `pg-connector-issue-jira status` shows the reason.

## Where to check

- The daemon's state directory `$XDG_STATE_HOME/pg-connector-issue-jira-daemon/` holds `events.jsonl`, `daemon.log.jsonl` and `client.log.jsonl`; the dashboard `pg-connector-issue-jira` shows the `pg_connector_issue_jira_*` series; `pjira auth-status` checks the credential.
- The fired alert's labels name the series; the rule is in `packages/pg-connector/alerting/jira-daemon/rules.yaml`.

## Possible causes

- Jira rejected the token (`token_rejected`).
- The keychain item is unavailable (`token_unavailable`) or the token file is unusable (`token_file`).

## Resolution

Rotate the `zr-jira` keychain item or fix the token file named by the `reason` label; the daemon re-probes and clears itself once a probe succeeds.
