# pg-claude-code-recorder doctor found a mismatch or is stale

## What it means

The doctor reports mismatched files, or its last completed cycle is more than 8 days old (`pg-ccrec-doctor-mismatch`, critical). The doctor compares the recorder copies with the source files; a mismatch means the archive differs from what Claude Code wrote. The rule also fires when the doctor gauge has been absent for 10 minutes (the no-data form).

## Where to check

- `pg-claude-code-recorder doctor` prints the mismatched files.
- The recorder log: `launchd-stderr.log` in the launch agent log directory (in Loki: `{service_name="pg-claude-code-recorder"} | json`).

## Possible causes

- A real divergence: a copy that missed bytes or a source file edited in place.
- The doctor has not completed a rolling cycle (a stuck loop or a stopped daemon).
- The daemon is down, so the gauge is absent (see the daemon-down runbook).

## Resolution

Run `pg-claude-code-recorder doctor` and follow its report for each mismatched file. If the last run is stale, check the doctor loop in `pg-claude-code-recorder status`.
