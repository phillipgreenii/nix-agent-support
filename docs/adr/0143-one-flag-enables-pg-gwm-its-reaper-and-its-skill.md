# One flag enables pg-gwm, its reaper, its audit, its exporter and its skill

**Status**: Accepted
**Date**: 2026-12-27
**Deciders**: Phillip Green II (direction ruled 2026-12-27, verbatim: "to be clear, it should be a single flag to enable all of this. if is't the case, we need to dig into why"; scope ruled the same day, verbatim: "any machine which is enabled." and, for folding the exporter under the flag, "yes")

The key words MUST, MUST NOT, SHOULD, SHOULD NOT and MAY in this record are to be read as in RFC 2119.

## Context

pg-gwm hands out leased git worktrees and a scheduled reaper keeps them bounded
([ADR 0126](0126-pg-gwm-owns-managed-worktrees-and-replaces-pg-checkout-pool.md)). Reading the modules on
2026-12-27 showed the parts did not hang off one switch:

- `phillipgreenii.programs.pg-gwm.enable` (default false) installed the CLI and rendered the config.
  The reaper and the weekly unmanaged-worktree audit were launchd agents only: on Linux there was no
  scheduler at all, and on darwin without the launchd registry option they were skipped silently.
- The metrics exporter, and with it the data behind the `pg-gwm-reaper-stale` alert, was a separate
  darwin system module with its own flag.
- The `pg-gwm` Claude plugin (the skill that leases a worktree) already followed the flag, because
  its `requires` names the feature.
- `repos` defaults to an empty table, so enabling the flag alone left `pg-gwm config check` showing no
  worktree-root, and the always-on rule that makes pg-gwm the default worktree path never selected it.

## Decision

1. `phillipgreenii.programs.pg-gwm.enable` MUST be the one switch for the CLI, the config file, the
   skill, the reaper, the unmanaged-worktree audit and the exporter.
2. On Linux the reaper and the audit MUST be home-manager systemd user units
   (`pg-gwm-reaper` and `pg-gwm-unmanaged-audit`, each a oneshot service plus a timer) defined in
   `home/programs/pg-gwm`, so every setting (repositories, interval, calendar and the two opt-outs
   `reaper.enable` and `unmanagedAudit.enable`) is per user. On darwin they stay launchd agents. Both
   platforms run the same command lines.
3. The darwin exporter (`phillipgreenii.services.pg-gwm-exporter`) MUST run whenever some
   home-manager user enables pg-gwm and the observability stack is on. `followHomeFlag = false` makes it
   follow only its own `enable`. It warns when a user enabled pg-gwm and observability is off.
4. On darwin, enabling the module without the launchd registry MUST fail evaluation (an assertion naming
   `reaper.enable = false` and `unmanagedAudit.enable = false` as the opt-out), not skip silently.
5. Enabling the module with an empty `repos` table MUST warn. It is a warning, not an assertion: the
   flag installs the tooling, and no repository is managed until `repos` has an entry.

## Consequences

- A machine turns pg-gwm on with `phillipgreenii.programs.pg-gwm.enable = true` plus at least one `repos`
  entry. Nothing else is needed for the scheduled jobs, the skill or the exporter.
- Linux gets no exporter: the observability registry exists only for darwin, so there is nothing to
  register a Linux scrape target with. A Linux host runs the reaper and the audit; the audit writes the
  count file the exporter would serve.
- The alert rule files (`packages/pg-gwm/alerting/rules.yaml`) and the dashboard are still registered by
  the machine that runs Prometheus and Grafana; this record does not change that.
- The ccpool handler still installs the `pg-gwm` binary on its own when a role uses worktree isolation,
  so the binary can exist on a host where this flag is off.
- A darwin host that sets the flag without importing the launchd registry now fails to build until it
  imports it or sets the two opt-outs.
