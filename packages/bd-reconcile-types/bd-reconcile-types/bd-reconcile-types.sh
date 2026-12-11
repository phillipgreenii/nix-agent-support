# shellcheck shell=bash
# bd-reconcile-types - register declared custom bead types in one tracker by
# reconciling its types.custom value. Never fails an activation: every failure
# is a warning and exit 0. Only a bad invocation exits 2.
#
# nix build already sources bd-reconcile-types.bash ahead of this body; this
# guard only fires for a raw `bash bd-reconcile-types.sh` run (local bats).
if ! declare -F brt_union >/dev/null 2>&1; then
  # shellcheck disable=SC1091  # sibling file resolved at runtime, by design
  source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/bd-reconcile-types.bash"
fi

show_help() {
  cat <<'HELP'
bd-reconcile-types: Register declared custom bead types in one tracker

Usage: bd-reconcile-types --bd-dir DIR --type NAME [--type NAME]... [--bd PATH]

Reads the registered custom types from both places bd keeps them (the
types.custom config value and bd's own table), and writes the config value only
when a declared type is absent from it. What it writes is the union, in this
order with duplicates dropped: the config value's types, the table's types, the
declared types. It then reads both places again and checks that no type listed
before the write was lost. It only ever adds.

Options:
  --bd-dir DIR   Tracker root (bd -C DIR). Required.
  --type NAME    A type to declare (repeatable, at least one).
  --bd PATH      The bd executable (default: bd on PATH).
  -h, --help     Show this help message
  -v, --version  Show version information

Output: the first stdout line is key=value pairs, one of
  outcome=unchanged types=<csv>
  outcome=written types=<csv> added=<csv>
  outcome=warned reason=<word>
  outcome=usage
types is the config value after the run, in its order; added is the declared
types the run added to it. reason is one of bd-missing, root-missing,
read-failed, write-failed, type-lost. A warning line also goes to stderr.

Exit status:
  0  unchanged, written or warned (a failure is a warning, never an error)
  2  usage error (outcome=usage)

Report bugs to: <https://github.com/phillipgreenii/phillipgreenii-nix-agent-support/issues>
HELP
}

usage_error() {
  echo "outcome=usage"
  echo "bd-reconcile-types: $1 (see --help)" >&2
  exit 2
}

warn_exit() { # reason detail
  echo "outcome=warned reason=$1"
  echo "warning: bd-reconcile-types: $2" >&2
  exit 0
}

BD_DIR=""
BD_BIN="bd"
DECLARED=()
while [[ $# -gt 0 ]]; do
  case "$1" in
  -h | --help)
    show_help
    exit 0
    ;;
  --bd-dir | --type | --bd)
    [[ $# -ge 2 && -n $2 ]] || usage_error "$1 requires a value"
    case "$1" in
    --bd-dir) BD_DIR="$2" ;;
    --bd) BD_BIN="$2" ;;
    --type)
      [[ $2 =~ ^[A-Za-z0-9][A-Za-z0-9._-]*$ ]] || usage_error "invalid --type '$2'"
      DECLARED+=("$2")
      ;;
    esac
    shift 2
    ;;
  *) usage_error "unknown argument: $1" ;;
  esac
done
[[ -n $BD_DIR ]] || usage_error "--bd-dir is required"
[[ ${#DECLARED[@]} -gt 0 ]] || usage_error "at least one --type is required"

export BEADS_DOLT_AUTO_START=0

if [[ $BD_BIN == */* ]]; then
  [[ -x $BD_BIN ]] || warn_exit bd-missing "bd is not executable: $BD_BIN"
else
  command -v "$BD_BIN" >/dev/null 2>&1 || warn_exit bd-missing "bd is not on PATH"
fi
[[ -d $BD_DIR ]] || warn_exit root-missing "tracker root is not a directory: $BD_DIR"

# read_types: sets CFG and TBL (csv) from the two places; returns 1 on failure.
read_types() {
  local raw json
  raw=$("$BD_BIN" -C "$BD_DIR" config get types.custom 2>/dev/null) || return 1
  CFG=$(brt_normalize_config "$raw")
  json=$("$BD_BIN" -C "$BD_DIR" types --json 2>/dev/null) || return 1
  TBL=$(printf '%s' "$json" | brt_table_csv 2>/dev/null) || return 1
}

CFG="" TBL=""
read_types || warn_exit read-failed "could not read the registered types from $BD_DIR"
BEFORE_CFG="$CFG"
BEFORE_TBL="$TBL"

DECLARED_CSV=$(brt_union "${DECLARED[@]}")
ADDED=$(brt_missing "$BEFORE_CFG" "$DECLARED_CSV")
if [[ -z $ADDED ]]; then
  echo "outcome=unchanged types=$BEFORE_CFG"
  exit 0
fi

WANT=$(brt_union "$BEFORE_CFG" "$BEFORE_TBL" "$DECLARED_CSV")
"$BD_BIN" -C "$BD_DIR" config set types.custom "$WANT" >/dev/null 2>&1 ||
  warn_exit write-failed "bd config set types.custom failed in $BD_DIR"

read_types || warn_exit read-failed "could not re-read the registered types from $BD_DIR after the write"
LOST=$(brt_missing "$CFG" "$(brt_union "$BEFORE_CFG" "$BEFORE_TBL")")
if [[ -n $LOST ]]; then
  warn_exit type-lost "types lost by the write in $BD_DIR: $LOST"
fi
echo "outcome=written types=$CFG added=$ADDED"
