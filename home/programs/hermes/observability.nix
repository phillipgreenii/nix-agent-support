# Pure observability data for Hermes (no pkgs, no module system), shared by the home module
# (which writes the files), the system-scope darwin module (which registers them as log sources)
# and the checks, so a log path is written exactly once and derived everywhere else.
#
# Layout: one directory per log source under the module's observability log directory, and the
# registered glob is `<dir>/<source>/*.jsonl`, the same shape the observability stack's default
# glob has (`${XDG_STATE_HOME}/<name>/*.jsonl`).
{ lib }:
rec {
  # Environment variable that moves the log directory away from the baked one. Only the checks
  # set it (a build sandbox has no writable state directory); the agents never do.
  logDirEnv = "HERMES_OBSERVABILITY_LOG_DIR";

  # name = the Loki `service_name`; file = the file the writer appends to.
  sources = {
    tool-calls = {
      serviceName = "hermes-tool-calls";
      file = "tool-calls.jsonl";
    };
    decisions = {
      serviceName = "hermes-decisions";
      file = "decisions.jsonl";
    };
    usage = {
      serviceName = "hermes-usage";
      file = "usage.jsonl";
    };
    # Every notification posted or suppressed and each daily digest (notify.nix).
    notifications = {
      serviceName = "hermes-notifications";
      file = "notifications.jsonl";
    };
  };

  # Hermes's own logs, both written by Hermes's logging (not by a model turn) and both shipped raw.
  # errors.log holds WARNING and above: the lapsed-login rule reads it, which works while the
  # login is lapsed, and the dashboard's error panels read it. agent.log is INFO and louder: it is
  # the only place the cron scheduler records a woken run (`Running job ...`) and a quiet one
  # (`wakeAgent=false, skipping agent run`), which the dashboard counts. WARNING and ERROR lines
  # therefore appear in both streams. Secret redaction is pinned on in the managed scope
  # (policy.nix) because agent.log leaves the Hermes process this way.
  errorsServiceName = "hermes-errors";
  agentLogServiceName = "hermes-agent";

  # The decision-record action vocabulary (design 7.10: none, comment, filed, handed off, notified).
  decisionActions = [
    "none"
    "comment"
    "filed"
    "handed_off"
    "notified"
  ];

  relFile = name: "${sources.${name}.serviceName}/${sources.${name}.file}";

  # Absolute file a writer appends to, and the glob the log source registers for it.
  logFile = logDir: name: "${logDir}/${relFile name}";
  logGlob = logDir: name: "${logDir}/${sources.${name}.serviceName}/*.jsonl";

  # { name = { path; format; serviceName; }; } as the system-scope module registers them.
  mkLogSources =
    { logDir, hermesHome }:
    (lib.mapAttrs' (
      name: s:
      lib.nameValuePair s.serviceName {
        path = logGlob logDir name;
        format = "jsonl";
        inherit (s) serviceName;
      }
    ) sources)
    // {
      ${errorsServiceName} = {
        path = "${hermesHome}/logs/errors.log";
        format = "raw";
        serviceName = errorsServiceName;
      };
      # The EXACT file, never a glob: Hermes rotates agent.log at 5 MB into agent.log.1..3, and a
      # glob would ingest each rotated file again.
      ${agentLogServiceName} = {
        path = "${hermesHome}/logs/agent.log";
        format = "raw";
        serviceName = agentLogServiceName;
      };
    };
}
