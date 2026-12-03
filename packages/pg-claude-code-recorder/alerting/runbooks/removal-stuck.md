# pg-claude-code-recorder a file is stuck in quarantine

## What it means

`quarantine_oldest_age_seconds` is above an hour: a file moved into quarantine during removal has not been released or deleted (`pg-ccrec-removal-stuck`, warning). The quarantine step normally takes seconds.

## Where to check

- `pg-claude-code-recorder remove --dry-run` and the quarantine directory under the state directory.
- The recorder log: `launchd-stderr.log` in the launch agent log directory (in Loki: `{service_name="pg-claude-code-recorder"} | json`).

## Possible causes

- A removal run was interrupted (the host slept, the process was killed) after quarantining.
- The delete failed (permissions, a busy file).

## Resolution

Re-run `pg-claude-code-recorder remove --all-eligible --yes` to finish the interrupted removal, or restore the quarantined file by hand if the removal should not proceed.
