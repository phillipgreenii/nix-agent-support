#!/usr/bin/env bats
# The golangci pre-commit hook (flake.nix golangci-hook-entry) against the REAL
# golangci-lint and go in a throwaway git repo holding two Go modules under
# packages/. Env (set by the flake check golangci-hook-scoping): HOOK,
# FILES_REGEX, GO_MINOR.

setup() {
  [[ -n "${HOOK-}" ]] || skip "HOOK comes from the flake check golangci-hook-scoping"
  work="$BATS_TEST_TMPDIR"
  export HOME="$work/home" GOCACHE="$work/gocache" GOPATH="$work/gopath" \
    GOLANGCI_LINT_CACHE="$work/lintcache" GOPROXY=off
  mkdir -p "$HOME"
  # The hooks skip themselves when NIX_BUILD_TOP is set. NIX_ENFORCE_PURITY goes with
  # it: the nix cc wrapper reads NIX_BUILD_TOP under `set -u` while purity is enforced,
  # so cgo (and with it net/http) would not compile.
  unset NIX_BUILD_TOP NIX_ENFORCE_PURITY IN_NIX_BUILD GOFLAGS PG_GOLANGCI_BASE_REV PG_TEST_RUNNER_TMP_ROOT
  repo="$work/repo"
  mkdir -p "$repo/packages/moda" "$repo/packages/modb"
  git -C "$repo" init -q -b main
  git -C "$repo" config user.email t@example.com
  git -C "$repo" config user.name t
  printf 'version: "2"\n' >"$repo/.golangci.yml"
  for m in moda modb; do
    printf 'module example.com/%s\n\ngo %s\n' "$m" "$GO_MINOR" >"$repo/packages/$m/go.mod"
    printf 'package %s\n\nfunc F() int { return 1 }\n' "$m" >"$repo/packages/$m/f.go"
  done
  git -C "$repo" add -A
  git -C "$repo" commit -q -m base
  base="$(git -C "$repo" rev-parse HEAD)"
  # moda gains a NEW errcheck finding; modb gains an equally bad one that the
  # hook must not even look at because the test hands it only moda's file.
  bad='package %s\n\nimport "os"\n\nfunc G() { os.Remove("x") }\n'
  # shellcheck disable=SC2059 # $bad is the format string
  printf "$bad" moda >"$repo/packages/moda/g.go"
  # shellcheck disable=SC2059
  printf "$bad" modb >"$repo/packages/modb/g.go"
  git -C "$repo" add -A
}

run_hook() {
  cd "$repo" || return 1
  # HOOK is a command line ("env GOWORK=off <script>"), so it must word-split.
  # shellcheck disable=SC2086
  PG_GOLANGCI_BASE_REV="${BASE_OVERRIDE:-$base}" run $HOOK "$@"
}

@test "blocks on a new finding in the touched module" {
  run_hook packages/moda/g.go
  [ "$status" -eq 1 ]
  [[ "$output" == *"packages/moda"* ]]
  [[ "$output" == *"errcheck"* ]]
}

@test "lints the touched module only: an untouched module with a finding is not linted" {
  run_hook packages/moda/g.go
  [[ "$output" != *"packages/modb"* ]]
}

@test "a module touched only through a clean file passes" {
  mkdir -p "$repo/packages/modc"
  printf 'module example.com/modc\n\ngo %s\n' "$GO_MINOR" >"$repo/packages/modc/go.mod"
  printf 'package modc\n\nfunc H() int { return 2 }\n' >"$repo/packages/modc/h.go"
  git -C "$repo" add -A
  run_hook packages/modc/h.go
  [ "$status" -eq 0 ]
}

@test "a pre-existing finding does not block (new findings only)" {
  git -C "$repo" commit -q -m "add findings"
  BASE_OVERRIDE="$(git -C "$repo" rev-parse HEAD)" run_hook packages/moda/g.go
  [ "$status" -eq 0 ]
}

@test "skips with a notice inside the nix build sandbox" {
  NIX_BUILD_TOP=/build run_hook packages/moda/g.go
  [ "$status" -eq 0 ]
  [[ "$output" == *"skipping"* ]]
  [[ "$output" != *"errcheck"* ]]
}

@test "files regex selects Go files under packages/ only" {
  [[ "packages/moda/g.go" =~ $FILES_REGEX ]]
  [[ "packages/moda/go.mod" =~ $FILES_REGEX ]]
  [[ "packages/moda/sub/go.sum" =~ $FILES_REGEX ]]
  [[ ! "scripts/tool/main.go" =~ $FILES_REGEX ]]
  [[ ! "packages/moda/README.md" =~ $FILES_REGEX ]]
}

# --- pg-go-vet hook entry (flake.nix pg-go-vet-hook-entry) -------------------
# The same scoping assertions against the REAL pg-go-vet in a throwaway repo
# with a clean and a bad module under packages/ and a local-replace stub of
# github.com/phillipgreenii/x. Env: VET_HOOK, VET_FILES_REGEX.

vet_setup() {
  [[ -n "${VET_HOOK-}" ]] || skip "VET_HOOK comes from the flake check golangci-hook-scoping"
  export GOFLAGS=-mod=mod
  vrepo="$work/vrepo"
  mkdir -p "$vrepo/stubs/x/scrapesnap/scrapetest" "$vrepo/packages/vgood" "$vrepo/packages/vbad"
  git -C "$vrepo" init -q -b main
  git -C "$vrepo" config user.email t@example.com
  git -C "$vrepo" config user.name t
  printf 'module github.com/phillipgreenii/x\n\ngo 1.26\n' >"$vrepo/stubs/x/go.mod"
  cat >"$vrepo/stubs/x/scrapesnap/scrapetest/scrapetest.go" <<'GO'
package scrapetest

import (
	"net/http"
	"testing"
)

func ScrapeNotBlocked(t testing.TB, h http.Handler, path string, opts ...any) {}
GO
  for m in vgood vbad; do
    printf 'module example.com/%s\n\ngo 1.26\n\nrequire github.com/phillipgreenii/x v0.0.0\n\nreplace github.com/phillipgreenii/x => ../../stubs/x\n' "$m" >"$vrepo/packages/$m/go.mod"
  done
  cat >"$vrepo/packages/vgood/good.go" <<'GO'
package vgood

import "net/http"

func handler(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) }

func Mux() *http.ServeMux {
	m := http.NewServeMux()
	m.HandleFunc("GET /metrics", handler)
	return m
}
GO
  cat >"$vrepo/packages/vgood/scrape_test.go" <<'GO'
package vgood

import (
	"testing"

	"github.com/phillipgreenii/x/scrapesnap/scrapetest"
)

func TestScrape(t *testing.T) { scrapetest.ScrapeNotBlocked(t, Mux(), "/metrics") }
GO
  cat >"$vrepo/packages/vbad/bad.go" <<'GO'
package vbad

import (
	"net/http"
	"os/exec"
)

func handler(w http.ResponseWriter, r *http.Request) {
	out, _ := exec.Command("git", "status").Output()
	_, _ = w.Write(out)
}

func Mux() *http.ServeMux {
	m := http.NewServeMux()
	m.HandleFunc("GET /metrics", handler)
	return m
}
GO
  git -C "$vrepo" add -A
  git -C "$vrepo" commit -q -m base
}

run_vet_hook() {
  cd "$vrepo" || return 1
  # shellcheck disable=SC2086
  run $VET_HOOK "$@"
}

@test "pg-go-vet: fails with a scrapepath diagnostic on a staged bad module" {
  vet_setup
  run_vet_hook packages/vbad/bad.go
  [ "$status" -ne 0 ]
  [[ "$output" == *"scrapepath:"* ]]
}

@test "pg-go-vet: passes on a clean module" {
  vet_setup
  run_vet_hook packages/vgood/good.go
  [ "$status" -eq 0 ]
  [[ "$output" != *"scrapepath:"* ]]
}

@test "pg-go-vet: an untouched bad module is not checked" {
  vet_setup
  run_vet_hook packages/vgood/good.go
  [ "$status" -eq 0 ]
  [[ "$output" != *"vbad"* ]]
}

@test "pg-go-vet: files regex selects Go files under packages/ only" {
  [[ -n "${VET_FILES_REGEX-}" ]] || skip "VET_FILES_REGEX comes from the flake check"
  [[ "packages/moda/g.go" =~ $VET_FILES_REGEX ]]
  [[ "packages/moda/go.mod" =~ $VET_FILES_REGEX ]]
  [[ ! "scripts/tool/main.go" =~ $VET_FILES_REGEX ]]
}
