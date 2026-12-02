{
  mkBashScript,
  pkgs,
  integrate-branch-support,
  pg-gwm,
  # pb is a test-only dependency: the bats suite runs `pb drain isolate` on the
  # same fixtures to prove wtnew's managed-repository decision agrees with it.
  pb,
  testSupport ? null,
}:
mkBashScript {
  name = "wtnew";
  src = ./.;
  description = "Create a fresh git worktree for manual (non-drain) work, reporting the hook-bundle state and printing integrate-branch-support's facts block";
  runtimeDeps = [
    pkgs.git
    pkgs.jq
    integrate-branch-support
    pg-gwm
  ];
  testDeps = [
    pkgs.git
    pkgs.jq
    integrate-branch-support
    pg-gwm
    pb
  ];
  inherit testSupport;
}
