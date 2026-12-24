# Eval-level test of the bash-lsp switch: phillipgreenii.programs.bash-language-server.enable
# defaults from claude-code.enable, installs the package, and the bash-lsp plugin requires it,
# so the plugin is never enabled while its binary is missing. The bash-language-server and
# marketplaces modules are the real ones and the plugin entry is built from the REAL plugin.json;
# the home-manager options are stubbed. Consumed by checks.<system>.test-bash-lsp-switch.
{ lib, pkgs }:
let
  marketplaceName = "example-marketplace-local";
  manifest = builtins.fromJSON (
    builtins.readFile ../claude-marketplace/bash-lsp/.claude-plugin/plugin.json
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
  key = "bash-lsp@${marketplaceName}";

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
        packages = lib.mkOption {
          type = lib.types.listOf lib.types.package;
          default = [ ];
        };
      };
      options.phillipgreenii.programs.claude-code = {
        enable = lib.mkEnableOption "claude-code";
        settings = lib.mkOption {
          type = lib.types.attrsOf lib.types.anything;
          default = { };
        };
      };
    };

  evaluate =
    extra:
    lib.evalModules {
      specialArgs = { inherit pkgs lib; };
      modules = [
        ../home/programs/bash-language-server/default.nix
        ../home/programs/claude-marketplaces/default.nix
        stub
        { phillipgreenii.programs.claude-code.marketplaces.nixProvided = [ marketplace ]; }
      ]
      ++ extra;
    };

  p = c: c.config.phillipgreenii.programs;
  pluginOn = c: (p c).claude-code.settings.enabledPlugins.${key} or false;
  installed = c: builtins.elem pkgs.bash-language-server c.config.home.packages;

  claudeOn = evaluate [ { phillipgreenii.programs.claude-code.enable = true; } ];
  claudeOff = evaluate [ ];
  vetoed = evaluate [
    {
      phillipgreenii.programs.claude-code.enable = true;
      phillipgreenii.programs.bash-language-server.enable = false;
    }
  ];
  vetoedOverride = evaluate [
    {
      phillipgreenii.programs = {
        claude-code = {
          enable = true;
          marketplaces.overrides.bash-lsp = true;
        };
        bash-language-server.enable = false;
      };
    }
  ];

  failuresOf = cs: builtins.attrNames (lib.filterAttrs (_: ok: !ok) cs);

  cases = {
    manifestRequiresFeature = builtins.elem "bash-language-server" manifest.requires;
    a_claudeOnFeatureOn = (p claudeOn).bash-language-server.enable == true;
    a_claudeOnInstalled = installed claudeOn;
    a_claudeOnPluginOn = pluginOn claudeOn;
    b_claudeOffFeatureOff = (p claudeOff).bash-language-server.enable == false;
    b_claudeOffNotInstalled = !(installed claudeOff);
    b_claudeOffPluginOff = !(pluginOn claudeOff);
    c_vetoNotInstalled = !(installed vetoed);
    c_vetoPluginOff = !(pluginOn vetoed);
    d_overrideCannotReenable = !(pluginOn vetoedOverride);
  };

  negativeFixture = {
    deliberateFailure = installed claudeOff;
    deliberatePass = !(installed claudeOff);
  };
  allCases = cases // {
    h_harnessReportsDeliberateFailure = failuresOf negativeFixture == [ "deliberateFailure" ];
  };
in
{
  cases = allCases;
  failures = failuresOf allCases;
}
