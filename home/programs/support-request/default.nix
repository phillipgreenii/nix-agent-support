{
  config,
  lib,
  pkgs,
  ...
}:
let
  cfg = config.phillipgreenii.programs.support-request;
in
{
  options.phillipgreenii.programs.support-request = {
    enable = lib.mkOption {
      type = lib.types.bool;
      default = config.phillipgreenii.programs.claude-code.enable;
      defaultText = lib.literalExpression "config.phillipgreenii.programs.claude-code.enable";
      example = true;
      description = ''
        Install the support-request CLI: files, lists and answers support-request beads (the
        asks a session raises when a bead cannot finish without an answer, an action or a look
        at a fault), for the beads-lifecycle, pb, bead-grooming and plan-decompose plugins.
        Registers the support-request bead type in every declared tracker root. Defaults on
        exactly when Claude is enabled, since it exists only to serve a Claude Code session.
      '';
    };
    package = lib.mkPackageOption pkgs "support-request" { };
  };

  config = lib.mkIf cfg.enable {
    # Register the support-request bead type in every declared tracker root.
    phillipgreenii.programs.beads.customTypes = [ "support-request" ];

    home.packages = [ cfg.package ];

    programs.tldr.customPages = lib.mkIf config.programs.tldr.enable {
      support-request = {
        platform = "common";
        source = "${cfg.package}/share/tldr/pages.common/support-request.md";
      };
    };
  };
}
