# Eval-level scenarios for darwin/modules/hermes (the system-scope observability companion),
# in the style of the pg-task-focus darwin module check: the module is evaluated against a stub
# of the observability option surface that mirrors the real submodules' fields, with
# `home-manager.users` holding REAL evaluations of the Hermes home module.
#
# Consumed by checks.<system>.test-hermes-darwin-module and test-hermes-observability.
#
# All values are EXAMPLE values.
{
  lib,
  pkgs,
  # { enable ? ...; } -> the evaluated home-manager config of ONE user (tests/hermes-checks.nix)
  evalHermes,
}:
let
  # The Grafana folder titles the stack allows (mirrors nix-repo-base lib.grafanaFolders). Exported
  # so the observability checks judge the rule file and the dashboard against the same list.
  allowedFolders = [
    "Host"
    "Daemon Health"
    "Claude Agents"
    "Work"
    "Build & Nix"
  ];

  dashboardProviderSubmodule = {
    options = {
      folder = lib.mkOption { type = lib.types.enum allowedFolders; };
      dashboards = lib.mkOption {
        type = lib.types.listOf lib.types.path;
        default = [ ];
      };
    };
  };

  logSourceSubmodule =
    { name, ... }:
    {
      options = {
        path = lib.mkOption {
          type = lib.types.str;
          default = "\${env:XDG_STATE_HOME}/${name}/*.jsonl";
        };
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
        ../darwin/modules/hermes/default.nix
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
              prometheusRuleFiles = lib.mkOption {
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
              dashboardProviders = lib.mkOption {
                type = lib.types.attrsOf (lib.types.submodule dashboardProviderSubmodule);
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

  hermesUser =
    extra:
    evalHermes {
      phillipgreenii.programs.hermes = {
        enable = true;
        installId = "example-install-id";
      }
      // extra;
    };
  disabledUser = evalHermes { phillipgreenii.programs.hermes.enable = false; };

  enabled = evalDarwin {
    obsEnable = true;
    users.alice = hermesUser { };
  };
  obsOff = evalDarwin {
    obsEnable = false;
    users.alice = hermesUser { };
  };
  noUser = evalDarwin {
    obsEnable = true;
    users.alice = disabledUser;
  };
  noUsersAtAll = evalDarwin {
    obsEnable = true;
    users = { };
  };
  twoUsers = evalDarwin {
    obsEnable = true;
    users = {
      alice = hermesUser { };
      bob = hermesUser { };
    };
  };
  matrixOn = evalDarwin {
    obsEnable = true;
    users.alice = hermesUser { matrix.enable = true; };
  };
  moved = evalDarwin {
    obsEnable = true;
    users.alice = hermesUser {
      hermesHome = "/example/hermes-home";
      observability.logDir = "/example/logs";
    };
  };

  obsOf = c: c.phillipgreenii.observability;
  hm = (hermesUser { }).phillipgreenii.programs.hermes;
  deleteFile = ../home/programs/hermes/grafana/alerts-delete.yaml;
  ruleFile = ../home/programs/hermes/alerting/rules.yaml;
  matrixRuleFile = ../home/programs/hermes/alerting/matrix-rules.yaml;
  lokiRuleFile = ../home/programs/hermes/alerting/loki-rules.yaml;
  matrixLokiRuleFile = ../home/programs/hermes/alerting/matrix-loki-rules.yaml;
  runbookDir = ../home/programs/hermes/alerting/runbooks;
  dashboardFile = ../home/programs/hermes/grafana/hermes.json;
  ruleFileText = builtins.readFile lokiRuleFile + builtins.readFile matrixLokiRuleFile;
  obsData = import ../home/programs/hermes/observability.nix { inherit lib; };

  cases = {
    registersEverySourceWhenBothGatesOpen =
      builtins.attrNames (obsOf enabled).logSources == [
        "hermes-agent"
        "hermes-decisions"
        "hermes-errors"
        "hermes-notifications"
        "hermes-tool-calls"
        "hermes-usage"
      ];
    # Grafana keeps only the delete-only file; the rules are native Prometheus and Loki files
    alertRuleFileRegistered =
      (obsOf enabled).alertRuleFiles == [ deleteFile ]
      && (obsOf enabled).prometheusRuleFiles == [ ruleFile ]
      && (obsOf enabled).lokiRuleFiles == [ lokiRuleFile ]
      && (obsOf enabled).alertRunbookDirs == { hermes = runbookDir; };
    # the Matrix alert rules (bot deaf, channel down, init incomplete) register only while
    # matrix.enable is set
    matrixAlertRulesRegisteredWhenMatrixEnabled =
      (obsOf matrixOn).alertRuleFiles == [ deleteFile ]
      &&
        (obsOf matrixOn).prometheusRuleFiles == [
          ruleFile
          matrixRuleFile
        ]
      &&
        (obsOf matrixOn).lokiRuleFiles == [
          lokiRuleFile
          matrixLokiRuleFile
        ];
    matrixAlertRulesAbsentWhenMatrixDisabled =
      !(builtins.elem matrixRuleFile (obsOf enabled).prometheusRuleFiles)
      && !(builtins.elem matrixLokiRuleFile (obsOf enabled).lokiRuleFiles);
    dashboardRegistered =
      (obsOf enabled).dashboardProviders == {
        hermes = {
          folder = "Claude Agents";
          dashboards = [ dashboardFile ];
        };
      };
    inertWithoutObservability =
      (obsOf obsOff).logSources == { }
      && (obsOf obsOff).alertRuleFiles == [ ]
      && (obsOf obsOff).prometheusRuleFiles == [ ]
      && (obsOf obsOff).lokiRuleFiles == [ ]
      && (obsOf obsOff).alertRunbookDirs == { }
      && (obsOf obsOff).dashboardProviders == { };
    inertWithoutAHermesUser =
      (obsOf noUser).logSources == { }
      && (obsOf noUser).alertRuleFiles == [ ]
      && (obsOf noUser).dashboardProviders == { };
    inertWithoutAnyUser =
      (obsOf noUsersAtAll).logSources == { } && (obsOf noUsersAtAll).dashboardProviders == { };
    pathsAreTheHomeModulesLogSources = lib.all (
      n: (obsOf enabled).logSources.${n}.path == hm.observability.logSources.${n}.path
    ) (builtins.attrNames hm.observability.logSources);
    jsonlSourcesAreJsonlAndErrorsIsRaw =
      (obsOf enabled).logSources.hermes-tool-calls.format == "jsonl"
      && (obsOf enabled).logSources.hermes-decisions.format == "jsonl"
      && (obsOf enabled).logSources.hermes-usage.format == "jsonl"
      && (obsOf enabled).logSources.hermes-notifications.format == "jsonl"
      && (obsOf enabled).logSources.hermes-errors.format == "raw"
      && ((obsOf enabled).logSources.hermes-agent.format or null) == "raw";
    # a decision record or a tool call is not an error: the generic error-rate alert stays off
    noGenericErrorAlertOnOurSources = lib.all (s: !s.errorAlert.enable) (
      builtins.attrValues (obsOf enabled).logSources
    );
    errorsSourceIsHermesOwnErrorLog =
      (obsOf enabled).logSources.hermes-errors.path == "${hm.hermesHome}/logs/errors.log";
    # the EXACT file, never a glob: Hermes rotates agent.log into agent.log.1..3, which a glob
    # would ingest again
    agentSourceIsHermesAgentLog =
      ((obsOf enabled).logSources.hermes-agent.path or null) == "${hm.hermesHome}/logs/agent.log"
      && ((obsOf enabled).logSources.hermes-agent.format or null) == "raw"
      && ((obsOf enabled).logSources.hermes-agent.serviceName or null) == "hermes-agent";
    optionsMoveTheSources =
      (obsOf moved).logSources.hermes-errors.path == "/example/hermes-home/logs/errors.log"
      && ((obsOf moved).logSources.hermes-agent.path or null) == "/example/hermes-home/logs/agent.log"
      && (obsOf moved).logSources.hermes-decisions.path == "/example/logs/hermes-decisions/*.jsonl";
    twoHermesUsersFailAnAssertion = lib.any (a: !a.assertion) twoUsers.assertions;
    oneHermesUserPassesEveryAssertion = lib.all (a: a.assertion) enabled.assertions;
    # the rule file reads the service names the module registers (one list in observability.nix)
    ruleFileNamesTheErrorsSource = lib.hasInfix ''service_name="${obsData.errorsServiceName}"'' ruleFileText;
  };
in
{
  inherit cases enabled allowedFolders;
  failures = lib.attrNames (lib.filterAttrs (_: ok: !ok) cases);
}
