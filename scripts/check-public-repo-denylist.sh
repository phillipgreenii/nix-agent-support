#!/usr/bin/env bash
# Public-repo check: this repository is public, so it MUST contain no employer-specific
# name, host or tracker. The forbidden tokens are NEVER committed to any repository; the
# check reads them from a machine-local plain-text file, one token per line (blank lines
# and lines starting with # ignored), at $PG_PUBLIC_REPO_DENYLIST when that variable is
# set, else $XDG_CONFIG_HOME/pg-public-repo/denylist.txt (XDG_CONFIG_HOME defaulting to
# ~/.config). The file is managed by the deployment repository as a home-manager option.
# It is NOT the identifier-allowlist hook, which is an allowlist of safe handles and
# holds no employer names.
#
# Matching is case-insensitive and literal over the git-tracked files of the root (or
# every regular file under it when it is not a git checkout).
#
# When the file is absent or holds no token the check prints
#   skipped: no denylist on this machine
# and exits 0. A skipped run is NEVER a pass: the output says "skipped", never "passed".
#
# Modes: enforce (the default) or warn, chosen by --warn / --enforce or, when neither flag
# is given, by PG_PUBLIC_REPO_MODE=warn|enforce. A flag wins over the variable. In warn
# mode a hit still prints its path:line lines, then a "warning: N hit(s) ..." line on
# stderr, and the run exits 0 so nothing is blocked; skipped and passed output are the
# same in both modes. The pre-land hook runs warn mode so a person sees the count at land
# time; switch it to enforce once the tree is clean.
#
# Usage: check-public-repo-denylist.sh [--warn|--enforce] [--root DIR]
#        (default root: the current directory)
#
# Exits 0 when no token is found (prints "passed: ..."), when skipped, or on a hit in warn
# mode; 1 on a hit in enforce mode, listing each hit as path:line (the token itself is not
# printed); 2 on a usage error.
set -euo pipefail

root="$PWD"
mode="${PG_PUBLIC_REPO_MODE:-enforce}"
while [ "$#" -gt 0 ]; do
  case "$1" in
  --root)
    root="${2:?--root needs a directory}"
    shift 2
    ;;
  --warn)
    mode=warn
    shift
    ;;
  --enforce)
    mode=enforce
    shift
    ;;
  -h | --help)
    sed -n '2,/^set -/p' "$0" | sed '$d'
    exit 0
    ;;
  *)
    echo "check-public-repo-denylist: unknown argument $1" >&2
    exit 2
    ;;
  esac
done
case "$mode" in warn | enforce) ;; *)
  echo "check-public-repo-denylist: PG_PUBLIC_REPO_MODE must be warn or enforce, got $mode" >&2
  exit 2
  ;;
esac
[ -d "$root" ] || {
  echo "check-public-repo-denylist: --root $root is not a directory" >&2
  exit 2
}

denylist="${PG_PUBLIC_REPO_DENYLIST:-${XDG_CONFIG_HOME:-$HOME/.config}/pg-public-repo/denylist.txt}"
if [ ! -f "$denylist" ]; then
  echo "skipped: no denylist on this machine"
  exit 0
fi

tokens="$(mktemp)"
files="$(mktemp)"
trap 'rm -f "$tokens" "$files"' EXIT
while IFS= read -r line || [ -n "$line" ]; do
  line="${line%$'\r'}"
  case "$line" in '' | '#'*) continue ;; esac
  printf '%s\n' "$line" >>"$tokens"
done <"$denylist"
if [ ! -s "$tokens" ]; then
  echo "skipped: no denylist on this machine"
  exit 0
fi

if [ "$(cd "$root" && pwd -P)" = "$(git -C "$root" rev-parse --show-toplevel 2>/dev/null || true)" ]; then
  git -C "$root" ls-files -z --cached --others --exclude-standard >"$files"
else
  (cd "$root" && find . -path ./.git -prune -o -type f -print0) |
    while IFS= read -r -d '' f; do printf '%s\0' "${f#./}"; done >"$files"
fi

out="$(cd "$root" && xargs -0 rg -n -i -F -f "$tokens" --no-heading --with-filename --color never -- <"$files" || true)"
if [ -n "$out" ]; then
  printf '%s\n' "$out" | cut -d: -f1,2
  n="$(printf '%s\n' "$out" | wc -l | tr -d ' ')"
  if [ "$mode" = warn ]; then
    echo "warning: check-public-repo-denylist: $n hit(s); the denylist file is $denylist (warn mode, not blocking)" >&2
    exit 0
  fi
  echo "check-public-repo-denylist: $n hit(s); the denylist file is $denylist" >&2
  exit 1
fi
echo "passed: no denylisted token in $(tr -cd '\0' <"$files" | wc -c | tr -d ' ') files (denylist file $denylist)"
