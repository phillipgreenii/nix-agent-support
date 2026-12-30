# claude-pane-status: tints the Claude icon of each tmux window by the state of the Claude Code
# sessions in it (waiting / idle / working), read from Claude's own session registry.
#
# The command is installed whenever Claude Code is, and it is harmless without tmux (it
# is only ever called from a tmux format). Wiring it into the window list goes through an
# extension point that the tmux module declares
# (`phillipgreenii.programs.tmux.windowIconColorCommands`, in the personal flake): this flake
# has no input on that module, so the definition is gated on the option's DECLARATION, never
# on `mkIf` alone (a definition of an undeclared option errors even under `mkIf false`). A
# machine without that tmux module simply gets the command and no wiring.
{
  config,
  lib,
  options,
  pkgs,
  ...
}:
let
  cfg = config.phillipgreenii.programs.claude-pane-status;
  tmuxExtensionDeclared = options.phillipgreenii.programs ? tmux;
in
{
  options.phillipgreenii.programs.claude-pane-status = {
    enable = lib.mkOption {
      type = lib.types.bool;
      default = config.phillipgreenii.programs.claude-code.enable;
      defaultText = lib.literalExpression "config.phillipgreenii.programs.claude-code.enable";
      example = true;
      description = ''
        Install claude-pane-status, which prints the status colour of the Claude Code sessions
        in a tmux window. Defaults on exactly when Claude Code is, since it exists only to
        serve Claude Code sessions.
      '';
    };

    package = lib.mkPackageOption pkgs "claude-pane-status" { };

    tmux.integrate = lib.mkOption {
      type = lib.types.bool;
      default = true;
      example = false;
      description = ''
        Tint the Claude icon of every tmux window-list entry by session state. Has an effect only where the tmux
        module (`phillipgreenii.programs.tmux`) is imported; elsewhere it is ignored.
      '';
    };
  };

  config = lib.mkIf cfg.enable (
    lib.mkMerge [
      {
        home.packages = [ cfg.package ];

        programs.tldr.customPages = lib.mkIf config.programs.tldr.enable {
          claude-pane-status = {
            platform = "common";
            source = "${cfg.package}/share/tldr/pages.common/claude-pane-status.md";
          };
        };
      }
      (lib.optionalAttrs tmuxExtensionDeclared {
        phillipgreenii.programs.tmux.windowIconColorCommands = lib.mkIf cfg.tmux.integrate [
          "${cfg.package}/bin/claude-pane-status --window"
        ];
      })
    ]
  );
}
