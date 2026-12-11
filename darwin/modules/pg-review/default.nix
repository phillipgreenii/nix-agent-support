{
  config,
  lib,
  ...
}:
let
  obs = config.phillipgreenii.observability;

  # The tool, its configuration and its router stanzas live in home-manager scope
  # (home/programs/pg-review). The alert-rule registration below is declared at
  # darwin/system scope, so it lives here and follows the HM flag across
  # `home-manager.users.<u>`, exactly as darwin/modules/pg-keep-awake does. The module is
  # inert until some user enables the tool AND the observability stack is on.
  hmUsers = config.home-manager.users or { };
  reviewUsers = lib.filter (u: u.phillipgreenii.programs.pg-review.enable or false) (
    lib.attrValues hmUsers
  );
  gate = (obs.enable or false) && reviewUsers != [ ];
in
{
  # Only the alert options are registered: the tool PUSHES OTLP gauges (metrics.catalog) and listens
  # on no port, so there is nothing to scrape, writes no event log for a log source, and has no
  # dashboard. The rules are native Prometheus rules; Grafana keeps only the deleteRules file that
  # removes the rules it provisioned before the port.
  config = lib.mkIf gate {
    phillipgreenii.observability = {
      alertRuleFiles = [ ../../../packages/pg-review/grafana/alerting/alerts-delete.yaml ];
      prometheusRuleFiles = [ ../../../packages/pg-review/alerting/rules.yaml ];
      alertRunbookDirs.pg-review = ../../../packages/pg-review/alerting/runbooks;
    };
  };
}
