{
  lib,
  mkGoApp,
  makeWrapper,
  pg-desk,
  pg-connector,
}:

let
  bareCommands = import ../bare-commands.nix { inherit lib; };
  # The PATH values the wrappers pass to wrapProgram; the shipped
  # share/bare-commands/<bin>.path files carry these same values (`$out`
  # expands in the shell, as in the wrapProgram lines).
  deciderPath = lib.makeBinPath [
    pg-desk
    pg-connector
  ];
  prChangePath = "${deciderPath}:$out/bin";
in
mkGoApp {
  pname = "pg-decider";

  # Pattern B (phillipg-nix-repo-base ADR 0008): go.mod replaces ../pg-desk for
  # its published contract package (pkg/deskapi, standard library only), so the
  # build sandbox holds this module and that one package at their relative
  # positions, plus pg-connector's published client package (go.mod replace
  # ../pg-connector). The rest of pg-desk is not a compile-time dependency: the
  # binary execs pg-desk and pg-connector as subprocesses.
  src = lib.fileset.toSource {
    root = ./..;
    fileset = lib.fileset.unions [
      ./.
      ../pg-desk/go.mod
      ../pg-desk/pkg/deskapi
      ../pg-connector
      # pg-connector's go.mod replaces the shared alert rule reader (its tests use it).
      ../alert-rules
    ];
  };
  modRoot = "pg-decider";

  # go.work is for the editor and go-work-vet only; a build resolves through go.mod.
  env.GOWORK = "off";

  gomod2nixToml = ./gomod2nix.toml;

  # pg-decider is the decider; pg-pr-change is the composed command a
  # `pr-change` role runs for one PR id (hydrate with `pg-desk pr refresh`, then
  # decide), kept in this module because it shares the decider's view, work-item
  # index and configuration packages. pg-pr-backfill is the PR lane's backfill
  # driver (enumerate, run over the composed command, plan summary, flip marker),
  # kept here for the same reason. Every one declares `var Version = "dev"`.
  subPackages = [
    "cmd/pg-decider"
    "cmd/pg-pr-change"
    "cmd/pg-pr-backfill"
  ];

  nativeBuildInputs = [ makeWrapper ];

  # Supplies pg-desk and pg-connector on PATH, resolved at runtime by bare
  # name. The unwrapped binary is left behind as `.pg-decider-wrapped`.
  #
  # The golden work-item key list is shipped at a stable path so Phase 9's
  # deployment-repo check can read it through its flake input.
  postInstall = ''
    wrapProgram $out/bin/pg-decider --prefix PATH : ${deciderPath}
    # pg-pr-change execs pg-desk, pg-decider (its sibling in this output) and
    # pg-connector by bare name. The unwrapped binary is `.pg-pr-change-wrapped`.
    wrapProgram $out/bin/pg-pr-change --prefix PATH : "${prChangePath}"
    # pg-pr-backfill execs pg-connector (the tracker and PR listings, the epic
    # comment, the watch reads and the inspection of mark-watched), pg-desk (the
    # hydrate-only refresh of mark-watched) and pg-pr-change (its sibling in this
    # output) by bare name. The unwrapped binary is `.pg-pr-backfill-wrapped`.
    wrapProgram $out/bin/pg-pr-backfill --prefix PATH : "${
      lib.makeBinPath [
        pg-connector
        pg-desk
      ]
    }:$out/bin"
    install -Dm644 ${./share/work-item-keys.json} $out/share/pg-decider/work-item-keys.json

    ${bareCommands.install [
      {
        bin = "pg-decider";
        manifest = ./share/bare-commands/pg-decider.txt;
        path = deciderPath;
      }
      {
        bin = "pg-pr-change";
        manifest = ./share/bare-commands/pg-pr-change.txt;
        path = prChangePath;
      }
    ]}
  '';

  # Fails when a `wrapper` line of a bare-command manifest does not resolve in
  # the shipped .path (the wrapper's PATH value).
  doInstallCheck = true;
  installCheckPhase = ''
    runHook preInstallCheck
    ${bareCommands.installCheck [
      { bin = "pg-decider"; }
      { bin = "pg-pr-change"; }
    ]}
    runHook postInstallCheck
  '';

  meta = {
    description = "Decider that plans and applies work-item changes from the pg-desk composite view, pg-pr-change, the command that hydrates a PR and then decides it, and pg-pr-backfill, the driver that runs it over the backfill set";
    mainProgram = "pg-decider";
  };
}
