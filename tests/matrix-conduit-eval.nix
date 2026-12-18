# Eval-level test of home/programs/matrix-conduit and darwin/modules/matrix-conduit, in the style of
# tests/pg-keep-awake-hm-launchd.nix: the module is evaluated against a STUB of personal's HM
# launchd registry option (tests/launchd-registry-stub.nix). Consumed by
# checks.<system>.test-matrix-conduit-eval and by the opt-in
# integration-checks.matrix-conduit-bootstrap (which runs the module's own wrapper and script).
#
# All values are EXAMPLE values.
{
  lib,
  pkgs,
  launchdBackgroundBand,
}:
let
  evaluate =
    {
      declareLaunchd ? true,
      isDarwin ? true,
      cfg ? { },
      home ? "/example/home",
    }:
    lib.evalModules {
      specialArgs = {
        pkgs = pkgs // {
          stdenv = pkgs.stdenv // {
            hostPlatform = pkgs.stdenv.hostPlatform // {
              inherit isDarwin;
            };
          };
        };
        inherit lib;
      };
      modules = [
        ../home/programs/matrix-conduit/default.nix
        (
          { lib, ... }:
          {
            options = {
              xdg = {
                configHome = lib.mkOption {
                  type = lib.types.str;
                  default = "${home}/.config";
                };
                dataHome = lib.mkOption {
                  type = lib.types.str;
                  default = "${home}/.local/share";
                };
                stateHome = lib.mkOption {
                  type = lib.types.str;
                  default = "${home}/.local/state";
                };
              };
              home.packages = lib.mkOption {
                type = lib.types.listOf lib.types.package;
                default = [ ];
              };
              assertions = lib.mkOption {
                type = lib.types.listOf lib.types.anything;
                default = [ ];
              };
            };
          }
        )
        {
          phillipgreenii.programs.matrix-conduit = {
            enable = true;
            serverName = "matrix.example.test";
            users = [
              "alice"
              "bot"
              "third"
            ];
          }
          // cfg;
        }
      ]
      ++ lib.optional declareLaunchd (
        import ./launchd-registry-stub.nix { inherit lib launchdBackgroundBand; }
      );
    };

  on = evaluate { };
  opts = c: c.config.phillipgreenii.programs.matrix-conduit;
  entries = c: c.config.phillipgreenii.programs.launchdServices.userAgents;
  entryOf = c: (entries c).matrix-conduit;
  failedAssertions = c: lib.filter (a: !a.assertion) c.config.assertions;
  messages = c: map (a: a.message) (failedAssertions c);

  e = entryOf on;
  env = e.serviceConfig.EnvironmentVariables;
  g = c: (opts c).settings.global;

  withWellKnown = evaluate { cfg.wellKnownClient = "https://matrix.example.test"; };
  noWellKnown = on;
  emptyUsers = evaluate { cfg.users = [ ]; };
  dupUsers = evaluate {
    cfg.users = [
      "alice"
      "alice"
    ];
  };
  badName = evaluate { cfg.users = [ "Alice Smith" ]; };
  disabled = evaluate { cfg.enable = false; };
  linux = evaluate { isDarwin = false; };
  linuxNoRegistry = evaluate {
    isDarwin = false;
    declareLaunchd = false;
  };
  darwinNoRegistry = evaluate { declareLaunchd = false; };

  # ---- the system-scope companion ------------------------------------------------------------
  allowedFolders = [
    "Host"
    "Daemon Health"
    "Claude Agents"
    "Work"
    "Build & Nix"
  ];
  logSourceSubmodule =
    { name, ... }:
    {
      options = {
        path = lib.mkOption { type = lib.types.str; };
        serviceName = lib.mkOption {
          type = lib.types.str;
          default = name;
        };
        format = lib.mkOption {
          type = lib.types.enum [
            "jsonl"
            "raw"
          ];
          default = "jsonl";
        };
        errorAlert.enable = lib.mkOption {
          type = lib.types.bool;
          default = true;
        };
      };
    };
  evalDarwin =
    { obsEnable, users }:
    (lib.evalModules {
      specialArgs = { inherit pkgs lib; };
      modules = [
        ../darwin/modules/matrix-conduit/default.nix
        {
          options = {
            assertions = lib.mkOption {
              type = lib.types.listOf lib.types.anything;
              default = [ ];
            };
            home-manager.users = lib.mkOption {
              type = lib.types.attrsOf lib.types.anything;
              default = { };
            };
            phillipgreenii.observability = {
              enable = lib.mkOption {
                type = lib.types.bool;
                default = false;
              };
              logSources = lib.mkOption {
                type = lib.types.attrsOf (lib.types.submodule logSourceSubmodule);
                default = { };
              };
              alertRuleFiles = lib.mkOption {
                type = lib.types.listOf lib.types.path;
                default = [ ];
              };
              lokiRuleFiles = lib.mkOption {
                type = lib.types.listOf lib.types.path;
                default = [ ];
              };
              alertRunbookDirs = lib.mkOption {
                type = lib.types.attrsOf lib.types.path;
                default = { };
              };
            };
          };
          config = {
            phillipgreenii.observability.enable = obsEnable;
            home-manager.users = users;
          };
        }
      ];
    }).config;
  dEnabled = evalDarwin {
    obsEnable = true;
    users.alice = on.config;
  };
  dObsOff = evalDarwin {
    obsEnable = false;
    users.alice = on.config;
  };
  dHmOff = evalDarwin {
    obsEnable = true;
    users.alice = disabled.config;
  };
  dTwo = evalDarwin {
    obsEnable = true;
    users = {
      alice = on.config;
      bob = on.config;
    };
  };
  src = dEnabled.phillipgreenii.observability.logSources;

  cases = {
    # ---- the agent -------------------------------------------------------------------------
    registeredAsMatrixConduit = builtins.attrNames (entries on) == [ "matrix-conduit" ];
    label = e.label == "com.phillipg.matrix-conduit" && (opts on).label == e.label;
    keepAliveRunAtLoad = e.keepAlive == true && e.runAtLoad == true;
    configIsAStoreFileThroughConduitConfig =
      lib.hasPrefix builtins.storeDir env.CONDUIT_CONFIG
      && env.CONDUIT_CONFIG == toString (opts on).configFile;
    oneLogFileBothStreams =
      e.serviceConfig.StandardOutPath == (opts on).logFile
      && e.serviceConfig.StandardErrorPath == (opts on).logFile
      && e.manageLogs.files == [ (opts on).logFile ];

    # ---- every setting of the rendered config ---------------------------------------------
    cfgAddress = (g on).address == "127.0.0.1";
    cfgPort = (g on).port == 6167;
    cfgServerName = (g on).server_name == "matrix.example.test";
    cfgNoFederation = (g on).allow_federation == false;
    cfgNoTrustedServers = (g on).trusted_servers == [ ];
    cfgNoUpdateCheck = (g on).allow_check_for_updates == false;
    cfgNoEncryption = (g on).allow_encryption == false;
    cfgNoRegistration = (g on).allow_registration == false;
    cfgRocksdb = (g on).database_backend == "rocksdb";
    cfgDatabasePathAbsolute = (g on).database_path == "/example/home/.local/share/matrix-conduit";
    wellKnownRendered = (g withWellKnown).well_known.client == "https://matrix.example.test";
    wellKnownAbsentByDefault = !(g noWellKnown ? well_known);
    portIsAnOption =
      (g (evaluate {
        cfg.port = 7000;
      })).port == 7000;

    # ---- the plist carries paths only, no secret --------------------------------------------
    plistEnvKeys =
      builtins.attrNames env == [
        "CONDUIT_CONFIG"
        "MATRIX_CONDUIT_BIN"
        "MATRIX_CONDUIT_DATA_DIR"
        "MATRIX_CONDUIT_EMERGENCY_PASSWORD_FILE"
        "MATRIX_CONDUIT_REGISTRATION_TOKEN_FILE"
      ];
    plistNoSecretVariable =
      let
        text = builtins.toJSON e.serviceConfig;
      in
      !lib.hasInfix "CONDUIT_REGISTRATION_TOKEN\"" text
      && !lib.hasInfix "CONDUIT_EMERGENCY_PASSWORD\"" text
      && !lib.hasInfix "CONDUIT_ALLOW_REGISTRATION" text;
    configHasNoSecretKey = !(g on ? registration_token) && !(g on ? emergency_password);
    secretFilePaths =
      env.MATRIX_CONDUIT_REGISTRATION_TOKEN_FILE
      == "/example/home/.config/matrix-conduit/registration-token"
      &&
        env.MATRIX_CONDUIT_EMERGENCY_PASSWORD_FILE
        == "/example/home/.config/matrix-conduit/emergency-password";
    dataDirEnv = env.MATRIX_CONDUIT_DATA_DIR == "/example/home/.local/share/matrix-conduit";

    # ---- the values other modules default from --------------------------------------------
    accountIds =
      (opts on).accountIds == [
        "@alice:matrix.example.test"
        "@bot:matrix.example.test"
        "@third:matrix.example.test"
      ];
    passwordFilesSkipTheAdmin =
      (opts on).passwordFiles == {
        bot = "/example/home/.config/matrix-conduit/bot.password";
        third = "/example/home/.config/matrix-conduit/third.password";
      };
    homeserverUrl = (opts on).homeserverUrl == "http://127.0.0.1:6167";
    initCommandIsInstalled =
      lib.hasSuffix "/bin/matrix-conduit-init" (opts on).initCommand
      && builtins.length on.config.home.packages == 1;

    # ---- no ZR-specific or machine default --------------------------------------------------
    noDefaultServerName =
      let
        r =
          builtins.tryEval
            (lib.evalModules {
              specialArgs = { inherit pkgs lib; };
              modules = [
                ../home/programs/matrix-conduit/default.nix
                {
                  options = {
                    xdg = {
                      configHome = lib.mkOption {
                        type = lib.types.str;
                        default = "/h";
                      };
                      dataHome = lib.mkOption {
                        type = lib.types.str;
                        default = "/h";
                      };
                      stateHome = lib.mkOption {
                        type = lib.types.str;
                        default = "/h";
                      };
                    };
                    home.packages = lib.mkOption {
                      type = lib.types.listOf lib.types.package;
                      default = [ ];
                    };
                    assertions = lib.mkOption {
                      type = lib.types.listOf lib.types.anything;
                      default = [ ];
                    };
                  };
                }
                (import ./launchd-registry-stub.nix { inherit lib launchdBackgroundBand; })
                {
                  phillipgreenii.programs.matrix-conduit = {
                    enable = true;
                    users = [ "a" ];
                  };
                }
              ];
            }).config.phillipgreenii.programs.matrix-conduit.serverName;
      in
      !r.success;

    # ---- assertions and gates ---------------------------------------------------------------
    emptyUsersAsserts = builtins.length (messages emptyUsers) == 1;
    duplicateUsersAssert = builtins.length (messages dupUsers) == 1;
    badLocalpartAsserts = builtins.length (messages badName) == 1;
    noAssertionFailsByDefault = failedAssertions on == [ ];
    disabledRegistersNothing = entries disabled == { } && disabled.config.home.packages == [ ];
    linuxNoEntry = entries linux == { } && failedAssertions linux == [ ];
    linuxNoRegistryNoFailure = failedAssertions linuxNoRegistry == [ ];
    darwinNoRegistryAsserts =
      builtins.length (messages darwinNoRegistry) == 1
      && lib.hasInfix "phillipgreenii.programs.launchdServices" (
        builtins.head (messages darwinNoRegistry)
      );

    # ---- the start wrapper is the file the entry runs ----------------------------------------
    scriptRunsTheWrapper = lib.hasInfix "conduit-start.sh" e.script;

    # ---- the darwin companion ----------------------------------------------------------------
    darwinRegistersExactRawSource =
      builtins.attrNames src == [ "matrix-conduit" ]
      && src.matrix-conduit.path == (opts on).logFile
      && src.matrix-conduit.format == "raw"
      && src.matrix-conduit.serviceName == "matrix-conduit"
      && !lib.hasInfix "*" src.matrix-conduit.path
      && src.matrix-conduit.errorAlert.enable == false;
    darwinRegistersTheRuleFile =
      map toString dEnabled.phillipgreenii.observability.alertRuleFiles == [
        (toString ../home/programs/matrix-conduit/grafana/alerts-delete.yaml)
      ]
      &&
        map toString dEnabled.phillipgreenii.observability.lokiRuleFiles == [
          (toString ../home/programs/matrix-conduit/alerting/loki-rules.yaml)
        ]
      &&
        builtins.attrNames dEnabled.phillipgreenii.observability.alertRunbookDirs == [ "matrix-conduit" ];
    darwinInertWithoutObservability =
      dObsOff.phillipgreenii.observability.logSources == { }
      && dObsOff.phillipgreenii.observability.alertRuleFiles == [ ]
      && dObsOff.phillipgreenii.observability.lokiRuleFiles == [ ];
    darwinInertWithoutTheHmFlag = dHmOff.phillipgreenii.observability.logSources == { };
    darwinTwoUsersAssert = builtins.length (lib.filter (a: !a.assertion) dTwo.assertions) == 1;
  };
in
{
  inherit cases;
  failures = builtins.attrNames (lib.filterAttrs (_: ok: !ok) cases);
  caseCount = builtins.length (builtins.attrNames cases);

  inherit allowedFolders;
  inherit ((opts on)) configFile;

  # For the opt-in integration test: the module's REAL wrapper, start script and init command for a
  # throwaway server name; the test overrides port and paths through CONDUIT_* and MATRIX_CONDUIT_*.
  live = {
    inherit (e) script;
    inherit env;
    inherit ((opts on)) initCommand;
    inherit ((opts on)) package;
    inherit ((opts on)) users;
    inherit ((opts on)) serverName;
  };
}
