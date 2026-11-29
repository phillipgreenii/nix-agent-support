{
  mkBashScript,
  pkgs,
  pgWiFlowLib,
  pgWiFlowData,
  testSupport ? null,
}:
mkBashScript {
  name = "pg-wi-flow";
  src = ./.;
  description = "pg-wi-flow: bead-workflow CLI framework (query, list, next, claim, release, context, explain, history, duplicates, docs; more subcommands land in later tc-9ddu3.1 packets)";
  libraries = [
    pgWiFlowLib.actor
    pgWiFlowLib.config
    pgWiFlowLib.tracker
    pgWiFlowLib.context
  ];
  # jq: every verb reads/builds JSON. git: pgwf_config_repo_path (via
  # lib/config.bash) resolves the repo config layer's location. coreutils:
  # escalate's fingerprint hashing (`sha256sum`, tc-9ddu3.1.4) -- same
  # precedent as a removed sibling session-id helper, which also added
  # coreutils explicitly for this reason. `bd` itself is deliberately NOT
  # listed here -- it is not packaged in this flake (an ambient tool the
  # agent's own environment already provides, same posture as this
  # workspace's other bd-invoking tooling).
  runtimeDeps = [
    pkgs.jq
    pkgs.git
    pkgs.coreutils
  ];
  testDeps = [
    pkgs.jq
    pkgs.git
    pkgs.coreutils
  ];
  # PG_WI_FLOW_DATA_UNDER_TEST: the built plugin-default data store path, read
  # by tests/test-pg-wi-flow-homelab-data.bats. It must stay an `exportedConfig`
  # entry: mkBashScript has no test-only environment option (its check exports
  # only the config and exportedConfig entries), and a plain `config` entry fails
  # the build's shellcheck with SC2034 because the CLI itself never reads it. The
  # shipped script therefore exports this one store path, inert for the CLI.
  exportedConfig.PG_WI_FLOW_DATA_UNDER_TEST = "${pgWiFlowData}";
  inherit testSupport;
}
