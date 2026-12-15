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
        xdg = {
          stateHome = lib.mkOption {
            type = lib.types.str;
            default = "/example/home/.local/state";
          };
          configHome = lib.mkOption {
            type = lib.types.str;
            default = "/example/home/.config";
          };
          dataHome = lib.mkOption {
            type = lib.types.str;
            default = "/example/home/.local/share";
          };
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

  evaluateFull =
    {
      isDarwin ? true,
      declareLaunchd ? true,
      hermes ? { },
      extraModules ? [ ],
    }:
    lib.evalModules {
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
      ]
      ++ extraModules
      ++ [
        (
          if declareLaunchd then
            import ./launchd-registry-stub.nix { inherit lib launchdBackgroundBand; }
          else
            { }
        )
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
    };
  evaluate = args: (evaluateFull args).config;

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
  dashboardOn = evaluate {
    hermes.dashboard = {
      enable = true;
      publicUrl = "https://hermes.example.test";
    };
  };
  dashboardNoUrl = evaluate { hermes.dashboard.enable = true; };
  # Matrix on, dashboard off: the wrapper still runs. All values are EXAMPLE values.
  matrixOptions = {
    enable = true;
    homeserverUrl = "http://127.0.0.1:6167";
    serverName = "matrix.example.test";
    botUser = "bot";
    operatorUser = "alice";
    thirdMember = "silent";
    hermesPasswordFile = "/example/home/.config/matrix-conduit/bot.password";
    noonePasswordFile = "/example/home/.config/matrix-conduit/silent.password";
    initCommand = "/example/bin/matrix-conduit-init";
  };
  matrixOn = evaluate { hermes.matrix = matrixOptions; };
  matrixOnBoth = evaluate {
    hermes = {
      matrix = matrixOptions;
      dashboard = {
        enable = true;
        publicUrl = "https://hermes.example.test";
      };
    };
  };
  # Matrix enabled with no values and no matrix-conduit module declared: the assertion fires.
  matrixNoValues = evaluate { hermes.matrix.enable = true; };
  # With the matrix-conduit module declared and enabled, the options default from it.
  conduitModules = [
    ../home/programs/matrix-conduit/default.nix
    {
      phillipgreenii.programs.matrix-conduit = {
        enable = true;
        serverName = "matrix.example.test";
        port = 6200;
        users = [
          "alice"
          "bot"
          "silent"
        ];
      };
    }
  ];
  matrixFromConduit =
    (evaluateFull {
      extraModules = conduitModules;
      hermes.matrix.enable = true;
    }).config;
  conduitDisabledNoValues =
    (evaluateFull {
      extraModules = [
        ../home/programs/matrix-conduit/default.nix
        {
          phillipgreenii.programs.matrix-conduit = {
            enable = false;
            serverName = "matrix.example.test";
            users = [ "alice" ];
          };
        }
      ];
      hermes.matrix.enable = true;
    }).config;
  matrixEntry = entryOf matrixOn;
  autoInitEntry =
    matrixOn.phillipgreenii.programs.launchdServices.userAgents.hermes-matrix-init-apply;
  matrixManaged = matrixOn.phillipgreenii.programs.hermes.managedConfig;
  dashboardEntry = c: c.phillipgreenii.programs.launchdServices.userAgents.hermes-dashboard;
  dashboardManaged = dashboardOn.phillipgreenii.programs.hermes.managedConfig;

  e = entryOf live;
  env = e.serviceConfig.EnvironmentVariables;
  hcfg = live.phillipgreenii.programs.hermes;
  managed = hcfg.managedConfig;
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
    # the activation shell runs `hermes backup` and every `hermes cron` call with only the
    # variables written here; without the binary path each import of the DirectSDK plugin logs
    # "Claude Code is not installed"
    activationHermesHomeCarriesClaudePath = carries "CLAUDE_SUBSCRIPTION_DIRECTSDK_COMMAND=${hcfg.claudePath} " live.home.activation.hermesHome.text;
    activationHermesCronCarriesClaudePath = carries "CLAUDE_SUBSCRIPTION_DIRECTSDK_COMMAND=${hcfg.claudePath} " live.home.activation.hermesCron.text;
    activationClaudePathFollowsTheOption =
      let
        o = evaluate { hermes.claudePath = "/example/other/claude"; };
      in
      carries "CLAUDE_SUBSCRIPTION_DIRECTSDK_COMMAND=/example/other/claude " o.home.activation.hermesHome.text
      && carries "CLAUDE_SUBSCRIPTION_DIRECTSDK_COMMAND=/example/other/claude " o.home.activation.hermesCron.text;
    # the job list is watch, usage-export and home-commit; only the watch job delivers to Matrix,
    # and home-commit records wakesPerDay 0
    cronHomeCommitNeverWakes = hcfg.cron.jobs.home-commit.wakesPerDay == 0;
    cronJobsAreWatchAndUsageExport =
      lib.sort lib.lessThan (lib.attrNames hcfg.cron.jobs) == [
        "home-commit"
        "usage-export"
        "watch"
      ];
    cronWatchDeliversToMatrix = hcfg.cron.jobs.watch.deliver == "matrix";
    cronOthersStayLocal = lib.all (n: n == "watch" || hcfg.cron.jobs.${n}.deliver == "local") (
      lib.attrNames hcfg.cron.jobs
    );
    kanbanDispatcherOffInGatewayEnv = env.HERMES_KANBAN_DISPATCH_IN_GATEWAY == "0";
    kanbanDispatcherOffInDashboardEnv =
      (dashboardEntry dashboardOn).serviceConfig.EnvironmentVariables.HERMES_KANBAN_DISPATCH_IN_GATEWAY
      == "0";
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
    dashboardOffByDefault =
      !(live.phillipgreenii.programs.launchdServices.userAgents ? hermes-dashboard);
    dashboardLabel = (dashboardEntry dashboardOn).label == "com.phillipg.hermes-dashboard";
    dashboardRunsOnLoopback =
      let
        d = dashboardEntry dashboardOn;
        denv = d.serviceConfig.EnvironmentVariables;
      in
      carries "dashboard-start.sh" d.script
      && denv.HERMES_DASHBOARD_PORT == "9119"
      && denv.HERMES_DASHBOARD_BIN == "${fakeHermes}/bin/hermes";
    dashboardSharesGatewayEnvironment =
      let
        denv = (dashboardEntry dashboardOn).serviceConfig.EnvironmentVariables;
        genv = (entryOf dashboardOn).serviceConfig.EnvironmentVariables;
      in
      lib.all (k: denv.${k} == genv.${k}) (lib.attrNames genv);
    dashboardKeepAliveIgnoresCleanExit =
      let
        d = dashboardEntry dashboardOn;
      in
      d.runAtLoad && d.keepAlive == { SuccessfulExit = false; };
    dashboardPortOption =
      (dashboardEntry (evaluate {
        hermes.dashboard = {
          enable = true;
          publicUrl = "https://hermes.example.test";
          port = 9300;
        };
      })).serviceConfig.EnvironmentVariables.HERMES_DASHBOARD_PORT == "9300";
    dashboardManagedPublicUrlAndUser =
      dashboardManaged.dashboard.public_url == "https://hermes.example.test"
      && dashboardManaged.dashboard.basic_auth.username == "hermes";
    dashboardManagedHasNoSecret =
      let
        # security.redact_secrets is the log-redaction switch, not a secret: drop the key name
        # before the search so it cannot hide or fake a match
        text = builtins.replaceStrings [ "\"redact_secrets\"" ] [ "" ] (
          builtins.toJSON dashboardOn.phillipgreenii.programs.hermes.managedConfig
        );
      in
      !(lib.hasInfix "password_hash" text) && !(lib.hasInfix "secret" text);
    dashboardKeepsMemoryWikiEnabled = lib.elem "memory-wiki" dashboardManaged.plugins.enabled;
    dashboardLoginAbsentFromManagedByDefault =
      !(managed.dashboard ? public_url) && !(managed.dashboard ? basic_auth);
    dashboardNeedsPublicUrl = lib.any (m: lib.hasInfix "dashboard needs publicUrl" m) (
      failed dashboardNoUrl
    );
    dashboardAbsentOnLinux =
      !(
        (evaluate {
          isDarwin = false;
          declareLaunchd = false;
          hermes.dashboard = {
            enable = true;
            publicUrl = "https://hermes.example.test";
          };
        }).phillipgreenii.programs
          ? launchdServices
      );
    # ---- Matrix wiring
    gatewayTrustEnvPinnedOff =
      managed.gateway.trust_env == false && dashboardManaged.gateway.trust_env == false;
    matrixOffRendersNothing =
      !(lib.hasInfix "matrix" (lib.toLower e.script))
      && !(lib.any (k: lib.hasPrefix "HERMES_MATRIX" k) (lib.attrNames env))
      && !(lib.any (g: lib.hasInfix "matrix" g) managed.approvals.deny);
    matrixOffAssertionsPass = failed live == [ ];
    matrixOnRunsTheWrapperWithDashboardOff =
      carries "gateway-start.sh" matrixEntry.script
      && !(matrixOn.phillipgreenii.programs.launchdServices.userAgents ? hermes-dashboard);
    matrixOnPassesFilePathsOnly =
      let
        menv = matrixEntry.serviceConfig.EnvironmentVariables;
      in
      menv.HERMES_MATRIX_ACCESS_TOKEN_FILE == "/example/home/.config/hermes-matrix/access-token"
      && menv.HERMES_MATRIX_DEVICE_ID_FILE == "/example/home/.config/hermes-matrix/device-id"
      && menv.HERMES_MATRIX_HOME_ROOM_FILE == "/example/home/.local/state/hermes-matrix/home-room"
      && !(menv ? MATRIX_ACCESS_TOKEN)
      && !(lib.hasInfix "MATRIX_ACCESS_TOKEN=" matrixEntry.script);
    matrixOnWithDashboardKeepsBothHalves =
      let
        menv = (entryOf matrixOnBoth).serviceConfig.EnvironmentVariables;
      in
      menv ? HERMES_DASHBOARD_PASSWORD_FILE && menv ? HERMES_MATRIX_ACCESS_TOKEN_FILE;
    matrixOnAssertionsPass = failed matrixOn == [ ];
    matrixOnDeniesBothInitScripts =
      let
        d = matrixManaged.approvals.deny;
      in
      lib.all (g: lib.elem g d) [
        "matrix-conduit-init"
        "matrix-conduit-init *"
        "hermes-matrix-init"
        "hermes-matrix-init *"
      ];
    matrixOnDeniesTheApplyInitRunner =
      let
        d = matrixManaged.approvals.deny;
      in
      lib.all (g: lib.elem g d) [
        "hermes-matrix-apply-init"
        "hermes-matrix-apply-init *"
      ];
    matrixOffDoesNotDenyTheApplyInitRunner =
      !(lib.any (g: lib.hasInfix "apply-init" g) managed.approvals.deny);
    # ---- apply-triggered init (matrix.autoInit)
    autoInitDefaultsToMatrixEnable =
      matrixOn.phillipgreenii.programs.hermes.matrix.autoInit.enable == true
      && live.phillipgreenii.programs.hermes.matrix.autoInit.enable == false;
    autoInitOffRendersNothing =
      let
        o = evaluate {
          hermes.matrix = matrixOptions // {
            autoInit.enable = false;
          };
        };
      in
      !(o.phillipgreenii.programs.launchdServices.userAgents ? hermes-matrix-init-apply)
      && !(o.home.activation ? hermesMatrixInitTrigger)
      && !(o.phillipgreenii.programs.hermes.observability.logSources ? hermes-matrix-init-apply)
      && failed o == [ ];
    matrixOffRendersNoAutoInit =
      !(live.phillipgreenii.programs.launchdServices.userAgents ? hermes-matrix-init-apply)
      && !(live.home.activation ? hermesMatrixInitTrigger)
      && !(live.phillipgreenii.programs.hermes.observability.logSources ? hermes-matrix-init-apply);
    autoInitOnRendersTheOneShotAgent =
      let
        a = autoInitEntry;
      in
      a.label == "com.phillipg.hermes-matrix-init-apply"
      && a.runAtLoad == true
      && a.keepAlive == false
      && a.healthCheck == false
      && a.backgroundBand.serves == false
      && carries "hermes-matrix-apply-init" a.script;
    autoInitHasNoIntervalOrSchedule =
      let
        s = autoInitEntry.serviceConfig;
      in
      !(s ? StartInterval)
      && !(s ? StartCalendarInterval)
      && !(s ? WatchPaths)
      && !(s ? KeepAlive)
      && autoInitEntry.launchOnlyOnce == false;
    autoInitLogsToTheRegisteredFile =
      let
        a = autoInitEntry;
        logFile = "/example/home/.local/state/hermes-launchd/matrix-init-apply.log";
        src = matrixOn.phillipgreenii.programs.hermes.observability.logSources.hermes-matrix-init-apply;
      in
      a.serviceConfig.StandardOutPath == logFile
      && a.serviceConfig.StandardErrorPath == logFile
      && a.manageLogs.files == [ logFile ]
      && src.path == logFile
      && src.format == "raw";
    autoInitActivationIsNonBlocking =
      let
        t = matrixOn.home.activation.hermesMatrixInitTrigger;
      in
      t.deps == [ "writeBoundary" ]
      && lib.hasSuffix "|| true\n" t.text
      && carries "--label com.phillipg.hermes-matrix-init-apply" t.text
      && carries "hermes-matrix-init-inputs.json" t.text
      && carries "/example/home/.local/state/hermes-matrix-init/state.json" t.text
      && !(carries "hermes-matrix-apply-init" t.text);
    autoInitInputsFollowTheOptions =
      let
        o = evaluate {
          hermes.matrix = matrixOptions // {
            botUser = "other-bot";
          };
        };
      in
      o.home.activation.hermesMatrixInitTrigger.text
      != matrixOn.home.activation.hermesMatrixInitTrigger.text;
    autoInitAbsentOnLinux =
      let
        o = evaluate {
          isDarwin = false;
          declareLaunchd = false;
          hermes.matrix = matrixOptions;
        };
      in
      !(o.phillipgreenii.programs ? launchdServices) && o.home.activation ? hermesMatrixInitTrigger;
    matrixOnKeepsTheBaselineDeny = lib.all (
      g: lib.elem g matrixManaged.approvals.deny
    ) managed.approvals.deny;
    matrixWithoutValuesFailsTheAssertion = lib.any (m: lib.hasInfix "matrix.enable needs" m) (
      failed matrixNoValues
    );
    matrixDefaultsFromConduit =
      let
        mc = matrixFromConduit.phillipgreenii.programs.hermes.matrix;
      in
      failed matrixFromConduit == [ ]
      && mc.homeserverUrl == "http://127.0.0.1:6200"
      && mc.serverName == "matrix.example.test"
      && mc.operatorUser == "alice"
      && mc.botUser == "bot"
      && mc.thirdMember == "silent"
      && mc.hermesPasswordFile == "/example/home/.config/matrix-conduit/bot.password"
      && mc.noonePasswordFile == "/example/home/.config/matrix-conduit/silent.password"
      && mc.initCommand == matrixFromConduit.phillipgreenii.programs.matrix-conduit.initCommand;
    matrixConduitDisabledHasNoDefaults =
      let
        mc = conduitDisabledNoValues.phillipgreenii.programs.hermes.matrix;
      in
      mc.homeserverUrl == null
      && mc.botUser == null
      && mc.initCommand == null
      && lib.any (m: lib.hasInfix "matrix.enable needs" m) (failed conduitDisabledNoValues);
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
    evaluateFull
    live
    entryOf
    failed
    hermesPackage
    ;
  entry = e;
  inherit
    withExtraEnv
    otherHome
    matrixOn
    matrixOnBoth
    matrixOptions
    dashboardOn
    dashboardEntry
    unpinned
    linux
    darwinNoRegistry
    ;
  hermesCfg = live.phillipgreenii.programs.hermes;
  activation = live.home.activation.hermesHome;
}
