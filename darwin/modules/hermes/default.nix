{
  config,
  lib,
  ...
}:
let
  obs = config.phillipgreenii.observability;

  # The Hermes agents, their configuration and the writers of the logs live in home-manager scope
  # (home/programs/hermes). The registrations below belong to the observability stack, which is
  # declared at darwin/system scope, so they live here and follow the HM flag across
  # `home-manager.users.<u>` the way darwin/modules/pg-task-focus does. The module is inert until
  # some user enables Hermes AND the observability stack is on.
  hmUsers = config.home-manager.users or { };
  hermesUsers = lib.filter (u: u.phillipgreenii.programs.hermes.enable or false) (
    lib.attrValues hmUsers
  );
  gate = (obs.enable or false) && hermesUsers != [ ];

  # The log sources are the ones the home module derived from its own options (observability.nix),
  # so the path a writer appends to and the glob registered here cannot drift apart. One Hermes
  # instance per machine: a second user would need its own sources, which one registration per
  # service name cannot express, so the assertion below says so.
  hermes = (lib.head hermesUsers).phillipgreenii.programs.hermes;
in
{
  config = lib.mkIf gate {
    assertions = [
      {
        assertion = builtins.length hermesUsers == 1;
        message = "phillipgreenii.programs.hermes.enable is set for ${toString (builtins.length hermesUsers)} home-manager users: the log sources and alert rules are one registration per machine, so enable Hermes for exactly one user.";
      }
    ];

    phillipgreenii.observability = {
      # The four JSONL logs Hermes's tooling writes (the tool-call hook, the decision-record
      # writer, the usage export, the notifier) and Hermes's own errors.log and agent.log, read
      # RAW: Hermes's logger writes plain text, the lapsed-login rule needs a line that no model
      # turn writes, and the dashboard counts the cron scheduler's run lines in agent.log. None
      # is an error stream, so the generic error-rate alert is off for each.
      logSources = lib.mapAttrs (_: s: {
        inherit (s) path format serviceName;
        errorAlert.enable = false;
      }) hermes.observability.logSources;

      # Health (hermes_gateway_up, the cron scheduler heartbeat, overdue jobs) and the lapsed
      # Claude login; the metric names are the ones the OTLP translation produces, noted in the
      # file. The group's folder is "Daemon Health".
      #
      # The Matrix channel's two failure alerts (the bot gone deaf, the channel down or missing)
      # register only while the Hermes user enables the Matrix channel.
      alertRuleFiles = [
        ../../../home/programs/hermes/alerting/hermes-alerts.yaml
      ]
      ++ lib.optional (hermes.matrix.enable or false
      ) ../../../home/programs/hermes/alerting/hermes-matrix-alerts.yaml;

      # The dashboard (gateway health, cron runs, tokens, tool calls, decisions, notifications,
      # errors). Its folder converges with other "Claude Agents" dashboards by title; never pin a
      # folderUid. Rendered only while the observability UI is on.
      dashboardProviders.hermes = {
        folder = "Claude Agents";
        dashboards = [ ../../../home/programs/hermes/grafana/hermes.json ];
      };
    };
  };
}
