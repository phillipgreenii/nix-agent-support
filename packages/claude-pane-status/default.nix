{
  pkgs,
  bashBuilders,
}:
let
  testSupport = ./test-support;

  claude-pane-status-lib = pkgs.callPackage ./lib {
    inherit (bashBuilders) mkBashLibrary;
    inherit pkgs testSupport;
  };

  claude-pane-status = pkgs.callPackage ./claude-pane-status {
    inherit (bashBuilders) mkBashScript;
    inherit pkgs claude-pane-status-lib testSupport;
  };
in
{
  inherit claude-pane-status-lib claude-pane-status;
  inherit (claude-pane-status) packages tldr;
  checks = {
    test-claude-pane-status-lib = claude-pane-status-lib.check;
    test-claude-pane-status = claude-pane-status.check;
  };
}
