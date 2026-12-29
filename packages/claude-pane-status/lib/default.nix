{
  mkBashLibrary,
  pkgs,
  testSupport ? null,
}:

mkBashLibrary {
  name = "claude-pane-status-lib";
  src = ./.;
  description = "Registry reading, roll-up and cache functions behind claude-pane-status";
  inherit testSupport;
  testDeps = [
    pkgs.coreutils
    pkgs.jq
  ];
}
