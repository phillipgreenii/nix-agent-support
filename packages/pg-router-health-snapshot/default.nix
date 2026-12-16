{
  lib,
  mkGoApp,
}:

let
  members = import ../pg-router/members.nix { inherit lib; };
  bareCommands = import ../bare-commands.nix { inherit lib; };
in
mkGoApp {
  pname = "pg-router-health-snapshot";

  # Pattern B (phillipg-nix-repo-base ADR 0008): built from the router module
  # (packages/pg-router, one go.mod). The fileset is exactly this member's cmd
  # directory, the shared set and the module files (members.json lists them),
  # so a router-engine edit does not bump this binary's --version.
  src = lib.fileset.toSource {
    root = members.packagesRoot;
    fileset = members.memberFileset "snapshot";
  };
  modRoot = "pg-router";

  # go.work is for the editor and go-work-vet only; a build resolves through go.mod.
  env.GOWORK = "off";

  gomod2nixToml = ../pg-router/gomod2nix.toml;

  subPackages = [ "cmd/pg-router-health-snapshot" ];

  # The bare-command manifest (ccpool and bd come from the caller's PATH, the
  # rest are macOS base tools) and the tldr page, flat under
  # share/tldr/pages.common (registered by the home module).
  postInstall =
    bareCommands.install [
      {
        bin = "pg-router-health-snapshot";
        manifest = ../pg-router/cmd/pg-router-health-snapshot/bare-commands.txt;
        path = "";
      }
    ]
    + ''
      mkdir -p $out/share/tldr/pages.common
      cp ${./share/tldr/pages.common/pg-router-health-snapshot.md} $out/share/tldr/pages.common/pg-router-health-snapshot.md
    '';

  doInstallCheck = true;
  installCheckPhase = ''
    runHook preInstallCheck
    ${bareCommands.installCheck [ { bin = "pg-router-health-snapshot"; } ]}
    runHook postInstallCheck
  '';

  meta = {
    description = "Gathers the pg-router health review's raw state (daemon, host, listeners, ccpool, beads, alerts) into one file and prints its path";
    mainProgram = "pg-router-health-snapshot";
  };
}
