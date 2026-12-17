#!/usr/bin/env bash
# Run one bats project's unit command for the `run-unit-tests` hook (see
# nix/hook-helpers.nix), narrowed to the selected repo-root bats files ONLY when
# that project is the repo root. pg-test-runner has one unit command per
# LANGUAGE and no per-project override, so the hook prefixes the bats unit
# command with this script; every bats project (the repo root and any nested
# one such as packages/<name>) then runs it from its own directory, which is
# the runner's working directory for that project.
#
# Usage: root-bats-unit.sh <repo-root> <selected> -- <unit-command>...
#   <selected> is the output of select-root-bats.sh, files separated by newlines
#   or commas (the hook joins them with commas because pg-test-runner splits an
#   argv token on newlines); empty when no root bats file is affected; <unit-command> is the language's
#   unchanged unit argv, whose last argument is the `tests/` directory.
# In the repo root: runs <unit-command> with its last argument replaced by the
#   selected files, or exits 0 without running anything when none is selected.
# In any other directory: runs <unit-command> unchanged, whatever <selected> is.
set -euo pipefail

if [ "$#" -lt 4 ] || [ "$3" != "--" ]; then
  echo "root-bats-unit: usage: root-bats-unit.sh <repo-root> <selected> -- <unit-command>..." >&2
  # Name the cause: record what the caller actually passed, one quoted value
  # per line, so empty and space- or comma-containing arguments are visible.
  echo "root-bats-unit: argc=$#" >&2
  n=0
  for arg in "$@"; do
    n=$((n + 1))
    printf 'root-bats-unit: arg[%d]=%q\n' "$n" "$arg" >&2
  done
  exit 2
fi
root="$1"
selected="$2"
shift 3

# A root that cannot be resolved compares unequal, so the command runs
# unchanged (the full suite): failing open runs more tests, never fewer.
root_phys="$(cd "$root" 2>/dev/null && pwd -P)" || root_phys=""
if [ "$root_phys" != "$(pwd -P)" ]; then
  exec "$@"
fi

if [ -z "$selected" ]; then
  echo "root-bats-unit: no repo-root bats file is affected by this change; not running the root bats tier"
  exit 0
fi

selected="${selected//,/$'\n'}"
files=()
while IFS= read -r f; do
  [ -n "$f" ] && files+=("$f")
done <<<"$selected"
exec "${@:1:$#-1}" "${files[@]}"
