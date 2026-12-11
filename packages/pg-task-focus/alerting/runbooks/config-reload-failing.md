# pg-task-focus configuration reload failing

## What it means

`pg_task_focus_config_valid` has been 0 for over 10 minutes (`pg-task-focus-config-reload-failing`, warning). The last SIGHUP reload was refused (a bad document, or one that removes the active profile) and the previous configuration is still in force.

## Where to check

- Run `pg-task-focus config check` on the rendered configuration file for the problems and their paths.
- `/healthz` field `config.reload_error` names the problems by path only.

## Possible causes

- A configuration document that fails validation.
- A configuration that no longer defines the active profile.

## Not caused by

The daemon being down: it keeps running on the older configuration.

## Resolution

Fix the configuration the check names, re-apply it, and reload (`pkill -HUP pg-task-focus`, or restart `com.phillipg.pg-task-focus`). The alert resolves once a reload succeeds and stays resolved for the `keep_firing_for` window.
