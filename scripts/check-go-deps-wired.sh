#!/usr/bin/env bash
# Flake check body for `checks.<system>.go-deps-wired`: every Go module in this
# repo MUST be refreshed by update-locks.sh, MUST have the thin update-deps.sh
# wrapper, and the shared updater MUST generate with --with-deps against the
# gomod2nix rev flake.lock locks (phillipg-nix-repo-base ADR 0031: a toml
# without `cachePackages` leaves every Go build compiling cold).
#
# Every packages/*/go.mod MUST carry the same `go` directive. With the optional
# second argument (the flake passes pkgs.go.version) that directive MUST equal
# `go <version>`, so modules are judged by the same compiler that builds the
# deployed binaries; without it the modules must only agree with each other.
#
# Usage: check-go-deps-wired.sh <repo-root> [expected-go-version]
#
# Exits 0 when everything is wired; exits 1 after listing EVERY problem.
set -euo pipefail

root="${1:?usage: check-go-deps-wired.sh <repo-root> [expected-go-version]}"
expected_go="${2:-}"
problems=()

# Module dirs that have a gomod2nix.toml (the source of truth for "is a Go module").
mapfile -t modules < <(
  for toml in "${root}"/packages/*/gomod2nix.toml; do
    [ -e "${toml}" ] || continue
    basename "$(dirname "${toml}")"
  done | sort
)
if [ "${#modules[@]}" -eq 0 ]; then
  echo "FAIL: found no packages/*/gomod2nix.toml under ${root} (wrong root?)" >&2
  exit 1
fi

# Module dirs update-locks.sh actually refreshes, as reported by the script itself.
mapfile -t wired < <(bash "${root}/update-locks.sh" --list-go-modules | sort)

for mod in "${modules[@]}"; do
  # Not `printf | grep -q`: grep exits at its first match, printf then takes SIGPIPE, and
  # pipefail turns that into a bogus "not refreshed" finding (flaky under load).
  if ! grep -Fxq -- "${mod}" <<<"$(printf '%s\n' "${wired[@]}")"; then
    problems+=("${mod}: gomod2nix.toml present but not refreshed by update-locks.sh")
  fi
  wrapper="${root}/packages/${mod}/update-deps.sh"
  if [ ! -x "${wrapper}" ]; then
    problems+=("${mod}: packages/${mod}/update-deps.sh missing or not executable")
  elif ! grep -Fq 'update-gomod2nix-deps.sh' "${wrapper}"; then
    problems+=("${mod}: update-deps.sh does not delegate to ../update-gomod2nix-deps.sh")
  fi
done

# update-locks.sh must not list a module that has no toml (stale wiring).
for mod in "${wired[@]}"; do
  [ -n "${mod}" ] || continue
  if [ ! -e "${root}/packages/${mod}/gomod2nix.toml" ]; then
    problems+=("${mod}: wired in update-locks.sh but has no packages/${mod}/gomod2nix.toml")
  fi
done

# One go directive everywhere (and the pinned one when the caller names it).
declare -A directives=()
for gomod in "${root}"/packages/*/go.mod; do
  [ -e "${gomod}" ] || continue
  mod="$(basename "$(dirname "${gomod}")")"
  directive="$(sed -n 's/^go[[:space:]][[:space:]]*\([^[:space:]]*\)[[:space:]]*$/\1/p' "${gomod}" | head -n 1)"
  directives["${mod}"]="${directive}"
  if [ -z "${directive}" ]; then
    problems+=("${mod}: packages/${mod}/go.mod has no go directive")
  elif [ -n "${expected_go}" ] && [ "${directive}" != "${expected_go}" ]; then
    problems+=("${mod}: go.mod says go ${directive}, expected go ${expected_go} (the locked pkgs.go)")
  fi
done
if [ -z "${expected_go}" ]; then
  distinct="$(printf '%s\n' "${directives[@]}" | sort -u | grep -c . || true)"
  if [ "${distinct}" -gt 1 ]; then
    problems+=("go.mod files disagree on the go directive: $(printf '%s\n' "${directives[@]}" | sort | uniq -c | tr -s ' ' | tr '\n' ';')")
  fi
fi

# The shared updater: --with-deps and the locked gomod2nix rev (read from flake.lock at run time).
updater="${root}/packages/update-gomod2nix-deps.sh"
if ! grep -Eq 'gomod2nix/\$\{GOMOD2NIX_REV\}#default' "${updater}" || ! grep -Eq '"\$\{GOMOD2NIX_BIN\}" generate --with-deps' "${updater}"; then
  problems+=("update-gomod2nix-deps.sh does not run 'generate --with-deps' at the locked GOMOD2NIX_REV")
fi
# The rev MUST come from flake.lock at run time, never from a literal in the script: a
# literal drifts the moment `nix flake update` moves the gomod2nix input.
if grep -Eq '^[[:space:]]*GOMOD2NIX_REV="[0-9a-f]{40}"' "${updater}"; then
  problems+=("update-gomod2nix-deps.sh hard-codes GOMOD2NIX_REV; it MUST read the rev from flake.lock")
fi
if ! grep -Eq '^GOMOD2NIX_REV="\$\(jq .*flake\.lock' "${updater}"; then
  problems+=("update-gomod2nix-deps.sh does not set GOMOD2NIX_REV from flake.lock with jq")
fi
if [ -z "$(jq -r '.nodes[.nodes.root.inputs.gomod2nix // "none"].locked.rev // empty' "${root}/flake.lock")" ]; then
  problems+=("flake.lock has no locked gomod2nix rev")
fi

# Every committed gomod2nix.toml must describe only its own module's dependency
# graph (scripts/check-gomod2nix-cache-scope.sh): a toml generated with a go.work
# in effect breaks go-cache-env. Exit 3 is findings; anything else means the
# check itself could not run, which must not pass silently.
scope_rc=0
scope_err="$(bash "$(dirname "${BASH_SOURCE[0]}")/check-gomod2nix-cache-scope.sh" "${root}" 2>&1 >/dev/null)" || scope_rc=$?
case "${scope_rc}" in
0) ;;
3)
  while IFS= read -r line; do
    case "${line}" in
    "  - "*) problems+=("${line#  - }") ;;
    esac
  done <<<"${scope_err}"
  ;;
*)
  problems+=("gomod2nix.toml scope check could not run (exit ${scope_rc}): ${scope_err}")
  ;;
esac

if [ "${#problems[@]}" -gt 0 ]; then
  echo "FAIL: Go dependency refresh is not fully wired (${#problems[@]} problem(s)):" >&2
  printf '  - %s\n' "${problems[@]}" >&2
  exit 1
fi
echo "OK: ${#modules[@]} Go modules wired into update-locks.sh with update-deps.sh wrappers and --with-deps at the locked gomod2nix rev."
