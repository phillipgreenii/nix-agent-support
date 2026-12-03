#!/usr/bin/env bash
# check-no-bead-ids-in-added-lines.sh: no NEW bead id in the trees the drain context
# diet writes. Only ADDED lines are judged, with renames disabled so moved text counts as
# added. Pattern (prefix-pinned; the generic prefix-dash-alphanumeric shape would flag
# drain-sc, claim-next, pre-land and example-1):
#
#   \b(pg2|tc)-[a-z0-9]{3,}(\.[0-9]+)*\b
#
# Modes (one required):
#   --cached        git diff --cached --no-renames -U0          (the commit hook)
#   --land          git diff --no-renames -U0 <primary>...HEAD  (pre-land; the primary
#                   branch is git config pgii-integrate-branch.primaryBranch, then
#                   origin/HEAD, then main)
#   --range <rev>   git diff --no-renames -U0 <rev>...HEAD
#   --stdin         a unified diff on standard input (tests)
#
# SCOPE (the file list lives HERE and nowhere else; hooks.nix repeats it as a `files`
# prefilter only): the .md files under claude-marketplace/{pb,beads-lifecycle,session-wrapup}/
# {skills,commands,agents}/, the docs the plan adds (docs/guides/drain-beads-operations.md,
# docs/drain-context-measurements.md, docs/adr/*-drain-context-*.md) and the scripts and bats
# the plan adds. NEVER testdata/ and never the generated golden corpus: the pattern matches
# thousands of tokens there. Inside this scope a new id is also a violation of the rule that
# no bead id is written into a repository, so an unrelated session is blocked only where it
# was already forbidden to write one.
set -euo pipefail

PATTERN='\b(pg2|tc)-[a-z0-9]{3,}(\.[0-9]+)*\b'
SCOPE_RE='^(claude-marketplace/(pb|beads-lifecycle|session-wrapup)/(skills|commands|agents)/.*\.md|docs/guides/drain-beads-operations\.md|docs/drain-context-measurements\.md|docs/adr/[0-9]+-drain-context-.*\.md|scripts/(measure-drain-context|check-drain-context-budget|check-no-bead-ids-in-added-lines|check-plugin-self-contained|check-drain-release-paths)\.sh|scripts/drain-context-budget\.table|tests/(measure-drain-context|drain-context-budget|drain-context-pins|drain-pointers|no-bead-ids-in-added-lines|plugin-self-contained|downstream-invariants|drain-verbs-registered|drain-release-paths)\.bats)$'

usage() {
  echo "usage: check-no-bead-ids-in-added-lines.sh --cached | --land | --range <rev> | --stdin" >&2
  exit 2
}

primary_branch() {
  local b
  b="$(git config --get pgii-integrate-branch.primaryBranch 2>/dev/null || true)"
  if [ -z "$b" ]; then
    b="$(git symbolic-ref --short refs/remotes/origin/HEAD 2>/dev/null || true)"
  fi
  printf '%s' "${b:-main}"
}

[ $# -ge 1 ] || usage
case "$1" in
--cached) diff_cmd=(git diff --cached --no-renames --no-ext-diff -U0) ;;
--land) diff_cmd=(git diff --no-renames --no-ext-diff -U0 "$(primary_branch)...HEAD") ;;
--range)
  [ $# -ge 2 ] || usage
  diff_cmd=(git diff --no-renames --no-ext-diff -U0 "$2...HEAD")
  ;;
--stdin) diff_cmd=(cat) ;;
*) usage ;;
esac

found=0
file=""
inscope=0
lno=0
while IFS= read -r line; do
  case "$line" in
  '+++ b/'*)
    file="${line#+++ b/}"
    if [[ $file =~ $SCOPE_RE ]]; then inscope=1; else inscope=0; fi
    ;;
  '+++ '*) inscope=0 ;;
  '@@ '*)
    hunk="${line#*+}"
    lno="${hunk%%[, ]*}"
    ;;
  '+'*)
    if [ "$inscope" = 1 ] && printf '%s\n' "${line#+}" | grep -Eq "$PATTERN"; then
      id="$(printf '%s\n' "${line#+}" | grep -Eo "$PATTERN" | head -1)"
      echo "FAIL: $file:$lno: an added line carries a bead id ($id); describe the behavior or cite who, when and the quoted ruling instead" >&2
      found=1
    fi
    lno=$((lno + 1))
    ;;
  esac
done < <("${diff_cmd[@]}")

[ "$found" = 0 ] || exit 1
echo "ok: no bead id in the added lines of the guarded trees"
