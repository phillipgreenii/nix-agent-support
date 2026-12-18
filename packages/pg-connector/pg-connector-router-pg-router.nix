{
  lib,
  mkGoApp,
  ...
}:

mkGoApp {
  pname = "pg-connector-router-pg-router";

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
      ++ map (p: ./. + "/${p}") (import ./filesets/pg-connector-router-pg-router.nix)
    );
  };
  gomod2nixToml = ./gomod2nix.toml;

  subPackages = [ "cmd/pg-connector-router-pg-router" ];

  # This package exports its version as `main.Version` (capitalised),
  # mirroring every sibling backend's own convention.
  versionPath = "main.Version";

  # No help2man/completions postInstall, no wrapProgram (matches every other
  # Tier-2 backend): this binary speaks only the scriptout wire protocol. It
  # runs the `pg-router` binary named by its per-backend config (default
  # `pg-router` on PATH) for `dispatches --json`; the deployment puts it there.

  meta = with lib; {
    description = "pg-connector's router capability Tier-2 backend, a read-only view of a work router's dispatch history and per-role summary through its `dispatches --json` verb — a scriptout-only binary with no independent CLI identity";
    platforms = platforms.all;
  };
}
