{
  pkgs,
  bashBuilders,
}:
let
  claude-flox-env = pkgs.callPackage ./claude-flox-env {
    inherit (bashBuilders) mkBashScript;
    inherit pkgs;
  };

  # The prelude Claude Code sources before every Bash command: the shipped
  # prelude.sh with the helper's store path filled in, so the hook never
  # depends on PATH.
  prelude = pkgs.writeText "claude-flox-env-prelude.sh" (
    builtins.replaceStrings [ "@helper@" ] [ "${claude-flox-env.script}/bin/claude-flox-env" ] (
      builtins.readFile ./claude-flox-env/prelude.sh
    )
  );

  # The SessionStart hook command: writes the one line that sources the
  # prelude into this hook's own CLAUDE_ENV_FILE.
  sessionStartHook = pkgs.writeShellScript "claude-flox-env-session-start" ''
    printf '%s\n' '. ${prelude}' >>"''${CLAUDE_ENV_FILE:?CLAUDE_ENV_FILE is not set}"
  '';
in
{
  inherit claude-flox-env prelude sessionStartHook;
  inherit (claude-flox-env) packages tldr;
  checks = {
    test-claude-flox-env = claude-flox-env.check;
  };
}
