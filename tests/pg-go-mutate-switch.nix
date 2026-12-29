# Eval-level test of the pg-go-mutate plugin switch: the plugin `requires` the
# `pg-go-mutate` feature (phillipgreenii.programs.pg-go-mutate, declared by nix-repo-base), so
# the plugin is on exactly when the feature is on and no override can turn it on while the
# tool is missing. The marketplaces module is the real one and the plugin entry is built from
# the REAL plugin.json; the home-manager options and the repo-base feature declaration are
# stubbed. Consumed by checks.<system>.test-pg-go-mutate-switch.
{ lib, pkgs }:
let
  marketplaceName = "example-marketplace-local";
  manifest = builtins.fromJSON (
    builtins.readFile ../claude-marketplace/pg-go-mutate/.claude-plugin/plugin.json
  );
  marketplace = pkgs.runCommand "example-marketplace" {
    passthru = {
      inherit marketplaceName;
      plugins = [
        {
          inherit (manifest) name version defaultEnabled;
          key = "${manifest.name}@${marketplaceName}";
          requires = manifest.requires or [ ];
        }
      ];
    };
  } "mkdir $out";
  key = "pg-go-mutate@${marketplaceName}";

  stub =
    { lib, ... }:
    {
      options.home = {
        homeDirectory = lib.mkOption {
          type = lib.types.str;
          default = "/example/home";
        };
        file = lib.mkOption {
          type = lib.types.attrsOf lib.types.anything;
          default = { };
        };
      };
      options.phillipgreenii.programs = {
        pg-go-mutate.enable = lib.mkEnableOption "pg-go-mutate (stub of the nix-repo-base module)";
        claude-code = {
          enable = lib.mkEnableOption "claude-code";
          settings = lib.mkOption {
            type = lib.types.attrsOf lib.types.anything;
            default = { };
          };
        };
      };
    };

  evaluate =
    extra:
    lib.evalModules {
      specialArgs = { inherit pkgs lib; };
      modules = [
        ../home/programs/claude-marketplaces/default.nix
        stub
        {
          phillipgreenii.programs.claude-code.enable = true;
          phillipgreenii.programs.claude-code.marketplaces.nixProvided = [ marketplace ];
        }
      ]
      ++ extra;
    };

  pluginOn = c: c.config.phillipgreenii.programs.claude-code.settings.enabledPlugins.${key} or false;

  featureOn = evaluate [ { phillipgreenii.programs.pg-go-mutate.enable = true; } ];
  featureOff = evaluate [ ];
  featureOnOverrideOff = evaluate [
    {
      phillipgreenii.programs.pg-go-mutate.enable = true;
      phillipgreenii.programs.claude-code.marketplaces.overrides.pg-go-mutate = false;
    }
  ];
  featureOffOverrideOn = evaluate [
    { phillipgreenii.programs.claude-code.marketplaces.overrides.pg-go-mutate = true; }
  ];

  failuresOf = cs: builtins.attrNames (lib.filterAttrs (_: ok: !ok) cs);

  cases = {
    manifestRequiresFeature = builtins.elem "pg-go-mutate" manifest.requires;
    a_featureOnPluginOn = pluginOn featureOn;
    b_featureOffPluginOff = !(pluginOn featureOff);
    c_overrideOffDisablesPlugin = !(pluginOn featureOnOverrideOff);
    d_overrideCannotEnableWithoutFeature = !(pluginOn featureOffOverrideOn);
  };

  negativeFixture = {
    deliberateFailure = pluginOn featureOff;
    deliberatePass = !(pluginOn featureOff);
  };
  allCases = cases // {
    h_harnessReportsDeliberateFailure = failuresOf negativeFixture == [ "deliberateFailure" ];
  };
in
{
  cases = allCases;
  failures = failuresOf allCases;
}
