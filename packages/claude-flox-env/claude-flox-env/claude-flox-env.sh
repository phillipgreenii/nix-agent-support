# shellcheck shell=bash
# claude-flox-env: print `export K=V` lines for the flox environment of the
# checkout containing a directory, for the Claude Code prelude to eval.

die() {
  echo "claude-flox-env: $1" >&2
  exit "${2:-2}"
}

show_help() {
  cat <<'HELP'
claude-flox-env: Print export lines for the flox environment of a checkout

Usage: claude-flox-env [DIR]

Finds the git top level of DIR (default: the current directory) and, when it
has .flox/env/manifest.toml, prints `export K=V` lines for the environment of
`flox -q activate -d <top> -- env -0`, computed from a base environment with
any inherited flox activation removed. The lines are cached per top level and
manifest.lock hash, so a repeat call is a cache read.

Prints nothing and exits 0 when the top level has no flox environment, when
SKIP_ZR_FLOX=1 is set, or when FLOX_ENV_PROJECT already equals the top level.

When activation fails it prints `zr-flox: flox activate -d <top> failed (exit
N): ...` on stderr, writes no cache file, and exits non-zero.

Environment:
  CLAUDE_FLOX_ENV_CACHE_DIR  cache directory (default:
                             ${XDG_CACHE_HOME:-~/.cache}/claude-flox-env)

Options:
  -h, --help     Show this help message
  -v, --version  Show version information
HELP
}

DIR=""
while [[ $# -gt 0 ]]; do
  case $1 in
  -h | --help)
    show_help
    exit 0
    ;;
  -*) die "unknown option: $1 (see --help)" ;;
  *)
    [[ -z $DIR ]] || die "at most one DIR is accepted"
    DIR="$1"
    ;;
  esac
  shift
done
DIR="${DIR:-$PWD}"

[[ ${SKIP_ZR_FLOX:-} != 1 ]] || exit 0

top="$(git -C "$DIR" rev-parse --show-toplevel 2>/dev/null)" || exit 0
[[ -f $top/.flox/env/manifest.toml ]] || exit 0
[[ ${FLOX_ENV_PROJECT:-} != "$top" ]] || exit 0

cache_dir="${CLAUDE_FLOX_ENV_CACHE_DIR:-${XDG_CACHE_HOME:-$HOME/.cache}/claude-flox-env}"
lock_hash=none
if [[ -f $top/.flox/env/manifest.lock ]]; then
  lock_hash="$(sha256sum <"$top/.flox/env/manifest.lock")"
  lock_hash="${lock_hash%% *}"
fi
key="$(printf '%s\0%s' "$top" "$lock_hash" | sha256sum)"
cache_file="$cache_dir/${key%% *}.env"

if [[ -f $cache_file ]]; then
  cat "$cache_file"
  exit 0
fi

# The environment holds secrets; keep the cache private.
umask 077
mkdir -p "$cache_dir"
raw="$(mktemp "$cache_dir/.raw.XXXXXX")"
err="$(mktemp "$cache_dir/.err.XXXXXX")"
lines="$(mktemp "$cache_dir/.lines.XXXXXX")"
trap 'rm -f "$raw" "$err" "$lines"' EXIT

# Base environment without any inherited flox activation.
unset_args=()
while IFS= read -r name; do
  [[ $name =~ ^_?FLOX_ ]] && unset_args+=(-u "$name")
done < <(compgen -e)
clean_path=""
IFS=: read -r -a path_entries <<<"${PATH:-}"
for entry in "${path_entries[@]}"; do
  case $entry in
  */.flox/run/* | */.flox/env/*) continue ;;
  esac
  if [[ -n ${FLOX_ENV:-} && ($entry == "$FLOX_ENV" || $entry == "$FLOX_ENV"/*) ]]; then
    continue
  fi
  clean_path+="${clean_path:+:}$entry"
done

if env "${unset_args[@]}" "PATH=$clean_path" flox -q activate -d "$top" -- env -0 >"$raw" 2>"$err"; then
  rc=0
else
  rc=$?
fi
if [[ $rc -ne 0 ]]; then
  tail_text="$(tail -n 5 "$err" | tr '\n' ' ')"
  echo "zr-flox: flox activate -d $top failed (exit $rc): ${tail_text% }; this checkout's tools are NOT active (set SKIP_ZR_FLOX=1 to bypass)" >&2
  exit "$rc"
fi

while IFS= read -r -d '' record; do
  name="${record%%=*}"
  [[ $name =~ ^[A-Za-z_][A-Za-z0-9_]*$ ]] || continue
  case $name in PWD | OLDPWD | SHLVL | _) continue ;; esac
  printf 'export %s=%q\n' "$name" "${record#*=}"
done <"$raw" >"$lines"

# Atomic publish: temp file in the same directory, then rename.
cp "$lines" "$cache_file.tmp.$$"
mv -f "$cache_file.tmp.$$" "$cache_file"
cat "$cache_file"
