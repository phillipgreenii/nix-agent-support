# shellcheck shell=bash

show_help() {
  cat <<'HELP'
claude-pane-status: print a tmux-styled status label for the Claude Code sessions in a tmux window

Usage: claude-pane-status --window WINDOW_ID [OPTIONS]

Reads Claude Code's per-process registry (sessions/*.json), keeps the sessions that are
still alive, and prints one label for the window: the most urgent session wins
(waiting > idle > working). Prints nothing when the window has no Claude session, so a
tmux window entry falls back to what it showed before. Always exits 0 for a valid call.

Options:
  --window ID          tmux window id, for example @3 (tmux #{window_id}) (required)
  --registry-dir DIR   Claude registry directory (default: $CLAUDE_CONFIG_DIR/sessions or ~/.claude/sessions)
  --cache-dir DIR      scan cache directory (default: $XDG_RUNTIME_DIR/claude-pane-status, else ~/.cache/claude-pane-status)
  --ttl SECONDS        how long one scan stays fresh (default: 5)
  --expire SECONDS     show nothing when the cached scan is older than this (default: 30)
  -h, --help           Show this help message
  -v, --version        Show version information

Environment: CPS_COLOR_WAITING, CPS_COLOR_IDLE, CPS_COLOR_WORKING and CPS_GLYPH_WAITING,
CPS_GLYPH_IDLE, CPS_GLYPH_WORKING override the colours (#rrggbb) and glyphs.
CPS_DETAIL=full adds the session name and the waiting reason; the default is the glyph alone.
HELP
}

die_usage() {
  echo "claude-pane-status: $1" >&2
  echo "Try 'claude-pane-status --help'." >&2
  exit 2
}

window=""
registry_dir=""
cache_dir=""

while [[ $# -gt 0 ]]; do
  case $1 in
  -h | --help)
    show_help
    exit 0
    ;;
  --window)
    [[ $# -ge 2 ]] || die_usage "--window needs a value"
    window=$2
    shift
    ;;
  --registry-dir)
    [[ $# -ge 2 ]] || die_usage "--registry-dir needs a value"
    registry_dir=$2
    shift
    ;;
  --cache-dir)
    [[ $# -ge 2 ]] || die_usage "--cache-dir needs a value"
    cache_dir=$2
    shift
    ;;
  --ttl)
    [[ $# -ge 2 && $2 =~ ^[0-9]+$ ]] || die_usage "--ttl needs a whole number of seconds"
    # shellcheck disable=SC2034  # read by claude-pane-status-lib
    CPS_TTL=$2
    shift
    ;;
  --expire)
    [[ $# -ge 2 && $2 =~ ^[0-9]+$ ]] || die_usage "--expire needs a whole number of seconds"
    # shellcheck disable=SC2034  # read by claude-pane-status-lib
    CPS_EXPIRE=$2
    shift
    ;;
  -*) die_usage "unknown option: $1" ;;
  *) die_usage "unexpected argument: $1" ;;
  esac
  shift
done

[[ $window =~ ^@[0-9]+$ ]] || die_usage "--window must be a tmux window id such as @3"

# shellcheck disable=SC2034  # read by claude-pane-status-lib
CPS_REGISTRY_DIR=${registry_dir:-${CLAUDE_CONFIG_DIR:-$HOME/.claude}/sessions}
out=${cache_dir:-${XDG_RUNTIME_DIR:-${XDG_CACHE_HOME:-$HOME/.cache}}/claude-pane-status}

cps_now
cps_refresh_if_due "$out" "$CPS_NOW_VALUE" || true
cps_read_window "$out" "$window" "$CPS_NOW_VALUE"
