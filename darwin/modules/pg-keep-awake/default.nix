{
  config,
  lib,
  ...
}:
let
  obs = config.phillipgreenii.observability;

  # The keeper, its configuration and its LaunchAgent live in home-manager scope
  # (home/programs/pg-keep-awake, the HM-scoped launchd pattern of
  # `phillipgreenii-nix-personal` ADR 0055). The alert-rule registration below
  # is declared at darwin/system scope (phillipgreenii-nix-support-apps), so it
  # lives here and follows the HM flag across `home-manager.users.<u>`, the way
  # darwin/modules/pg-task-focus does. The module is inert until some user
  # enables the keeper AND the observability stack is on.
  hmUsers = config.home-manager.users or { };
  keeperUsers = lib.filter (u: u.phillipgreenii.programs.pg-keep-awake.enable or false) (
    lib.attrValues hmUsers
  );
  gate = (obs.enable or false) && keeperUsers != [ ];
in
{
  # Only the alert-rule options are registered. The other three
  # registrations pg-task-focus makes are deliberately absent:
  #  - metricsTargets: the keeper PUSHES OTel (design section 12) and listens on
  #    no port, so there is nothing to scrape; its rules read the pushed series.
  #  - logSources: the keeper writes no *.jsonl event log under XDG_STATE_HOME
  #    (launchd only captures stdout/stderr in `pg-keep-awake-launchd/`, and its
  #    logs go to OTel), so a Loki log source would match nothing.
  #  - dashboardProviders: no dashboard is designed.
  # The rule group's folder "Host" is created by alerting provisioning
  # BY TITLE (never pin a folderUid: Grafana ignores it, grafana/grafana#125079).
  config = lib.mkIf gate {
    # The rules are native Prometheus rules; Grafana keeps only the deleteRules file that removes the
    # rules it provisioned before the port.
    phillipgreenii.observability = {
      alertRuleFiles = [ ../../../packages/pg-keep-awake/grafana/alerting/alerts-delete.yaml ];
      prometheusRuleFiles = [ ../../../packages/pg-keep-awake/alerting/rules.yaml ];
      alertRunbookDirs.pg-keep-awake = ../../../packages/pg-keep-awake/alerting/runbooks;
    };
  };
}
