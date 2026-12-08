#!/usr/bin/env bats
# Listener tests against the real bash in a temporary state directory. Tag `fast`: reading a line,
# the burst of 200, the directory rules. Tag `slow`: heal, replace, stale file and parent-death
# cleanup, which wait for the one-second health check.

setup() {
  # the bash that runs the listener: PGCC_BASH (the flake runs this file under nix bash 5 and under
  # macOS /bin/bash 3.2), else the bash on PATH
  LISTEN_BASH="${PGCC_BASH:-bash}"
  LISTEN="${PGCC_LISTEN:-$BATS_TEST_DIRNAME/../scripts/listen.sh}"
  STATE="$(mktemp -d)"
  export PG_CLAUDE_CONTROL_STATE_DIR="$STATE"
  OUT="$STATE.out"
  ERR="$STATE.err"
  PIDF="$STATE.pid"
  OUT2="$STATE.second"
  PARENT=""
}

teardown() {
  [ -n "$PARENT" ] && kill -9 "$PARENT" 2>/dev/null || true
  [ -f "$PIDF" ] && kill -9 "$(cat "$PIDF")" 2>/dev/null || true
  rm -rf "$STATE" "$OUT" "$ERR" "$PIDF" "$OUT2"
}

# Starts the listener as a child of a throwaway bash (its $PPID), which stays alive until killed.
start_listener() {
  (exec bash -c '"$5" "$1" >"$2" 2>"$3" & echo $! >"$4"; wait' _ "$LISTEN" "$OUT" "$ERR" "$PIDF" "$LISTEN_BASH") &
  PARENT=$!
  FIFO="$STATE/inbox/$PARENT.fifo"
  for _ in $(seq 1 50); do
    [ -p "$FIFO" ] && return 0
    sleep 0.1
  done
  return 1
}

wait_for() { # <timeout-s> <cmd...>
  local n=$(($1 * 10))
  shift
  for _ in $(seq 1 "$n"); do
    "$@" && return 0
    sleep 0.1
  done
  return 1
}

# Waits on a condition that depends on the listener's own one-second health-check cycle. Under heavy
# host load that cycle can be starved for many seconds, and wait_for counts 0.1 s iterations, so a
# small budget races it. These conditions become true once and stay true, so wait up to a wall-clock
# hang guard instead; a healthy listener satisfies them in about a second.
wait_healed() { # <cmd...>
  local deadline=$((SECONDS + 60))
  while [ "$SECONDS" -lt "$deadline" ]; do
    "$@" && return 0
    sleep 0.1
  done
  return 1
}

out_lines() { [ "$(wc -l <"$OUT" | tr -d ' ')" -eq "$1" ]; }

mode_of() { ls -ld "$1" | cut -c1-10; }

# bats test_tags=fast
@test "the listener holds <pid>.fifo (0600) in an inbox (0700) and is a child of its parent" {
  start_listener
  [ "$(mode_of "$STATE/inbox")" = "drwx------" ]
  [ "$(mode_of "$FIFO")" = "prw-------" ]
  [ "$(mode_of "$STATE/inbox/payloads")" = "drwx------" ]
  # the FIFO is named by the listener's $PPID, so the parent's pid in its name is the proof
  [ "$FIFO" = "$STATE/inbox/$PARENT.fifo" ]
  [ "$(cat "$PIDF")" != "$PARENT" ]
}

# bats test_tags=fast
@test "an existing looser inbox directory is tightened to 0700" {
  mkdir -p "$STATE/inbox"
  chmod 755 "$STATE/inbox"
  start_listener
  [ "$(mode_of "$STATE/inbox")" = "drwx------" ]
}

# bats test_tags=fast
@test "a symbolic link as the inbox directory is refused with exit 20 and an event" {
  mkdir -p "$STATE/elsewhere"
  ln -s "$STATE/elsewhere" "$STATE/inbox"
  run "$LISTEN_BASH" "$LISTEN"
  [ "$status" -eq 20 ]
  [[ "$output" == *"inbox_dir_refused"* ]]
}

# bats test_tags=fast
@test "a directory owned by someone else is refused" {
  [ ! -O / ] || skip "the root directory is ours"
  PG_CLAUDE_CONTROL_STATE_DIR=/ run "$LISTEN_BASH" "$LISTEN"
  [ "$status" -eq 20 ]
  [[ "$output" == *"not owned"* ]]
}

# bats test_tags=fast
@test "a line written to the FIFO arrives on stdout" {
  start_listener
  printf 'id=a1 ping\n' >"$FIFO"
  wait_for 3 grep -qx 'id=a1 ping' "$OUT"
}

# bats test_tags=fast
@test "a burst of 200 lines is received completely and in order" {
  start_listener
  for i in $(seq 1 200); do printf 'ping n=%s\n' "$i"; done >"$FIFO"
  wait_for 5 out_lines 200
  [ "$(head -1 "$OUT")" = "ping n=1" ]
  [ "$(tail -1 "$OUT")" = "ping n=200" ]
}

# bats test_tags=fast
@test "two concurrent writers of lines within the 512-byte cap do not interleave" {
  start_listener
  pad="$(printf 'x%.0s' $(seq 1 400))"
  (for i in $(seq 1 60); do printf 'A%s %s\n' "$i" "$pad"; done >"$FIFO") &
  (for i in $(seq 1 60); do printf 'B%s %s\n' "$i" "$pad"; done >"$FIFO") &
  wait_for 8 out_lines 120
  [ "$(grep -c "^[AB][0-9]* $pad\$" "$OUT")" -eq 120 ]
}

# bats test_tags=slow
@test "a deleted FIFO is recreated" {
  start_listener
  rm -f "$FIFO"
  wait_healed test -p "$FIFO"
  printf 'ping after-heal\n' >"$FIFO"
  wait_healed grep -qx 'ping after-heal' "$OUT"
}

# bats test_tags=slow
@test "a FIFO replaced by another file is detected and healed" {
  start_listener
  rm -f "$FIFO"
  echo not-a-fifo >"$FIFO"
  wait_healed test -p "$FIFO"
  printf 'ping after-replace\n' >"$FIFO"
  wait_healed grep -qx 'ping after-replace' "$OUT"
}

# bats test_tags=slow
@test "a stale FIFO left by a killed listener is replaced when the next listener of that pid starts" {
  # one parent starts a listener, SIGKILLs it (its FIFO stays), then starts a second one
  (exec bash -c '
    "$7" "$1" >"$2" 2>"$3" & first=$!
    for _ in $(seq 1 50); do [ -p "$5"/inbox/$$.fifo ] && break; sleep 0.1; done
    kill -9 $first
    chmod 644 "$5"/inbox/$$.fifo # marks the stale FIFO: the replacement is created 0600
    "$7" "$1" >"${6:?second output path required}" 2>"$3" & echo $! >"$4"
    wait' _ "$LISTEN" "$OUT" "$ERR" "$PIDF" "$STATE" "$OUT2" "$LISTEN_BASH") &
  PARENT=$!
  FIFO="$STATE/inbox/$PARENT.fifo"
  wait_healed test -s "$PIDF"
  # The second listener replaces the stale FIFO. Do NOT compare inode numbers: the filesystem
  # frees the stale FIFO's inode on rm and mkfifo may hand the same number straight back, which
  # made this test fail ~3 runs in 4 (tc-5ndv0). Prove replacement by behaviour instead: a ping
  # written to a FIFO nobody reads (the stale one) is lost when it is replaced, so keep pinging
  # until the second listener, which now holds the FIFO, prints one.
  # Ping only once the FIFO is the replacement (0600, set after the listener's rm and mkfifo):
  # opening it read-write while the listener is between its rm and mkfifo would create a regular
  # file at the path and make mkfifo fail.
  ping_second() {
    [ -p "$FIFO" ] && [ "$(mode_of "$FIFO")" = "prw-------" ] || return 1
    exec 9<>"$FIFO" # read-write open never blocks, whoever is reading
    printf 'ping second\n' >&9
    exec 9>&-
    sleep 0.2
    grep -qx 'ping second' "$OUT2"
  }
  wait_healed ping_second
}

# bats test_tags=slow
@test "when the parent dies by SIGKILL the listener removes its FIFO and exits" {
  start_listener
  lpid="$(cat "$PIDF")"
  kill -9 "$PARENT"
  wait_healed test ! -e "$FIFO"
  wait_healed bash -c "! kill -0 $lpid 2>/dev/null"
  PARENT=""
}

# bats test_tags=slow
@test "the listener survives past 5 seconds of idle (a read timeout is not EOF) and still delivers" {
  start_listener
  sleep 5
  [ -p "$FIFO" ]
  kill -0 "$(cat "$PIDF")"
  printf 'ping after-idle\n' >"$FIFO"
  wait_healed grep -qx 'ping after-idle' "$OUT"
}

# bats test_tags=fast
@test "a refused inbox directory also prints a listener_exit line with rc=20" {
  mkdir -p "$STATE/elsewhere"
  ln -s "$STATE/elsewhere" "$STATE/inbox"
  run bash "$LISTEN"
  [ "$status" -eq 20 ]
  [[ "$output" == *"listener_exit: inbox_dir_refused rc=20"* ]]
}

# bats test_tags=fast
@test "a TERM names the exit as listener_exit: signal_TERM rc=0" {
  start_listener
  wait_for 3 grep -qx "listener_started: $PARENT" "$ERR"
  kill -TERM "$(cat "$PIDF")"
  wait_for 3 grep -qx "listener_exit: signal_TERM rc=0" "$ERR"
}

# A signal during the one-second read must end the process even when cleanup is slow (the orphans
# hung inside the EXIT trap, run from a signal handler, on bash 3.2). A shim rm sleeps 2 s once the
# marker exists, so a listener that exits inside the handler stays alive.
slow_rm_signal() { # <TERM|HUP>
  local shim="$STATE.shim"
  mkdir -p "$shim"
  printf '#!/bin/sh\nif [ -e "%s" ]; then sleep 2; fi\nexec /bin/rm "$@"\n' "$STATE.marker" >"$shim/rm"
  chmod +x "$shim/rm"
  PATH="$shim:$PATH" start_listener
  wait_for 3 grep -qx "listener_started: $PARENT" "$ERR"
  touch "$STATE.marker"
  local lpid
  lpid=$(cat "$PIDF")
  kill -"$1" "$lpid"
  wait_healed bash -c "! kill -0 $lpid 2>/dev/null" || { cat "$ERR" >&3; ps -o pid,ppid,stat,command -p "$lpid" >&3; false; }
  [ ! -e "$FIFO" ]
  rm -rf "$shim" "$STATE.marker"
}

# bats test_tags=slow
@test "a TERM during a slow cleanup still ends the listener" {
  slow_rm_signal TERM
}

# bats test_tags=slow
@test "a HUP during a slow cleanup still ends the listener" {
  # a shell started with HUP ignored (nohup, some runners) cannot trap it, so the test cannot apply
  [ "$(bash -c 'trap "echo caught" HUP; kill -HUP $$; sleep 0.2' 2>/dev/null)" = caught ] || skip "HUP is ignored in this environment"
  slow_rm_signal HUP
}

# bats test_tags=slow
@test "a parent that dies names the exit as listener_exit: parent_gone rc=0" {
  start_listener
  kill -9 "$PARENT"
  wait_healed grep -qx "listener_exit: parent_gone rc=0" "$ERR"
  PARENT=""
}

# bats test_tags=slow
@test "a closed stdout names the exit as listener_exit: stdout_closed rc=0" {
  start_listener
  # replace the listener's stdout with a closed pipe by starting one whose stdout is closed
  rm -f "$ERR"
  (exec bash -c 'bash "$1" >&- 2>"$2" & echo $! >"$3"; wait' _ "$LISTEN" "$ERR" "$PIDF") &
  P2=$!
  wait_for 3 test -s "$PIDF"
  F2="$STATE/inbox/$P2.fifo"
  wait_for 3 test -p "$F2"
  printf 'ping x\n' >"$F2"
  wait_healed grep -qx "listener_exit: stdout_closed rc=0" "$ERR"
  kill -9 "$P2" 2>/dev/null || true
}

# bats test_tags=fast
@test "the listener announces its parent's pid on stderr at start" {
  start_listener
  wait_for 3 grep -qx "listener_started: $PARENT" "$ERR"
}
