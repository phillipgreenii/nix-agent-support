{
  lib,
  mkGoApp,
}:

mkGoApp {
  pname = "pg-gwm";

  # Pattern B (phillipg-nix-repo-base ADR 0008): go.mod replaces the shared
  # alert rule reader (the metrics test reads the native rule file through
  # it), so the build sandbox holds both package dirs at their relative
  # positions.
  src = lib.fileset.toSource {
    root = ./..;
    fileset = lib.fileset.unions [
      ./.
      ../alert-rules
    ];
  };
  modRoot = "pg-gwm";

  gomod2nixToml = ./gomod2nix.toml;

  subPackages = [ "cmd/pg-gwm" ];

  # The tldr page, flat under share/tldr/pages.common (the layout pg-probe and
  # pg-keep-awake ship; a home module registers it through
  # programs.tldr.customPages).
  postInstall = ''
    mkdir -p $out/share/tldr/pages.common
    cp ${./share/tldr/pages.common/pg-gwm.md} $out/share/tldr/pages.common/pg-gwm.md
  '';

  meta = {
    description = "Worktree manager (renamed from a bounded pool of reusable repository checkouts): per-slot lock, atomic lease records and slot state machine, with lease, renew, release, reap and status commands";
    mainProgram = "pg-gwm";
  };
}
