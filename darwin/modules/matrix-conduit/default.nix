{
  config,
  lib,
  ...
}:
let
  obs = config.phillipgreenii.observability;

  # The agent and its config live in home-manager scope (home/programs/matrix-conduit); the log
  # source and the alert rule belong to the observability stack at system scope, so they live here
  # and follow the HM flag across `home-manager.users.<u>`, as darwin/modules/hermes does. Inert
  # until some user enables Conduit AND the observability stack is on.
  hmUsers = config.home-manager.users or { };
  conduitUsers = lib.filter (u: u.phillipgreenii.programs.matrix-conduit.enable or false) (
    lib.attrValues hmUsers
  );
  gate = (obs.enable or false) && conduitUsers != [ ];

  conduit = (lib.head conduitUsers).phillipgreenii.programs.matrix-conduit;
in
{
  config = lib.mkIf gate {
    assertions = [
      {
        assertion = builtins.length conduitUsers == 1;
        message = "phillipgreenii.programs.matrix-conduit.enable is set for ${toString (builtins.length conduitUsers)} home-manager users: the log source and alert rule are one registration per machine, so enable Conduit for exactly one user.";
      }
    ];

    phillipgreenii.observability = {
      # Conduit's tracing output, read RAW at the EXACT file launchd writes it to (never a glob).
      # The generic error-rate alert is off: the dedicated rule below reads the same stream.
      logSources.matrix-conduit = {
        path = conduit.logFile;
        format = "raw";
        serviceName = "matrix-conduit";
        errorAlert.enable = false;
      };

      # Conduit errors (warning) is a native Loki rule. "Conduit down" is the launchd liveness
      # check the agent registry generates. Grafana keeps only the deleteRules file for the uid it
      # provisioned before the port.
      alertRuleFiles = [ ../../../home/programs/matrix-conduit/grafana/alerts-delete.yaml ];
      lokiRuleFiles = [ ../../../home/programs/matrix-conduit/alerting/loki-rules.yaml ];
      alertRunbookDirs.matrix-conduit = ../../../home/programs/matrix-conduit/alerting/runbooks;
    };
  };
}
