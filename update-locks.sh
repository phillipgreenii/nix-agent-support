#!/usr/bin/env bash
# Standalone developer utility — not Nix-wrapped intentionally
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

# Every Go step resolves a module through its own go.mod, never the root go.work
# (which is for the editor and go-work-vet only), so `go get -u` and the
# regenerated gomod2nix.toml see only that module's dependency graph.
export GOWORK=off
WORKSPACE_ROOT="${SCRIPT_DIR}/.."

# Every Go module in this repo is identified by a committed gomod2nix.toml beside
# its go.mod. This list is the module universe the `go-deps-wired` flake check
# covers (wrapper present, toml in scope and not stale); the scheduled refresh
# below runs only the GO_GET_U_MODULES subset.
#
# Emitted in dependency order (a module AFTER the sibling modules it reaches via
# `replace => ../sibling`) so a dependent's `go mod tidy` sees the sibling's
# already-refreshed go.mod.
go_module_dirs() {
  local toml
  for toml in "${SCRIPT_DIR}"/packages/*/gomod2nix.toml; do
    [ -e "${toml}" ] || continue
    basename "$(dirname "${toml}")"
  done | while IFS= read -r mod; do
    printf '%s %s\n' "$(go_module_depth "${mod}")" "${mod}"
  done | sort -s -n -k1,1 | cut -d' ' -f2
}

# Longest chain of local `replace => ../sibling` edges below a module (0 = leaf).
go_module_depth() {
  local dep d max=0
  while IFS= read -r dep; do
    d=$(($(go_module_depth "${dep}") + 1))
    [ "${d}" -gt "${max}" ] && max="${d}"
  done < <(sed -n 's/^[[:space:]]*\(replace[[:space:]]\{1,\}\)\{0,1\}[^[:space:]]\{1,\}[[:space:]]\{1,\}=>[[:space:]]\{1,\}\.\.\/\([^[:space:]]\{1,\}\)[[:space:]]*$/\2/p' "${SCRIPT_DIR}/packages/$1/go.mod")
  echo "${max}"
}

# Step bodies (run by ul_run_step in a subshell from the repo root).
refresh_go_module() { (cd "packages/$1" && ./update-deps.sh); }
# Each stage names itself on failure so the run's own output says which command broke
# and with what error (the failing command's stderr is also teed above it by ul_run_step).
refresh_go_module_with_bump() {
  local mod="$1" rc=0 errf
  errf="$(mktemp)"
  (cd "packages/${mod}" && go get -u ./... 2>"${errf}") || rc=$?
  if [ "${rc}" -ne 0 ]; then
    cat "${errf}" >&2
    echo "update-locks: ${mod}: 'go get -u ./...' failed (exit ${rc}); last error lines:" >&2
    tail -n 5 "${errf}" >&2
    rm -f "${errf}"
    return "${rc}"
  fi
  rm -f "${errf}"
  (
    cd "packages/${mod}" && ./update-deps.sh 2>&1 | tee "${errf}" >&2
    exit "${PIPESTATUS[0]}"
  ) || rc=$?
  if [ "${rc}" -ne 0 ]; then
    echo "update-locks: ${mod}: './update-deps.sh' failed (exit ${rc}); last output lines:" >&2
    tail -n 5 "${errf}" >&2
  fi
  rm -f "${errf}"
  return "${rc}"
}

# Modules whose third-party deps are bumped (`go get -u ./...`) before regenerating.
# Every OTHER module only gets `go mod tidy` + `gomod2nix generate --with-deps`: a
# blanket `go get -u` can raise the go directive above pkgs.go and upgrades the
# targets of local replaces. Do not grow this list without that review.
GO_GET_U_MODULES=(claude-extended-tool-approver pa-monitor pg-connector)

case "${1:-}" in
--ci)
  export UL_CI_MODE=true
  shift
  ;;
--list-go-modules)
  # Read-only: print every Go module dir, then exit (used by
  # the go-deps-wired flake check; touches no tree state, needs no nix).
  go_module_dirs
  exit 0
  ;;
-h | --help)
  echo "Usage: $0 [--ci | --list-go-modules]"
  echo "  --ci               Disable laptop-only checks (nix daemon health, time-based cache)"
  echo "  --list-go-modules  Print every Go module dir (the go-deps-wired universe), then exit"
  exit 0
  ;;
"") ;;
*)
  echo "Unknown argument: $1" >&2
  echo "Usage: $0 [--ci | --list-go-modules]" >&2
  exit 1
  ;;
esac

# Resolve which update-locks-lib.bash to source via the canonical flake resolver.
# Pin nix-repo-base to the locked rev via the shared resolve-nrb-ref helper
# (pg2-pwfqqn ruling a+c). FAIL CLOSED: there is no unpinned fallback. The helper
# cannot be run without a rev, so the bootstrap reads the rev straight from
# flake.lock and aborts when the node is missing (run `nix flake lock`).
NRB_BOOT_REV=$(jq -er '.nodes."phillipgreenii-nix-base".locked.rev' "${SCRIPT_DIR}/flake.lock") ||
  {
    echo "update-locks.sh: flake.lock has no phillipgreenii-nix-base rev; run 'nix flake lock'" >&2
    exit 1
  }
NRB_REF=$(nix run "github:phillipgreenii/nix-repo-base/${NRB_BOOT_REV}#resolve-nrb-ref" -- --lock "${SCRIPT_DIR}/flake.lock") || exit 1
# Pass WORKSPACE_ROOT so the resolver can prefer the on-disk sibling when present.
export WORKSPACE_ROOT
UL_LIB_DIR="${UL_LIB_DIR:-$(nix run "${NRB_REF}#determine-ul-lib-dir")}"
# shellcheck disable=SC1091
source "${UL_LIB_DIR}/update-locks-lib.bash"
ul_reexec_in_dev_shell "$@"
ul_setup "phillipgreenii-nix-agent-support" "${SCRIPT_DIR}"

ul_run_step "nix-flake-update" \
  "update-locks: update nix flake.lock" \
  nix flake update

# One scheduled step per BUMPED Go module (GO_GET_U_MODULES). The other modules get
# no scheduled step: `go mod tidy` + `gomod2nix generate --with-deps` changes their
# files only when that module's own code or go.mod changed (no upstream moves), and
# that is already enforced at check time: the `go-deps-wired` flake check runs
# scripts/check-gomod2nix-cache-scope.sh over EVERY module and fails when a
# gomod2nix.toml is stale against go.mod/go.sum. The step name keeps the historical
# `update-deps-<name>` form so existing step caches still match.
while IFS= read -r go_mod; do
  go_get_u=false
  for m in "${GO_GET_U_MODULES[@]}"; do
    [ "${m}" = "${go_mod}" ] && go_get_u=true
  done
  [ "${go_get_u}" = true ] || continue
  ul_run_step "update-deps-${go_mod}" \
    "update-locks: update ${go_mod} Go deps + gomod2nix.toml" \
    refresh_go_module_with_bump "${go_mod}"
done < <(go_module_dirs)

# The Go steps above run with GOWORK=off, so they never write the root go.work.sum
# and their bumps leave it stale; the next workspace-mode go invocation (go-work-vet,
# an editor) would rewrite it. Refresh it here, in workspace mode, so the refresh
# commit carries it. Touches go.work.sum only (never a module go.mod/go.sum); the script sets GOWORK itself.
ul_run_step "go-work-sum" \
  "update-locks: refresh go.work.sum" \
  bash "${SCRIPT_DIR}/scripts/refresh-go-work-sum.sh" --root "${SCRIPT_DIR}"

# Refresh the SHA pins of every `uses: owner/repo@<sha> # <ref>` in .github/workflows
# (ul_refresh_action_pins, shared step from nix-repo-base lib/scripts/update-action-pins-lib.bash;
# beads pg2-ehu9q, pg2-ct1mp, pg2-1dleq). Mutable refs are reported, not rewritten.
ul_run_step "github-action-pins" \
  "update-locks: refresh GitHub Action SHA pins" \
  ul_refresh_action_pins

ul_finalize
