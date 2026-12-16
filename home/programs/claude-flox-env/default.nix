# Runs every Claude Code Bash command inside the flox environment of the
# checkout the command runs in.
#
# Operator rulings (Phillip, 2026-12-15, verbatim):
#   - "i agree that interactive agents should enable flox if it is there."
#   - "any agent working againt the monorepo should activate flox for the
#     worktree for which they are working."
#   - "if flox fails, then that should be a large and loud failure.  not having
#     flox isn't a good state to be in."
#
# Mechanism: a SessionStart hook writes ONE line into its own CLAUDE_ENV_FILE,
# `. <prelude>`. Claude Code sources that file in the shell of every Bash
# command, so the prelude decides from that command's own working directory
# (a cache read when warm, `flox activate` once per checkout and manifest.lock),
# prints a loud error and fails the command when activation fails, and applies
# nothing outside a flox checkout. SKIP_ZR_FLOX=1 bypasses it.
#
# The hook is a STANDALONE entry in ~/.claude/settings.json, never a
# claude-hook-router delegate: the router deliberately strips CLAUDE_ENV_FILE
# from delegates and handles no SessionStart event. Claude Code gives each hook
# its own env file, so this entry does not collide with other SessionStart hooks.
{
  config,
  lib,
  pkgs,
  ...
}:
let
  cfg = config.phillipgreenii.programs.claude-flox-env;
  marker = "claude-flox-env-session-start";
  hookCommand = "${cfg.sessionStartHook}";
  settings = "${config.home.homeDirectory}/.claude/settings.json";
in
{
  options.phillipgreenii.programs.claude-flox-env = {
    enable = lib.mkEnableOption "activating the flox environment of the current checkout before every Claude Code Bash command";
    package = lib.mkPackageOption pkgs "claude-flox-env" { };
    sessionStartHook = lib.mkOption {
      type = lib.types.package;
      default = pkgs.claude-flox-env-session-start;
      defaultText = lib.literalExpression "pkgs.claude-flox-env-session-start";
      description = ''
        The SessionStart hook command: writes `. <prelude>` into the hook's own
        CLAUDE_ENV_FILE. Its store path is registered as a standalone entry under
        `hooks.SessionStart` in `~/.claude/settings.json`, and the entry is removed
        again when the module is disabled.
      '';
    };
  };

  config = lib.mkMerge [
    (lib.mkIf cfg.enable { home.packages = [ cfg.package ]; })
    {
      # Runs in both states so disabling the module removes the entry.
      home.activation.claude-flox-env-hook = lib.hm.dag.entryAfter [ "writeBoundary" ] ''
        SETTINGS=${lib.escapeShellArg settings}
        if [ -f "$SETTINGS" ] || ${lib.boolToString cfg.enable}; then
          mkdir -p "$(dirname "$SETTINGS")"
          [ -f "$SETTINGS" ] || echo '{}' > "$SETTINGS"
          ${pkgs.jq}/bin/jq \
            --arg marker ${lib.escapeShellArg marker} \
            --arg cmd ${lib.escapeShellArg hookCommand} \
            --argjson enable ${lib.boolToString cfg.enable} '
            ((.hooks.SessionStart // [])
              | map(select(([.hooks[]?.command // ""] | any(contains($marker))) | not)))
              as $kept
            | ($kept + (if $enable then [{hooks: [{type: "command", command: $cmd}]}] else [] end))
              as $next
            | if ($next | length) > 0 then .hooks.SessionStart = $next
              else del(.hooks.SessionStart) end
            | if (.hooks // {}) == {} then del(.hooks) else . end
          ' "$SETTINGS" > "$SETTINGS.tmp" && mv -f "$SETTINGS.tmp" "$SETTINGS"
        fi
      '';
    }
  ];
}
