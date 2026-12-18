# Eval-level test for home/programs/pg-desk's `attentionPlugin` option (bead
# pg2-5l0x4.5). Evaluates the pg-desk and pg-connector modules together
# (stubbing only home.packages and xdg.configFile, like
# tests/pg-connector-home-render.nix) and returns, per scenario, what the
# plugin option did to pg-connector's `attention.sources` and to
# home.packages. Consumed by checks.test-pg-desk-attention-registration.
#
# All values are EXAMPLE values for fixtures only; the real registration lives
# in the consuming machine flake.
{ lib, pkgs }:
let
  evaluate =
    {
      pluginEnable,
      connectorSources ? [ ],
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
          phillipgreenii.programs.pg-desk = {
            enable = true;
            selfLogin = "example-login";
            attentionPlugin.enable = pluginEnable;
            # Set alongside the plugin option on purpose: `attention` (a leaf
            # nullOr submodule) and the plugin option must be able to coexist
            # in one evaluation (bead pg2-9yuqa).
            attention.rules."pr.own-ci-failing".enabled = true;
          };
          phillipgreenii.programs.pg-connector = {
            enable = true;
            attention.sources = connectorSources;
          };
        }
      ];
    }).config;

  summarize = c: {
    sources = c.phillipgreenii.programs.pg-connector.attention.sources;
    hasPlugin = builtins.elem pkgs.pg-desk-attention c.home.packages;
    hasDesk = builtins.elem pkgs.pg-desk c.home.packages;
  };
in
{
  # Plugin on, connector already registers a source of its own.
  enabled = summarize (evaluate {
    pluginEnable = true;
    connectorSources = [ "pg-connector-alert-pagerduty" ];
  });
  # Plugin on, connector registers the standalone-Alertmanager alert backend
  # as its attention source: pg-desk-attention is appended after it, so the
  # new source name is accepted next to (and ordered before) the plugin.
  enabledAlertmanager = summarize (evaluate {
    pluginEnable = true;
    connectorSources = [ "pg-connector-alert-alertmanager" ];
  });
  # Plugin on, no other source.
  enabledAlone = summarize (evaluate {
    pluginEnable = true;
  });
  # Default: the option is off and changes nothing.
  disabled = summarize (evaluate {
    pluginEnable = false;
    connectorSources = [ "pg-connector-alert-pagerduty" ];
  });
}
