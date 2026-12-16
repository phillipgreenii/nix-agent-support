# Eval-level test of the support-request home module: the module is evaluated against stubs of
# the options it writes (home.packages, programs.tldr, the beads custom-type list) and of the
# claude-code switch its enable flag defaults to. Consumed by
# checks.<system>.test-support-request-hm.
#
# All values are EXAMPLE values.
{ lib, pkgs }:
let
  fakePkg = pkgs.writeShellScriptBin "support-request" "exit 0";

  stubs = _: {
    options = {
      home.packages = lib.mkOption {
        type = lib.types.listOf lib.types.package;
        default = [ ];
      };
      programs.tldr = {
        enable = lib.mkOption {
          type = lib.types.bool;
          default = false;
        };
        customPages = lib.mkOption {
          type = lib.types.attrsOf lib.types.anything;
          default = { };
        };
      };
      # The real option lives in the beads module (list of strings, merged by concatenation).
      phillipgreenii.programs.beads.customTypes = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        default = [ ];
      };
      phillipgreenii.programs.claude-code.enable = lib.mkOption {
        type = lib.types.bool;
        default = false;
      };
    };
  };

  evaluate =
    {
      claudeCode ? false,
      tldr ? false,
      enable ? null,
      extra ? [ ],
    }:
    (lib.evalModules {
      specialArgs = { inherit pkgs lib; };
      modules = [
        stubs
        ../home/programs/support-request/default.nix
        {
          phillipgreenii.programs.claude-code.enable = claudeCode;
          programs.tldr.enable = tldr;
          phillipgreenii.programs.support-request.package = fakePkg;
        }
        (lib.optionalAttrs (enable != null) {
          phillipgreenii.programs.support-request.enable = enable;
        })
      ]
      ++ extra;
    }).config;

  enabled = evaluate {
    enable = true;
    tldr = true;
  };
  enabledNoTldr = evaluate { enable = true; };
  disabled = evaluate {
    enable = false;
    tldr = true;
  };
  followsClaudeOn = evaluate { claudeCode = true; };
  followsClaudeOff = evaluate { claudeCode = false; };
  otherTypeKept = evaluate {
    enable = true;
    extra = [ { phillipgreenii.programs.beads.customTypes = [ "handoff" ]; } ];
  };

  cases = {
    enabledInstallsPackage = builtins.elem fakePkg enabled.home.packages;
    enabledAppendsType = enabled.phillipgreenii.programs.beads.customTypes == [ "support-request" ];
    enabledRegistersTldr =
      enabled.programs.tldr.customPages.support-request.source
      == "${fakePkg}/share/tldr/pages.common/support-request.md"
      && enabled.programs.tldr.customPages.support-request.platform == "common";
    tldrOnlyUnderTldr = enabledNoTldr.programs.tldr.customPages == { };
    enabledWithoutTldrStillInstalls =
      builtins.elem fakePkg enabledNoTldr.home.packages
      && enabledNoTldr.phillipgreenii.programs.beads.customTypes == [ "support-request" ];
    disabledInstallsNothing = !(builtins.elem fakePkg disabled.home.packages);
    disabledAppendsNothing = disabled.phillipgreenii.programs.beads.customTypes == [ ];
    disabledRegistersNoTldr = disabled.programs.tldr.customPages == { };
    defaultFollowsClaudeOn = followsClaudeOn.phillipgreenii.programs.support-request.enable;
    defaultFollowsClaudeOff = !followsClaudeOff.phillipgreenii.programs.support-request.enable;
    appendMergesWithOthers =
      lib.sort lib.lessThan otherTypeKept.phillipgreenii.programs.beads.customTypes == [
        "handoff"
        "support-request"
      ];
  };
in
{
  failures = lib.attrNames (lib.filterAttrs (_: ok: !ok) cases);
  inherit cases;
}
