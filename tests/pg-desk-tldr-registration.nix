# Eval-level test for home/programs/pg-desk's tldr registration (docket
# pg2-2j5ac.44, the focus help packet). Evaluates the pg-desk and pg-connector
# modules together (stubbing only home.packages, xdg.configFile and
# home-manager's programs.tldr, like tests/pg-desk-tool-install.nix) and
# returns, per scenario, which custom pages the module registered. Consumed by
# checks.test-pg-desk-tldr-registration.
#
# All values are EXAMPLE values for fixtures only.
{ lib, pkgs }:
let
  evaluate =
    {
      deskEnable,
      tldrEnable,
      connectorEnable ? false,
    }:
    (lib.evalModules {
      specialArgs = { inherit pkgs lib; };
      modules = [
        ../home/programs/pg-desk/default.nix
        ../home/programs/pg-connector/default.nix
        (
          { lib, ... }:
          {
            options = {
              home.packages = lib.mkOption {
                type = lib.types.listOf lib.types.anything;
                default = [ ];
              };
              xdg.configFile = lib.mkOption {
                type = lib.types.attrsOf lib.types.anything;
                default = { };
              };
              programs.tldr.enable = lib.mkEnableOption "tldr (stub)";
              programs.tldr.customPages = lib.mkOption {
                type = lib.types.attrsOf lib.types.anything;
                default = { };
              };
              # The pg-connector module (loaded alongside pg-desk) reads the home
              # directory and writes warnings and assertions (home-manager declares all three).
              home.homeDirectory = lib.mkOption {
                type = lib.types.str;
                default = "/example/home";
              };
              warnings = lib.mkOption {
                type = lib.types.listOf lib.types.str;
                default = [ ];
              };
              assertions = lib.mkOption {
                type = lib.types.listOf lib.types.anything;
                default = [ ];
              };
            };
          }
        )
        {
          programs.tldr.enable = tldrEnable;
          phillipgreenii.programs.pg-desk = {
            enable = deskEnable;
            selfLogin = "example-login";
          };
          phillipgreenii.programs.pg-connector.enable = connectorEnable;
        }
      ];
    }).config;

  summarize = c: {
    pages = builtins.attrNames c.programs.tldr.customPages;
    connectorSource = c.programs.tldr.customPages.pg-connector-issue-list.source or null;
    replySource = c.programs.tldr.customPages.pg-connector-pr-reply.source or null;
    reviewPublishSource = c.programs.tldr.customPages.pg-connector-pr-review-publish.source or null;
    platform = c.programs.tldr.customPages.pg-desk-focus.platform or null;
    source = c.programs.tldr.customPages.pg-desk-focus.source or null;
    matterPlatform = c.programs.tldr.customPages.pg-desk-matter.platform or null;
    matterSource = c.programs.tldr.customPages.pg-desk-matter.source or null;
  };
in
{
  # tldr and pg-desk both on: the page is registered from the package.
  tldrOn = summarize (evaluate {
    deskEnable = true;
    tldrEnable = true;
  });
  # tldr off: nothing is registered.
  tldrOff = summarize (evaluate {
    deskEnable = true;
    tldrEnable = false;
  });
  # pg-desk off: nothing is registered, whatever tldr does.
  deskDisabled = summarize (evaluate {
    deskEnable = false;
    tldrEnable = true;
  });
  # pg-connector enabled with tldr on (bead pg2-eclw3j.4): its issue-list page
  # is registered next to pg-desk's; with tldr off nothing is.
  connectorOn = summarize (evaluate {
    deskEnable = true;
    tldrEnable = true;
    connectorEnable = true;
  });
  connectorTldrOff = summarize (evaluate {
    deskEnable = true;
    tldrEnable = false;
    connectorEnable = true;
  });
}
