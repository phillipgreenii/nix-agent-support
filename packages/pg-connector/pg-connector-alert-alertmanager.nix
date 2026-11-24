{
  lib,
  mkGoApp,
  ...
}:

mkGoApp {
  pname = "pg-connector-alert-alertmanager";

  # Shares the SAME Go module as ./default.nix's cmd/pg-connector build and
  # every sibling backend's own <name>.nix: one go.mod, one gomod2nix.toml, N
  # mkGoApp calls building N different binaries out of it
  # (layout_convention_test.go). The src is filtered to the binary's own Go
  # import closure, so editing any sibling backend's files does not touch this
  # derivation's content hash.
  src = lib.fileset.toSource {
    root = ./.;
    # Generated from the binary's Go import graph by ./gen-filesets.sh (kept
    # current by the pg-connector-filesets pre-commit hook); never hand-list.
    fileset = lib.fileset.unions (
      [
        ./go.mod
        ./go.sum
        ./gomod2nix.toml
      ]
      ++ map (p: ./. + "/${p}") (import ./filesets/pg-connector-alert-alertmanager.nix)
    );
  };
  gomod2nixToml = ./gomod2nix.toml;

  subPackages = [ "cmd/pg-connector-alert-alertmanager" ];

  # This package exports its version as `main.Version` (capitalised),
  # mirroring every sibling backend's own convention.
  versionPath = "main.Version";

  # No help2man/completions postInstall, no wrapProgram (matches every other
  # Tier-2 backend): this binary speaks only the scriptout wire protocol. It
  # talks only to the Alertmanager and Prometheus named by its per-backend
  # config, over plain HTTP with no credential.

  meta = with lib; {
    description = "pg-connector's alert capability standalone-Alertmanager Tier-2 backend, listing active and suppressed alerts from the v2 alerts API and reading history from Prometheus' ALERTS series — a scriptout-only binary with no independent CLI identity";
    platforms = platforms.all;
  };
}
