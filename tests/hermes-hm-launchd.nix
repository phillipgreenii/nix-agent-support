# Eval-level scenarios for home/programs/hermes' launchd registration and activation, in the
# style of tests/pg-assistants-hm-launchd.nix: the module is evaluated against the shared
# registry STUB (tests/launchd-registry-stub.nix), stubbed home-manager options and a stubbed
# platform. Consumed by checks.<system>.test-hermes-hm-launchd (which runs the rendered entry
# and the activation script) and checks.<system>.test-hermes-activation (real hermes).
#
# All values are EXAMPLE values.
{
  lib,
  pkgs,
  launchdBackgroundBand,
  hermesPackage,
}:
let
  # A stand-in `hermes` that records its argv and the environment it was started with.
  fakeHermes = pkgs.writeShellScriptBin "hermes" ''
    {
      echo "argv: $*"
      env | sort
    } >> "''${FAKE_HERMES_LOG:?}"
  '';

  # Plugin sources shaped like a hermes plugin directory (plugin.yaml + __init__.py).
  mkPlugin =
    name:
    pkgs.runCommand "fixture-plugin-${name}" { } ''
      mkdir -p $out/${name}
      printf 'name: ${name}\nversion: 1.0.0\ndescription: fixture\nkind: standalone\n' > $out/${name}/plugin.yaml
      printf 'def register(ctx):\n    pass\n' > $out/${name}/__init__.py
    '';
  directSdkSrc = mkPlugin "claude-subscription-directsdk";
  memoryWikiSrc = mkPlugin "memory-wiki";

  hmLib = lib // {
    hm = (lib.hm or { }) // {
      dag = (lib.hm.dag or { }) // {
        entryAfter = deps: text: { inherit deps text; };
      };
    };
  };

  withPlatform = isDarwin: {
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
        assertions = lib.mkOption {
          type = lib.types.listOf lib.types.anything;
          default = [ ];
        };
        warnings = lib.mkOption {
          type = lib.types.listOf lib.types.str;
          default = [ ];
        };
        xdg.stateHome = lib.mkOption {
          type = lib.types.str;
          default = "/example/home/.local/state";
        };
        home = {
          homeDirectory = lib.mkOption {
            type = lib.types.str;
            default = "/example/home";
          };
          username = lib.mkOption {
            type = lib.types.str;
            default = "example-user";
          };
          packages = lib.mkOption {
            type = lib.types.listOf lib.types.package;
            default = [ ];
          };
          activation = lib.mkOption {
            type = lib.types.attrsOf lib.types.anything;
            default = { };
          };
        };
      };
    };

  evaluate =
    {
      isDarwin ? true,
      declareLaunchd ? true,
      hermes ? { },
    }:
    (lib.evalModules {
      specialArgs = {
        lib = hmLib;
        pkgs =
          pkgs
          // (withPlatform isDarwin)
          // {
            llm-agentsPkgs.claude-code = pkgs.writeShellScriptBin "claude" "exit 0";
          };
      };
      modules = [
        ../home/programs/hermes/default.nix
        stubs
        (lib.optionalAttrs declareLaunchd (
          import ./launchd-registry-stub.nix { inherit lib launchdBackgroundBand; } { }
        ))
        {
          phillipgreenii.programs.hermes = {
            enable = true;
            package = fakeHermes;
            installId = "example-install-id";
            plugins = {
              claude-subscription-directsdk.src = directSdkSrc;
              claude-subscription-directsdk.subdir = "claude-subscription-directsdk";
              memory-wiki.src = memoryWikiSrc;
              memory-wiki.subdir = "memory-wiki";
            };
          }
          // hermes;
        }
      ];
    }).config;

  live = evaluate { };
  entryOf = c: c.phillipgreenii.programs.launchdServices.userAgents.hermes-gateway;
  failed = c: map (a: a.message) (lib.filter (a: !a.assertion) c.assertions);
  unpinned = evaluate { hermes.plugins.memory-wiki.src = lib.mkForce null; };
  linux = evaluate {
    isDarwin = false;
    declareLaunchd = false;
  };
  darwinNoRegistry = evaluate { declareLaunchd = false; };
  withExtraEnv = evaluate {
    hermes.extraEnvironment.CLAUDE_CONFIG_DIR = "/example/claude-login";
  };
  otherHome = evaluate { hermes.hermesHome = "/example/elsewhere"; };

  e = entryOf live;
  env = e.serviceConfig.EnvironmentVariables;
  hcfg = live.phillipgreenii.programs.hermes;
  managed = builtins.fromJSON (builtins.readFile "${hcfg.managedDir}/config.yaml");
  carries = needle: lib.hasInfix (builtins.unsafeDiscardStringContext needle);

  cases = {
    label = e.label == "com.phillipg.hermes-gateway";
    keepAliveRunAtLoad = e.keepAlive == true && e.runAtLoad == true;
    commandIsGatewayRun = e.script == "exec ${fakeHermes}/bin/hermes gateway run\n";
    neverGatewayInstall =
      !(carries "gateway install" e.script)
      && !(carries "gateway install" live.home.activation.hermesHome.text);
    workingDirectory = e.serviceConfig.WorkingDirectory == "/example/home/.hermes";
    hermesHomeEnv = env.HERMES_HOME == "/example/home/.hermes";
    managedDirEnv = env.HERMES_MANAGED_DIR == toString hcfg.managedDir;
    claudeAbsolute =
      lib.hasPrefix "/" env.CLAUDE_SUBSCRIPTION_DIRECTSDK_COMMAND
      && env.CLAUDE_SUBSCRIPTION_DIRECTSDK_COMMAND == hcfg.claudePath;
    writeSafeRoot = env.HERMES_WRITE_SAFE_ROOT == env.HERMES_HOME;
    pathProfileFirst = lib.hasPrefix "/etc/profiles/per-user/example-user/bin:" env.PATH;
    noLoginSelectorByDefault = !(env ? CLAUDE_CONFIG_DIR);
    extraEnvironmentReachesAgent =
      (entryOf withExtraEnv).serviceConfig.EnvironmentVariables.CLAUDE_CONFIG_DIR
      == "/example/claude-login";
    hermesHomeOptionMovesEverything =
      let
        o = entryOf otherHome;
      in
      o.serviceConfig.WorkingDirectory == "/example/elsewhere"
      && o.serviceConfig.EnvironmentVariables.HERMES_HOME == "/example/elsewhere"
      && o.serviceConfig.EnvironmentVariables.HERMES_WRITE_SAFE_ROOT == "/example/elsewhere";
    terminalCwdIsHermesHome = managed.terminal.cwd == "/example/home/.hermes";
    defaultsAssertionsPass = failed live == [ ];
    unpinnedPluginFails = lib.any (m: lib.hasInfix "src must be set" m) (failed unpinned);
    darwinWithoutRegistryFails = lib.any (m: lib.hasInfix "launchdServices" m) (
      failed darwinNoRegistry
    );
    linuxRegistersNothing = failed linux == [ ] && !(linux.phillipgreenii.programs ? launchdServices);
    activationAfterWriteBoundary = live.home.activation.hermesHome.deps == [ "writeBoundary" ];
    activationListsBothPlugins =
      carries "claude-subscription-directsdk=${directSdkSrc}/claude-subscription-directsdk" live.home.activation.hermesHome.text
      && carries "memory-wiki=${memoryWikiSrc}/memory-wiki" live.home.activation.hermesHome.text;
  };
in
{
  failures = lib.attrNames (lib.filterAttrs (_: ok: !ok) cases);
  inherit
    fakeHermes
    directSdkSrc
    memoryWikiSrc
    evaluate
    live
    entryOf
    failed
    hermesPackage
    ;
  entry = e;
  inherit
    withExtraEnv
    otherHome
    unpinned
    linux
    darwinNoRegistry
    ;
  hermesCfg = live.phillipgreenii.programs.hermes;
  activation = live.home.activation.hermesHome;
}
