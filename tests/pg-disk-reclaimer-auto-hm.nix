# Eval-level test of the scheduled `auto` job and the grower registry items of
# home/programs/pg-disk-reclaimer. Consumed by
# checks.<system>.test-pg-disk-reclaimer-auto-hm. The real module is evaluated against
# stubbed home-manager options and personal's HM launchd registry option
# (tests/launchd-registry-stub.nix); the stub cannot render a plist, so these cases pin
# the entry the module hands the registry, not what launchd does with it.
#
# Returns { failures; caseCount; registry; }: `registry` is the rendered registry.json
# of the default configuration, which the check validates with the real CLI.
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
        };
      };
    };

  stubs =
    { lib, ... }:
    {
      options = {
        phillipgreenii.programs.pg-claude-code-recorder.remove.enable = lib.mkOption {
          type = lib.types.bool;
          default = false;
        };
        programs.tldr = {
          enable = lib.mkOption {
            type = lib.types.bool;
            default = false;
          };
          customPages = lib.mkOption {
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
        assertions = lib.mkOption {
          type = lib.types.listOf lib.types.unspecified;
          default = [ ];
        };
      };
    };

  evalWith =
    {
      isDarwin ? true,
      declareLaunchd ? true,
      cfg,
    }:
    (lib.evalModules {
      specialArgs = {
        osConfig = null;
        pkgs = withPlatform isDarwin;
        inherit lib;
      };
      modules = [
        ../home/programs/pg-disk-reclaimer/default.nix
        stubs
        {
          phillipgreenii.programs.pg-disk-reclaimer = {
            enable = true;
            # This test reads the rendered registry.json at evaluation time, which
            # cannot carry the store paths the stray-nix-gcroots commands embed;
            # that item is covered by test-pg-disk-reclaimer-hm-registry.
            strayGcRoots.enable = lib.mkDefault false;
            cacheScratch.enable = lib.mkDefault false;
          };
        }
        cfg
      ]
      ++ lib.optional declareLaunchd (
        import ./launchd-registry-stub.nix { inherit lib launchdBackgroundBand; }
      );
    }).config;

  autoOn.phillipgreenii.programs.pg-disk-reclaimer.auto.enable = true;

  defaultC = evalWith { cfg = { }; };
  recorderOnC = evalWith {
    cfg.phillipgreenii.programs.pg-claude-code-recorder.remove.enable = true;
  };
  autoC = evalWith { cfg = autoOn; };
  customC = evalWith {
    cfg.imports = [
      autoOn
      {
        phillipgreenii.programs.pg-disk-reclaimer.auto = {
          thresholds = {
            level1BelowGb = 100;
            level2BelowGb = 80;
            level3BelowGb = 50;
          };
          maxLevel = 1;
          intervalSeconds = 300;
        };
      }
    ];
  };
  badOrderC = evalWith {
    cfg.imports = [
      autoOn
      { phillipgreenii.programs.pg-disk-reclaimer.auto.thresholds.level3BelowGb = 90; }
    ];
  };
  noGrowersC = evalWith {
    cfg.phillipgreenii.programs.pg-disk-reclaimer.growerEntries.enable = false;
  };
  noRegistryC = evalWith {
    declareLaunchd = false;
    cfg = autoOn;
  };
  linuxC = evalWith {
    isDarwin = false;
    cfg = autoOn;
  };

  telemetryC = evalWith { cfg.phillipgreenii.programs.pg-disk-reclaimer.telemetry.enable = true; };
  telemetryDirC = evalWith {
    cfg.phillipgreenii.programs.pg-disk-reclaimer.telemetry = {
      enable = true;
      spoolDir = "/example/spool";
    };
  };
  # Rendered files are derivations; reading one is import-from-derivation. The
  # content cases below compare the file's store path with the path of the same
  # value rendered by the same generator (equal name and value give equal paths,
  # no build needed), and read values from the options the module renders from.
  telemetryFile = c: c.xdg.configFile."pg-disk-reclaimer/telemetry.toml".source;
  tomlOf = v: (pkgs.formats.toml { }).generate "pg-disk-reclaimer-telemetry.toml" v;
  registryEntriesOf =
    c:
    map (lib.filterAttrs (
      _name: value: value != null
    )) c.phillipgreenii.programs.pg-disk-reclaimer.registryEntries;

  agents = c: c.phillipgreenii.programs.launchdServices.userAgents;
  agent = c: (agents c).pg-disk-reclaimer-auto;
  failedAssertions = c: lib.filter (a: !a.assertion) c.assertions;
  messages = c: map (a: a.message) (failedAssertions c);
  has = needle: hay: lib.hasInfix needle hay;
  registryJson = registryEntriesOf;
  ids = c: map (i: i.id) (registryJson c);
  item = c: id: lib.findFirst (i: i.id == id) null (registryJson c);
  levels = c: id: map (v: v.aggressiveness) (item c id).variants;

  # Failed entries of the stub's band assertion (the base rule, personal ADR 0063).
  bandProblems = c: lib.filter (m: lib.hasInfix "(nix-personal ADR 0063)" m) (messages c);

  cases = [
    {
      name = "every enabled launchd entry passes the Background band rule";
      ok = lib.all (c: bandProblems c == [ ]) [
        defaultC
        recorderOnC
        autoC
        customC
        noGrowersC
        telemetryC
        telemetryDirC
        linuxC
      ];
    }
    {
      name = "the registry file is the JSON rendering of the registry entries";
      ok =
        defaultC.xdg.configFile."pg-disk-reclaimer/registry.json".source
        == (pkgs.formats.json { }).generate "pg-disk-reclaimer-registry.json" (registryEntriesOf defaultC);
    }
    {
      name = "auto is off by default: no agent, no failure";
      ok = agents defaultC == { } && failedAssertions defaultC == [ ];
    }
    {
      name = "auto on: one agent labelled com.phillipg.pg-disk-reclaimer-auto";
      ok =
        lib.attrNames (agents autoC) == [ "pg-disk-reclaimer-auto" ]
        && (agent autoC).label == "com.phillipg.pg-disk-reclaimer-auto";
    }
    {
      name = "the script runs the absolute store path with --apply and the default 60/45/30 thresholds";
      ok =
        has "exec /nix/store/" (agent autoC).script
        && has "pg-disk-reclaimer auto --apply" (agent autoC).script
        && has "--below1-gb 60" (agent autoC).script
        && has "--below2-gb 45" (agent autoC).script
        && has "--below3-gb 30" (agent autoC).script
        && has "--max-level 3" (agent autoC).script
        && !(has "--aggressiveness" (agent autoC).script);
    }
    {
      name = "thresholds and interval are operator-adjustable";
      ok =
        has "--below1-gb 100" (agent customC).script
        && has "--below2-gb 80" (agent customC).script
        && has "--below3-gb 50" (agent customC).script
        && has "--max-level 1" (agent customC).script
        && (agent customC).serviceConfig.StartInterval == 300
        && (agent autoC).serviceConfig.StartInterval == 900;
    }
    {
      name = "the scheduled run time-boxes the scratch-root sweeps at 300 s by default";
      ok = has "export PGDR_TMP_SWEEP_BUDGET_SECONDS=300" (agent autoC).script;
    }
    {
      name = "a job that exits between runs: keepAlive and healthCheck off, runAtLoad on";
      ok =
        (agent autoC).keepAlive == false
        && (agent autoC).healthCheck == false
        && (agent autoC).runAtLoad == true;
    }
    {
      name = "stdout is the JSON-lines run log under the XDG state home, stderr its own file";
      ok =
        (agent autoC).serviceConfig.StandardOutPath
        == "/example/home/.local/state/pg-disk-reclaimer/auto.jsonl"
        &&
          (agent autoC).serviceConfig.StandardErrorPath
          == "/example/home/.local/state/pg-disk-reclaimer/launchd-stderr.log";
    }
    {
      name = "the environment carries HOME, XDG_CONFIG_HOME and a PATH";
      ok =
        (agent autoC).serviceConfig.EnvironmentVariables.HOME == "/example/home"
        && (agent autoC).serviceConfig.EnvironmentVariables.XDG_CONFIG_HOME == "/example/home/.config"
        && has "/etc/profiles/per-user/example/bin" (agent autoC).serviceConfig.EnvironmentVariables.PATH;
    }
    {
      name = "thresholds out of order fail an assertion";
      ok =
        lib.any (m: has "level1BelowGb >= level2BelowGb >= level3BelowGb" m) (messages badOrderC)
        && failedAssertions autoC == [ ];
    }
    {
      name = "without the launchd registry on darwin an assertion fires instead of an eval error";
      ok = lib.any (m: has "needs phillipgreenii.programs.launchdServices" m) (messages noRegistryC);
    }
    {
      name = "a non-darwin host gets no agent and no failure";
      ok = agents linuxC == { } && failedAssertions linuxC == [ ];
    }
    {
      name = "the grower items are in the registry by default and absent when disabled; the recorder store item needs the recorder retention enabled";
      ok =
        lib.all (id: lib.elem id (ids defaultC)) [
          "pg2-scratch-caches"
          "library-caches"
          "treefmt-eval-cache"
          "pg-ccaudit-index"
          "ceta-asks-db"
        ]
        && ids noGrowersC == [ ]
        && lib.elem "pg-claude-code-recorder-store" (ids recorderOnC)
        && !(lib.elem "pg-claude-code-recorder-store" (ids defaultC))
        && !(lib.elem "pg-claude-code-recorder-store" (ids noGrowersC));
    }
    {
      name = "the recorder store item only calls the recorder's own retention command";
      ok =
        let
          v = lib.head (item recorderOnC "pg-claude-code-recorder-store").variants;
        in
        v.removeCommand == "pg-claude-code-recorder remove --all-eligible --yes"
        && v.dryRunCommand == "pg-claude-code-recorder remove --dry-run";
    }
    {
      name = "the retired claude-projects transcript-delete item does not come back";
      ok = !(lib.elem "claude-projects" (ids defaultC));
    }
    {
      name = "each grower item runs at its intended aggressiveness level";
      ok =
        levels defaultC "pg2-scratch-caches" == [ 2 ]
        && levels defaultC "library-caches" == [ 2 ]
        && levels defaultC "treefmt-eval-cache" == [ 2 ]
        && levels recorderOnC "pg-claude-code-recorder-store" == [ 3 ]
        && levels defaultC "pg-ccaudit-index" == [ 4 ]
        && levels defaultC "ceta-asks-db" == [ 4 ];
    }
    {
      name = "the pg-ccaudit item prunes to 45 days, the CETA item to 90, and each only deletes on their own commands";
      ok =
        let
          ccaudit = lib.head (item defaultC "pg-ccaudit-index").variants;
          ceta = lib.head (item defaultC "ceta-asks-db").variants;
        in
        ccaudit.dryRunCommand == "pg-ccaudit prune --days 45"
        && ccaudit.removeCommand == "pg-ccaudit prune --days 45 --yes"
        && has "archive --days 90 --dry-run" ceta.dryRunCommand
        && has "archive --days 90 --yes --fixtures-out" ceta.removeCommand;
    }
    {
      name = "telemetry is off without an observability stack: no telemetry.toml";
      ok = !(defaultC.xdg.configFile ? "pg-disk-reclaimer/telemetry.toml");
    }
    {
      name = "telemetry on renders enabled = true and leaves the spool directory to the tool default";
      ok =
        let
          t = telemetryFile telemetryC;
        in
        t == tomlOf { enabled = true; };
    }
    {
      name = "telemetry.spoolDir renders spool_dir";
      ok =
        telemetryFile telemetryDirC == tomlOf {
          enabled = true;
          spool_dir = "/example/spool";
        };
    }
    {
      name = "every grower removal has an age cutoff";
      ok = lib.all (id: has "time +" (lib.head (item defaultC id).variants).removeCommand) [
        "pg2-scratch-caches"
        "library-caches"
        "treefmt-eval-cache"
      ];
    }
  ];
in
{
  failures = map (c: c.name) (lib.filter (c: !c.ok) cases);
  caseCount = lib.length cases;
  registry = defaultC.xdg.configFile."pg-disk-reclaimer/registry.json".source;
}
