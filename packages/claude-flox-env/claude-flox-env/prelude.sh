# shellcheck shell=bash
# claude-flox-env prelude. Claude Code sources this (one line in the
# SessionStart hook's CLAUDE_ENV_FILE) in the shell of EVERY Bash command, so
# it decides from that command's own $PWD. It MUST stay valid in both zsh and
# bash, and cost only a git rev-parse and a cache read when the cache is warm.
# `@helper@` is replaced with the helper's store path at build time.
#
# When activation fails the helper has already printed the loud message on
# stderr; the shell exits non-zero before the command runs.
__cfe_out=$("@helper@" "$PWD") || {
  __cfe_rc=$?
  unset __cfe_out
  exit "$__cfe_rc"
}
eval "$__cfe_out"
unset __cfe_out __cfe_rc
