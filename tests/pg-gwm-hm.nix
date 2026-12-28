# Eval-level test of home/programs/pg-gwm: the scheduled reaper's launchd entry and
# systemd user timers, the guards, the rendered configuration file and the options. Consumed by
# checks.<system>.test-pg-gwm-hm. The real module is evaluated against stubbed
# home-manager options and personal's HM launchd registry option
# (tests/launchd-registry-stub.nix); the stub cannot render a plist, so these cases
# pin the entry the module hands the registry, not what launchd does with it.
#
# Returns { failures; caseCount; script; config; }: `script` is the reaper's
# rendered command and `config` the rendered, build-time-checked config.toml, which
# the check runs and reads with the real CLI.
{
  lib,
  pkgs,
  launchdBackgroundBand,
}:
let
  withPlatform =
    isDarwin:
    pkgs
    // {
      stdenv = pkgs.stdenv // {
        hostPlatform = pkgs.stdenv.hostPlatform // {
          inherit isDarwin;
          isLinux = !isDarwin;
        };
      };
    };

  stubs =
    { lib, ... }:
    {
      options = {
        programs = {
          tldr = {
            enable = lib.mkOption {
              type = lib.types.bool;
              default = true;
            };
            customPages = lib.mkOption {
              type = lib.types.attrsOf lib.types.anything;
              default = { };
            };
          };
          bash.initExtra = lib.mkOption {
            type = lib.types.lines;
            default = "";
          };
          zsh.initContent = lib.mkOption {
            type = lib.types.lines;
            default = "";
          };
        };
        # personal's shell flags, which the completion lines are gated on
        phillipgreenii.programs.bash.enable = lib.mkOption {
          type = lib.types.bool;
          default = true;
        };
        phillipgreenii.programs.zsh.enable = lib.mkOption {
          type = lib.types.bool;
          default = true;
        };
        assertions = lib.mkOption {
          type = lib.types.listOf lib.types.anything;
          default = [ ];
        };
        warnings = lib.mkOption {
          type = lib.types.listOf lib.types.str;
          default = [ ];
        };
        # home-manager's systemd user units (Linux): the module hands them over as
        # attribute sets, which these cases read back.
        systemd.user = {
          services = lib.mkOption {
            type = lib.types.attrsOf lib.types.anything;
            default = { };
          };
          timers = lib.mkOption {
            type = lib.types.attrsOf lib.types.anything;
            default = { };
          };
        };
        home = {
          packages = lib.mkOption {
            type = lib.types.listOf lib.types.package;
            default = [ ];
          };
          homeDirectory = lib.mkOption {
            type = lib.types.str;
            default = "/example/home";
          };
          username = lib.mkOption {
            type = lib.types.str;
            default = "example";
          };
          profileDirectory = lib.mkOption {
            type = lib.types.str;
            default = "/etc/profiles/per-user/example";
          };
        };
        xdg = {
          stateHome = lib.mkOption {
            type = lib.types.str;
            default = "/example/home/.local/state";
          };
          configHome = lib.mkOption {
            type = lib.types.str;
            default = "/example/home/.config";
          };
          configFile = lib.mkOption {
            type = lib.types.attrsOf (
              lib.types.submodule { options.source = lib.mkOption { type = lib.types.path; }; }
            );
            default = { };
          };
        };
      };
    };

  evalWith =
    {
      isDarwin ? true,
      declareLaunchd ? true,
      cfg ? { },
    }:
    (lib.evalModules {
      specialArgs = {
        pkgs = withPlatform isDarwin;
        inherit lib;
      };
      modules = [
        ../home/programs/pg-gwm/default.nix
        stubs
        {
          phillipgreenii.programs.pg-gwm = {
            enable = true;
            repos."/x".min = 2;
          };
        }
        cfg
      ]
      ++ lib.optional declareLaunchd (
        import ./launchd-registry-stub.nix { inherit lib launchdBackgroundBand; }
      );
    }).config;

  defaultC = evalWith { };
  customC = evalWith { cfg.phillipgreenii.programs.pg-gwm.reaper.intervalSeconds = 300; };
  offC = evalWith { cfg.phillipgreenii.programs.pg-gwm.reaper.enable = false; };
  disabledC = evalWith { cfg.phillipgreenii.programs.pg-gwm.enable = lib.mkForce false; };
  noRegistryC = evalWith { declareLaunchd = false; };
  linuxC = evalWith { isDarwin = false; };
  linuxNoRegistryC = evalWith {
    isDarwin = false;
    declareLaunchd = false;
  };
  linuxCustomC = evalWith {
    isDarwin = false;
    cfg.phillipgreenii.programs.pg-gwm = {
      reaper.intervalSeconds = 300;
      unmanagedAudit = {
        weekday = 0;
        hour = 5;
        minute = 7;
      };
    };
  };
  linuxReaperOffC = evalWith {
    isDarwin = false;
    cfg.phillipgreenii.programs.pg-gwm.reaper.enable = false;
  };
  linuxAuditOffC = evalWith {
    isDarwin = false;
    cfg.phillipgreenii.programs.pg-gwm.unmanagedAudit.enable = false;
  };
  linuxDisabledC = evalWith {
    isDarwin = false;
    cfg.phillipgreenii.programs.pg-gwm.enable = lib.mkForce false;
  };
  noRegistryOptOutC = evalWith {
    declareLaunchd = false;
    cfg.phillipgreenii.programs.pg-gwm = {
      reaper.enable = false;
      unmanagedAudit.enable = false;
    };
  };
  emptyReposC = evalWith { cfg.phillipgreenii.programs.pg-gwm.repos = lib.mkForce { }; };
  emptyReposDisabledC = evalWith {
    cfg.phillipgreenii.programs.pg-gwm = {
      repos = lib.mkForce { };
      enable = lib.mkForce false;
    };
  };

  units = c: c.systemd.user;
  svc = c: n: (units c).services.${n};
  tmr = c: n: (units c).timers.${n};

  agents = c: c.phillipgreenii.programs.launchdServices.userAgents;
  agent = c: (agents c).pg-gwm-reaper;
  has = needle: hay: lib.hasInfix needle hay;
  # The rendered file is a build output (checked by `pg-gwm config check`), so
  # reading it would be import-from-derivation; cases read the repos table it is
  # generated from. test-pg-gwm-hm's build step checks the file itself.
  repos = c: c.phillipgreenii.programs.pg-gwm.repos;

  failedAssertions = c: lib.filter (a: !a.assertion) c.assertions;
  # Failed entries of the stub's band assertion (the base rule, personal ADR 0063).
  bandProblems =
    c:
    lib.filter (m: lib.hasInfix "(nix-personal ADR 0063)" m) (map (a: a.message) (failedAssertions c));

  cases = [
    {
      name = "every enabled launchd entry passes the Background band rule";
      ok = lib.all (c: bandProblems c == [ ]) [
        defaultC
        customC
        offC
        linuxC
      ];
    }
    {
      name = "the reaper runs every 600 seconds by default and 300 when set";
      ok =
        (agent defaultC).serviceConfig.StartInterval == 600
        && (agent customC).serviceConfig.StartInterval == 300;
    }
    {
      name = "the reaper is not keep-alive, runs at Nice 10, and is a Standard job";
      ok =
        (agent defaultC).keepAlive == false
        && (agent defaultC).serviceConfig.Nice == 10
        && (agent defaultC).serviceConfig.ProcessType == "Standard"
        && (agent defaultC).backgroundBand == null;
    }
    {
      name = "the reaper has the label and a PATH with the per-user profile, /usr/bin and /bin";
      ok =
        let
          p = (agent defaultC).serviceConfig.EnvironmentVariables.PATH;
        in
        (agent defaultC).label == "com.phillipg.pg-gwm-reaper"
        && has "/etc/profiles/per-user/example/bin" p
        && has "/usr/bin" p
        && has "/bin" p;
    }
    {
      name = "the reaper command reaps all repositories with a 10m deadline in JSON, longer than one measured 7m40s create";
      ok = has "reap --all-repos --deadline 10m --format=json" (agent defaultC).script;
    }
    {
      name = "the unmanaged audit runs weekly (Monday 09:00 by default), audits every configured repository and writes the exporter's count file";
      ok =
        let
          a = (agents defaultC).pg-gwm-unmanaged-audit;
        in
        a.label == "com.phillipg.pg-gwm-unmanaged-audit"
        && a.keepAlive == false
        &&
          a.serviceConfig.StartCalendarInterval == {
            Weekday = 1;
            Hour = 9;
            Minute = 0;
          }
        && has "unmanaged --repo /x" a.script
        && has "--metrics-file /example/home/.local/state/pg-gwm/unmanaged-worktrees.json" a.script
        && lib.hasSuffix "/audit.log" a.serviceConfig.StandardOutPath;
    }
    {
      name = "the unmanaged audit can be switched off without touching the reaper";
      ok =
        let
          c = evalWith { cfg.phillipgreenii.programs.pg-gwm.unmanagedAudit.enable = false; };
        in
        !((agents c) ? pg-gwm-unmanaged-audit) && (agents c) ? pg-gwm-reaper;
    }
    {
      name = "a disabled reaper produces no entry";
      ok = !((agents offC) ? pg-gwm-reaper);
    }
    {
      name = "a disabled module produces no entry, no package and no config file";
      ok =
        agents disabledC == { }
        && disabledC.home.packages == [ ]
        && !(disabledC.xdg.configFile ? "pg-gwm/config.toml");
    }
    {
      name = "off darwin the module evaluates with no launchd entry, and on darwin it makes no systemd unit";
      ok = agents linuxC == { } && (units defaultC).services == { } && (units defaultC).timers == { };
    }
    {
      name = "darwin without the launchd registry is a failed assertion, not a silent skip";
      ok =
        noRegistryC.home.packages != [ ]
        && lib.length (failedAssertions noRegistryC) == 1
        && has "phillipgreenii.programs.pg-gwm.reaper.enable" (lib.head (failedAssertions noRegistryC))
        .message
        && failedAssertions defaultC == [ ];
    }
    {
      name = "darwin without the registry passes once the reaper and the audit are both switched off";
      ok = failedAssertions noRegistryOptOutC == [ ];
    }
    {
      name = "linux needs no launchd registry: no assertion fails and the units exist";
      ok = failedAssertions linuxNoRegistryC == [ ] && (units linuxNoRegistryC).timers ? pg-gwm-reaper;
    }
    {
      name = "linux: one enable makes the reaper service and a timer that fires every 600 seconds from boot";
      ok =
        (svc linuxC "pg-gwm-reaper").Service.Type == "oneshot"
        && (svc linuxC "pg-gwm-reaper").Service.Nice == 10
        && has "\"reap\" \"--all-repos\" \"--deadline\" \"10m\" \"--format=json\"" (svc linuxC "pg-gwm-reaper")
        .Service.ExecStart
        && (tmr linuxC "pg-gwm-reaper").Timer.OnBootSec == "600s"
        && (tmr linuxC "pg-gwm-reaper").Timer.OnUnitActiveSec == "600s"
        && (tmr linuxC "pg-gwm-reaper").Install.WantedBy == [ "timers.target" ];
    }
    {
      name = "linux: the reaper interval follows reaper.intervalSeconds";
      ok = (tmr linuxCustomC "pg-gwm-reaper").Timer.OnUnitActiveSec == "300s";
    }
    {
      name = "linux: the reaper unit has a PATH with git and the per-user profile, and the XDG directories";
      ok =
        let
          env = (svc linuxC "pg-gwm-reaper").Service.Environment;
          path = lib.head (lib.filter (lib.hasPrefix "PATH=") env);
        in
        has "/etc/profiles/per-user/example/bin" path
        && has "-git-" path
        && lib.elem "XDG_CONFIG_HOME=/example/home/.config" env
        && lib.elem "XDG_STATE_HOME=/example/home/.local/state" env
        && lib.elem "HOME=/example/home" env;
    }
    {
      name = "linux: the unmanaged audit runs weekly (Monday 09:00), catches up after sleep, audits every repository and writes the exporter's count file";
      ok =
        let
          s = (svc linuxC "pg-gwm-unmanaged-audit").Service;
          t = (tmr linuxC "pg-gwm-unmanaged-audit").Timer;
        in
        t.OnCalendar == "Mon *-*-* 09:00:00"
        && t.Persistent
        && has "\"unmanaged\" \"--repo\" \"/x\" \"--metrics-file\" \"/example/home/.local/state/pg-gwm/unmanaged-worktrees.json\"" s.ExecStart
        && s.SuccessExitStatus == 1
        && lib.any (lib.hasSuffix "/bin/pg-gwm") (
          map (lib.removePrefix "PG_GWM_BIN=") (lib.filter (lib.hasPrefix "PG_GWM_BIN=") s.Environment)
        );
    }
    {
      name = "linux: the audit calendar follows weekday, hour and minute (weekday 0 is Sunday, two digits)";
      ok = (tmr linuxCustomC "pg-gwm-unmanaged-audit").Timer.OnCalendar == "Sun *-*-* 05:07:00";
    }
    {
      name = "linux: reaper.enable = false drops only the reaper, unmanagedAudit.enable = false only the audit";
      ok =
        !((units linuxReaperOffC).services ? pg-gwm-reaper)
        && !((units linuxReaperOffC).timers ? pg-gwm-reaper)
        && (units linuxReaperOffC).timers ? pg-gwm-unmanaged-audit
        && !((units linuxAuditOffC).services ? pg-gwm-unmanaged-audit)
        && !((units linuxAuditOffC).timers ? pg-gwm-unmanaged-audit)
        && (units linuxAuditOffC).timers ? pg-gwm-reaper;
    }
    {
      name = "linux: a disabled module makes no unit";
      ok = (units linuxDisabledC).services == { } && (units linuxDisabledC).timers == { };
    }
    {
      name = "an empty repos table with the module enabled warns once; a repos entry or a disabled module does not";
      ok =
        lib.length emptyReposC.warnings == 1
        && has "phillipgreenii.programs.pg-gwm.repos is empty" (lib.head emptyReposC.warnings)
        && defaultC.warnings == [ ]
        && emptyReposDisabledC.warnings == [ ];
    }
    {
      name = "the repos table has /x with min = 2, and the config file is installed";
      ok = (repos defaultC)."/x".min == 2 && defaultC.xdg.configFile ? "pg-gwm/config.toml";
    }
    {
      name = "the package, completion and tldr page are installed";
      ok =
        lib.length defaultC.home.packages == 1
        && has "pg-gwm completion bash" defaultC.programs.bash.initExtra
        && has "pg-gwm completion zsh" defaultC.programs.zsh.initContent
        && defaultC.programs.tldr.customPages.pg-gwm.platform == "common";
    }
  ];
in
{
  failures = map (c: c.name) (lib.filter (c: !c.ok) cases);
  caseCount = lib.length cases;
  inherit ((agent defaultC)) script;
  config = defaultC.xdg.configFile."pg-gwm/config.toml".source;
}
