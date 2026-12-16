{
  mkBashScript,
  pkgs,
}:

mkBashScript {
  name = "claude-flox-env";
  src = ./.;
  description = "Print export lines for the flox environment of a checkout, cached per checkout and manifest.lock";
  # `flox` is deliberately NOT pinned: it MUST be the machine's own, found on
  # the caller's PATH (the tests put a fake one there).
  runtimeDeps = [
    pkgs.coreutils
    pkgs.git
  ];
  testDeps = [
    pkgs.coreutils
    pkgs.git
    pkgs.zsh
  ];
}
