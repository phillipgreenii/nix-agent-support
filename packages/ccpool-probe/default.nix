{
  lib,
  mkGoApp,
}:

let
  bareCommands = import ../bare-commands.nix { inherit lib; };
in
mkGoApp {
  pname = "ccpool-probe";

  # Pattern B (phillipg-nix-repo-base ADR 0008): go.mod replaces ../pg-connector
  # for its published client package (decodes pg-connector's answers), so the
  # build sandbox holds this module and that one at their relative positions.
  #
  # It still execs both `ccpool` and `pg-connector` as ambient-$PATH
  # subprocesses for every read/write; pg-connector is a compile-time
  # dependency only for the client package's result types [design:
  # "pg-router-probe and ccpool-probe" intro].
  src = lib.fileset.toSource {
    root = ./..;
    fileset = lib.fileset.unions [
      ./.
      ../pg-connector
      # pg-connector's go.mod replaces the shared alert rule reader (its tests use it).
      ../alert-rules
    ];
  };
  modRoot = "ccpool-probe";

  # go.work is for the editor and go-work-vet only; a build resolves through go.mod.
  env.GOWORK = "off";

  gomod2nixToml = ./gomod2nix.toml;

  subPackages = [ "cmd/ccpool-probe" ];

  # The package passes no PATH to a wrapper, so the shipped .path is empty.
  postInstall = bareCommands.install [
    {
      bin = "ccpool-probe";
      manifest = ./share/bare-commands/ccpool-probe.txt;
      path = "";
    }
  ];

  doInstallCheck = true;
  installCheckPhase = ''
    runHook preInstallCheck
    ${bareCommands.installCheck [ { bin = "ccpool-probe"; } ]}
    runHook postInstallCheck
  '';

  meta = {
    description = "Deterministic health probe over ccpool's own operational health from pg-router's point of view, filing/updating an `escalated`-labeled bd issue via pg-connector on a real finding";
    mainProgram = "ccpool-probe";
  };
}
