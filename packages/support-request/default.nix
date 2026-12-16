{
  lib,
  mkGoApp,
}:

mkGoApp {
  pname = "support-request";

  src = lib.cleanSource ./.;

  subPackages = [ "cmd/support-request" ];

  # gomod2nix engine (ADR 0008, Case A): no local replace; third-party deps
  # pinned in gomod2nix.toml; buildGoApplication builds from src, no vendorHash.
  gomod2nixToml = ./gomod2nix.toml;

  # support-request exports its version as `main.Version` (capitalised).
  versionPath = "main.Version";

  # Unlike pb, nothing is wrapped onto PATH: the helper runs the machine's own bd
  # (and so never starts a dolt server), and its unit tests use a fake bd.

  meta = {
    description = "Files, lists and answers support-request beads (asks that block a bead's work)";
    mainProgram = "support-request";
  };
}
