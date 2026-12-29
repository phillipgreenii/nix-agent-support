{
  mkBashScript,
  pkgs,
  claude-pane-status-lib,
  testSupport ? null,
}:

mkBashScript {
  name = "claude-pane-status";
  src = ./.;
  description = "Print a tmux status label for the Claude Code sessions in a tmux window (waiting, idle or working)";
  libraries = [ claude-pane-status-lib ];
  runtimeDeps = [
    pkgs.coreutils
    pkgs.jq
  ];
  testDeps = [
    pkgs.coreutils
    pkgs.jq
  ];
  inherit testSupport;
}
