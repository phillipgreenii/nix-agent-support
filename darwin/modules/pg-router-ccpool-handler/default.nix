{
  config,
  lib,
  pkgs,
  ...
}:
let
  # Read pg-router-ccpool-handler.daemon.enable across all HM users; the
  # LaunchAgent gets registered once at system scope when any user opted in
  # -- mirrors darwin/modules/pg-router's own hmUsers pattern (which in turn
  # mirrors pa-monitor's). Exactly one daemon-enabled user's config drives
  # the single LaunchAgent instance (scoped to ENABLED users only:
  # socket/id have no default, so reading them off a daemon-DISABLED user
  # would throw "used but not defined"). `periodicDrain` has no darwin-side
  # equivalent yet, matching darwin/modules/pg-router's own precedent
  # ("periodicDrain has no darwin-side equivalent yet -- a darwin deployment
  # that wants the timer-driven form still needs its own launchd timer
  # wiring, or should use daemon instead").
  hmUsers = config.home-manager.users or { };
  daemonUsers = lib.filter (
    u: u.phillipgreenii.programs.pg-router-ccpool-handler.daemon.enable or false
  ) (lib.attrValues hmUsers);
  daemonEnabledByAnyUser = daemonUsers != [ ];
  handlerEnabledByAnyUser =
    lib.filter (u: u.phillipgreenii.programs.pg-router-ccpool-handler.enable or false) (
      lib.attrValues hmUsers
    ) != [ ];
  daemonCfg =
    if daemonEnabledByAnyUser then
      (lib.head daemonUsers).phillipgreenii.programs.pg-router-ccpool-handler.daemon
    else
      null;

  # poolMetrics (bead pg2-mr0sl): the ONE HM option group in this module
  # that gets a REAL darwin mirror (unlike periodicDrain/daemon's own
  # freeform systemd-string intervals, "no darwin-side equivalent yet")
  # because `intervalSeconds` is a plain integer -- see that HM option's
  # own doc comment for why. `script` is the SAME rendered
  # mkPoolMetricsScript derivation the HM module's own systemd timer runs
  # (re-exposed via the HM module's own readOnly `poolMetrics.script`
  # output),
  # so darwin never re-derives the `--pool <name>=<dir>` argv independently.
  poolMetricsUsers = lib.filter (
    u: u.phillipgreenii.programs.pg-router-ccpool-handler.poolMetrics.enable or false
  ) (lib.attrValues hmUsers);
  poolMetricsEnabledByAnyUser = poolMetricsUsers != [ ];
  poolMetricsCfg =
    if poolMetricsEnabledByAnyUser then
      (lib.head poolMetricsUsers).phillipgreenii.programs.pg-router-ccpool-handler.poolMetrics
    else
      null;

  # janitor (bead pg2-fx5x0l.4, INV-CCH-41): the scheduled housekeeping run,
  # mirrored from the HM `janitor` group exactly as poolMetrics is (plain
  # integer `intervalSeconds`, the SAME rendered script re-exposed as
  # `janitor.script`). Darwin only: the operator ruled no Linux support for the
  # handler (2026-10-30), so the HM module renders no systemd timer for it.
  janitorUsers = lib.filter (
    u: u.phillipgreenii.programs.pg-router-ccpool-handler.janitor.enable or false
  ) (lib.attrValues hmUsers);
  janitorEnabledByAnyUser = janitorUsers != [ ];
  janitorCfg =
    if janitorEnabledByAnyUser then
      (lib.head janitorUsers).phillipgreenii.programs.pg-router-ccpool-handler.janitor
    else
      null;

  pkg = pkgs.pg-router-ccpool-handler;

  # XDG_STATE_HOME default for macOS user agents. The launchdServices helper
  # plist runs under the primary user, so resolve via system.primaryUser --
  # same rationale as darwin/modules/pg-router's own stateHome.
  primaryUser = config.system.primaryUser or null;
  stateHome =
    if primaryUser != null then
      "/Users/${primaryUser}/.local/state"
    else
      "/tmp/pg-router-ccpool-handler";

  # The primary user's nix-darwin/home-manager profile bin dir (bug
  # pg2-se8rv), mirroring darwin/modules/pg-router/default.nix's own
  # `hmProfileBin` precedent (bead pg2-gt3ju) exactly: a launchd UserAgent's
  # process starts from launchd's own bare default PATH
  # (`/usr/bin:/bin:/usr/sbin:/sbin`), which never includes this profile --
  # unlike an interactive login shell, which always has it. The poolMetrics
  # LaunchAgent below runs `mkPoolMetricsScript`
  # (home/programs/pg-router-ccpool-handler/default.nix), which shells out
  # to bare `ccpool`/`bd`/`git`; without this on PATH every run fails with
  # "executable file not found in $PATH" (confirmed live, 36/36 runs).
  hmProfileBin = if primaryUser != null then "/etc/profiles/per-user/${primaryUser}/bin" else null;

  # phillipgreenii.observability is declared at darwin/system scope in
  # phillipgreenii-nix-support-apps; this repo does not declare that flake as
  # an input, so the option only exists once a consuming machine flake
  # imports both -- same defensive pattern as darwin/modules/pa-monitor's/
  # pg-router's own `obs` binding.
  obs = config.phillipgreenii.observability;

  # OTel emitter env for the pool-metrics LaunchAgent (bead pg2-om899.6),
  # mirroring darwin/modules/ccpool's own pattern: the pool-capacity
  # subcommand execs `ccpool capacity --emit-metrics` (inherits this env) so
  # ccpool pushes the ccpool_pool_capacity OTLP gauge. serviceName "ccpool"
  # because the emitting process is ccpool. `obs ? mkEmitterEnv` guards a
  # narrower eval fixture / a machine without the observability stack.
  emitterEnv =
    if obs ? mkEmitterEnv then
      obs.mkEmitterEnv {
        serviceName = "ccpool";
        protocol = "grpc";
      }
    else
      { };
in
{
  config = lib.mkMerge [
    (lib.mkIf daemonEnabledByAnyUser {
      # LaunchAgent registration via the canonical helper (ADR 0049, amended by
      # 0051), mirroring darwin/modules/pg-router/default.nix's own daemon
      # LaunchAgent (precedents: pa-monitor, codeburn, ccpool, pg-ccaudit,
      # pg-router): the HM systemd.user.services daemon unit alone is a darwin
      # no-op (darwin has no systemd), so this module's own daemon submodule
      # needs its own LaunchAgent to actually run there (Task 5.12; ADR 0065's
      # "Operator surface" section).
      phillipgreenii.system.launchdServices.userAgents.pg-router-ccpool-handler-daemon = {
        label = "com.phillipg.pg-router-ccpool-handler-daemon";
        script = ''
          exec ${pkg}/bin/pg-router-handler-ccpool register \
            --socket ${lib.escapeShellArg daemonCfg.socket} \
            --id ${lib.escapeShellArg daemonCfg.id} \
            --self ${lib.escapeShellArg daemonCfg.self} \
            ${lib.optionalString (daemonCfg.token != null) "--token ${lib.escapeShellArg daemonCfg.token}"}
        '';
        runAtLoad = true;
        # keepAlive = false (unlike pg-router's own daemon LaunchAgent, which
        # uses keepAlive = true for its genuinely long-running `run`): `register`
        # is a one-shot request/reply that exits 0 on success, so relaunching it
        # on every clean exit would just spam re-registrations. runAtLoad above
        # still re-announces this participant on every login/boot.
        keepAlive = false;
        # healthCheck = false (bug pg2-c6l6g; matches -pool-metrics below):
        # confirmed by reading register.go's runRegister -- it dials the core
        # socket, sends one register request, relays the single reply, and
        # returns, so the process exits almost immediately after registering.
        # A one-shot that exits right after runAtLoad never sustains
        # state = running, which is what the post-activation health check
        # polls for; without this it can make darwin-rebuild switch fail that
        # poll for a daemon that is actually behaving correctly.
        healthCheck = false;
        serviceConfig = {
          StandardErrorPath = "${stateHome}/pg-router-ccpool-handler/launchd-stderr.log";
          StandardOutPath = "${stateHome}/pg-router-ccpool-handler/launchd-stdout.log";
        };
      };
    })
    # pg2-fdtvv: this binary has no OTel/JSONL logging -- cmd/pg-router-
    # ccpool-handler's register/preShutdown/reconcile/query/dispatch paths
    # log via bare `log/slog` calls (slog.Info/slog.Warn) with no custom
    # handler installed, so Go's default text handler writes plain
    # `key=value` lines to stderr, captured by the -daemon userAgent's own
    # StandardErrorPath above. format = "raw": plain text, not the ADR 0038
    # JSONL contract. Guarded on obs.enable so it is a no-op on machines
    # without the stack (phillipgreenii.observability.logSources is declared
    # at darwin/system scope in phillipgreenii-nix-support-apps).
    (lib.mkIf (daemonEnabledByAnyUser && (obs.enable or false)) {
      phillipgreenii.observability.logSources.pg-router-ccpool-handler-daemon = {
        path = "${stateHome}/pg-router-ccpool-handler/launchd-*.log";
        format = "raw";
      };
    })
    # The handler's own event log (bead pg2-vsepbz): dispatch_start records the
    # launched model and effort (INV-CCH-40). Guarded on the handler's HM
    # `enable` (the deployment never sets the handler's own daemon.enable) and
    # obs.enable. errorAlert is off: dispatch_result lines are level "error" by
    # design, so the generic error alert would fire on every failed dispatch.
    (lib.mkIf (handlerEnabledByAnyUser && (obs.enable or false)) {
      #
      # The Claude Code login expired rule reads that log stream. It is a native Loki rule (its own file
      # next to the router's Prometheus rules); Grafana keeps only the deleteRules file that removes the
      # rule it provisioned before the port. The runbook key is the router's, set to the same path as in
      # darwin/modules/pg-router.
      phillipgreenii.observability = {
        logSources.pg-router-ccpool-handler-events = {
          path = "${stateHome}/pg-router-ccpool-handler/events.jsonl";
          format = "jsonl";
          errorAlert.enable = false;
        };
        alertRuleFiles = [
          ../../../packages/pg-router/grafana/alerting/claude-login-alerts-delete.yaml
        ];
        lokiRuleFiles = [
          ../../../packages/pg-router/alerting/loki-rules.yaml
        ];
        alertRunbookDirs.pg-router = ../../../packages/pg-router/alerting/runbooks;
      };
    })
    (lib.mkIf poolMetricsEnabledByAnyUser {
      # poolMetrics LaunchAgent (bead pg2-mr0sl): the periodic pool-capacity
      # pass, via the SAME canonical helper the daemon LaunchAgent above
      # uses. `script` runs the HM module's own rendered
      # `poolMetrics.script` derivation directly (no argv to reconstruct
      # here) -- keepAlive = false + StartInterval, the SAME
      # "periodic short task, not a long-running daemon" shape
      # darwin/modules/pg-ccaudit's own sweep agent already established
      # (see that module's own doc comment for the keepAlive=false
      # rationale: launchd would otherwise treat every clean exit as a
      # crash to respawn).
      phillipgreenii.system.launchdServices.userAgents.pg-router-ccpool-handler-pool-metrics = {
        label = "com.phillipg.pg-router-ccpool-handler-pool-metrics";
        script = ''
          ${lib.optionalString (
            hmProfileBin != null
          ) ''export PATH=${lib.escapeShellArg hmProfileBin}:"$PATH"''}
          exec ${poolMetricsCfg.script}
        '';
        runAtLoad = true;
        keepAlive = false;
        healthCheck = false; # a one-shot never reaches state=running (pg-ccaudit precedent)
        serviceConfig = {
          StartInterval = poolMetricsCfg.intervalSeconds;
          EnvironmentVariables = emitterEnv;
          StandardErrorPath = "${stateHome}/pg-router-ccpool-handler/pool-metrics-launchd-stderr.log";
          StandardOutPath = "${stateHome}/pg-router-ccpool-handler/pool-metrics-launchd-stdout.log";
        };
      };
    })
    # pg2-fdtvv: same "no OTel/JSONL logging, default slog to stderr, format
    # = raw" reasoning as the -daemon logSources entry above -- `pool-
    # capacity` now emits over OTLP (pg2-om899.6) and prints nothing on
    # success, so this userAgent's StandardOutPath/StandardErrorPath carry
    # only the subcommand's failure diagnostics -- still this agent's real
    # log signal.
    (lib.mkIf (poolMetricsEnabledByAnyUser && (obs.enable or false)) {
      phillipgreenii.observability.logSources.pg-router-ccpool-handler-pool-metrics = {
        path = "${stateHome}/pg-router-ccpool-handler/pool-metrics-launchd-*.log";
        format = "raw";
      };
    })
    (lib.mkIf janitorEnabledByAnyUser {
      # janitor LaunchAgent (bead pg2-fx5x0l.4): the SAME periodic one-shot shape
      # as -pool-metrics (keepAlive = false, healthCheck = false, StartInterval),
      # run niced: it is background hygiene and the host is often loaded. The
      # script is the HM module's rendered `janitor.script`; hmProfileBin puts
      # `ccpool`/`bd`/`git` on the bare launchd PATH. The janitor is
      # single-flight, so a run that outlives its interval just makes the next
      # one skip.
      phillipgreenii.system.launchdServices.userAgents.pg-router-ccpool-handler-janitor = {
        label = "com.phillipg.pg-router-ccpool-handler-janitor";
        script = ''
          ${lib.optionalString (
            hmProfileBin != null
          ) ''export PATH=${lib.escapeShellArg hmProfileBin}:"$PATH"''}
          exec ${janitorCfg.script}
        '';
        runAtLoad = true;
        keepAlive = false;
        healthCheck = false; # a one-shot never reaches state=running (pg-ccaudit precedent)
        serviceConfig = {
          StartInterval = janitorCfg.intervalSeconds;
          Nice = 10;
          # pg2-e55tqh: the janitor's `ccpool emit-gauge` exports over OTLP from the
          # inherited OTEL_* env and is a silent no-op without it; the helper
          # merges this into its own PG_LAUNCHD_WRAPPER variable, not over it.
          EnvironmentVariables = emitterEnv;
          StandardErrorPath = "${stateHome}/pg-router-ccpool-handler/janitor-launchd-stderr.log";
          StandardOutPath = "${stateHome}/pg-router-ccpool-handler/janitor-launchd-stdout.log";
        };
      };
    })
    # Plain `log/slog` text on stderr, like the -pool-metrics agent: format = "raw".
    (lib.mkIf (janitorEnabledByAnyUser && (obs.enable or false)) {
      phillipgreenii.observability.logSources.pg-router-ccpool-handler-janitor = {
        path = "${stateHome}/pg-router-ccpool-handler/janitor-launchd-*.log";
        format = "raw";
      };
    })
  ];
}
