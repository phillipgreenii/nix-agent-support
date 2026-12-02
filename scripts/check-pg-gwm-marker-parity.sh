#!/usr/bin/env bash
# Asserts each exception marker name is spelled identically in the always-on rules text
# (R-4/R-5 for PG_GWM_EXCEPTION, L-6 for PG_NIX_OUTLINK_EXCEPTION) and in the tool
# approver rule that implements it (the ExceptionEnv constant its deny message prints).
# Usage: check-pg-gwm-marker-parity.sh <rules.md> <rule.go>...
# Each rule.go names its marker; the marker's family is chosen from the table below by
# prefix, and every token of that family in the rules text must be exactly that marker.
set -euo pipefail
rules="${1:?rules markdown file}"
shift
[ "$#" -ge 1 ] || {
  echo "FAIL: at least one rule.go is required" >&2
  exit 1
}

# Marker families: token prefix in the rules text.
prefixes=(PG_GWM_ PG_NIX_OUTLINK_)

markers=()
for rule_go in "$@"; do
  marker="$(sed -n 's/^const ExceptionEnv = "\(.*\)"$/\1/p' "$rule_go")"
  if [ -z "$marker" ]; then
    echo "FAIL: no 'const ExceptionEnv' in $rule_go" >&2
    exit 1
  fi
  if ! [[ "$marker" =~ ^[A-Z][A-Z0-9_]*$ ]]; then
    echo "FAIL: marker '$marker' in $rule_go is not an upper-case identifier" >&2
    exit 1
  fi
  if ! grep -qF -- "$marker" "$rules"; then
    echo "FAIL: marker '$marker' (hook) does not appear in $rules" >&2
    exit 1
  fi
  family=""
  for p in "${prefixes[@]}"; do
    [[ "$marker" == "$p"* ]] && family="$p"
  done
  if [ -z "$family" ]; then
    echo "FAIL: marker '$marker' in $rule_go matches no known family (${prefixes[*]})" >&2
    exit 1
  fi
  # Every token of the family in the rules must be exactly the hook's marker.
  bad="$(grep -oE "${family}[A-Z0-9_]*" "$rules" | sort -u | grep -vxF -- "$marker" || true)"
  if [ -n "$bad" ]; then
    echo "FAIL: $rules names a ${family}* marker the hook does not implement: $bad" >&2
    exit 1
  fi
  markers+=("$marker")
done

# The pg-gwm rule text must also name the three prohibited routes.
if printf '%s\n' "${markers[@]}" | grep -qx PG_GWM_EXCEPTION; then
  for lit in EnterWorktree 'git worktree add' bin/worktree; do
    grep -qF -- "$lit" "$rules" || {
      echo "FAIL: $rules lacks '$lit'" >&2
      exit 1
    }
  done
fi
# The L-6 rule text must name the rule module and the unit location.
if printf '%s\n' "${markers[@]}" | grep -qx PG_NIX_OUTLINK_EXCEPTION; then
  for lit in nix-out-link --no-link; do
    grep -qF -- "$lit" "$rules" || {
      echo "FAIL: $rules lacks '$lit'" >&2
      exit 1
    }
  done
fi
echo "ok: ${markers[*]}"
