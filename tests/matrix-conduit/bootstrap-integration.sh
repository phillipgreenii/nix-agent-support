#!/usr/bin/env bash
# Opt-in integration test (integration-checks.matrix-conduit-bootstrap, never a gate): the module's
# REAL start wrapper, the REAL Conduit binary and the REAL matrix-conduit-init, on a throwaway port,
# data directory and HOME. It starts a daemon, so it is not a unit test (V-4).
#
# Inputs (environment):
#   WRAPPER      the launchd entry's script text, as a file (exec bash <store>/conduit-start.sh)
#   ENTRY_ENV    JSON of the entry's EnvironmentVariables (paths only, no secret)
#   INIT         the module's matrix-conduit-init executable (site values baked in)
#   SERVER_NAME  the server name baked into the rendered config and INIT
set -euo pipefail

: "${WRAPPER:?}" "${ENTRY_ENV:?}" "${INIT:?}" "${SERVER_NAME:?}"

T="$(mktemp -d "${TMPDIR:-/tmp}/matrix-conduit-it.XXXXXX")"
export HOME="$T/home"
mkdir -p "$HOME"
CFG="$T/config/matrix-conduit"
DATA="$T/data/matrix-conduit"
LOG="$T/conduit.log"
PIDFILE="$T/conduit.pid"
TOKEN_FILE="$CFG/registration-token"
EMERGENCY_FILE="$CFG/emergency-password"
SNAP="$T/emergency-snapshot"
RESTARTS="$T/restarts"
: >"$RESTARTS"

# a free loopback port
PORT=""
for _ in $(seq 1 50); do
  p=$((20000 + RANDOM % 20000))
  if ! curl -s --max-time 1 -o /dev/null "http://127.0.0.1:$p/" 2>/dev/null; then
    PORT="$p"
    break
  fi
done
[ -n "$PORT" ] || {
  echo "no free port" >&2
  exit 1
}
HS="http://127.0.0.1:$PORT"

fail() {
  echo "FAIL: $*" >&2
  echo "--- conduit log" >&2
  tail -n 30 "$LOG" >&2 || true
  exit 1
}
ok() { echo "ok: $*"; }

stop_conduit() {
  if [ -f "$PIDFILE" ]; then
    pid="$(cat "$PIDFILE")"
    kill "$pid" 2>/dev/null || true
    for _ in $(seq 1 100); do
      kill -0 "$pid" 2>/dev/null || break
      sleep 0.1
    done
    kill -9 "$pid" 2>/dev/null || true
    rm -f "$PIDFILE"
  fi
}
cleanup() {
  stop_conduit
  rm -rf "$T"
}
trap cleanup EXIT

# The module's own wrapper, with the entry's environment and the throwaway overrides.
ev() { jq -r --arg k "$1" '.[$k]' <<<"$ENTRY_ENV"; }
export CONDUIT_CONFIG
CONDUIT_CONFIG="$(ev CONDUIT_CONFIG)"
export MATRIX_CONDUIT_BIN
MATRIX_CONDUIT_BIN="$(ev MATRIX_CONDUIT_BIN)"
export MATRIX_CONDUIT_DATA_DIR="$DATA"
export MATRIX_CONDUIT_REGISTRATION_TOKEN_FILE="$TOKEN_FILE"
export MATRIX_CONDUIT_EMERGENCY_PASSWORD_FILE="$EMERGENCY_FILE"
# Conduit merges CONDUIT_* variables over its config file: that is how the throwaway port and data
# directory replace the rendered ones.
export CONDUIT_PORT="$PORT"
export CONDUIT_DATABASE_PATH="$DATA"

start_conduit() {
  (
    bash "$WRAPPER" </dev/null >>"$LOG" 2>&1 &
    echo $! >"$PIDFILE"
  )
  for _ in $(seq 1 100); do
    curl -fsS --max-time 1 -o /dev/null "$HS/_matrix/client/versions" 2>/dev/null && return 0
    sleep 0.3
  done
  fail "Conduit did not start"
}

# ---- Matrix helpers (test-side; secrets in argv are fine here) -------------------------------
code() { # METHOD PATH [TOKEN] [BODY] -> http code; body in $T/out
  local m="$1" p="$2" tok="${3:-}" body="${4:-}"
  local args=(-sS -X "$m" -o "$T/out" -w '%{http_code}' -H 'content-type: application/json')
  [ -n "$tok" ] && args+=(-H "authorization: Bearer $tok")
  [ -n "$body" ] && args+=(--data-binary "$body")
  curl "${args[@]}" "$HS$p"
}
login_token() { # USER PASSWORD -> token (empty when refused)
  local c
  c="$(code POST /_matrix/client/v3/login "" "$(jq -nc --arg u "$1" --arg p "$2" '{type:"m.login.password",identifier:{type:"m.id.user",user:$u},password:$p}')")"
  if [ "$c" = 200 ]; then jq -r .access_token "$T/out"; fi
}
register_probe() { # the code of the first step of a registration of a throwaway name
  code POST /_matrix/client/v3/register "" '{"username":"probe-never-registered","password":"x","inhibit_login":true}'
}

# The restart command the scripts are given. It stops and starts the real daemon, and records,
# for the assertions: how often it ran, the emergency password the wrapper was about to read, and,
# at the closing restart of a reset (file gone, daemon still up), how many sessions @conduit holds.
cat >"$T/restart.sh" <<EOF
#!/usr/bin/env bash
echo restart >>"$RESTARTS"
if [ -f "$EMERGENCY_FILE" ]; then
  cp "$EMERGENCY_FILE" "$SNAP"
elif [ -f "$SNAP" ] && [ -f "$PIDFILE" ]; then
  pw="\$(head -n 1 "$SNAP")"
  tok="\$(curl -sS -X POST -H 'content-type: application/json' --data-binary "\$(jq -nc --arg p "\$pw" '{type:"m.login.password",identifier:{type:"m.id.user",user:"conduit"},password:\$p}')" "$HS/_matrix/client/v3/login" | jq -r '.access_token // empty')"
  if [ -n "\$tok" ]; then
    curl -sS -H "authorization: Bearer \$tok" "$HS/_matrix/client/v3/devices" | jq '.devices | length' >"$T/conduit-sessions-at-close"
    curl -sS -X POST -H "authorization: Bearer \$tok" "$HS/_matrix/client/v3/logout" >/dev/null
  else
    echo 0 >"$T/conduit-sessions-at-close"
  fi
fi
EOF
chmod +x "$T/restart.sh"
# the stop and start of the real daemon, run last by restart.sh
cat >"$T/lifecycle.sh" <<EOF
pid="\$(cat "$PIDFILE" 2>/dev/null || true)"
if [ -n "\$pid" ]; then
  kill "\$pid" 2>/dev/null || true
  for _ in \$(seq 1 100); do kill -0 "\$pid" 2>/dev/null || break; sleep 0.1; done
  kill -9 "\$pid" 2>/dev/null || true
fi
( bash "$WRAPPER" </dev/null >>"$LOG" 2>&1 & echo \$! >"$PIDFILE" )
EOF
echo 'bash '"$T"'/lifecycle.sh' >>"$T/restart.sh"

init() { # args... ; stdout captured by the caller
  "$INIT" --homeserver "$HS" --config-dir "$CFG" --restart-command "bash $T/restart.sh" --ready-timeout 60 "$@"
}
mode() { stat -c '%a' "$1"; }
alice_pw_from() { sed -nE 's/^alice password \(shown once, not stored anywhere\): (.+)$/\1/p' <<<"$1"; }

# ======================================================================================
echo "--- 1. registration opens only while the token file exists"
start_conduit
[ "$(register_probe)" = 403 ] || fail "registration is open with no token file (HTTP $(register_probe))"
ok "closed with no token file"
mkdir -p "$CFG"
chmod 700 "$CFG"
printf 'probe-token\n' >"$TOKEN_FILE"
chmod 600 "$TOKEN_FILE"
bash "$T/restart.sh"
for _ in $(seq 1 100); do
  curl -fsS --max-time 1 -o /dev/null "$HS/_matrix/client/versions" 2>/dev/null && break
  sleep 0.3
done
[ "$(register_probe)" = 401 ] || fail "registration did not open while the token file exists (HTTP $(register_probe))"
ok "open while the token file exists"
rm -f "$TOKEN_FILE"
bash "$T/restart.sh"
for _ in $(seq 1 100); do
  curl -fsS --max-time 1 -o /dev/null "$HS/_matrix/client/versions" 2>/dev/null && break
  sleep 0.3
done
[ "$(register_probe)" = 403 ] || fail "registration stayed open after the token file went"
ok "closed again after the token file is removed"

echo "--- 1b. a failing matrix-conduit-init still closes registration"
# third.password exists but is unreadable: alice and bot register, then the run stops
: >"$CFG/third.password"
chmod 000 "$CFG/third.password"
if out="$(init 2>"$T/err")"; then fail "the init with an unreadable password file succeeded"; fi
[ ! -e "$TOKEN_FILE" ] || fail "the failed init left the registration token behind"
for _ in $(seq 1 100); do
  curl -fsS --max-time 1 -o /dev/null "$HS/_matrix/client/versions" 2>/dev/null && break
  sleep 0.3
done
[ "$(register_probe)" = 403 ] || fail "registration stayed open after a failed init"
ok "a failed init closes registration (token file deleted, Conduit restarted)"
chmod 600 "$CFG/third.password"
rm -f "$CFG/third.password"

echo "--- 2. accounts register in order, no device, re-run is a no-op, modes"
# the failed run registered alice (admin) and bot; wipe so this run shows the whole sequence
stop_conduit
rm -rf "$DATA" "$CFG"
: >"$RESTARTS"
start_conduit
out="$(init)"
ALICE_PW="$(alice_pw_from "$out")"
[ -n "$ALICE_PW" ] || fail "the first account's password was not printed once: $out"
[ "$(grep -c 'password (shown once' <<<"$out")" = 1 ] || fail "more than one password printed"
ALICE_TOK="$(login_token alice "$ALICE_PW")"
[ -n "$ALICE_TOK" ] || fail "alice cannot log in with the printed password"
for u in bot third; do
  [ -s "$CFG/$u.password" ] || fail "$u.password missing"
  [ -n "$(login_token "$u" "$(head -n 1 "$CFG/$u.password")")" ] || fail "$u cannot log in with its file's password"
done
[ ! -e "$CFG/alice.password" ] || fail "the admin's password was written to a file"
# admin is the first account: it is in the admin room, the bot is not
code GET /_matrix/client/v3/directory/room/%23admins%3A"$SERVER_NAME" "$ALICE_TOK" >/dev/null
ADMIN_ROOM="$(jq -r .room_id "$T/out")"
code GET "/_matrix/client/v3/sync?timeout=0" "$ALICE_TOK" >/dev/null
jq -e --arg r "$ADMIN_ROOM" '(.rooms.join // {} | has($r)) or (.rooms.invite // {} | has($r))' "$T/out" >/dev/null || fail "alice (first account) is neither joined to nor invited to the admin room"
BOT_TOK="$(login_token bot "$(head -n 1 "$CFG/bot.password")")"
code GET "/_matrix/client/v3/sync?timeout=0" "$BOT_TOK" >/dev/null
jq -e --arg r "$ADMIN_ROOM" '(.rooms.join // {} | has($r)) or (.rooms.invite // {} | has($r)) | not' "$T/out" >/dev/null || fail "the bot is in the admin room"
ok "alice registered first and is the admin; the bot is not"
# no device was created by registration: the one device is the login just made
code GET /_matrix/client/v3/devices "$BOT_TOK" >/dev/null
# (the test logged bot in twice above: those two are the only devices)
[ "$(jq '.devices | length' "$T/out")" = 2 ] || fail "registration created a device for bot: $(cat "$T/out")"
# the admin's registration has to log in for Conduit to grant admin; the script logs that session out
code GET /_matrix/client/v3/devices "$ALICE_TOK" >/dev/null
[ "$(jq '.devices | length' "$T/out")" = 1 ] || fail "registration left a device behind for alice: $(cat "$T/out")"
ok "registration created no device"
[ "$(mode "$CFG")" = 700 ] || fail "config dir mode $(mode "$CFG")"
for f in bot.password third.password; do [ "$(mode "$CFG/$f")" = 600 ] || fail "$f mode $(mode "$CFG/$f")"; done
[ ! -e "$TOKEN_FILE" ] || fail "registration token left behind"
ok "files 0600 in a 0700 directory"
sum_before="$(cat "$CFG/bot.password" "$CFG/third.password" | cksum)"
n_before="$(wc -l <"$RESTARTS")"
out="$(init)"
[ "$(cat "$CFG/bot.password" "$CFG/third.password" | cksum)" = "$sum_before" ] || fail "a re-run overwrote a password file"
[ "$(wc -l <"$RESTARTS")" = "$n_before" ] || fail "a no-op re-run restarted Conduit (it opened registration)"
[ -z "$(alice_pw_from "$out")" ] || fail "a re-run printed a password"
ok "a re-run neither overwrites a password file nor registers twice"

echo "--- 3. a wiped data directory plus a re-run re-registers the accounts"
bot_before="$(cat "$CFG/bot.password")"
stop_conduit
rm -rf "$DATA"
start_conduit
out="$(init)"
ALICE_PW="$(alice_pw_from "$out")"
[ -n "$ALICE_PW" ] || fail "the wiped database did not re-register alice"
[ -n "$(login_token alice "$ALICE_PW")" ] || fail "alice cannot log in after the rebuild"
[ "$(cat "$CFG/bot.password")" = "$bot_before" ] || fail "the bot's password file changed on re-registration"
[ -n "$(login_token bot "$bot_before")" ] || fail "bot cannot log in with its existing file after the rebuild"
ok "accounts re-registered, existing password files reused"

echo "--- 3b. an account whose password file is missing stops with a pointer to --reset"
mv "$CFG/third.password" "$T/third.password.saved"
if out="$(init 2>"$T/err")"; then fail "init accepted an existing account with no password file"; fi
grep -q -- '--reset third' "$T/err" || fail "the stop message does not name --reset third: $(cat "$T/err")"
mv "$T/third.password.saved" "$CFG/third.password"
ok "stops and names --reset"

echo "--- 4. a leftover registration-token or emergency-password file is deleted by the next run"
printf 'stale\n' >"$TOKEN_FILE"
printf 'stale\n' >"$EMERGENCY_FILE"
chmod 600 "$TOKEN_FILE" "$EMERGENCY_FILE"
rm -f "$SNAP"
n_before="$(wc -l <"$RESTARTS")"
init >/dev/null
[ ! -e "$TOKEN_FILE" ] && [ ! -e "$EMERGENCY_FILE" ] || fail "a leftover secret file survived the next run"
[ "$(wc -l <"$RESTARTS")" -gt "$n_before" ] || fail "Conduit was not restarted after deleting a leftover file"
for _ in $(seq 1 100); do
  curl -fsS --max-time 1 -o /dev/null "$HS/_matrix/client/versions" 2>/dev/null && break
  sleep 0.3
done
[ "$(register_probe)" = 403 ] || fail "registration open after leftover cleanup"
ok "leftovers deleted, Conduit restarted closed"
rm -f "$SNAP"

echo "--- 5. --reset round trip"
BOT_OLD_PW="$(cat "$CFG/bot.password")"
BOT_SESSION="$(login_token bot "$BOT_OLD_PW")"
[ -n "$BOT_SESSION" ] || fail "no existing session to compare against"
out="$(init --reset bot)"
BOT_NEW_PW="$(cat "$CFG/bot.password")"
[ "$BOT_NEW_PW" != "$BOT_OLD_PW" ] || fail "--reset bot did not change the password file"
[ "$(mode "$CFG/bot.password")" = 600 ] || fail "reset password file mode"
[ -n "$(login_token bot "$BOT_NEW_PW")" ] || fail "the new password does not log in"
[ -z "$(login_token bot "$BOT_OLD_PW")" ] || fail "the old password still logs in"
ok "the new password logs in"
[ -f "$SNAP" ] || fail "the test never saw the emergency password"
[ -z "$(login_token conduit "$(head -n 1 "$SNAP")")" ] || fail "the emergency login still works after the reset"
ok "the emergency login then fails"
[ ! -e "$EMERGENCY_FILE" ] || fail "the emergency-password file was left behind"
[ "$(cat "$T/conduit-sessions-at-close" 2>/dev/null || echo missing)" = 1 ] || fail "an @conduit session remained (sessions seen at close incl. the probe: $(cat "$T/conduit-sessions-at-close" 2>/dev/null))"
ok "no @conduit session remains"
# alice's password was printed by step 3's run (ALICE_PW)
ALICE_TOK="$(login_token alice "$ALICE_PW")"
[ -n "$ALICE_TOK" ] || fail "alice cannot log in"
code GET /_matrix/client/v3/directory/room/%23admins%3A"$SERVER_NAME" "$ALICE_TOK" >/dev/null
ADMIN_ROOM="$(jq -r .room_id "$T/out")"
code POST "/_matrix/client/v3/join/$ADMIN_ROOM" "$ALICE_TOK" '{}' >/dev/null
code GET "/_matrix/client/v3/rooms/$ADMIN_ROOM/messages?dir=b&limit=50" "$ALICE_TOK" >/dev/null
if jq -r '.chunk[] | .content.body // empty' "$T/out" | grep -qE 'reset-password|Successfully reset'; then
  fail "the reset command or reply is still readable in the admin room"
fi
jq -e '[.chunk[] | select(.type == "m.room.redaction" or .unsigned.redacted_because != null)] | length >= 2' "$T/out" >/dev/null || fail "no redaction events found for the command and reply"
ok "the command and reply events are redacted"
[ "$(code GET /_matrix/client/v3/account/whoami "$BOT_SESSION")" = 200 ] || fail "an existing session stopped working after the reset"
ok "an existing session still works"

echo "--- 5b. --reset of the first account: the password is printed once and written nowhere"
out="$(init --reset alice)"
NEW_ALICE_PW="$(sed -nE 's/^alice password \(shown once, not stored anywhere\): (.+)$/\1/p' <<<"$out")"
[ -n "$NEW_ALICE_PW" ] || fail "--reset alice printed no password: $out"
[ -n "$(login_token alice "$NEW_ALICE_PW")" ] || fail "the printed password does not log in"
[ ! -e "$CFG/alice.password" ] || fail "an alice password file was written"
if grep -rF -- "$NEW_ALICE_PW" "$T" --exclude=out 2>/dev/null | grep -q .; then
  fail "a file under the throwaway root holds alice's new password"
fi
ok "alice's new password is in no file"

echo "--- 6. Conduit's log has no ESC bytes"
[ -s "$LOG" ] || fail "the log is empty, so the check would be vacuous"
if LC_ALL=C grep -q "$(printf '\033')" "$LOG"; then fail "ESC bytes in Conduit's log"; fi
ok "no ESC bytes in $(wc -l <"$LOG") log lines"

echo "matrix-conduit-bootstrap: all assertions passed"
