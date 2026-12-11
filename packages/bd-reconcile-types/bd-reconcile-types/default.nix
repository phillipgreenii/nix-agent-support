{
  mkBashScript,
  coreutils,
  gawk,
  jq,
  git,
  beads,
  testSupport ? null,
}:
mkBashScript {
  name = "bd-reconcile-types";
  src = ./.;
  description = "Register declared custom bead types in one tracker by reconciling its types.custom value; every failure is a warning";
  # `bd` is deliberately not pinned here (see ../default.nix): it resolves from
  # the ambient machine PATH (or --bd), so the machine wrapper's
  # BEADS_DOLT_AUTO_START=0 and guards apply.
  runtimeDeps = [
    coreutils
    gawk
    jq
  ];
  testDeps = [
    coreutils
    gawk
    jq
    git
    beads
  ];
  inherit testSupport;
}
