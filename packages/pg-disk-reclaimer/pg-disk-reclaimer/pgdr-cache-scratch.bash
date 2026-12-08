# shellcheck shell=bash
# pgdr-cache-scratch.bash: the sweep behind the pg-disk-reclaimer registry item
# `cache-scratch-entries`. It removes TOP-LEVEL entries of ~/.cache that agents
# left behind as scratch (despite the rule that scratch belongs under
# CLAUDE_CODE_TMPDIR) and that nothing has touched for a long time.
#
# ONE entry point:
#
#   pgdr_cache_scratch <dry|apply|size> <min-days> <allowlist-file>
#
# Sourced by ABSOLUTE store path from registry commands of the form
#   : ; ( . <lib> && pgdr_cache_scratch apply 30 <allowlist> )
# The `( )` subshell matters for the same reason as in pgdr-tmp-sweep.bash: the
# CLI runs a registry command by a bare in-process `eval`. This file never calls
# `exit`.
#
# INPUTS. The cache directory is "$HOME/.cache" (tests point HOME at a fixture).
# ALLOWLIST_FILE holds one top-level entry NAME per line (tool caches and tool
# state that must never be swept); blank lines are ignored.
#
# CANDIDATES. A top-level entry E of the cache directory is removed when ALL hold:
#   1. its name is not in the allowlist;
#   2. it is not a symlink and is owned by the user;
#   3. nothing at or under E, the whole tree, has a modification time newer than
#      MIN-DAYS days (find -mmin, no -type filter, symlinks not followed);
#   4. no process has a file open at or under E (lsof, captured once; a failed or
#      empty capture refuses with status 2 and removes nothing).
# Removal runs `chmod -R u+rwX` first (Go module trees are read-only), then rm -rf,
# after re-checking rule 3 at the moment of removal.
#
# MODES. dry prints `would remove: <path> (<KiB> KiB)` for exactly the entries
# apply would remove; apply prints `removed: <path>`; size prints one integer, the
# KiB (du -sk) summed over every non-allowlisted entry whatever its age (an upper
# bound: it includes entries the age and open-file rules keep). Diagnostics go to
# stderr, the last line of dry and apply is a summary. Status: 0 ok, 2 refused
# (nothing removed), 3 a removal failed.
#
# Portability: bash 3.2 syntax, only flags common to BSD and GNU find/chmod/rm/du,
# tolerant of set -e/-u/pipefail.

# pgdr_cache_log: one diagnostic line on stderr.
pgdr_cache_log() {
  printf 'pgdr-cache-scratch: %s\n' "$*" >&2
}

# pgdr_cache_lsof ARGS...: run lsof. PGDR_TOOL_LSOF (an absolute path the package
# pins) wins, else lsof on PATH, else /usr/sbin/lsof (macOS; not on a launchd PATH).
pgdr_cache_lsof() {
  local bin="${PGDR_TOOL_LSOF:-}"
  if [ -z "$bin" ]; then
    if command -v lsof >/dev/null 2>&1; then
      bin=lsof
    elif [ -x /usr/sbin/lsof ]; then
      bin=/usr/sbin/lsof
    else
      bin=lsof
    fi
  fi
  "$bin" "$@"
}

# pgdr_cache_allowed NAME ALLOWLIST-FILE: true when NAME is on the allowlist.
pgdr_cache_allowed() {
  local name="${1:-}" file="${2:-}" line
  while IFS= read -r line || [ -n "$line" ]; do
    [ -n "$line" ] || continue
    [ "$line" = "$name" ] && return 0
  done <"$file"
  return 1
}

# pgdr_cache_recent ENTRY MINUTES: true when anything at or under ENTRY was
# modified within MINUTES.
pgdr_cache_recent() {
  local find_bin="${PGDR_TOOL_FIND:-find}" hit
  hit="$("$find_bin" "$1" -mmin "-$2" -print -quit 2>/dev/null)" || true
  [ -n "$hit" ]
}

# pgdr_cache_open ENTRY: true when a captured open-file path is ENTRY or under it.
pgdr_cache_open() {
  local e="${1:-}"
  printf '%s\n' "$_PGDR_CACHE_LSOF" | awk -v p="$e/" -v x="$e" \
    'index($0, p) == 1 || $0 == x { f = 1; exit } END { exit !f }'
}

# pgdr_cache_capture: capture the open-file paths ONCE into _PGDR_CACHE_LSOF (one
# absolute path per line). Fails closed: an lsof error or an empty capture
# returns 2.
pgdr_cache_capture() {
  local out
  _PGDR_CACHE_LSOF=""
  if ! out="$(pgdr_cache_lsof -n -w -Fn 2>/dev/null)" && [ -z "$out" ]; then
    pgdr_cache_log "refusing: lsof failed, cannot tell which files are open"
    return 2
  fi
  if [ -z "$out" ]; then
    pgdr_cache_log "refusing: lsof printed nothing, cannot tell which files are open"
    return 2
  fi
  _PGDR_CACHE_LSOF="$(printf '%s\n' "$out" | awk '/^n\// { print substr($0, 2) }')"
  return 0
}

# pgdr_cache_scratch MODE MIN-DAYS ALLOWLIST-FILE
pgdr_cache_scratch() {
  local mode="${1:-}" days="${2:-}" allow="${3:-}"
  local cache="${HOME:-}/.cache" find_bin="${PGDR_TOOL_FIND:-find}"
  local chmod_bin="${PGDR_TOOL_CHMOD:-chmod}" rm_bin="${PGDR_TOOL_RM:-rm}"
  local e name kib minutes total=0 n=0 fails=0
  case "$mode" in dry | apply | size) ;; *)
    pgdr_cache_log "refusing: mode must be dry, apply or size"
    return 2
    ;;
  esac
  case "$days" in '' | *[!0-9]* | 0)
    pgdr_cache_log "refusing: min-days must be a positive integer"
    return 2
    ;;
  esac
  if [ ! -r "$allow" ]; then
    pgdr_cache_log "refusing: allowlist file '$allow' is not readable"
    return 2
  fi
  case "${HOME:-}" in /?*) ;; *)
    pgdr_cache_log "refusing: HOME is not an absolute path"
    return 2
    ;;
  esac
  minutes=$((days * 1440))
  if [ ! -d "$cache" ] || [ -L "$cache" ]; then
    [ "$mode" = size ] && echo 0
    return 0
  fi
  if [ "$mode" != size ]; then
    pgdr_cache_capture || return 2
  fi
  while IFS= read -r -d '' e; do
    name="${e##*/}"
    pgdr_cache_allowed "$name" "$allow" && continue
    [ -L "$e" ] && continue
    if [ "$mode" = size ]; then
      kib="$(du -sk "$e" 2>/dev/null | {
        read -r k _
        echo "${k:-0}"
      })"
      total=$((total + ${kib:-0}))
      continue
    fi
    [ -O "$e" ] || {
      pgdr_cache_log "skipping '$name': not owned by this user"
      continue
    }
    pgdr_cache_recent "$e" "$minutes" && continue
    pgdr_cache_open "$e" && continue
    kib="$(du -sk "$e" 2>/dev/null | {
      read -r k _
      echo "${k:-0}"
    })"
    if [ "$mode" = dry ]; then
      printf 'would remove: %s (%s KiB)\n' "$e" "${kib:-0}"
      n=$((n + 1))
      continue
    fi
    # Re-check at removal time: something may have written since the scan.
    if pgdr_cache_recent "$e" "$minutes"; then
      continue
    fi
    if "$chmod_bin" -R u+rwX "$e" 2>/dev/null; then :; fi
    if "$rm_bin" -rf -- "$e" 2>/dev/null && [ ! -e "$e" ]; then
      printf 'removed: %s\n' "$e"
      n=$((n + 1))
    else
      pgdr_cache_log "failed to remove '$e'"
      fails=$((fails + 1))
    fi
  done < <("$find_bin" "$cache" -mindepth 1 -maxdepth 1 -print0 2>/dev/null)
  if [ "$mode" = size ]; then
    echo "$total"
    return 0
  fi
  printf 'cache-scratch: %s %s, %s failed\n' "$n" "$([ "$mode" = dry ] && echo 'would be removed' || echo removed)" "$fails"
  [ "$fails" -eq 0 ] || return 3
  return 0
}
