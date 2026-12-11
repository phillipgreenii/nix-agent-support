# pg-task-focus cycle stuck in overtime

## What it means

A running cycle is more than 3600 seconds past its planned end for over 5 minutes (`pg-task-focus-stuck-overtime`, warning). The reminder sound has been repeating.

## Where to check

- Check `pg_task_focus_cycle_overtime_seconds` in the pg-task-focus dashboard.

## Possible causes

- The cycle was left running after the work stopped.
- The Mac slept through the planned end.

## Not caused by

A daemon fault: the cycle state is real user state, not a symptom of the store or the notifier.

## Resolution

Stop the cycle (`pg-task-focus cycle stop`), or end it at the time you really stopped with `--at`. The alert resolves once no cycle is over its plan by an hour and stays resolved for the `keep_firing_for` window.
