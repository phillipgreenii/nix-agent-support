{
  config,
  lib,
  pkgs,
  ...
}:
let
  cfg = config.phillipgreenii.services.pg-gwm-exporter;
  obs = config.phillipgreenii.observability;

  # XDG_STATE_HOME default for macOS user agents, matching every other
  # generic services.* launchd module in this repo (beads-exporter, pg-router).
  primaryUser = config.system.primaryUser or null;
  homeDir = if primaryUser != null then "/Users/${primaryUser}" else "/tmp/pg-gwm-exporter";
  stateHome = "${homeDir}/.local/state";
  stateDir = "${stateHome}/pg-gwm-exporter";

  # The binary logs plain lines on stderr (and prints nothing on stdout), so
  # both launchd streams are kept as plain log files, rotated by manageLogs.
  stdoutLog = "${stateDir}/launchd-stdout.log";
  stderrLog = "${stateDir}/launchd-stderr.log";

  # The exporter follows the one flag, phillipgreenii.programs.pg-gwm.enable, of any
  # home-manager user (the same aggregation as darwin/modules/pg-task-focus); `or false`
  # because a user may not import the pg-gwm module at all. Read here in the body's let,
  # not in an option default, so the option tree never depends on home-manager's.
  hmUsers = config.home-manager.users or { };
  anyUserEnabled = lib.any (u: u.phillipgreenii.programs.pg-gwm.enable or false) (
    lib.attrValues hmUsers
  );
  wanted = cfg.enable || (cfg.followHomeFlag && anyUserEnabled);

  gate = wanted && (obs.enable or false);
in
{
  options.phillipgreenii.services.pg-gwm-exporter = {
    enable = lib.mkEnableOption "the pg-gwm Prometheus exporter (pg-gwm serve) as a launchd user agent";

    followHomeFlag = lib.mkOption {
      type = lib.types.bool;
      default = true;
      description = ''
        Run the exporter whenever some home-manager user sets
        `phillipgreenii.programs.pg-gwm.enable`, so that flag is the only switch for
        pg-gwm. Set to `false` to run the exporter only when `enable` is set here.
        Either way the exporter also needs `phillipgreenii.observability.enable`.
        The agent runs as the primary user (`system.primaryUser`), so that user is
        the one that should enable pg-gwm.
      '';
    };

    package = lib.mkPackageOption pkgs "pg-gwm" { };

    port = lib.mkOption {
      type = lib.types.port;
      default = 9148;
      description = ''
        Loopback listen port of the metrics endpoint. The default is the
        port reserved for this exporter in the shared port ledger; this repo
        cannot read that ledger, so the value is a literal here.
      '';
    };

    pprof.enable = lib.mkOption {
      type = lib.types.bool;
      default = true;
      description = ''
        Expose Go's runtime profiler (`net/http/pprof`) for the exporter on a
        mode-0600 unix socket at `$XDG_STATE_HOME/pg-gwm-exporter/pprof.sock`
        (the module writes the resolved absolute path into the launchd agent's
        `PG_GWM_PPROF_ADDR`). On by default (the Go daemon guide requires it): when `false` the
        variable is absent and the exporter opens no profiling listener. The
        endpoint is a unix socket only, so no
        port is allocated, so the port ledger is not involved. Capture recipe:
        `docs/go-daemon-profiling-runbook.md` in `phillipg-nix-repo-base`.
      '';
    };
  };

  config = lib.mkMerge [
    # A user enabled pg-gwm but the observability stack is off: say so instead of silently
    # running no exporter (and so no pg-gwm-reaper-stale signal).
    {
      warnings =
        lib.optional (wanted && !(obs.enable or false))
          "pg-gwm is enabled but phillipgreenii.observability.enable is false, so the pg-gwm metrics exporter is not running.";
    }
    (lib.mkIf gate {
      phillipgreenii = {
        system.launchdServices.userAgents.pg-gwm-exporter = {
          label = "com.phillipg.pg-gwm-exporter";
          # The environment is explicit: nothing is inherited from launchd's bare
          # default environment. The listener is loopback only (the command
          # refuses any other address).
          script = ''
            export HOME=${lib.escapeShellArg homeDir}
            export XDG_STATE_HOME=${lib.escapeShellArg stateHome}
            export XDG_CONFIG_HOME=${lib.escapeShellArg "${homeDir}/.config"}
            mkdir -p ${lib.escapeShellArg stateDir}
            exec ${cfg.package}/bin/pg-gwm serve \
              --addr 127.0.0.1:${toString cfg.port}
          '';
          runAtLoad = true;
          keepAlive = true;
          manageLogs = {
            enable = true;
            files = [
              stdoutLog
              stderrLog
            ];
          };
          serviceConfig = {
            ProcessType = "Standard";
            # serve bounds the http Shutdown at 5 s (cmd/pg-gwm/serve.go)
            # and launchd's default ExitTimeOut is also 5 s, so launchd could
            # SIGKILL mid-drain. Keep this above that bound, under the 60 s cap.
            ExitTimeOut = 15;
            StandardOutPath = stdoutLog;
            StandardErrorPath = stderrLog;
          }
          # Profiling endpoint (github.com/phillipgreenii/x/pprofserver): a 0600
          # unix socket under the exporter's own state dir (created by the script
          # above). launchd does not expand $XDG_STATE_HOME in
          # EnvironmentVariables, so the resolved stateDir is written out.
          // lib.optionalAttrs cfg.pprof.enable {
            EnvironmentVariables.PG_GWM_PPROF_ADDR = "${stateDir}/pprof.sock";
          };
        };

        observability = {
          # The binary logs plain text (not the jsonl contract), so the launchd
          # stdout and stderr files are a raw source; the registry requires an entry
          # for every launchd service with log collection on.
          logSources.pg-gwm-exporter = {
            path = "${stateDir}/launchd-*.log";
            format = "raw";
          };

          # Working signal (nix-support-apps ADR 0041, option a): the
          # pg-gwm-exporter-down rule in the pg-gwm alert file watches
          # up{job="pg-gwm"}; the job name is the attribute name below.
          # That file, the dashboard and the probe registration of its uids are
          # wired by the machine (the rule files are not added here, so a machine
          # that registers them keeps one copy).
          metricsTargets.pg-gwm = {
            inherit (cfg) port;
            scrapeInterval = "60s";
            servedBy = "pg-gwm-exporter";
          };

          # The pg-gwm dashboard's "Current leases" table reads serve's GET /leases
          # (JSON, same loopback port) through this Infinity datasource; its panel
          # uses a relative URL, so the port lives only here. The registry option
          # is declared by nix-support-apps' observability module.
          infinityDatasources.pg-gwm-infinity = {
            inherit (cfg) port;
          };
        };
      };
    })
  ];
}
