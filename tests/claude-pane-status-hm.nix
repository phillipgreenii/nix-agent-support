# Eval-level test of the claude-pane-status home module: the command is installed when Claude
# Code is, and it is wired into tmux's window list ONLY where the tmux extension option is
# declared (this flake has no input on the personal tmux module, so its option is stubbed here
# with the type the real module declares). The module is the real one; the home-manager
# options are stubbed. Consumed by checks.<system>.test-claude-pane-status-hm.
{ lib, pkgs }:
let
  fakePackage = pkgs.runCommand "claude-pane-status-fake" { } ''
    mkdir -p $out/bin
    echo '#!/bin/sh' > $out/bin/claude-pane-status
    chmod +x $out/bin/claude-pane-status
  '';

  stubBase =
    { lib, ... }:
    {
      options = {
        home.packages = lib.mkOption {
          type = lib.types.listOf lib.types.package;
          default = [ ];
        };
        programs.tldr = {
          enable = lib.mkEnableOption "tldr";
          customPages = lib.mkOption {
            type = lib.types.attrsOf lib.types.anything;
            default = { };
          };
        };
        phillipgreenii.programs.claude-code.enable = lib.mkEnableOption "claude-code";
      };
    };

  # What the personal tmux module declares (a list of commands that receive the window id).
  stubTmux =
    { lib, ... }:
    {
      options.phillipgreenii.programs.tmux.windowIconColorCommands = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        default = [ ];
      };
    };

  evaluate =
    extra:
    lib.evalModules {
      specialArgs = { inherit pkgs lib; };
      modules = [
        ../home/programs/claude-pane-status/default.nix
        stubBase
        { phillipgreenii.programs.claude-pane-status.package = fakePackage; }
      ]
      ++ extra;
    };

  claudeOn = {
    phillipgreenii.programs.claude-code.enable = true;
  };
  p = c: c.config.phillipgreenii.programs;
  installed = c: builtins.elem fakePackage c.config.home.packages;
  wiring = c: (p c).tmux.windowIconColorCommands;

  withoutTmuxModule = evaluate [ claudeOn ];
  withTmuxModule = evaluate [
    stubTmux
    claudeOn
  ];
  claudeOff = evaluate [ stubTmux ];
  notIntegrated = evaluate [
    stubTmux
    claudeOn
    { phillipgreenii.programs.claude-pane-status.tmux.integrate = false; }
  ];
  vetoed = evaluate [
    stubTmux
    claudeOn
    { phillipgreenii.programs.claude-pane-status.enable = false; }
  ];

  failuresOf = cs: builtins.attrNames (lib.filterAttrs (_: ok: !ok) cs);

  cases = {
    # Claude on, no tmux module imported: evaluates, installs, wires nothing.
    a_noTmuxModuleEvaluates = (p withoutTmuxModule).claude-pane-status.enable == true;
    a_noTmuxModuleInstalled = installed withoutTmuxModule;
    a_noTmuxModuleNoTmuxOption = !((p withoutTmuxModule) ? tmux);

    # Claude on, tmux module imported: installed and wired with the window id as last argument.
    b_installed = installed withTmuxModule;
    b_wired = wiring withTmuxModule == [ "${fakePackage}/bin/claude-pane-status --window" ];

    # Claude off: nothing installed, nothing wired (tmux keeps its previous behaviour).
    c_claudeOffNotInstalled = !(installed claudeOff);
    c_claudeOffNotWired = wiring claudeOff == [ ];

    # Opt-outs.
    d_integrateOffNotWired = wiring notIntegrated == [ ];
    d_integrateOffStillInstalled = installed notIntegrated;
    e_vetoNotInstalled = !(installed vetoed);
    e_vetoNotWired = wiring vetoed == [ ];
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
