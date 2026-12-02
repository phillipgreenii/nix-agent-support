{
  config,
  lib,
  pkgs,
  options,
  # Set by the nix-darwin / NixOS home-manager integration; null for a
  # standalone home-manager activation (no system scope to read from).
  osConfig ? null,
  ...
}:

let
  cfg = config.phillipgreenii.programs.pa-monitor;
  tomlFormat = pkgs.formats.toml { };

  # The observability surface is declared at darwin/system scope (in
  # phillipgreenii-nix-support-apps). Read it null-safely from osConfig: absent
  # osConfig (standalone HM), absent `phillipgreenii.observability`, or an
  # observability stack without `mkEmitterEnv` all fall back to "no OTel".
  obs = if osConfig == null then { } else osConfig.phillipgreenii.observability or { };

  # OTel emitter env for the daemon, resolved from the system observability
  # stack. Only the endpoint is carried into config.toml below.
  emitterEnv =
    if obs ? mkEmitterEnv then
      obs.mkEmitterEnv {
        serviceName = "pa-monitor";
        protocol = "grpc";
      }
    else
      { };

  # OTel settings for the shared config file, derived from the same emitterEnv
  # the daemon used to receive via its plist. The ENDPOINT key is present iff
  # obs.enable, so it is the correct gate. We deliberately carry only the
  # endpoint: there is no `protocol` config field (the Go exporters are
  # gRPC-only), OTEL_SERVICE_NAME is set in Go, and no resourceAttrs are passed
  # so OTEL_RESOURCE_ATTRIBUTES is absent.
  otelSettings = lib.optionalAttrs (emitterEnv ? OTEL_EXPORTER_OTLP_ENDPOINT) {
    otel.endpoint = emitterEnv.OTEL_EXPORTER_OTLP_ENDPOINT;
  };

  # Whether the composing flake imports personal's home module, which declares
  # the HM launchdServices registry (cross-platform, ADR 0047). Read from the
  # module `options` arg, NOT from `pkgs`/`config`: both are config-derived, so
  # using them to pick which attribute NAMES this module defines is infinite
  # recursion. A definition of an undeclared option errors even under `mkIf
  # false`, and a linux host may not import personal, so the definition below is
  # only emitted when the option exists; a darwin host that lacks it gets a
  # clear assertion instead of a silent no-op.
  hasLaunchdRegistry = options.phillipgreenii.programs ? launchdServices;
  # Same option-tree probe for the pg-keep-awake HM module, so keepAwake.package
  # follows the keeper's own package when that module is imported.
  hasKeepAwakeModule = options.phillipgreenii.programs ? pg-keep-awake;
  isDarwin = pkgs.stdenv.hostPlatform.isDarwin;

  # True when some module defines the option itself: an option with only its
  # `default` resolves at the mkOptionDefault priority, and `isDefined` is true
  # for that too, so it cannot tell "left alone" from "set".
  explicitlySet = opt: opt.highestPrio < (lib.mkOptionDefault null).priority;

  # SwiftBar menu bar plugin (packages/pa-monitor-swiftbar). The wrapper is a
  # function of this module's config (it bakes in cfg.package and the stale
  # threshold), so it is built here rather than being a fixed overlay attr.
  swiftbarPlugin = import ../../../packages/pa-monitor-swiftbar/plugin.nix { inherit lib pkgs; };
in
{
  options.phillipgreenii.programs.pa-monitor = {
    enable = lib.mkEnableOption "pa-monitor (per-user Claude agents daemon + TUI)";
    package = lib.mkPackageOption pkgs "pa-monitor" { };

    daemon.enable = lib.mkEnableOption ''
      pa-monitor-daemon LaunchAgent — runs the daemon continuously at
      login. Disabled by default; opt in per host.

      On darwin the LaunchAgent is registered right here, in this HM
      module, via `phillipgreenii.programs.launchdServices.userAgents`
      (personal ADR 0055), co-located with the per-user config.toml it
      reads. That registry is provided by phillipgreenii-nix-personal's
      home module, which the composing flake MUST also import. On linux
      the systemd --user unit lives in nixos/modules/pa-monitor, which
      reads this flag across `config.home-manager.users.<u>`.
    '';

    keepAwake.package = lib.mkOption {
      type = lib.types.package;
      default =
        if hasKeepAwakeModule then
          config.phillipgreenii.programs.pg-keep-awake.package
        else
          pkgs.pg-keep-awake;
      defaultText = lib.literalMD "`phillipgreenii.programs.pg-keep-awake.package` when that module is imported, else `pkgs.pg-keep-awake`";
      description = ''
        The pg-keep-awake package whose `bin/pg-keep-awake` the daemon runs to
        acquire and release the keep-awake assertion. Rendered as the
        `keep_awake_bin` config key (an absolute store path, so the lookup never
        depends on the PATH launchd gives the daemon). Only rendered when
        `daemon.enable` is set.
      '';
    };

    caffeinate = {
      batteryHoldPercent = lib.mkOption {
        type = lib.types.ints.between 0 100;
        default = 30;
        description = ''
          DEPRECATED: set `phillipgreenii.programs.pg-keep-awake.battery.holdPct`
          instead. pg-keep-awake now owns the low-battery rule and pa-monitor
          ignores this value; setting it emits a warning but still evaluates.

          Low-battery HOLD threshold for the keep-awake assertion (pa-monitor
          `caffeinate_battery_hold_pct`). While the Mac is on battery power at or
          below this charge, the daemon does NOT start a caffeinate subprocess,
          whatever the caffeinate toggle says, so the Mac can idle-sleep with its
          state intact instead of running the battery down to 1% under agent load
          (the 2026-10-09 and 2026-10-10 host stalls). The normal rule resumes as
          soon as AC returns, or the charge is above this value plus the daemon's
          5-point hysteresis. Set to 0 to disable the rule. Only rendered when
          `daemon.enable` is set; a change takes effect when the daemon restarts.
        '';
      };

      batteryReleasePercent = lib.mkOption {
        type = lib.types.ints.between 0 100;
        default = 20;
        description = ''
          DEPRECATED: set `phillipgreenii.programs.pg-keep-awake.battery.releasePct`
          instead. pg-keep-awake now owns the low-battery rule and pa-monitor
          ignores this value; setting it emits a warning but still evaluates.

          Low-battery RELEASE threshold (pa-monitor
          `caffeinate_battery_release_pct`). While on battery at or below this
          charge, a RUNNING caffeinate subprocess is stopped at the next tick.
          Between this value and `batteryHoldPercent` a running subprocess is
          kept but no new one starts. MUST NOT exceed `batteryHoldPercent`
          (asserted). Set to 0 to never stop a running subprocess.
        '';
      };
    };

    pprof.enable = lib.mkOption {
      type = lib.types.bool;
      default = true;
      description = ''
        Expose the daemon's Go profiling endpoint (net/http/pprof) on a unix
        socket at `$XDG_STATE_HOME/pa-monitor/pprof.sock` (mode 0600, owner
        only; never a TCP port). The launchd agent sets `PA_MONITOR_PPROF_ADDR`
        to that path; with it unset the daemon opens no listener. The listener
        comes from the shared `github.com/phillipgreenii/x/pprofserver` package.
        How to capture a CPU profile or a goroutine dump from that socket is in
        the runbook `docs/go-daemon-profiling-runbook.md` in `nix-repo-base`.
      '';
    };

    swiftbar = {
      enable = lib.mkEnableOption ''
        the pa-monitor SwiftBar menu bar plugin: the current 5-hour usage window,
        the usage-limit countdown, and one-click caffeinate / auto-resume toggles.
        Darwin only. Requires `enable`: the plugin wrapper bakes in
        `''${package}/bin/pa-monitor`. This module only installs the plugin file;
        installing SwiftBar and pointing its PluginDirectory at the same
        directory as `pluginDir` is the composing flake's job
      '';

      package = lib.mkPackageOption pkgs "pa-monitor-swiftbar" { };

      pluginDir = lib.mkOption {
        type = lib.types.str;
        default = "Library/Application Support/SwiftBar/Plugins";
        description = ''
          SwiftBar's plugin directory, relative to the home directory. The
          composing flake MUST set SwiftBar's PluginDirectory from this same
          string so the two cannot drift.
        '';
      };

      staleAfterS = lib.mkOption {
        type = lib.types.ints.positive;
        default = cfg.settings.stale_after_s or 600;
        defaultText = lib.literalExpression "config.phillipgreenii.programs.pa-monitor.settings.stale_after_s or 600";
        description = ''
          Age in seconds after which the plugin renders the usage reading as stale
          (dimmed colors and a data-age row). Defaults to pa-monitor's own
          `stale_after_s` setting, else 600.
        '';
      };
    };

    settings = lib.mkOption {
      inherit (tomlFormat) type;
      default = { };
      example = {
        otel.endpoint = "http://127.0.0.1:4317";
      };
      description = ''
        Written to `~/.config/pa-monitor/config.toml`. Keys must match
        pa-monitor's TOML schema (e.g. `otel.endpoint`,
        `otel.resource_attributes`, `plan_tier`, `[[decorator]]`). When empty,
        no file is written and pa-monitor uses its built-in defaults. The file
        is rendered whenever the program (`enable`) **or** the daemon
        (`daemon.enable`) is enabled, so a daemon-only host still gets its
        config.
      '';
    };
  };

  # Only the Grafana dashboard/alert registration lives in the parallel darwin
  # module (darwin/modules/pa-monitor), because those options are declared at
  # darwin/system scope, not HM scope. The LaunchAgent is registered below.
  config = lib.mkMerge [
    (lib.mkIf (config.phillipgreenii.programs.claude-code.enable && cfg.enable) {
      home.packages = [ cfg.package ];
    })
    # config.toml is the daemon's single source of OTel settings. Render it
    # whenever settings were supplied AND the full program OR the daemon is
    # enabled — decoupled from `claude.enable && enable` so a daemon-only host
    # (the LaunchAgent gate below is daemon.enable-only)
    # still gets its config file. Intentionally NOT coupled to home.packages:
    # the LaunchAgent runs the daemon from the Nix store path, so the binary
    # need not be on the user's PATH.
    (lib.mkIf
      (
        cfg.settings != { }
        && ((config.phillipgreenii.programs.claude-code.enable && cfg.enable) || cfg.daemon.enable)
      )
      {
        xdg.configFile."pa-monitor/config.toml".source =
          tomlFormat.generate "pa-monitor-config.toml" cfg.settings;
      }
    )
    # Feed the system observability OTel endpoint into this user's settings
    # (formerly pushed from the darwin module via home-manager.sharedModules).
    # Reads only this user's own daemon.enable and the read-only osConfig, so
    # there is no read-then-write recursion over home-manager.users.
    (lib.mkIf (cfg.daemon.enable && otelSettings != { }) {
      phillipgreenii.programs.pa-monitor.settings = otelSettings;
    })
    # Low-battery keep-awake thresholds (bead pg2-s86z9), now DEPRECATED
    # (docket pg2-8bgxg.2, packet 21-pa-options): the pg-keep-awake keeper owns the
    # battery rule and pa-monitor ignores the keys, but the options keep
    # evaluating and keep rendering so an older pa-monitor (a rollback) still
    # reads the operator's values. The daemon is the only reader, so they render
    # with daemon.enable, into the same config.toml as the OTel endpoint.
    #
    # keep_awake_bin is the absolute path of the pg-keep-awake executable the
    # daemon runs (20-pa-cli's `keep_awake_bin` key): a launchd agent's PATH does
    # not list the per-user profile, so a PATH lookup would fail there.
    (lib.mkIf cfg.daemon.enable {
      phillipgreenii.programs.pa-monitor.settings = {
        caffeinate_battery_hold_pct = cfg.caffeinate.batteryHoldPercent;
        caffeinate_battery_release_pct = cfg.caffeinate.batteryReleasePercent;
        keep_awake_bin = "${cfg.keepAwake.package}/bin/pg-keep-awake";
      };
    })
    {
      # Deprecation: `isDefined` is also true for an option's default, so `explicitlySet`
      # (let above) tests the priority instead; an unset configuration emits nothing.
      warnings =
        lib.optional (explicitlySet options.phillipgreenii.programs.pa-monitor.caffeinate.batteryHoldPercent) "phillipgreenii.programs.pa-monitor.caffeinate.batteryHoldPercent is deprecated and ignored: pg-keep-awake owns the low-battery rule now. Set phillipgreenii.programs.pg-keep-awake.battery.holdPct instead."
        ++ lib.optional (explicitlySet options.phillipgreenii.programs.pa-monitor.caffeinate.batteryReleasePercent) "phillipgreenii.programs.pa-monitor.caffeinate.batteryReleasePercent is deprecated and ignored: pg-keep-awake owns the low-battery rule now. Set phillipgreenii.programs.pg-keep-awake.battery.releasePct instead.";
    }
    {
      assertions = [
        {
          assertion = cfg.caffeinate.batteryReleasePercent <= cfg.caffeinate.batteryHoldPercent;
          message = "phillipgreenii.programs.pa-monitor.caffeinate.batteryReleasePercent (${toString cfg.caffeinate.batteryReleasePercent}) must not exceed batteryHoldPercent (${toString cfg.caffeinate.batteryHoldPercent}): the release threshold would stop a hold the hold threshold never restricted.";
        }
      ];
    }
    # SwiftBar menu bar plugin. The ENTRY is darwin-only (mkIf: home.file is a
    # real HM option on every platform, unlike the launchd registry below); the
    # assertion requires `enable` because the wrapper bakes in
    # `${cfg.package}/bin/pa-monitor`.
    {
      assertions = [
        {
          assertion = !cfg.swiftbar.enable || cfg.enable;
          message = "phillipgreenii.programs.pa-monitor.swiftbar.enable requires phillipgreenii.programs.pa-monitor.enable: the plugin wrapper bakes in the pa-monitor package.";
        }
      ];
    }
    (lib.mkIf (cfg.swiftbar.enable && isDarwin) {
      home.file."${cfg.swiftbar.pluginDir}/${swiftbarPlugin.pluginFileName}".source =
        swiftbarPlugin.mkPluginWrapper
          {
            script = cfg.swiftbar.package;
            paMonitor = cfg.package;
            userName = config.home.username;
            staleAfterS = cfg.swiftbar.staleAfterS;
          };
    })
    # LaunchAgent registration via the HM-scoped launchdServices registry
    # (personal ADR 0055, amending ADR 0049). The wrapper still lands at
    # /nix/var/nix/profiles/system/sw/libexec/pg-launchd/pa-monitor-daemon (stable
    # path, off the user PATH, GC-rooted via the system profile by the darwin
    # bridge), and the helper embeds PG_LAUNCHD_WRAPPER = wrapper.outPath so a
    # pa-monitor change restarts the agent. HM's own activation health check
    # (home.activation.launchdServicesHealthCheck) polls it after
    # setupLaunchAgents and, if it is not running, warns in an N-of-M summary
    # while activation continues (personal ADR 0057; the support-apps
    # launchd-health exporter alerts if it stays down).
    #
    # Presence gate: see hasLaunchdRegistry above (optionalAttrs on the option's
    # declaration, never on config). daemon.enable and the platform gate the
    # ENTRY (config-level, so mkIf is fine). launchd.agents only emits on darwin;
    # on linux the daemon is a systemd --user unit from nixos/modules/pa-monitor.
    {
      assertions = [
        {
          assertion = !(cfg.daemon.enable && isDarwin) || hasLaunchdRegistry;
          message = "phillipgreenii.programs.pa-monitor.daemon.enable on darwin needs phillipgreenii.programs.launchdServices, which phillipgreenii-nix-personal's home module declares (personal ADR 0055); import it alongside this module.";
        }
      ];
    }
    (lib.optionalAttrs hasLaunchdRegistry {
      phillipgreenii.programs.launchdServices.userAgents.pa-monitor-daemon =
        lib.mkIf (cfg.daemon.enable && isDarwin)
          {
            label = "com.phillipg.pa-monitor-daemon";
            script = ''
              exec ${cfg.package}/bin/pa-monitor daemon "$@"
            '';
            runAtLoad = true;
            keepAlive = true;
            serviceConfig = {
              # launchd SIGKILLs a job ExitTimeOut seconds after SIGTERM (default 5). The
              # daemon bounds its own shutdown at 8 s (internal/shutdown.Deadline, hard
              # exit 10 with a shutdown_overrun log); 15 is that plus a 7 s margin, under
              # launchd's silent 60 s clamp. Keep the two in step.
              ExitTimeOut = 15;
              StandardErrorPath = "${config.xdg.stateHome}/pa-monitor/launchd-stderr.log";
              StandardOutPath = "${config.xdg.stateHome}/pa-monitor/launchd-stdout.log";
              # ProcessType Standard (launchd priority 20, like pg-router and dolt; still
              # below claude sessions and apps). This REVERSES an earlier Background
              # setting (priority 4, chosen so the daemon yielded to builds when the host
              # was saturated). Reason: at host load1 of 139 to 348 a Background daemon
              # answered GetState slower than the claude-sensor's 3 s status deadline, so
              # the sensor pull failed (23 failures in one day). The daemon's load is
              # in-process (poll/assemble), so there is no child process to push down the
              # way beads-exporter does; Standard is the smallest change that keeps the
              # monitor answering under load.
              ProcessType = "Standard";
              # Profiling endpoint (github.com/phillipgreenii/x/pprofserver): a 0600
              # unix socket beside the daemon's own socket, so no port is allocated
              # or exposed. The daemon creates the socket itself and ignores a bad
              # value. Capture recipe: docs/go-daemon-profiling-runbook.md in
              # nix-repo-base.
              EnvironmentVariables = lib.optionalAttrs cfg.pprof.enable {
                PA_MONITOR_PPROF_ADDR = "${config.xdg.stateHome}/pa-monitor/pprof.sock";
              };
              # OTel is sourced from ~/.config/pa-monitor/config.toml (single source
              # of truth, written above from the system observability stack) — not
              # injected as plist env.
            };
            # logCollection.enable = false (pg2-fdtvv): ADR 0011 ("Persist transitions to a JSONL
            # file, tail with the OTel collector" was explicitly REJECTED) means this daemon's real
            # log stream (internal/otel/emitter.go's LogEvent calls — block.usage.limit_hit,
            # nudge.sent, etc.) is pushed directly over OTLP via otlploggrpc, never written to a
            # local file. There is therefore no file for a filelog-based `logSources` entry to tail;
            # the StandardOutPath/StandardErrorPath above only ever carry occasional
            # failed-to-start diagnostics (daemon.go's fmt.Fprintf(os.Stderr, ...) calls), not this
            # daemon's real signal — same "launchd's raw process output, not the app's structured
            # log" distinction ccpool-reap's own StandardOutPath/StandardErrorPath comment draws.
            logCollection.enable = false;
          };
    })
  ];
}
