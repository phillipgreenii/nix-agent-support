# Eval-level test of phillipgreenii.programs.beads.doltCli.enable: the dolt command is
# installed by default and left out when the option is off, and bd itself is installed either
# way. The beads module is the real one; packages and home-manager options are stubbed.
# Consumed by checks.<system>.test-beads-dolt-cli.
{ lib }:
let
  stubPkg = name: {
    type = "derivation";
    inherit name;
    outPath = "/example/${name}";
  };
  pkgs = {
    llm-agentsPkgs.beads = stubPkg "beads";
    bd-reconcile-types = stubPkg "bd-reconcile-types";
    unstable.dolt = stubPkg "dolt";
  };

  anything = lib.mkOption {
    type = lib.types.attrsOf lib.types.anything;
    default = { };
  };
  homeStub.options = {
    assertions = lib.mkOption {
      type = lib.types.listOf lib.types.anything;
      default = [ ];
    };
    home = {
      packages = lib.mkOption {
        type = lib.types.listOf lib.types.package;
        default = [ ];
      };
      activation = anything;
      sessionVariables = anything;
    };
    programs = {
      tldr = {
        enable = lib.mkEnableOption "tldr";
        customPages = anything;
      };
      bash.initExtra = lib.mkOption {
        type = lib.types.lines;
        default = "";
      };
      zsh.initContent = lib.mkOption {
        type = lib.types.lines;
        default = "";
      };
    };
    phillipgreenii.programs = {
      bash.enable = lib.mkEnableOption "bash";
      zsh.enable = lib.mkEnableOption "zsh";
    };
  };

  packagesWith =
    beads:
    map (p: p.name)
      (lib.evalModules {
        specialArgs = { inherit pkgs; };
        modules = [
          homeStub
          ../home/programs/beads
          { phillipgreenii.programs.beads = beads; }
        ];
      }).config.home.packages;
in
{
  failures = map (f: f.name) (
    lib.runTests {
      testDoltInstalledByDefault = {
        expr = lib.elem "dolt" (packagesWith {
          enable = true;
        });
        expected = true;
      };
      testDoltLeftOut = {
        expr = lib.sort lib.lessThan (packagesWith {
          enable = true;
          doltCli.enable = false;
        });
        expected = [
          "bd-reconcile-types"
          "beads"
        ];
      };
    }
  );
}
