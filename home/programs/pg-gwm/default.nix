{
  config,
  lib,
  pkgs,
  options,
  ...
}:

let
  cfg = config.phillipgreenii.programs.pg-gwm;
  tomlFormat = pkgs.formats.toml { };
  isDarwin = pkgs.stdenv.hostPlatform.isDarwin;
  isLinux = pkgs.stdenv.hostPlatform.isLinux;

  # Read from the `options` argument, never from `config`/`pkgs` (using those to
  # choose attribute NAMES is infinite recursion; see home/programs/pa-monitor).
  hasLaunchdRegistry = options.phillipgreenii.programs ? launchdServices;

  # One table per repository, keyed by the main checkout's real path, with the
  # behavior README's keys verbatim: [repos."/abs/path"].
  configUnchecked = tomlFormat.generate "pg-gwm-config-unchecked.toml" { inherit (cfg) repos; };

  # Checked at BUILD time by the package's own `config check --config`, which
  # runs only the pure checks (no repository lookups), so a malformed file fails
  # the build and never reaches the machine. Warnings are allowed (exit 0).
  configFile =
    pkgs.runCommand "pg-gwm-config.toml"
      {
        nativeBuildInputs = [ cfg.package ];
      }
      ''
        pg-gwm config check --config ${configUnchecked}
        cp ${configUnchecked} "$out"
      '';

  reaperLogDir = "${config.xdg.stateHome}/pg-gwm-reaper";
  auditLogDir = "${config.xdg.stateHome}/pg-gwm-unmanaged-audit";
  # The count file `pg-gwm serve` reads for pg_gwm_unmanaged_worktrees
  # (state.UnmanagedPath: $XDG_STATE_HOME/pg-gwm/unmanaged-worktrees.json).
  auditCountFile = "${config.xdg.stateHome}/pg-gwm/unmanaged-worktrees.json";

  # The same commands on both platforms: launchd (darwin) and systemd --user
  # (linux) run these lines, so the reaper and the audit behave identically.
  reapCommand = [
    "${cfg.package}/bin/pg-gwm"
    "reap"
    "--all-repos"
    "--deadline"
    "10m"
    "--format=json"
  ];
  auditCommand = [
    (lib.getExe' cfg.unmanagedAudit.package "wtaudit")
    "unmanaged"
  ]
  ++ lib.concatMap (r: [
    "--repo"
    r
  ]) (lib.attrNames cfg.repos)
  ++ [
    "--metrics-file"
    auditCountFile
  ];

  # One ExecStart line: every word double-quoted, with systemd's own `%` and `$`
  # specifiers doubled (the same quoting as nixpkgs' NixOS-module-only escapeSystemdExecArgs,
  # which home-manager does not have).
  systemdExecArgs =
    args:
    lib.concatMapStringsSep " " (
      a: builtins.toJSON (lib.replaceStrings [ "%" "$" ] [ "%%" "$$" ] a)
    ) args;

  # systemd's OnCalendar names the weekday (the option counts 0 or 7 as Sunday).
  weekdayName = lib.elemAt [
    "Sun"
    "Mon"
    "Tue"
    "Wed"
    "Thu"
    "Fri"
    "Sat"
    "Sun"
  ] cfg.unmanagedAudit.weekday;
  twoDigits = n: lib.fixedWidthString 2 "0" (toString n);

  # A systemd user unit starts with a bare PATH: give git (worktree commands and the
  # repository's hooks) and the per-user profile.
  unitPath = lib.concatStringsSep ":" [
    "${config.home.profileDirectory}/bin"
    "/etc/profiles/per-user/${config.home.username}/bin"
    "/run/current-system/sw/bin"
    "/nix/var/nix/profiles/default/bin"
    (lib.makeBinPath [ pkgs.git ])
  ];
  unitEnvironment = [
    "HOME=${config.home.homeDirectory}"
    "XDG_CONFIG_HOME=${config.xdg.configHome}"
    "XDG_STATE_HOME=${config.xdg.stateHome}"
    "PATH=${unitPath}"
  ];
in
{
  options.phillipgreenii.programs.pg-gwm = {
    enable = lib.mkEnableOption ''
      pg-gwm: leases of git worktrees, kept bounded and reaped. This is the one
      switch: it installs the CLI, its shell completion and tldr page, renders
      the configuration file, enables the `pg-gwm` Claude plugin (its skill),
      schedules the reaper and the unmanaged-worktree audit (launchd on darwin,
      systemd user timers on Linux), and turns on the darwin metrics exporter
      (`phillipgreenii.services.pg-gwm-exporter`) where the observability stack
      is enabled. Set at least one `repos` entry, or no repository is managed
    '';

    package = lib.mkPackageOption pkgs "pg-gwm" { };

    repos = lib.mkOption {
      inherit (tomlFormat) type;
      default = { };
      example = lib.literalExpression ''
        {
          "/Users/me/src/project" = {
            min = 2;
            max = 6;
            reuse-reclaimed-worktrees = true;
            clean-reused-worktree = true;
          };
        }
      '';
      description = ''
        Per-repository settings, keyed by the repository's main checkout (its
        real path). Each value is an attribute set of the keys in the behavior
        README's "Repository configuration" table (`min`, `max`, `worktree-root`,
        `default-ttl`, ...), rendered verbatim to
        `$XDG_CONFIG_HOME/pg-gwm/config.toml`. The file is checked at build time
        with `pg-gwm config check --config`.
      '';
    };

    reaper = {
      enable = lib.mkOption {
        type = lib.types.bool;
        default = true;
        description = ''
          Run `pg-gwm reap --all-repos` on a schedule: a launchd user agent
          (`com.phillipg.pg-gwm-reaper`) on darwin, a systemd user timer
          (`pg-gwm-reaper.timer`) on Linux. Darwin needs
          `phillipgreenii.programs.launchdServices`, which
          phillipgreenii-nix-personal's home module declares; without that
          option the build fails (set this to `false` to opt out).
        '';
      };

      intervalSeconds = lib.mkOption {
        type = lib.types.ints.positive;
        default = 600;
        description = "How often the reaper runs (launchd StartInterval; systemd OnUnitActiveSec). One machine runs one reaper, so this is not a per-repository setting.";
      };
    };
  };

  options.phillipgreenii.programs.pg-gwm.unmanagedAudit = {
    enable = lib.mkOption {
      type = lib.types.bool;
      default = true;
      description = ''
        Run `wtaudit unmanaged` weekly over every repository in `repos`
        (launchd user agent `com.phillipg.pg-gwm-unmanaged-audit` on darwin,
        systemd user timer `pg-gwm-unmanaged-audit.timer` on Linux; the darwin
        registry requirement is the reaper's). It reports each worktree that
        is neither locked by pg-gwm nor covered by the repository's exceptions
        list, appends the report to
        `$XDG_STATE_HOME/pg-gwm-unmanaged-audit/audit.log`, and writes the count
        the exporter serves as `pg_gwm_unmanaged_worktrees`.
      '';
    };
    package = lib.mkPackageOption pkgs "wtaudit" { };
    weekday = lib.mkOption {
      type = lib.types.ints.between 0 7;
      default = 1;
      description = "Day of the week the audit runs (0 or 7 is Sunday, 1 Monday).";
    };
    hour = lib.mkOption {
      type = lib.types.ints.between 0 23;
      default = 9;
      description = "Hour of the day the audit runs.";
    };
    minute = lib.mkOption {
      type = lib.types.ints.between 0 59;
      default = 0;
      description = "Minute of the hour the audit runs.";
    };
  };

  config = lib.mkMerge [
    (lib.mkIf cfg.enable {
      home.packages = [ cfg.package ];

      xdg.configFile."pg-gwm/config.toml".source = configFile;

      programs = {
        bash.initExtra = lib.mkIf config.phillipgreenii.programs.bash.enable ''
          source <(pg-gwm completion bash)
        '';

        zsh.initContent = lib.mkIf config.phillipgreenii.programs.zsh.enable ''
          source <(pg-gwm completion zsh)
        '';

        tldr.customPages.pg-gwm = lib.mkIf config.programs.tldr.enable {
          platform = "common";
          source = "${cfg.package}/share/tldr/pages.common/pg-gwm.md";
        };
      };
    })

    # Gated on the option's DECLARATION (optionalAttrs), never isDarwin alone: a
    # definition of an undeclared option errors even under mkIf false.
    (lib.optionalAttrs hasLaunchdRegistry {
      phillipgreenii.programs.launchdServices.userAgents.pg-gwm-reaper =
        lib.mkIf (cfg.enable && cfg.reaper.enable && isDarwin)
          {
            label = "com.phillipg.pg-gwm-reaper";
            # The deadline is checked only between steps, so one worktree create always
            # finishes. A cold monorepo create was measured at 7m40s, so 10m lets a reap that
            # needs one create end "completed"; a reap that needs more ends "deadline" and the
            # next run continues. A run lasts at most about 10m plus one create (under 18m), so
            # the 1800 s pg-gwm-reaper-stale threshold (three intervals) still holds.
            script = ''
              exec ${cfg.package}/bin/pg-gwm reap --all-repos --deadline 10m --format=json
            '';
            runAtLoad = false;
            keepAlive = false;
            # Not a service that stays running: the activation health check would
            # misread the gap between runs as a failure.
            healthCheck = false;
            serviceConfig = {
              StartInterval = cfg.reaper.intervalSeconds;
              Nice = 10;
              # Standard, not Background: Background I/O throttling made a 2 s `git status`
              # take 55 to 77 s under load (measured 2026-12-15); Nice 10 keeps it polite.
              ProcessType = "Standard";
              StandardOutPath = "${reaperLogDir}/reap.jsonl";
              StandardErrorPath = "${reaperLogDir}/launchd-stderr.log";
              EnvironmentVariables = {
                HOME = config.home.homeDirectory;
                XDG_CONFIG_HOME = config.xdg.configHome;
                XDG_STATE_HOME = config.xdg.stateHome;
                # So git and the repository's hooks resolve under launchd's bare PATH.
                PATH = lib.concatStringsSep ":" [
                  "${config.home.profileDirectory}/bin"
                  "/etc/profiles/per-user/${config.home.username}/bin"
                  "/run/current-system/sw/bin"
                  "/nix/var/nix/profiles/default/bin"
                  "/usr/bin"
                  "/bin"
                ];
              };
            };
          };
    })

    # The weekly read-only audit of worktrees outside pg-gwm. It exits 1 when it
    # finds any, which launchd merely records; the finding reaches an operator
    # through pg_gwm_unmanaged_worktrees and its alert rule.
    (lib.optionalAttrs hasLaunchdRegistry {
      phillipgreenii.programs.launchdServices.userAgents.pg-gwm-unmanaged-audit =
        lib.mkIf (cfg.enable && cfg.unmanagedAudit.enable && isDarwin)
          {
            label = "com.phillipg.pg-gwm-unmanaged-audit";
            script = ''
              ${lib.escapeShellArgs auditCommand}
            '';
            runAtLoad = false;
            keepAlive = false;
            healthCheck = false;
            backgroundBand = {
              serves = false;
              reason = "A weekly audit that writes a metrics file for a scraper to read later; no caller waits on it.";
            };
            serviceConfig = {
              StartCalendarInterval = {
                Weekday = cfg.unmanagedAudit.weekday;
                Hour = cfg.unmanagedAudit.hour;
                Minute = cfg.unmanagedAudit.minute;
              };
              Nice = 10;
              ProcessType = "Background";
              StandardOutPath = "${auditLogDir}/audit.log";
              StandardErrorPath = "${auditLogDir}/launchd-stderr.log";
              EnvironmentVariables = {
                HOME = config.home.homeDirectory;
                XDG_CONFIG_HOME = config.xdg.configHome;
                XDG_STATE_HOME = config.xdg.stateHome;
                PG_GWM_BIN = "${cfg.package}/bin/pg-gwm";
                PATH = lib.concatStringsSep ":" [
                  "${config.home.profileDirectory}/bin"
                  "/etc/profiles/per-user/${config.home.username}/bin"
                  "/run/current-system/sw/bin"
                  "/nix/var/nix/profiles/default/bin"
                  "/usr/bin"
                  "/bin"
                ];
              };
            };
          };
    })

    # Linux: the same two jobs as systemd user timers, per user, from the same flag. Nothing
    # here needs the launchd registry, so no import is required for them.
    (lib.mkIf (cfg.enable && isLinux) {
      systemd.user = {
        services = {
          pg-gwm-reaper = lib.mkIf cfg.reaper.enable {
            Unit.Description = "pg-gwm: reap the managed worktrees of every configured repository";
            Service = {
              Type = "oneshot";
              ExecStart = systemdExecArgs reapCommand;
              Nice = 10;
              Environment = unitEnvironment;
              # A run lasts at most about 10m plus one worktree create (the --deadline above).
              TimeoutStartSec = "20m";
            };
          };

          pg-gwm-unmanaged-audit = lib.mkIf cfg.unmanagedAudit.enable {
            Unit.Description = "pg-gwm: report worktrees outside pg-gwm and write the exporter's count";
            Service = {
              Type = "oneshot";
              ExecStart = systemdExecArgs auditCommand;
              Nice = 10;
              Environment = unitEnvironment ++ [ "PG_GWM_BIN=${cfg.package}/bin/pg-gwm" ];
              # wtaudit exits 1 when it finds any; that is a finding, not a failed unit.
              SuccessExitStatus = 1;
            };
          };
        };

        timers = {
          pg-gwm-reaper = lib.mkIf cfg.reaper.enable {
            Unit.Description = "pg-gwm: run the reaper periodically";
            Timer = {
              OnBootSec = "${toString cfg.reaper.intervalSeconds}s";
              OnUnitActiveSec = "${toString cfg.reaper.intervalSeconds}s";
            };
            Install.WantedBy = [ "timers.target" ];
          };

          pg-gwm-unmanaged-audit = lib.mkIf cfg.unmanagedAudit.enable {
            Unit.Description = "pg-gwm: run the unmanaged-worktree audit weekly";
            Timer = {
              OnCalendar = "${weekdayName} *-*-* ${twoDigits cfg.unmanagedAudit.hour}:${twoDigits cfg.unmanagedAudit.minute}:00";
              # A host asleep at the appointed time still runs it on the next wake.
              Persistent = true;
            };
            Install.WantedBy = [ "timers.target" ];
          };
        };
      };
    })

    {
      assertions = [
        {
          # Not a silent skip: without the registry the scheduled jobs would never exist.
          assertion =
            !(cfg.enable && (cfg.reaper.enable || cfg.unmanagedAudit.enable) && isDarwin) || hasLaunchdRegistry;
          message = "phillipgreenii.programs.pg-gwm.enable on darwin schedules the reaper and the unmanaged audit through phillipgreenii.programs.launchdServices, which phillipgreenii-nix-personal's home module declares; import it, or set phillipgreenii.programs.pg-gwm.reaper.enable and phillipgreenii.programs.pg-gwm.unmanagedAudit.enable to false.";
        }
      ];

      # Without a repository entry the config names no worktree-root, so
      # `pg-gwm config check` shows none and agents keep using plain worktrees.
      warnings =
        lib.optional (cfg.enable && cfg.repos == { })
          "phillipgreenii.programs.pg-gwm.enable is set but phillipgreenii.programs.pg-gwm.repos is empty: no repository is managed, so pg-gwm leases no worktree and the reaper has nothing to reap. Add a repos entry for each repository.";
    }
  ];
}
