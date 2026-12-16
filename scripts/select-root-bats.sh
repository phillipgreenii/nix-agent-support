#!/usr/bin/env bash
# Select the repo-root bats files a commit's changed files affect, for the
# `run-unit-tests` hook (see nix/hook-helpers.nix). The hook used to hand the
# runner every tests/*.bats file whenever any file the root suite reads changed,
# and that whole tier overran the 300 s per-project cap at ordinary host load.
#
# Usage: select-root-bats.sh <repo-root> <inputs-csv> <changed-file>...
#   <inputs-csv> lists the root-suite input paths (files or directories, the
#   `rootSuiteInputs` list of nix/hook-helpers.nix); a changed file outside every
#   one of them is ignored, so a flake.nix named in many comments selects nothing.
# Prints, one per line and sorted, each tests/*.bats file that should run:
#   - a changed tests/X.bats selects itself;
#   - any other changed file selects every tests/*.bats whose text names the
#     file's path, one of its ancestor directories (three or more path
#     components, so a bare `home/` or `packages/` never selects everything),
#     or, for a file under tests/, its basename (bats files refer to a sibling
#     by `$BATS_TEST_DIRNAME/x.nix` or `tests/x.nix`).
# Prints nothing when no bats file is affected. Pure text scan: grep only.
set -euo pipefail

if [ "$#" -lt 2 ]; then
  echo "select-root-bats: usage: select-root-bats.sh <repo-root> <inputs-csv> <changed-file>..." >&2
  exit 2
fi
root="$1"
IFS=, read -r -a inputs <<<"$2"
shift 2
cd "$root"

needles=()
selected=()
for f in "$@"; do
  f="${f#./}"
  is_input=0
  for i in "${inputs[@]}"; do
    case "$f" in "$i" | "$i"/*) is_input=1 ;; esac
  done
  [ "$is_input" -eq 1 ] || continue
  case "$f" in
  tests/*.bats)
    [ -f "$f" ] && selected+=("$f")
    continue
    ;;
  esac
  needles+=("$f")
  d="$f"
  while [ "$d" != "." ] && [ "$d" != "/" ]; do
    d="$(dirname "$d")"
    case "$d" in */*/*) needles+=("$d") ;; esac
  done
  case "$f" in tests/*) needles+=("$(basename "$f")") ;; esac
done

if [ "${#needles[@]}" -gt 0 ]; then
  pattern_file="$(mktemp "${TMPDIR:-/tmp}/select-root-bats.XXXXXX")"
  trap 'rm -f "$pattern_file"' EXIT
  printf '%s\n' "${needles[@]}" >"$pattern_file"
  for b in tests/*.bats; do
    [ -f "$b" ] || continue
    if grep -qFf "$pattern_file" "$b"; then selected+=("$b"); fi
  done
fi

if [ "${#selected[@]}" -gt 0 ]; then
  printf '%s\n' "${selected[@]}" | sort -u
fi
