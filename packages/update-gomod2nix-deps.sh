#!/usr/bin/env bash
# Standalone developer utility - not Nix-wrapped intentionally
set -euo pipefail

# Shared Go dependency updater for this repo's gomod2nix packages.
#
# Refresh Go module dependencies and regenerate gomod2nix.toml for ONE package.
# These packages build on the gomod2nix engine (ADR 0008), so the dependency
# graph is pinned by a committed gomod2nix.toml beside go.mod — there is no
# vendorHash to rewrite. `gomod2nix generate` rewrites the toml in place; no
# nix-update, no fake-hash dance, no fsmonitor hack.
#
# `generate --with-deps` is REQUIRED (phillipg-nix-repo-base ADR 0031): it writes
# the `cachePackages` list that primes mkGoApp's Go build cache. A plain
# `generate` silently REMOVES `cachePackages`, so every build compiles the whole
# dependency graph cold again.
#
# gomod2nix is PINNED to the rev this repo's flake.lock locks (an unpinned
# `nix run github:nix-community/gomod2nix` follows HEAD and can generate a toml
# the locked builder does not match). The script refuses to run if the pin
# drifts from flake.lock; bump both together.
#
# The package name and flake root are derived from the package directory, so
# this single script serves every package. Each package's ./update-deps.sh is a
# thin wrapper that passes its own directory.
#
# Usage: update-gomod2nix-deps.sh <package-dir>

GOMOD2NIX_REV="1201ddd1279c35497754f016ef33d5e060f3da8d"

PKG_DIR="$(cd "${1:?usage: update-gomod2nix-deps.sh <package-dir>}" && pwd)"
PKG_NAME="$(basename "${PKG_DIR}")"
FLAKE_ROOT="$(cd "${PKG_DIR}/../.." && pwd)"

# Devbox may export GOEXPERIMENT from its Go; clear so Nix-managed Go isn't confused.
unset GOEXPERIMENT

# Resolve this module through its OWN go.mod, as every nix build and hook does.
# The repository-root go.work (for the editor and go-work-vet) would otherwise
# put the whole workspace in gomod2nix's `all` scope, so the regenerated toml
# would list other modules' packages in cachePackages and break go-cache-env.
export GOWORK=off

SCOPE_CHECK="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)/scripts/check-gomod2nix-cache-scope.sh"

# Refuse to generate with a gomod2nix that differs from the locked builder.
LOCKED_REV="$(jq -r '.nodes[.nodes.root.inputs.gomod2nix].locked.rev // empty' "${FLAKE_ROOT}/flake.lock")"
if [ "${LOCKED_REV}" != "${GOMOD2NIX_REV}" ]; then
  echo "ERROR: GOMOD2NIX_REV (${GOMOD2NIX_REV}) does not match flake.lock's gomod2nix rev (${LOCKED_REV:-<none>})." >&2
  echo "       Update GOMOD2NIX_REV in $0 to the locked rev." >&2
  exit 1
fi

cd "${PKG_DIR}"

echo "==> Tidying Go modules..."
go mod tidy

# The nix build below is driven by gomod2nix.toml, not go.mod/go.sum, so it can
# pass while a plain `go build` (what hooks and developers run) fails, e.g. on a
# go.sum that lacks an entry for an indirect import (pg2-lkhaon). Assert the
# plain build here, before regenerating, and name the module on failure.
echo ""
echo "==> Verifying plain go build ./... (module ${PKG_NAME})..."
if ! go build ./...; then
  echo "" >&2
  echo "✗ go build ./... failed in module '${PKG_NAME}' (${PKG_DIR}); go.mod/go.sum are incomplete or the code does not compile. Fix before regenerating gomod2nix.toml." >&2
  exit 1
fi

echo ""
echo "==> Regenerating gomod2nix.toml (--with-deps, gomod2nix ${GOMOD2NIX_REV})..."
# Run the gomod2nix binary UNWRAPPED. Its nix wrapper (bin/gomod2nix) prepends the
# go 1.24.5 it was built with to PATH, so `go mod download` inside it rejects every
# module whose go directive is newer ("go.mod requires go >= 1.26.10 (running go
# 1.24.5; GOTOOLCHAIN=local)") and the refresh panics. The wrapped binary beside it
# uses the caller's PATH go, which is the repo's pinned toolchain.
GOMOD2NIX_OUT="$(nix build --no-link --print-out-paths "github:nix-community/gomod2nix/${GOMOD2NIX_REV}#default" | tail -n 1)"
GOMOD2NIX_BIN="${GOMOD2NIX_OUT}/bin/.gomod2nix-wrapped"
[ -x "${GOMOD2NIX_BIN}" ] || GOMOD2NIX_BIN="${GOMOD2NIX_OUT}/bin/gomod2nix"
"${GOMOD2NIX_BIN}" generate --with-deps

# Gate the regenerated toml for EVERY module, library modules included (they
# have no package build below to catch a bad toml), before anything commits it.
echo ""
echo "==> Checking gomod2nix.toml scope (module ${PKG_NAME})..."
scope_rc=0
bash "${SCOPE_CHECK}" "${FLAKE_ROOT}" "${PKG_NAME}" || scope_rc=$?
if [ "${scope_rc}" -eq 3 ]; then
  echo "" >&2
  echo "✗ Regenerated gomod2nix.toml for '${PKG_NAME}' lists entries outside the module's own dependency graph (see above)." >&2
  exit 3
elif [ "${scope_rc}" -ne 0 ]; then
  echo "✗ gomod2nix.toml scope check could not run for '${PKG_NAME}' (exit ${scope_rc})." >&2
  exit 1
fi

# Library modules (e.g. claude-transcript) have no flake package attr, so there
# is nothing to `nix build`; skip the verify step for them.
SYSTEM="$(nix eval --impure --raw --expr builtins.currentSystem)"
HAS_ATTR="$(cd "${FLAKE_ROOT}" && nix eval --json ".#packages.${SYSTEM}" --apply "builtins.hasAttr \"${PKG_NAME}\"")"

echo ""
if [ "${HAS_ATTR}" != "true" ]; then
  echo "==> No flake package attr '${PKG_NAME}' (library module); skipping build verification."
  echo ""
  echo "✓ Success! Dependencies updated and gomod2nix.toml regenerated."
  echo "  Updated: go.mod, go.sum"
  echo "  Updated: gomod2nix.toml"
  exit 0
fi

echo "==> Verifying build..."
if (cd "${FLAKE_ROOT}" && nix build ".#${PKG_NAME}" --no-link); then
  echo ""
  echo "✓ Success! Dependencies updated and gomod2nix.toml regenerated."
  echo "  Updated: go.mod, go.sum"
  echo "  Updated: gomod2nix.toml"
else
  echo ""
  echo "✗ Build failed. Check the output above." >&2
  exit 1
fi
