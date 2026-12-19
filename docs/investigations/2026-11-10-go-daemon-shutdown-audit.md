# Go daemon shutdown audit (2026-11-10)

Audit of every Go process that handles signals or runs under launchd, against the "Shutdown
requirements" (S1 to S8) and the module `ExitTimeOut` rule in `docs/go-daemons.md` of the
`nix-repo-base` repository. Point-in-time snapshot; paths are relative to each package or module
root and line numbers refer to the code as read on 2026-11-10.

## Method

- Every `signal.Notify` / `signal.NotifyContext` call site in the workspace Go code was listed,
  and every launchd registration (`launchdServices.userAgents.*`, `launchd.daemons.*`) in the
  workspace nix modules was read.
- The module rule: no module except the `pg-router` one sets `serviceConfig.ExitTimeOut`
  (`rg ExitTimeOut` over all workspace `*.nix` finds only `darwin/modules/pg-router/default.nix:196`
  and its flake assertion). Every other daemon therefore runs with launchd's default (5 s, as
  recorded in the comment at `darwin/modules/pg-router/default.nix:167-175`).
- "Fails margin" means the worst-case shutdown the code allows is at or above the 5 s default, so
  launchd can SIGKILL a daemon that is still shutting down.

## Findings

| Daemon | Repo and path | Conforms | Failing rule, evidence | Fix lands in |
| ----------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------- | ----------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------ | ---- |
| pg-router | nix-agent-support `packages/pg-router` | partly | ExitTimeOut 60 (`darwin/modules/pg-router/default.nix:196`), drain 20 s (`cmd/pg-router/run.go:94`), inFlight tail 5 s (`run.go:67`), session sweep allowance 30 s: the module rule holds. S5 fails: no overall deadline watchdog that logs in-flight work and exits non-zero (`runLongRunningBody`, `run.go:1740+`, ends in plain deferred cleanups; `preShutdownAll` runs on `context.Background()`). S7 fails: no `shutdown_*` log events anywhere in `packages/pg-router` | nix-agent-support |
| pg-connector-github | nix-agent-support `packages/pg-connector/cmd/pg-connector-github` | no | Module rule: no ExitTimeOut (`home/programs/pg-connector/default.nix:1331-1352`). S5: the drain runs two sequential 30 s bounds, handlers then hooks (`pkg/connectord/proc/proc.go:53`, `:331-343`), so worst case is 60 s, above the cap, and there is no hard-exit watchdog. S7: events are named `drain_*`, not `shutdown_*`. Lock is released last (`proc.go` `releaseLocked`): S4 holds | nix-agent-support |
| pg-connector-issue-jira | same package, `cmd/pg-connector-issue-jira` | no | Same shared `proc` package and same module gap (`home/programs/pg-connector/default.nix:1359-1380`) | nix-agent-support |
| pg-keep-awake keeper | nix-agent-support `packages/pg-keep-awake` | no | Module rule: no ExitTimeOut (`home/programs/pg-keep-awake/default.nix:271-300`). Shutdown is a sweep (lock wait up to `lease.LockTimeout` 2 s, `internal/lease/lock.go:14`) plus a 3 s emitter flush (`internal/keeper/keeper.go:25`, `:248-257`), about 5 s worst case plus a tick already in flight (`Tick` takes no context, `keeper.go:233`): at the 5 s default. Keeper lock is released last (`cmd/pg-keep-awake/keeper.go:44`) | nix-agent-support |
| pg-claude-code-recorder | nix-agent-support `packages/pg-claude-code-recorder` | in progress | Code side landed (`internal/shutdown/shutdown.go`, 8 s watchdog, `shutdown_*` events). The module sets no ExitTimeOut yet (`rg ExitTimeOut home/programs/pg-claude-code-recorder` is empty); the recorder plan sets it to 15 | covered by the recorder plan |
| pg-checkout-pool serve | nix-agent-support `packages/pg-checkout-pool` | no | Stateless exporter, but it handles the signal and bounds `http.Server.Shutdown` at 5 s (`cmd/pg-checkout-pool/serve.go:82`), equal to the default; no ExitTimeOut (`darwin/modules/pg-checkout-pool-exporter/default.nix:85`) | nix-agent-support |
| pg-task-focus | nix-agent-support `packages/pg-task-focus` | no | `shutdown()` is HTTP shutdown 5 s then store close then telemetry flush 3 s (`internal/daemon/run.go:173-194`): about 8 s worst case against the 5 s default; no ExitTimeOut (`home/programs/pg-task-focus/default.nix:326`) | nix-agent-support |
| pg-desk serve | nix-agent-support `packages/pg-desk` | no | `shutdownGrace` 5 s (`cmd/pg-desk/serve.go:24`) is used twice, for `srv.Shutdown` (`:205`) and again for telemetry (`:161`): up to 10 s; no ExitTimeOut (`darwin/modules/pg-desk-serve/default.nix:206`) | nix-agent-support |
| beads-exporter | nix-agent-support `packages/beads-exporter` | no | `srv.Shutdown` bounded 5 s (`cmd/beads-exporter/main.go:158-160`) then three unbounded `<-done` waits (`:161-163`) on loops that run `bd` children (child kill depends on `WaitDelay`, `internal/bd/runner.go:49`); no ExitTimeOut (`darwin/modules/beads-exporter/default.nix:193`) | nix-agent-support |
| pa-monitor daemon | nix-agent-support `packages/pa-monitor` | no | S5/S2: `opts.Emitter.Shutdown(context.Background())` is unbounded (`internal/daemon/lifecycle.go:357`); no ExitTimeOut (`home/programs/pa-monitor/default.nix:315`); no hard-exit watchdog | nix-agent-support |
| pg-router-disk-watchdog | nix-agent-support `packages/pg-router-disk-watchdog` | n/a | Not a daemon: a one-shot role the router launches on a timer. It installs no signal handler and each `pg-router` call is bounded by `--exec-timeout` (`cmd/pg-router-disk-watchdog/main.go:79`, `watchdog.go:199-205`) | none |
| pg-review-router-adapter | nix-agent-support `packages/pg-review-router-adapter` | n/a | Router handler child, not under launchd (`cmd/pg-review-router-adapter/main.go:29`) | none |
| pg-router-ccpool-handler register | nix-agent-support `packages/pg-router-handlers` | n/a | One-shot `register` (`keepAlive = false`), exits immediately | none |
| grafana-notifier | nix-support-apps `packages/grafana-notifier` | no | Shutdown bounded at 10 s (`cmd/grafana-notifier/launcher.go:22`, `main.go:93-98`); no ExitTimeOut (`darwin/modules/observability/notifier.nix:97`): above the 5 s default | nix-support-apps |
| docker-state-exporter | nix-support-apps `packages/docker-state-exporter` | no | `shutdownTimeout` 5 s (`cmd/docker-state-exporter/main.go:51`, `:218`), equal to the default; no ExitTimeOut (`darwin/modules/observability/docker-state.nix:271`) | nix-support-apps |
| pg-osx-notifier | nix-support-apps `packages/pg-osx-notifier` | no | `DefaultShutdownTimeout` 5 s (`internal/daemon/daemon.go:28`, used `:123-168`), equal to the default; no ExitTimeOut (`darwin/modules/pg-osx-notifier/default.nix:63`). Socket removed after the wait: stale socket is handled at start | nix-support-apps |
| host-activity serve (and analyze) | nix-support-apps `packages/host-activity` | no | S1/S2/S5: `defer sup.Wait()` waits for every collector with no bound (`cmd/host-activity/serve.go:99-100`; `internal/collect/supervisor.go:220`); no ExitTimeOut (`darwin/modules/observability/host-activity.nix:1046`). The `analyze` subcommand also handles signals (`cmd/host-activity/action.go:128`) and was not found to have an unbounded wait | nix-support-apps |
| pg-osx-bridge-api | nix-support-apps `packages/pg-osx-bridge-api` | yes | `Serve` returns as soon as the context ends and does not wait for handlers (`internal/socketserver/server.go:327-346`); holds no lock; stale socket replaced at start (`cmd/pg-osx-bridge-api/main.go:312-320`). Shutdown is milliseconds, so the 5 s default has margin | none |
| display-class | nix-support-apps `packages/display-class` | yes | The watch loop selects on the context (`internal/displayclass/watcher.go:111-114`), the main run loop is stopped when the watcher returns (`cmd/display-class/main.go:164-167`), the only children are `pgrep`/`open` run with `exec.CommandContext` (`internal/swiftbar/refresher.go:71`). No lock; shutdown is milliseconds | none |
| launchd-health-exporter, git-repo-exporter, mysql-probe-exporter, fsmonitor-daemon-exporter, chrome-tabs-exporter | nix-support-apps `packages/<name>` | yes | None registers a signal handler (no hit in the `signal.Notify                                                                                                                                                                                                                                                                                                                                                                                                                 | NotifyContext`search), hold no lock, and exit on default SIGTERM: the stateless-exporter clause of`docs/go-daemons.md` applies | none |
| codeburn, ollama | nix-agent-support `darwin/modules` | n/a | Not Go daemons | none |
| pn, pg-nix-log-wrapped, pg-go-mutate-tui | nix-repo-base | n/a | CLIs that handle signals for their own children; not launchd daemons | none |

The other workspace repositories contain no Go signal handler
and no Go daemon of their own.

## Corrections to the pre-triage hint

- pg-connector github and issue-jira do not conform: no `ExitTimeOut`, and the drain can take 60 s.
- pg-keep-awake does not conform: no `ExitTimeOut`, and shutdown sits at the default.
- pg-router conforms on `ExitTimeOut` only; S5 (deadline watchdog) and S7 (shutdown events) are
  absent.
- pg-task-focus and pg-desk are worse than "equal to the default": about 8 s and 10 s.
- pg-osx-notifier needs a fix (5 s, equal to the default); pg-osx-bridge-api, display-class do not.
- pg-router-disk-watchdog is not a daemon.
- The five stateless exporters conform; no shared fix is needed.

## Suggested common change

For the daemons whose only gap is the margin, set `serviceConfig.ExitTimeOut = 15` in the module
(the same value the recorder plan uses; deadline plus 7 s stays under the 60 s cap). Daemons with
an unbounded wait (pa-monitor, host-activity, beads-exporter) first need that wait bounded.
