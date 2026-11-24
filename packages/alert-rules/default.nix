{
  lib,
  mkGoApp,
}:

# alert-rule-uids: prints the rule uids of an alert rule file through the shared
# rule reader, for the flake checks that compare a package's rule uids with a
# registration list (check-signals-registration.sh). Pattern A (phillipg-nix-repo-base
# ADR 0008): one standalone module at this package dir, no local `replace`.
mkGoApp {
  pname = "alert-rule-uids";

  src = lib.cleanSource ./.;
  modRoot = null;

  gomod2nixToml = ./gomod2nix.toml;

  subPackages = [ "cmd/alert-rule-uids" ];

  # This build is NOT the Go test gate (mkGoApp defaults doCheck = false): the
  # whole-module gate is checks.<system>.alert-rules-go-tests in flake.nix.

  meta = {
    description = "alert-rule-uids: print the rule uids of an alert rule file (Grafana or native format)";
    mainProgram = "alert-rule-uids";
  };
}
