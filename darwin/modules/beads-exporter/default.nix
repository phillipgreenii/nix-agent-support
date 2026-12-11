{
  config,
  lib,
  pkgs,
  ...
}:
let
  cfg = config.phillipgreenii.services.beads-exporter;
  obs = config.phillipgreenii.observability;

  # XDG_STATE_HOME default for macOS user agents, matching every other
  # generic services.* launchd module in this repo (pg-desk-serve, pg-router).
  primaryUser = config.system.primaryUser or null;
  homeDir = if primaryUser != null then "/Users/${primaryUser}" else "/tmp/beads-exporter";
  stateHome = "${homeDir}/.local/state";
  stateDir = "${stateHome}/beads-exporter";

  # The binary's stdout is JSON lines (slog), so the stdout file is named
  # *.jsonl: the logSources entry below keeps its default glob
  # ${XDG_STATE_HOME}/beads-exporter/*.jsonl, which matches this file and not
  # its rotated archive (.1) or the stderr file.
  stdoutLog = "${stateDir}/beads-exporter.jsonl";
  stderrLog = "${stateDir}/launchd-stderr.log";

  # The queue definitions are read at eval time from the committed mirror, never
  # from a runtime plugin cache.
  queues = builtins.fromJSON (builtins.readFile ../../../claude-marketplace/pb/queues.json);

  # PATH of every bd child: bash and coreutils only. git is deliberately absent.
  childPath = lib.makeBinPath [
    pkgs.bash
    pkgs.coreutils
  ];

  # Every bd child runs in the Background scheduling band (priority 4) through
  # taskpolicy, while the exporter itself runs at the standard priority: a
  # Background HTTP handler is starved under host CPU saturation and misses the
  # pg-router sensor's 5 s scrape timeout. The children inherit the band, so the
  # deliberate low load posture for bd work is kept. /usr/sbin/taskpolicy ships
  # with macOS.
  bdWrapper = pkgs.writeShellScript "beads-exporter-bd" ''
    exec /usr/sbin/taskpolicy -b ${cfg.bdPackage}/bin/bd "$@"
  '';

  configJson = pkgs.writeText "beads-exporter-config-unchecked.json" (
    builtins.toJSON {
      bdPath = "${bdWrapper}";
      inherit childPath;
      beadsDirs = lib.mapAttrs (_: db: db.beadsDir) cfg.dbs;
      inherit (cfg)
        port
        pollIntervalSeconds
        strandedIntervalSeconds
        staleClaimHours
        commandTimeoutSeconds
        downAfterConsecutiveFailures
        labelCap
        ;
      inherit queues;
    }
  );

  # Validated at build time, so a malformed configuration fails the build and
  # never reaches launchd. The wrapper references this file, so a config-only
  # change changes the wrapper and restarts the agent.
  configFile =
    pkgs.runCommand "beads-exporter-config.json"
      {
        nativeBuildInputs = [ cfg.package ];
      }
      ''
        beads-exporter -check-config ${configJson}
        cp ${configJson} "$out"
      '';

  gate = cfg.enable && (obs.enable or false) && cfg.dbs != { };
in
{
  options.phillipgreenii.services.beads-exporter = {
    enable = lib.mkEnableOption "the beads-exporter Prometheus exporter as a launchd user agent";

    package = lib.mkPackageOption pkgs "beads-exporter" { };

    bdPackage = lib.mkOption {
      type = lib.types.package;
      description = ''
        The bd package the exporter runs, by absolute path. There is no default:
        this MUST be the machine's own wrapped bd, because an unwrapped bd would
        not see the machine's configuration.
      '';
    };

    dbs = lib.mkOption {
      type = lib.types.attrsOf (
        lib.types.submodule {
          options.beadsDir = lib.mkOption {
            type = lib.types.strMatching "^/.*";
            description = "Absolute path of the database's .beads directory.";
          };
        }
      );
      default = { };
      description = ''
        The bead databases to export, keyed by database name (the `db` label
        value). The module is inert while this is empty.
      '';
    };

    port = lib.mkOption {
      type = lib.types.port;
      default = 9146;
      description = ''
        Loopback listen port of the metrics endpoint. The default is the
        port reserved for this exporter in the shared port ledger; this repo
        cannot read that ledger, so the value is a literal here.
      '';
    };

    pollIntervalSeconds = lib.mkOption {
      type = lib.types.ints.positive;
      default = 120;
      description = "Period of the main collection pass.";
    };

    strandedIntervalSeconds = lib.mkOption {
      type = lib.types.ints.positive;
      default = 600;
      description = "Period of the throughput and stranded-claim passes.";
    };

    staleClaimHours = lib.mkOption {
      type = lib.types.ints.positive;
      default = 12;
      description = ''
        Age after which a claim counts as stranded: a claimed bead (open,
        in_progress or hooked, with an assignee) whose bd `updated_at` is
        older than this many hours, whoever the assignee is. A `bd comment`
        does not move `updated_at`, so comments do not count as updates.
      '';
    };

    commandTimeoutSeconds = lib.mkOption {
      type = lib.types.ints.positive;
      default = 90;
      description = ''
        Bound on each bd call. A healthy call takes well under a second, so
        the bound only has to tell a hang from a call slowed by host CPU
        saturation, which has stretched a whole pass past 70 s. This bounds each
        try: a call that times out is tried once more, so one failed call takes
        up to twice this before the pass fails.
      '';
    };

    downAfterConsecutiveFailures = lib.mkOption {
      type = lib.types.ints.positive;
      default = 2;
      description = ''
        How many consecutive failed main collection passes (per database) it
        takes before `beads_exporter_up{db}` goes to 0; a success resets the
        count. With the default of 2, one isolated failed pass (for example a
        single timeout while the host is stalled) still counts in
        `beads_exporter_collect_errors_total` and drops that pass's series,
        but leaves `up` at 1 and does not page. Set to 1 for the old
        behaviour, where any failed pass is down. This is separate from the
        retry-once of a timed-out bd call, which is unchanged.
      '';
    };

    labelCap = lib.mkOption {
      type = lib.types.ints.positive;
      default = 500;
      description = "How many bead labels get their own series; the rest are counted together.";
    };

    pprof.enable = lib.mkOption {
      type = lib.types.bool;
      default = true;
      description = ''
        Expose Go's runtime profiler (`net/http/pprof`) for the exporter on a
        mode-0600 unix socket at `$XDG_STATE_HOME/beads-exporter/pprof.sock`
        (the module writes the resolved absolute path into the launchd agent's
        `BEADS_EXPORTER_PPROF_ADDR`). When `false` the variable is absent and
        the exporter opens no profiling listener. Capture recipe:
        `docs/go-daemon-profiling-runbook.md` in `phillipg-nix-repo-base`.
      '';
    };

    internal.configFile = lib.mkOption {
      type = lib.types.path;
      internal = true;
      readOnly = true;
      default = configFile;
      defaultText = lib.literalMD "the rendered, build-time-validated configuration file";
      description = ''
        The rendered configuration file in the store. Read-only; the machine
        wiring runs the exporter's -check-config on it.
      '';
    };
  };

  config = lib.mkIf gate {
    phillipgreenii = {
      system.launchdServices.userAgents.beads-exporter = {
        label = "com.phillipg.beads-exporter";
        # The environment is explicit and complete: the exporter re-asserts the
        # same values on every bd child (defence in depth), and nothing is
        # inherited from launchd's bare default environment.
        script = ''
          export HOME=${lib.escapeShellArg homeDir}
          export PATH=${lib.escapeShellArg childPath}
          export BD_JSON_ENVELOPE=1
          export BEADS_DOLT_AUTO_START=0
          export BD_BACKUP_ENABLED=0
          mkdir -p ${lib.escapeShellArg stateDir}
          exec ${cfg.package}/bin/beads-exporter -config ${cfg.internal.configFile}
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
          # Standard, not Background: the exporter answers the pg-router
          # sensor's scrape and must not be starved by host CPU load. Only its
          # bd children are deprioritised (see bdWrapper).
          ProcessType = "Standard";
          # serve bounds the HTTP drain at 5 s and the pass-loop join at 5 s
          # (cmd/beads-exporter/main.go), about 10 s in all, and launchd's
          # default ExitTimeOut is 5 s. Keep this above that, under the 60 s cap.
          ExitTimeOut = 15;
          StandardOutPath = stdoutLog;
          StandardErrorPath = stderrLog;
        }
        # Profiling endpoint (github.com/phillipgreenii/x/pprofserver): a 0600
        # unix socket under the exporter's own state dir (created by the script
        # above), so no port is allocated or exposed. launchd does not expand
        # $XDG_STATE_HOME in EnvironmentVariables, so the resolved stateDir is
        # written out. Absent when pprof.enable is false. Capture recipe:
        # docs/go-daemon-profiling-runbook.md in phillipg-nix-repo-base.
        // lib.optionalAttrs cfg.pprof.enable {
          EnvironmentVariables.BEADS_EXPORTER_PPROF_ADDR = "${stateDir}/pprof.sock";
        };
      };

      observability = {
        logSources.beads-exporter = {
          format = "jsonl";
        };

        metricsTargets.beads-exporter = {
          inherit (cfg) port;
          scrapeInterval = "60s";
        };

        dashboardProviders.beads-exporter = {
          folder = "Claude Agents";
          dashboards = [ ../../../packages/beads-exporter/grafana/beads.json ];
        };

        # The rules are native Prometheus rules; Grafana keeps only the deleteRules file that removes the
        # rules it provisioned before the port.
        alertRuleFiles = [ ../../../packages/beads-exporter/grafana/alerting/alerts-delete.yaml ];
        prometheusRuleFiles = [ ../../../packages/beads-exporter/alerting/rules.yaml ];
        alertRunbookDirs.beads-exporter = ../../../packages/beads-exporter/alerting/runbooks;
      };
    };
  };
}
