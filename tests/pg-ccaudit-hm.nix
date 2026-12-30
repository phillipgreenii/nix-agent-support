# Eval-level test of home/programs/pg-ccaudit's scheduled sweep: the systemd user
# units on Linux, and none on darwin (the darwin module registers the launchd agent).
# Consumed by checks.<system>.test-pg-ccaudit-hm. The real module is evaluated
# against stubbed home-manager options.
{ lib, pkgs }:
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

  anyOption =
    default:
    lib.mkOption {
      type = lib.types.anything;
      inherit default;
    };
  attrsOption = lib.mkOption {
    type = lib.types.attrsOf lib.types.anything;
    default = { };
  };

  stubs = {
    options = {
      home = {
        homeDirectory = anyOption "/example/home";
        packages = anyOption [ ];
        sessionVariables = attrsOption;
      };
      xdg = {
        dataHome = anyOption "/example/home/.local/share";
        stateHome = anyOption "/example/home/.local/state";
      };
      systemd.user = {
        services = attrsOption;
        timers = attrsOption;
      };
    };
  };

  units =
    isDarwin: settings:
    (lib.evalModules {
      modules = [
        stubs
        ../home/programs/pg-ccaudit
        {
          _module.args.pkgs = withPlatform isDarwin;
          phillipgreenii.programs.pg-ccaudit = settings;
        }
      ];
    }).config.systemd.user;

  none = u: u.services == { } && u.timers == { };
  on = units false {
    enable = true;
    sweep.enable = true;
  };
  tuned = units false {
    enable = true;
    databasePath = "/example/db/t.db";
    sweep = {
      enable = true;
      intervalSeconds = 60;
      thinking = true;
    };
  };
  command = u: u.services.pg-ccaudit-ingest.Service.ExecStart;

  cases = [
    {
      name = "linux: the service runs a quiet ingest with no start timeout";
      ok =
        command on == "${pkgs.pg-ccaudit}/bin/pg-ccaudit ingest --quiet"
        && on.services.pg-ccaudit-ingest.Service.Type == "oneshot"
        && on.services.pg-ccaudit-ingest.Service.TimeoutStartSec == "infinity";
    }
    {
      name = "linux: the timer is wanted by timers.target and uses the default interval";
      ok =
        on.timers.pg-ccaudit-ingest.Install.WantedBy == [ "timers.target" ]
        && on.timers.pg-ccaudit-ingest.Timer.OnUnitInactiveSec == "900s";
    }
    {
      name = "linux: the interval, the thinking flag and the database path are honoured";
      ok =
        tuned.timers.pg-ccaudit-ingest.Timer.OnUnitInactiveSec == "60s"
        && lib.hasSuffix " --thinking" (command tuned)
        && lib.elem "PG_CCAUDIT_DB=/example/db/t.db" tuned.services.pg-ccaudit-ingest.Service.Environment;
    }
    {
      name = "no units without sweep.enable, without enable, or on darwin";
      ok =
        none (units false { enable = true; })
        && none (units false { sweep.enable = true; })
        && none (
          units true {
            enable = true;
            sweep.enable = true;
          }
        );
    }
  ];
in
{
  failures = map (c: c.name) (lib.filter (c: !c.ok) cases);
}
