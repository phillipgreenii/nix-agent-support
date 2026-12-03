#!/usr/bin/env bash
# check-plugin-self-contained.sh: an installed plugin, and a running agent, never need
# the flake or the repo. No skill, command or agent text may instruct a session to Read or
# rely on a file outside the plugin (a path in this repository, an ADR, docs/, the flake, a
# sibling repository). Reading the workspace repository being worked on is fine.
#
#   check-plugin-self-contained.sh [--allow <file>] <plugin-dir>...
#
# Scans the .md files under skills/, commands/ and agents/ of each plugin directory (not
# evals/, not hooks/). Path-shaped tokens that point outside the plugin fail:
#   docs/(adr|guides|investigations|superpowers|behavior)/, packages/, home/programs/,
#   flake.nix, tests/, scripts/, nix-agent-support, /Volumes/, and any claude-marketplace/
#   path that is not under the plugin's own name.
# Allow FAMILIES, applied before matching and keyed on file and token, never on line numbers:
#   1. installed path: any token under pgii-marketplaces/<marketplace>/ is the plugin itself
#      (the marketplace name contains `nix-agent-support`), so those tokens are stripped;
#   2. the workspace repository being worked on: a line with `git -C <repo>` or that names a
#      workspace or target repo `CLAUDE.md`;
#   3. inside the plugin: a scripts/ or tests/ token naming a file that exists in the plugin.
# Per-file rows in the --allow file (file | token | until | reason; file relative to the
# plugin parent, e.g. pb/skills/x/SKILL.md; `*` in token matches any suffix) cover dated
# follow-up hits; a row that matches nothing is reported as stale and fails.
# ADR numbers cited as provenance are reported as `info:` and never fail.
# The check reads files only: no network, no build.
set -euo pipefail

allow=""
if [ "${1:-}" = "--allow" ]; then
  allow="${2:?--allow needs a file}"
  shift 2
fi
[ $# -ge 1 ] || {
  echo "usage: check-plugin-self-contained.sh [--allow <file>] <plugin-dir>..." >&2
  exit 2
}

TOKEN_RE='docs/(adr|guides|investigations|superpowers|behavior)/[A-Za-z0-9._/-]*|packages/[A-Za-z0-9._/-]+|home/programs/[A-Za-z0-9._/-]*|flake\.nix|tests/[A-Za-z0-9._/-]+|scripts/[A-Za-z0-9._/-]+|nix-agent-support|/Volumes/[A-Za-z0-9._/-]*|claude-marketplace/[A-Za-z0-9._/-]+'

declare -a ALLOW_FILE=() ALLOW_TOKEN=() ALLOW_USED=()
if [ -n "$allow" ]; then
  [ -r "$allow" ] || {
    echo "check-plugin-self-contained: cannot read $allow" >&2
    exit 2
  }
  while IFS='|' read -r f t _; do
    f="$(echo "$f" | sed -e 's/^ *//' -e 's/ *$//')"
    t="$(echo "$t" | sed -e 's/^ *//' -e 's/ *$//')"
    [ -n "$f" ] || continue
    ALLOW_FILE+=("$f")
    ALLOW_TOKEN+=("$t")
    ALLOW_USED+=(0)
  done < <(grep -v '^#' "$allow" | grep -v '^$' || true)
fi

fail=0
scanned=0
for plugin in "$@"; do
  plugin="${plugin%/}"
  [ -d "$plugin" ] || {
    echo "check-plugin-self-contained: not a directory: $plugin" >&2
    exit 2
  }
  pname="$(basename "$plugin")"
  parent="$(dirname "$plugin")"
  while IFS= read -r f; do
    scanned=$((scanned + 1))
    rel="$pname/${f#"$plugin"/}"
    # Only lines that can carry a finding are examined (one grep per file).
    while IFS= read -r numbered || [ -n "$numbered" ]; do
      lno="${numbered%%:*}"
      line="${numbered#*:}"
      if [[ $line =~ ADR[[:space:]]+[0-9]{4} ]]; then
        echo "info: $rel:$lno: cites an ADR as provenance"
      fi
      # family 1: strip installed-path tokens
      stripped="$(printf '%s\n' "$line" | sed -E 's#[~A-Za-z0-9._/$-]*pgii-marketplaces/[A-Za-z0-9._/-]*##g')"
      # family 2: the workspace or target repository being worked on
      if [[ $stripped == *"git -C "* || $stripped == *CLAUDE.md* ]]; then
        continue
      fi
      while IFS= read -r tok; do
        [ -n "$tok" ] || continue
        # an own-plugin claude-marketplace path is fine
        if [[ $tok == claude-marketplace/* ]]; then
          rest="${tok#claude-marketplace/}"
          [ "${rest%%/*}" != "$pname" ] || continue
        fi
        # family 3: inside the plugin
        if [[ $tok == scripts/* || $tok == tests/* ]]; then
          if [ -n "$(find "$plugin" -path "*/$tok" -print -quit 2>/dev/null)" ]; then
            continue
          fi
        fi
        hit=0
        for ((a = 0; a < ${#ALLOW_FILE[@]}; a++)); do
          # shellcheck disable=SC2053 # the token column of an allow row is a glob on purpose
          if [ "${ALLOW_FILE[$a]}" = "$rel" ] && [[ $tok == ${ALLOW_TOKEN[$a]} ]]; then
            ALLOW_USED[a]=1
            hit=1
          fi
        done
        [ "$hit" = 1 ] && continue
        echo "FAIL: $rel:$lno: points outside the plugin: $tok" >&2
        fail=1
      done < <(printf '%s\n' "$stripped" | grep -Eo "$TOKEN_RE" || true)
    done < <(grep -n -E "$TOKEN_RE|ADR[[:space:]]+[0-9]{4}" "$f" || true)
  done < <(find "$plugin/skills" "$plugin/commands" "$plugin/agents" -type f -name '*.md' -not -path '*/evals/*' 2>/dev/null | sort)
  : "$parent"
done

[ "$scanned" -ge 1 ] || {
  echo "check-plugin-self-contained: liveness failure: no markdown scanned" >&2
  exit 2
}
for ((a = 0; a < ${#ALLOW_FILE[@]}; a++)); do
  if [ "${ALLOW_USED[$a]}" = 0 ]; then
    echo "FAIL: stale allow row (matches nothing): ${ALLOW_FILE[$a]} | ${ALLOW_TOKEN[$a]}" >&2
    fail=1
  fi
done
[ "$fail" = 0 ] || exit 1
echo "ok: $scanned markdown file(s) scanned; every pointer stays inside the plugin or an allowed family"
