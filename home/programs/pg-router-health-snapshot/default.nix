{
  config,
  lib,
  pkgs,
  ...
}:

let
  cfg = config.phillipgreenii.programs.pg-router-health-snapshot;
in
{
  options.phillipgreenii.programs.pg-router-health-snapshot = {
    enable = lib.mkEnableOption ''
      pg-router-health-snapshot: gathers the raw state the weekly pg-router health review
      reads (daemon, host, listeners, ccpool, beads, alerts) into one file and prints its path.
      It judges nothing and files nothing. Installing it does not grant it: a session's
      `--allowed-tools` list (the consuming machine flake) decides who may run it.
      At runtime it needs `bd` and `ccpool` on PATH (its bare-command manifest names them)
    '';
    package = lib.mkPackageOption pkgs "pg-router-health-snapshot" { };
  };

  config = lib.mkIf cfg.enable {
    home.packages = [ cfg.package ];

    programs.tldr.customPages = lib.mkIf config.programs.tldr.enable {
      pg-router-health-snapshot = {
        platform = "common";
        source = "${cfg.package}/share/tldr/pages.common/pg-router-health-snapshot.md";
      };
    };
  };
}
