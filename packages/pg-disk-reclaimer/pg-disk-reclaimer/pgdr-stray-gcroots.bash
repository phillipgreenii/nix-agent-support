# shellcheck shell=bash
# pgdr-stray-gcroots.bash: the scheduled backstop behind the pg-disk-reclaimer
# registry item `stray-nix-gcroots`. It lists (dry) and removes (apply) user-owned
# out-links that keep store paths alive through /nix/var/nix/gcroots/auto but that
# nothing intends to keep: the links a stray `nix build` leaves in a working
# directory, `~/.cache` and the like.
#
# ONE entry point:
#
#   pgdr_stray_gcroots <dry|apply> <min-minutes> <canonical-file> <swept-file>
#
# It is sourced by ABSOLUTE store path from registry commands of the form
#   : ; ( . <lib> && pgdr_stray_gcroots apply 10080 <canonical> <swept> )
# The `( )` subshell matters for the same reason as in pgdr-tmp-sweep.bash: the
# CLI runs a registry command by a bare in-process `eval`. This file never calls
# `exit`.
#
# INPUTS. The environment names the two directories the library reads:
#   PGDR_GCROOTS_AUTO_DIR  the auto GC-root directory (production value
#                          /nix/var/nix/gcroots/auto, rendered by the module)
#   PGDR_NIX_STORE_DIR     the store prefix (production value /nix/store)
# Both MUST be absolute. The tests point them at a fixture under the test root
# (tests/hermetic.bash), so a suite never sees the real roots.
#   CANONICAL_FILE: one shell glob per line (`*` also matches `/`): the roots that
#                   are kept on purpose. Blank lines are ignored.
#   SWEPT_FILE:     one swept tmp root per line, tab separated:
#                   <path> <marker> <depth> [<exempt>,<exempt>...]
#
# CANDIDATES. Each entry of the auto directory is a symlink to an out-link L. L is
# a candidate when ALL of these hold:
#   - L is an absolute path that is still a symlink whose target lies in the store;
#   - find L -maxdepth 0 -type l -user <uid> -mmin +MIN matches (find looks at the
#     link itself, `[ -O ]` would follow it);
#   - L matches no canonical glob;
#   - L is not an allowed link of any swept root.
# An allowed link of a swept root R (path, marker, depth d, exempt names) is a link
# whose parent directory, after symlink resolution, lies under the resolved R, with
# L at least d+1 components below R, where the first component is not exempt and no
# component starts with `.sweeping.`. Such a link sits strictly inside a swept unit
# (which the tmp sweep removes whole), never at a depth the sweep skips. A root
# counts only while <path>/<marker> exists. A link under an exempt first component
# (`R/shared/...`) is NOT inside a unit, so it stays a candidate.
#
# APPLY re-checks each candidate and runs `rm -f -- L`. It never touches the
# root-owned auto entries (GC drops dangling ones), the store or any directory.
# DRY prints exactly the list apply would remove, one path per line; apply prints
# `removed: <path>`. Diagnostics go to stderr, the last line is a summary.
# Status: 0 ok, 2 refused or unreadable (nothing removed), 3 a removal failed.
#
# Portability: bash 3.2 syntax, only flags common to BSD and GNU find and
# readlink (no -f), tolerant of set -e/-u/pipefail.

# pgdr_stray_log: one diagnostic line on stderr.
pgdr_stray_log() {
  printf 'pgdr-stray-gcroots: %s\n' "$*" >&2
}

# pgdr_stray_uid: the uid whose out-links are candidates. A seam: the tests
# override it to stand for "a link owned by another uid", which cannot be built
# without root.
pgdr_stray_uid() {
  id -u
}

# pgdr_stray_in_swept PATH SWEPT_FILE: true when PATH is an allowed link of a
# swept root listed in SWEPT_FILE (see the header).
pgdr_stray_in_swept() {
  local l="${1:-}" swept="${2:-}" parent base phys rp rel full c1 comp exempt ex
  local rpath marker depth rest n skip
  parent="${l%/*}"
  base="${l##*/}"
  [ -n "$parent" ] || parent=/
  phys="$(CDPATH='' cd -P -- "$parent" 2>/dev/null && pwd -P)" || return 1
  [ -n "$phys" ] || return 1
  while IFS=$'\t' read -r rpath marker depth exempt || [ -n "${rpath:-}" ]; do
    [ -n "${rpath:-}" ] || continue
    [ -f "$rpath/$marker" ] || continue
    rp="$(CDPATH='' cd -P -- "$rpath" 2>/dev/null && pwd -P)" || continue
    case "$phys" in
    "$rp") rel="" ;;
    "$rp"/*) rel="${phys#"$rp"/}" ;;
    *) continue ;;
    esac
    if [ -n "$rel" ]; then
      full="$rel/$base"
    else
      full="$base"
    fi
    case "$depth" in
    '' | *[!0-9]*) continue ;;
    esac
    # components below the root
    rest="$full"
    n=0
    skip=0
    c1="${rest%%/*}"
    while [ -n "$rest" ]; do
      comp="${rest%%/*}"
      n=$((n + 1))
      case "$comp" in .sweeping.*) skip=1 ;; esac
      case "$rest" in
      */*) rest="${rest#*/}" ;;
      *) rest="" ;;
      esac
    done
    [ "$skip" -eq 0 ] || continue
    [ "$n" -ge $((depth + 1)) ] || continue
    skip=0
    if [ -n "${exempt:-}" ]; then
      local oldifs="$IFS"
      IFS=,
      for ex in $exempt; do
        [ "$ex" = "$c1" ] && skip=1
      done
      IFS="$oldifs"
    fi
    [ "$skip" -eq 0 ] || continue
    return 0
  done <"$swept"
  return 1
}

# pgdr_stray_canonical PATH CANONICAL_FILE: true when PATH matches a glob.
pgdr_stray_canonical() {
  local l="${1:-}" canon="${2:-}" pat
  while IFS= read -r pat || [ -n "$pat" ]; do
    [ -n "$pat" ] || continue
    # shellcheck disable=SC2254 # the glob is the point: shell-pattern semantics
    case "$l" in
    $pat) return 0 ;;
    esac
  done <"$canon"
  return 1
}

# pgdr_stray_candidate L MIN CANONICAL_FILE SWEPT_FILE UID: true when L is a
# candidate (see the header).
pgdr_stray_candidate() {
  local l="${1:-}" min="${2:-}" canon="${3:-}" swept="${4:-}" uid="${5:-}" target hit
  local readlink_bin="${PGDR_TOOL_READLINK:-readlink}" find_bin="${PGDR_TOOL_FIND:-find}"
  case "$l" in
  /*) ;;
  *) return 1 ;;
  esac
  case "$l" in
  *$'\n'*) return 1 ;;
  "$PGDR_NIX_STORE_DIR"/* | "$PGDR_GCROOTS_AUTO_DIR"/*) return 1 ;;
  esac
  [ -L "$l" ] || return 1
  target="$("$readlink_bin" -- "$l" 2>/dev/null)" || return 1
  case "$target" in
  "$PGDR_NIX_STORE_DIR"/*) ;;
  *) return 1 ;;
  esac
  hit="$("$find_bin" "$l" -maxdepth 0 -type l -user "$uid" -mmin "+$min" -print 2>/dev/null)" || return 1
  [ -n "$hit" ] || return 1
  if pgdr_stray_canonical "$l" "$canon"; then
    return 1
  fi
  if pgdr_stray_in_swept "$l" "$swept"; then
    return 1
  fi
  return 0
}

# pgdr_stray_list MIN CANONICAL_FILE SWEPT_FILE UID: print each candidate once.
pgdr_stray_list() {
  local min="${1:-}" canon="${2:-}" swept="${3:-}" uid="${4:-}" entry l seen=$'\n'
  local readlink_bin="${PGDR_TOOL_READLINK:-readlink}"
  for entry in "$PGDR_GCROOTS_AUTO_DIR"/*; do
    [ -L "$entry" ] || continue
    l="$("$readlink_bin" -- "$entry" 2>/dev/null)" || continue
    case "$seen" in *$'\n'"$l"$'\n'*) continue ;; esac
    seen="$seen$l"$'\n'
    if pgdr_stray_candidate "$l" "$min" "$canon" "$swept" "$uid"; then
      printf '%s\n' "$l"
    fi
  done
}

# pgdr_stray_gcroots MODE MIN-MINUTES CANONICAL_FILE SWEPT_FILE: the entry point.
pgdr_stray_gcroots() {
  local mode="${1:-}" min="${2:-}" canon="${3:-}" swept="${4:-}" uid l list n=0 failed=0
  local rm_bin="${PGDR_TOOL_RM:-rm}"
  case "$mode" in
  dry | apply) ;;
  *)
    pgdr_stray_log "mode must be dry or apply (got '$mode')"
    return 2
    ;;
  esac
  case "$min" in
  '' | *[!0-9]*)
    pgdr_stray_log "min-minutes must be a non-negative integer (got '$min')"
    return 2
    ;;
  esac
  case "${PGDR_GCROOTS_AUTO_DIR:-}" in
  /*) ;;
  *)
    pgdr_stray_log "PGDR_GCROOTS_AUTO_DIR must be an absolute path (got '${PGDR_GCROOTS_AUTO_DIR:-}')"
    return 2
    ;;
  esac
  case "${PGDR_NIX_STORE_DIR:-}" in
  /*) ;;
  *)
    pgdr_stray_log "PGDR_NIX_STORE_DIR must be an absolute path (got '${PGDR_NIX_STORE_DIR:-}')"
    return 2
    ;;
  esac
  if [ ! -d "$PGDR_GCROOTS_AUTO_DIR" ]; then
    pgdr_stray_log "the auto directory does not exist: $PGDR_GCROOTS_AUTO_DIR"
    return 2
  fi
  if [ ! -r "$canon" ] || [ ! -r "$swept" ]; then
    pgdr_stray_log "the canonical or swept roots file is unreadable"
    return 2
  fi
  if ! uid="$(pgdr_stray_uid)" || [ -z "$uid" ]; then
    pgdr_stray_log "cannot determine the uid"
    return 2
  fi
  list="$(pgdr_stray_list "$min" "$canon" "$swept" "$uid")"
  if [ "$mode" = dry ]; then
    [ -z "$list" ] || printf '%s\n' "$list"
    n=0
    [ -z "$list" ] || n="$(printf '%s\n' "$list" | wc -l | tr -d ' ')"
    pgdr_stray_log "dry: candidates=$n"
    return 0
  fi
  while IFS= read -r l; do
    [ -n "$l" ] || continue
    # re-check right before removing
    pgdr_stray_candidate "$l" "$min" "$canon" "$swept" "$uid" || continue
    if "$rm_bin" -f -- "$l"; then
      printf 'removed: %s\n' "$l"
      n=$((n + 1))
    else
      pgdr_stray_log "failed to remove: $l"
      failed=$((failed + 1))
    fi
  done <<EOF
$list
EOF
  pgdr_stray_log "apply: removed=$n failed=$failed"
  [ "$failed" -eq 0 ] || return 3
  return 0
}

# ---------------------------------------------------------------------------
# SIZE ESTIMATE (sizeMethod gcroot-closure-delta).
#
#   pgdr_stray_size <min-minutes> <canonical-file> <swept-file>
#
# Prints the KiB (bytes / 1024, integer division) that removing the candidates
# would let a GC free: narSize(live closure of ALL roots) minus narSize(live
# closure of the roots WITHOUT the candidates). Computed from nix's SQLite
# database, opened read-only, without running the collector. It extends the
# `nix-store-gc` sqlite-closure method and follows keep-derivations (a live path
# keeps its deriver) and keep-outputs (a live .drv keeps its DerivationOutputs).
#
# ENVIRONMENT, in addition to the two directories pgdr_stray_gcroots reads:
#   PGDR_NIX_DB            the nix database (production /nix/var/nix/db/db.sqlite)
#   PGDR_TOOL_NIX_STORE    nix-store, for `--gc --print-roots`
#   PGDR_TOOL_NIX          nix, for `config show keep-derivations|keep-outputs`
#   PGDR_TOOL_SQLITE3      sqlite3
# each falling back to its bare name.
#
# With no candidates it prints 0 and never opens the database or runs a tool.
# When a figure cannot be computed (unreadable database, a failing tool, no roots)
# it prints nothing and returns 1, so `reclaim` reports the size as unknown.
# ---------------------------------------------------------------------------

# pgdr_stray_roots_values: stdin is `nix-store --gc --print-roots` output
# (`<link> -> <store path>`); $1 is a newline-delimited candidate list to leave
# out. Prints the distinct store paths as a SQL VALUES list `('p'),('q')`
# (`(NULL)` when there are none). Roots named `{temp:*}` are dropped, as in the
# nix-store-gc method.
pgdr_stray_roots_values() {
  local drop="${1:-}" line link target out="" seen=$'\n'
  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in
    '{temp:'* | '"{temp:'*) continue ;;
    *' -> '*) ;;
    *) continue ;;
    esac
    link="${line% -> *}"
    target="${line##* -> }"
    case "$target" in
    "$PGDR_NIX_STORE_DIR"/*) ;;
    *) continue ;;
    esac
    if [ -n "$drop" ]; then
      case $'\n'"$drop"$'\n' in *$'\n'"$link"$'\n'*) continue ;; esac
    fi
    # keep only the store path itself, not a sub-path inside it
    target="${target#"$PGDR_NIX_STORE_DIR"/}"
    target="$PGDR_NIX_STORE_DIR/${target%%/*}"
    case "$seen" in *$'\n'"$target"$'\n'*) continue ;; esac
    seen="$seen$target"$'\n'
    target="${target//\'/\'\'}"
    out="$out${out:+,}('$target')"
  done
  printf '%s\n' "${out:-(NULL)}"
}

# pgdr_stray_closure_cte NAME ROOTS-CTE KEEP_DERIVATIONS KEEP_OUTPUTS: one
# recursive CTE, NAME(id), the live closure of ROOTS-CTE(p).
pgdr_stray_closure_cte() {
  local name="$1" roots="$2" keep_drv="$3" keep_out="$4"
  printf '%s(id) AS (\n  SELECT id FROM ValidPaths WHERE path IN (SELECT p FROM %s)\n' "$name" "$roots"
  printf '  UNION SELECT r.reference FROM Refs r JOIN %s l ON r.referrer = l.id\n' "$name"
  if [ "$keep_drv" = true ]; then
    printf '  UNION SELECT d.id FROM %s l JOIN ValidPaths p ON p.id = l.id JOIN ValidPaths d ON d.path = p.deriver\n' "$name"
  fi
  if [ "$keep_out" = true ]; then
    printf '  UNION SELECT o.id FROM %s l JOIN DerivationOutputs x ON x.reference = l.id JOIN ValidPaths o ON o.path = x.path\n' "$name"
  fi
  printf ')'
}

# pgdr_stray_nix_bool KEY: print true or false for a nix setting, from
# `nix config show KEY`; return 1 on any other answer.
pgdr_stray_nix_bool() {
  local nix_bin="${PGDR_TOOL_NIX:-nix}" v
  v="$("$nix_bin" --extra-experimental-features nix-command config show "$1" 2>/dev/null)" || return 1
  case "$v" in
  true | false) printf '%s\n' "$v" ;;
  *) return 1 ;;
  esac
}

pgdr_stray_size() {
  local min="${1:-}" canon="${2:-}" swept="${3:-}" uid list roots all_v kept_v keep_drv keep_out sql bytes
  local nix_store_bin="${PGDR_TOOL_NIX_STORE:-nix-store}" sqlite_bin="${PGDR_TOOL_SQLITE3:-sqlite3}"
  case "$min" in
  '' | *[!0-9]*)
    pgdr_stray_log "min-minutes must be a non-negative integer (got '$min')"
    return 2
    ;;
  esac
  case "${PGDR_GCROOTS_AUTO_DIR:-}" in
  /*) ;;
  *)
    pgdr_stray_log "PGDR_GCROOTS_AUTO_DIR must be an absolute path (got '${PGDR_GCROOTS_AUTO_DIR:-}')"
    return 2
    ;;
  esac
  case "${PGDR_NIX_STORE_DIR:-}" in
  /*) ;;
  *)
    pgdr_stray_log "PGDR_NIX_STORE_DIR must be an absolute path (got '${PGDR_NIX_STORE_DIR:-}')"
    return 2
    ;;
  esac
  if [ ! -d "$PGDR_GCROOTS_AUTO_DIR" ] || [ ! -r "$canon" ] || [ ! -r "$swept" ]; then
    pgdr_stray_log "the auto directory or a roots file is unreadable"
    return 2
  fi
  if ! uid="$(pgdr_stray_uid)" || [ -z "$uid" ]; then
    pgdr_stray_log "cannot determine the uid"
    return 2
  fi
  list="$(pgdr_stray_list "$min" "$canon" "$swept" "$uid")"
  if [ -z "$list" ]; then
    printf '0\n'
    return 0
  fi
  case "${PGDR_NIX_DB:-}" in
  /*) ;;
  *)
    pgdr_stray_log "PGDR_NIX_DB must be an absolute path (got '${PGDR_NIX_DB:-}')"
    return 2
    ;;
  esac
  [ -r "$PGDR_NIX_DB" ] || {
    pgdr_stray_log "the nix database is unreadable: $PGDR_NIX_DB"
    return 1
  }
  keep_drv="$(pgdr_stray_nix_bool keep-derivations)" || {
    pgdr_stray_log "cannot read keep-derivations"
    return 1
  }
  keep_out="$(pgdr_stray_nix_bool keep-outputs)" || {
    pgdr_stray_log "cannot read keep-outputs"
    return 1
  }
  roots="$("$nix_store_bin" --gc --print-roots 2>/dev/null)" || {
    pgdr_stray_log "nix-store --gc --print-roots failed"
    return 1
  }
  all_v="$(printf '%s\n' "$roots" | pgdr_stray_roots_values "")"
  [ "$all_v" != "(NULL)" ] || {
    pgdr_stray_log "no roots found"
    return 1
  }
  kept_v="$(printf '%s\n' "$roots" | pgdr_stray_roots_values "$list")"
  sql="WITH RECURSIVE
all_roots(p) AS (VALUES $all_v),
kept_roots(p) AS (VALUES $kept_v),
$(pgdr_stray_closure_cte live_all all_roots "$keep_drv" "$keep_out"),
$(pgdr_stray_closure_cte live_kept kept_roots "$keep_drv" "$keep_out")
SELECT COALESCE(SUM(narSize), 0) FROM ValidPaths
WHERE id IN (SELECT id FROM live_all) AND id NOT IN (SELECT id FROM live_kept);"
  bytes="$("$sqlite_bin" -readonly "$PGDR_NIX_DB" "$sql")" || {
    pgdr_stray_log "sqlite3 failed"
    return 1
  }
  case "$bytes" in
  '' | *[!0-9]*)
    pgdr_stray_log "unexpected sqlite3 output: $bytes"
    return 1
    ;;
  esac
  printf '%s\n' "$((bytes / 1024))"
}
