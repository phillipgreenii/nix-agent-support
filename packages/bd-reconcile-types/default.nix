{
  pkgs,
  bashBuilders,
  # bd, for the test checks ONLY (the real-bd throwaway-DB fixture of the opt-in
  # suite). At runtime the script resolves `bd` from the ambient machine PATH
  # (or --bd), so it is deliberately NOT a runtimeDeps entry.
  beads,
}:
let
  # Shared bats helper (bd_fixture.bash): the throwaway-bd-DB isolation harness.
  testSupport = ./test-support;

  bd-reconcile-types = pkgs.callPackage ./bd-reconcile-types {
    inherit (bashBuilders) mkBashScript;
    inherit testSupport beads;
  };
in
{
  inherit bd-reconcile-types;
  inherit (bd-reconcile-types) packages tldr;
  checks = {
    test-bd-reconcile-types = bd-reconcile-types.check;
  };

  # Opt-in tier (BD_RECONCILE_TYPES_REAL_BD=1): the suite against the real bd in
  # a throwaway embedded database. NOT a check: the flake publishes it under
  # `legacyPackages.<system>.integration-checks` so `nix flake check` never
  # builds it. Build by name:
  # `nix build --no-link .#integration-checks.test-bd-reconcile-types-realbd`.
  integration-checks = {
    test-bd-reconcile-types-realbd = bd-reconcile-types.check.overrideAttrs (_: {
      BD_RECONCILE_TYPES_REAL_BD = "1";
    });
  };
}
