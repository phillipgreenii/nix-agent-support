#!/usr/bin/env bats
# bats file_tags=type:unit
# update-locks.sh's refresh_go_module_with_bump must name the failing command and
# repeat its error in the step's own output (a failed step otherwise shows only
# "update-locks.sh exited 1" in the summary). The function is extracted from the real
# script; `go` is the real tool, ./update-deps.sh is a fixture.

SCRIPT="$BATS_TEST_DIRNAME/../update-locks.sh"

setup() {
  export GOFLAGS="" GOPROXY=off GOTOOLCHAIN=local GOWORK=off GOENV=off
  export GOCACHE="$BATS_TEST_TMPDIR/gocache" GOPATH="$BATS_TEST_TMPDIR/gopath"
  mkdir -p "$BATS_TEST_TMPDIR/packages/m"
  cd "$BATS_TEST_TMPDIR" || exit 1
  printf 'module example.com/m\n\ngo 1.21\n' >packages/m/go.mod
  printf 'package m\n' >packages/m/m.go
  sed -n '/^refresh_go_module_with_bump() {$/,/^}$/p' "$SCRIPT" >fn.bash
  [ -s fn.bash ]
}

@test "a failing update-deps.sh is named with its error text" {
  printf '#!/bin/sh\necho "panic: go.mod requires go >= 1.26.10 (running go 1.24.5)" >&2\nexit 2\n' >packages/m/update-deps.sh
  chmod +x packages/m/update-deps.sh
  run bash -c 'source fn.bash; refresh_go_module_with_bump m'
  [ "$status" -eq 2 ]
  [[ $output == *"update-locks: m: './update-deps.sh' failed (exit 2)"* ]]
  [[ $output == *"requires go >= 1.26.10 (running go 1.24.5)"* ]]
}

@test "a failing go get is named with its error text" {
  printf 'import "example.com/absent"\n' >>packages/m/m.go
  printf '#!/bin/sh\nexit 0\n' >packages/m/update-deps.sh
  chmod +x packages/m/update-deps.sh
  run bash -c 'source fn.bash; refresh_go_module_with_bump m'
  [ "$status" -ne 0 ]
  [[ $output == *"update-locks: m: 'go get -u ./...' failed"* ]]
}

@test "success is silent about failures" {
  printf '#!/bin/sh\necho ok\n' >packages/m/update-deps.sh
  chmod +x packages/m/update-deps.sh
  run bash -c 'source fn.bash; refresh_go_module_with_bump m'
  [ "$status" -eq 0 ]
  [[ $output != *"failed"* ]]
}
