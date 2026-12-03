# pg-claude-code-recorder a Process lost its control inbox

## What it means

A live Claude Code Process has a control inbox state of `gone`: the recorder cannot deliver control requests to it (`pg-ccrec-control-inbox-gone`, warning).

## Where to check

- `pg-claude-code-recorder status` lists Processes and their inbox state.
- The recorder log: `launchd-stderr.log` in the launch agent log directory (in Loki: `{service_name="pg-claude-code-recorder"} | json`).

## Possible causes

- The control mod inside the Claude Code process exited or was unloaded while the process kept running.
- The inbox directory was removed (a state directory cleanup).

## Resolution

Restart the affected Claude Code session so the control mod re-creates its inbox. The alert clears when no live Process has a gone inbox.
