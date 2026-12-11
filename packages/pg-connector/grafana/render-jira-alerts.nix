# Renders the Jira daemon's native Prometheus rule file for one tracked_set_alert_size.
#
# The rule file (alerting/jira-daemon/rules.yaml) carries the daemon's default size (55) in the
# pg-conn-jira-tracked-over threshold, summary and description, so it is a valid rule file as it
# stands and the contract checks run over it. The daemon's own `tracked_set_alert_size` setting is
# the single source of truth: callers pass that value (the darwin module reads it from
# `jira.settings`), and the default below MUST equal the daemon's DefaultTrackedSetAlertSize (the
# flake check test-pg-connector-issue-jira-alert-rules compares them). A render replaces the two
# marked spots (the threshold and the "more than N entities" phrase) with the configured value.
{ pkgs }:
let
  inherit (pkgs) lib;
  template = ../alerting/jira-daemon/rules.yaml;
in
rec {
  # Mirrors DefaultTrackedSetAlertSize in
  # cmd/pg-connector-issue-jira/internal/config/defaults.go.
  defaultTrackedSetAlertSize = 55;

  # The text of the rule file that carries the size: the threshold and the phrase the summary and
  # description share. A render replaces every occurrence.
  thresholdText = n: "tracked_entities)) > ${toString n}";
  phraseText = n: "more than ${toString n} entities";

  inherit template;

  render =
    size:
    assert lib.assertMsg (
      builtins.isInt size && size > 0
    ) "tracked_set_alert_size must be a positive integer, got: ${builtins.toJSON size}";
    pkgs.writeText "pg-connector-issue-jira-daemon-rules.yaml" (
      builtins.replaceStrings
        [ (thresholdText defaultTrackedSetAlertSize) (phraseText defaultTrackedSetAlertSize) ]
        [ (thresholdText size) (phraseText size) ]
        (builtins.readFile template)
    );
}
