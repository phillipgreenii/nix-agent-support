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
  moved = evalDarwin {
    obsEnable = true;
    users.alice = hermesUser {
      hermesHome = "/example/hermes-home";
      observability.logDir = "/example/logs";
    };
  };

  obsOf = c: c.phillipgreenii.observability;
  hm = (hermesUser { }).phillipgreenii.programs.hermes;
  ruleFile = ../home/programs/hermes/alerting/hermes-alerts.yaml;
  ruleFileText = builtins.readFile ruleFile;
  obsData = import ../home/programs/hermes/observability.nix { inherit lib; };

  cases = {
    registersEverySourceWhenBothGatesOpen =
      builtins.attrNames (obsOf enabled).logSources == [
        "hermes-decisions"
        "hermes-errors"
        "hermes-notifications"
        "hermes-tool-calls"
        "hermes-usage"
      ];
    alertRuleFileRegistered = (obsOf enabled).alertRuleFiles == [ ruleFile ];
    inertWithoutObservability =
      (obsOf obsOff).logSources == { } && (obsOf obsOff).alertRuleFiles == [ ];
    inertWithoutAHermesUser = (obsOf noUser).logSources == { } && (obsOf noUser).alertRuleFiles == [ ];
    inertWithoutAnyUser = (obsOf noUsersAtAll).logSources == { };
    pathsAreTheHomeModulesLogSources = lib.all (
      n: (obsOf enabled).logSources.${n}.path == hm.observability.logSources.${n}.path
    ) (builtins.attrNames hm.observability.logSources);
    jsonlSourcesAreJsonlAndErrorsIsRaw =
      (obsOf enabled).logSources.hermes-tool-calls.format == "jsonl"
      && (obsOf enabled).logSources.hermes-decisions.format == "jsonl"
      && (obsOf enabled).logSources.hermes-usage.format == "jsonl"
      && (obsOf enabled).logSources.hermes-notifications.format == "jsonl"
      && (obsOf enabled).logSources.hermes-errors.format == "raw";
    # a decision record or a tool call is not an error: the generic error-rate alert stays off
    noGenericErrorAlertOnOurSources = lib.all (s: !s.errorAlert.enable) (
      builtins.attrValues (obsOf enabled).logSources
    );
    errorsSourceIsHermesOwnErrorLog =
      (obsOf enabled).logSources.hermes-errors.path == "${hm.hermesHome}/logs/errors.log";
    optionsMoveTheSources =
      (obsOf moved).logSources.hermes-errors.path == "/example/hermes-home/logs/errors.log"
      && (obsOf moved).logSources.hermes-decisions.path == "/example/logs/hermes-decisions/*.jsonl";
    twoHermesUsersFailAnAssertion = lib.any (a: !a.assertion) twoUsers.assertions;
    oneHermesUserPassesEveryAssertion = lib.all (a: a.assertion) enabled.assertions;
    # the rule file reads the service names the module registers (one list in observability.nix)
    ruleFileNamesTheErrorsSource = lib.hasInfix ''service_name="${obsData.errorsServiceName}"'' ruleFileText;
  };
in
{
  inherit cases enabled;
  failures = lib.attrNames (lib.filterAttrs (_: ok: !ok) cases);
}
