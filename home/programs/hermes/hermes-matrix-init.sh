#!/usr/bin/env bash
# hermes-matrix-init: keep the Hermes bot's Matrix credentials and the shared room valid. Operator
# run, idempotent, after `pn workspace apply`. It runs matrix-conduit-init first (accounts), then
# uses ONLY the bot's credentials (and the third member's, to join once).
#
#   hermes-matrix-init [options]
#   hermes-matrix-init [options] --status
#   hermes-matrix-init [options] --check
#
# What it does:
#   1. Bot token: keeps the access-token and device-id files when whoami accepts the token and
#      reports the same device; otherwise logs in as the bot, rewrites both files and deletes the
#      bot's other devices. To rotate the token, delete the access-token file and run it again.
#   2. Room: resolves #hermes:<server name>; creates it when the alias is missing (named Hermes,
#      m.federate false, not direct, unencrypted, the operator at power level 100); invites the
#      operator and the third member when either is neither joined nor invited; the third member
#      joins (login with its file, join, logout of that session). Rewrites the home-room file when
#      it differs.
#      A member who left (the operator or the third member) is healthy: the room is never
#      re-invited to someone who left, only to a member who was never invited or joined.
#   3. Restarts the gateway only when a derived file changed.
#   --status: read-only. Prints no values: the presence of the two password files and the three
#      derived files, whether the alias resolves and who is joined or invited, any leftover
#      registration-token or emergency-password file, and the names of MATRIX_* keys in
#      HERMES_HOME/.env. Also prints one account line per configured user (exists or missing),
#      read from `matrix-conduit-init --check`.
#   --check: read-only, no values printed, machine-readable. Takes no lock, writes no file,
#      restarts nothing, and reads membership with the bot's token only (it never joins the room).
#      Exit 0 when healthy; exit 3 with one defect per line on stdout (account-missing:<name>,
#      password-file-missing:<name>, token-invalid, derived-file-missing:<name>, room-missing,
#      member-missing:<name>, leftover-registration-file); exit 4 when the homeserver is not
#      answering (not an init defect). It needs --conduit-init.
#
# Lock: a bare run takes the mkdir lock (HERMES_MATRIX_LOCK_DIR, default
# $XDG_STATE_HOME/hermes-matrix-init/lock; stale after 15 minutes) and refuses while it is held;
# it exports HERMES_MATRIX_LOCK_HELD=1 to the conduit init it runs. When HERMES_MATRIX_LOCK_HELD=1
# is already set the caller holds the lock and this script never takes it. --status and --check
# take no lock.
#
# Options (a later flag wins):
#   --homeserver URL                 the homeserver's client-server base URL
#   --server-name NAME               the server name every id embeds
#   --bot-user NAME                  the bot account (bare name)
#   --operator-user NAME             the operator account (bare name)
#   --third-user NAME                the silent third member (bare name)
#   --bot-password-file FILE         the bot's password (written by matrix-conduit-init)
#   --third-password-file FILE       the third member's password
#   --access-token-file FILE         derived: the bot's access token
#   --device-id-file FILE            derived: the bot's device id
#   --home-room-file FILE            derived: the home room id
#   --unattended                     passed through to the conduit init (it affects registration
#                                    only: the admin's password is generated and discarded)
#   --hermes-home DIR               HERMES_HOME (only --status reads its .env)
#   --conduit-init CMD               the matrix-conduit-init executable, run first
#   --conduit-restart-command CMD    run through `bash -c` to restart Conduit (default: launchctl
#                                    kickstart -k of --conduit-label); also passed to --conduit-init
#   --conduit-label LABEL            the Conduit launchd label
#   --gateway-restart-command CMD    run through `bash -c` to restart the gateway (default:
#                                    launchctl kickstart -k of --gateway-label)
#   --gateway-label LABEL            the gateway launchd label
#   --ready-timeout SECS             how long to wait for Conduit to answer (default 60)
#
# Secrets: none goes in argv (bodies go on curl's stdin, the bearer header in a curl config read
# from a process substitution, jq takes values from its environment), none in a store path. No
# `set -x`. Logout is always of this script's own session, never /logout/all.
set -euo pipefail
umask 077

die() {
  echo "hermes-matrix-init: $*" >&2
  exit 1
}
log() { echo "hermes-matrix-init: $*" >&2; }

homeserver=""
server_name=""
bot_user=""
operator_user=""
third_user=""
bot_password_file=""
third_password_file=""
access_token_file=""
device_id_file=""
home_room_file=""
hermes_home=""
conduit_init=""
conduit_restart_command=""
conduit_label=""
gateway_restart_command=""
gateway_label=""
ready_timeout=60
status_only=0
check_only=0
unattended=0

while [ "$#" -gt 0 ]; do
  case "$1" in
  --status)
    status_only=1
    shift
    ;;
  --check)
    check_only=1
    shift
    ;;
  --unattended)
    unattended=1
    shift
    ;;
  --homeserver | --server-name | --bot-user | --operator-user | --third-user | --bot-password-file | --third-password-file | --access-token-file | --device-id-file | --home-room-file | --hermes-home | --conduit-init | --conduit-restart-command | --conduit-label | --gateway-restart-command | --gateway-label | --ready-timeout)
    [ "$#" -ge 2 ] || die "$1 needs a value"
    case "$1" in
    --homeserver) homeserver="${2%/}" ;;
    --server-name) server_name="$2" ;;
    --bot-user) bot_user="$2" ;;
    --operator-user) operator_user="$2" ;;
    --third-user) third_user="$2" ;;
    --bot-password-file) bot_password_file="$2" ;;
    --third-password-file) third_password_file="$2" ;;
    --access-token-file) access_token_file="$2" ;;
    --device-id-file) device_id_file="$2" ;;
    --home-room-file) home_room_file="$2" ;;
    --hermes-home) hermes_home="$2" ;;
    --conduit-init) conduit_init="$2" ;;
    --conduit-restart-command) conduit_restart_command="$2" ;;
    --conduit-label) conduit_label="$2" ;;
    --gateway-restart-command) gateway_restart_command="$2" ;;
    --gateway-label) gateway_label="$2" ;;
    --ready-timeout) ready_timeout="$2" ;;
    esac
    shift 2
    ;;
  -h | --help)
    sed -n '2,/^set -euo/p' "$0" | sed '$d' | sed 's/^# \{0,1\}//'
    exit 0
    ;;
  *) die "unknown argument: $1" ;;
  esac
done

for v in homeserver server_name bot_user operator_user third_user bot_password_file third_password_file access_token_file device_id_file home_room_file; do
  [ -n "${!v}" ] || die "--${v//_/-} is required"
done
[ "$status_only" = 0 ] || [ "$check_only" = 0 ] || die "--status and --check cannot be combined"
case "$ready_timeout" in '' | *[!0-9]*) die "--ready-timeout must be whole seconds" ;; esac

conduit_config_dir="$(dirname "$bot_password_file")"
token_file="$conduit_config_dir/registration-token"
emergency_file="$conduit_config_dir/emergency-password"
alias_localpart="hermes"
operator_id="@$operator_user:$server_name"
bot_id="@$bot_user:$server_name"
third_id="@$third_user:$server_name"
alias_enc="%23$alias_localpart%3A$server_name"

conduit_args=(--homeserver "$homeserver" --config-dir "$conduit_config_dir" --ready-timeout "$ready_timeout")
if [ -n "$conduit_restart_command" ]; then conduit_args+=(--restart-command "$conduit_restart_command"); fi
if [ "$unattended" = 1 ]; then conduit_args+=(--unattended); fi

work="$(mktemp -d "${TMPDIR:-/tmp}/hermes-matrix-init.XXXXXX")"
chmod 0700 "$work"

# ---- Matrix client-server calls ------------------------------------------------------------
# api METHOD PATH [TOKEN]: the request body, when there is one, comes from stdin. Sets HTTP_CODE
# and leaves the body in "$work/body". The bearer token goes to curl through a config file read
# from a process substitution, never through argv.
HTTP_CODE=""
api() {
  local method="$1" path="$2" token="${3:-}" data=()
  if [ "${API_BODY:-0}" = 1 ]; then data=(--data-binary @-); fi
  HTTP_CODE="$(curl -sS --max-time 30 -X "$method" -o "$work/body" -w '%{http_code}' \
    -K <(
      printf 'header = "content-type: application/json"\n'
      if [ -n "$token" ]; then printf 'header = "authorization: Bearer %s"\n' "$token"; fi
    ) \
    ${data[@]+"${data[@]}"} "$homeserver$path")" || die "cannot reach $homeserver ($method $path)"
}
# api_body: like api, with the JSON body on stdin.
api_body() { API_BODY=1 api "$@"; }

errcode() { jq -r '[.errcode, .error] | map(select(. != null)) | join(": ")' "$work/body" 2>/dev/null || true; }
uri() { jq -rn --arg s "$1" '$s | @uri'; }

wait_ready() {
  local i=0
  while [ "$i" -lt "$ready_timeout" ]; do
    if curl -fsS --max-time 2 -o /dev/null "$homeserver/_matrix/client/versions" 2>/dev/null; then
      return 0
    fi
    sleep 1
    i=$((i + 1))
  done
  die "Conduit did not answer at $homeserver within ${ready_timeout}s"
}

restart_conduit() {
  local cmd="$conduit_restart_command"
  if [ -z "$cmd" ]; then
    [ -n "$conduit_label" ] || die "give --conduit-restart-command or --conduit-label"
    cmd="launchctl kickstart -k \"gui/\$(id -u)/$conduit_label\""
  fi
  log "restarting Conduit"
  bash -c "$cmd" >/dev/null 2>&1 || die "the Conduit restart command failed"
  sleep 1
  wait_ready
}

restart_gateway() {
  local cmd="$gateway_restart_command"
  if [ -z "$cmd" ]; then
    [ -n "$gateway_label" ] || die "give --gateway-restart-command or --gateway-label"
    cmd="launchctl kickstart -k \"gui/\$(id -u)/$gateway_label\""
  fi
  log "restarting the gateway (a derived file changed)"
  bash -c "$cmd" >/dev/null 2>&1 || die "the gateway restart command failed"
}

read_secret() { head -n 1 "$1"; }

# write_secret FILE VALUE: 0600 in a 0700 directory, replaced atomically.
write_secret() {
  local f="$1" tmp
  install -d -m 0700 "$(dirname "$f")"
  tmp="$(mktemp "$f.XXXXXX")"
  printf '%s\n' "$2" >"$tmp"
  chmod 0600 "$tmp"
  mv -f "$tmp" "$f"
}

# ---- --status ------------------------------------------------------------------------------
present() { if [ -s "$1" ]; then echo present; else echo missing; fi; }

membership_of() { # USER_ID LISTING
  awk -v u="$1" '$1 == u { print $2 }' <<<"$2"
}

# conduit_check: runs `matrix-conduit-init --check` (read-only) and leaves its defect lines
# (account-missing:<name>, password-file-missing:<name>) in cdefects. Returns 1 when it could not
# be run or exited with anything other than 0 or 3.
cdefects=()
conduit_check() {
  local out rc=0 l
  cdefects=()
  out="$("$conduit_init" "${conduit_args[@]}" --check)" || rc=$?
  case "$rc" in
  0) ;;
  3)
    while IFS= read -r l; do
      if [ -n "$l" ]; then cdefects+=("$l"); fi
    done <<<"$out"
    ;;
  *) return 1 ;;
  esac
}

if [ "$status_only" = 1 ]; then
  trap 'rm -rf "$work"' EXIT
  echo "password files:"
  echo "  $bot_user: $(present "$bot_password_file")"
  echo "  $third_user: $(present "$third_password_file")"
  echo "derived files:"
  echo "  access-token: $(present "$access_token_file")"
  echo "  device-id: $(present "$device_id_file")"
  echo "  home-room: $(present "$home_room_file")"
  for f in "$token_file" "$emergency_file"; do
    if [ -e "$f" ]; then echo "leftover: $(basename "$f") is present (the next run deletes it)"; fi
  done
  if [ -n "$hermes_home" ] && [ -f "$hermes_home/.env" ]; then
    keys="$(sed -nE 's/^(export[[:space:]]+)?(MATRIX_[A-Za-z0-9_]+)[[:space:]]*=.*/\2/p' "$hermes_home/.env" | sort -u | tr '\n' ' ')"
    if [ -n "$keys" ]; then echo "HERMES_HOME/.env sets MATRIX_* keys (they are overridden or ignored; remove them): $keys"; fi
  fi
  if ! curl -fsS --max-time 5 -o /dev/null "$homeserver/_matrix/client/versions" 2>/dev/null; then
    echo "homeserver: not answering"
    exit 0
  fi
  if [ -z "$conduit_init" ]; then
    echo "accounts: unknown (no --conduit-init)"
  elif conduit_check; then
    echo "accounts:"
    for u in "$bot_user" "$operator_user" "$third_user"; do
      acct=exists
      for l in ${cdefects[@]+"${cdefects[@]}"}; do
        if [ "$l" = "account-missing:$u" ]; then acct=missing; fi
      done
      echo "  $u: $acct"
    done
  else
    echo "accounts: unknown (matrix-conduit-init --check failed)"
  fi
  api GET "/_matrix/client/v3/directory/room/$alias_enc" "$(if [ -s "$access_token_file" ]; then read_secret "$access_token_file"; fi)"
  if [ "$HTTP_CODE" != 200 ]; then
    echo "alias #$alias_localpart:$server_name: does not resolve"
    exit 0
  fi
  echo "alias #$alias_localpart:$server_name: resolves"
  room_id="$(jq -r '.room_id' "$work/body")"
  if [ -s "$access_token_file" ]; then
    api GET "/_matrix/client/v3/rooms/$(uri "$room_id")/members" "$(read_secret "$access_token_file")"
    if [ "$HTTP_CODE" = 200 ]; then
      jq -r '.chunk[] | select(.type == "m.room.member") | "  \(.state_key | ltrimstr("@") | split(":")[0]): \(.content.membership)"' "$work/body" | sort
    else
      echo "membership: unknown (the access token was not accepted)"
    fi
  else
    echo "membership: unknown (no access token)"
  fi
  exit 0
fi

# ---- --check ------------------------------------------------------------------------------
# Read-only: it branches before the lock, the leftover deletion and every restart, and reads
# membership with the bot's token only (the members() path of a normal run joins the room).
if [ "$check_only" = 1 ]; then
  trap 'rm -rf "$work"' EXIT
  [ -n "$conduit_init" ] || die "--conduit-init is required with --check"
  if ! curl -fsS --max-time 5 -o /dev/null "$homeserver/_matrix/client/versions" 2>/dev/null; then
    echo "homeserver: not answering"
    exit 4
  fi
  defects=()
  conduit_check || die "matrix-conduit-init --check failed"
  for l in ${cdefects[@]+"${cdefects[@]}"}; do defects+=("$l"); done
  for pair in "access-token:$access_token_file" "device-id:$device_id_file" "home-room:$home_room_file"; do
    if [ ! -s "${pair#*:}" ]; then defects+=("derived-file-missing:${pair%%:*}"); fi
  done
  for f in "$token_file" "$emergency_file"; do
    if [ -e "$f" ]; then
      defects+=("leftover-registration-file")
      break
    fi
  done
  tok=""
  token_ok=0
  if [ -s "$access_token_file" ] && [ -s "$device_id_file" ]; then
    tok="$(read_secret "$access_token_file")"
    api GET /_matrix/client/v3/account/whoami "$tok"
    if [ "$HTTP_CODE" = 200 ] &&
      [ "$(jq -r '.user_id' "$work/body")" = "$bot_id" ] &&
      [ "$(jq -r '.device_id // empty' "$work/body")" = "$(read_secret "$device_id_file")" ]; then
      token_ok=1
    else
      defects+=("token-invalid")
    fi
  fi
  api GET "/_matrix/client/v3/directory/room/$alias_enc" "$(if [ "$token_ok" = 1 ]; then echo "$tok"; fi)"
  if [ "$HTTP_CODE" != 200 ]; then
    defects+=("room-missing")
  elif [ "$token_ok" = 1 ]; then
    room_enc="$(uri "$(jq -r '.room_id' "$work/body")")"
    api GET "/_matrix/client/v3/rooms/$room_enc/members" "$tok"
    if [ "$HTTP_CODE" = 200 ]; then
      listing="$(jq -r '.chunk[] | select(.type == "m.room.member") | "\(.state_key) \(.content.membership)"' "$work/body")"
      # a member who left is healthy: only one never invited or joined is missing
      for pair in "$bot_user:$bot_id" "$operator_user:$operator_id" "$third_user:$third_id"; do
        if [ -z "$(membership_of "${pair#*:}" "$listing")" ]; then defects+=("member-missing:${pair%%:*}"); fi
      done
    else
      defects+=("member-missing:$bot_user")
    fi
  fi
  if [ "${#defects[@]}" -gt 0 ]; then
    printf '%s\n' "${defects[@]}"
    exit 3
  fi
  exit 0
fi

# ---- cleanup ------------------------------------------------------------------------------
third_token=""
lock_dir="${HERMES_MATRIX_LOCK_DIR:-${XDG_STATE_HOME:-$HOME/.local/state}/hermes-matrix-init/lock}"
lock_taken=0
finish() {
  local status=$?
  trap - EXIT
  set +e
  if [ "$lock_taken" = 1 ]; then rmdir "$lock_dir" 2>/dev/null; fi
  if [ -n "$third_token" ]; then
    api POST /_matrix/client/v3/logout "$third_token" </dev/null
    third_token=""
  fi
  rm -rf "$work"
  exit "$status"
}
trap finish EXIT
trap 'exit 130' INT TERM

# Lock: only the outermost entry takes it. HERMES_MATRIX_LOCK_HELD=1 says the caller holds it, so
# this script never takes it then; a bare run takes it (stale after 15 minutes by mtime: macOS has
# no flock) and tells the conduit init it runs that the lock is held.
if [ "${HERMES_MATRIX_LOCK_HELD:-}" != 1 ]; then
  mkdir -p "$(dirname "$lock_dir")"
  if ! mkdir "$lock_dir" 2>/dev/null; then
    if [ -n "$(find "$lock_dir" -maxdepth 0 -mmin +15 2>/dev/null)" ]; then
      rmdir "$lock_dir" 2>/dev/null || true
      mkdir "$lock_dir" 2>/dev/null || die "another Matrix init holds the lock ($lock_dir)"
    else
      die "another Matrix init holds the lock ($lock_dir); try again when it is done"
    fi
  fi
  lock_taken=1
  export HERMES_MATRIX_LOCK_HELD=1
fi

# A killed run's leftovers: delete them, and restart Conduit so the closed state is real.
stale=0
for f in "$token_file" "$emergency_file"; do
  if [ -e "$f" ]; then
    rm -f "$f"
    stale=1
    log "deleted a leftover $(basename "$f")"
  fi
done
if [ "$stale" = 1 ]; then restart_conduit; fi

# ---- 1. accounts (matrix-conduit-init), and only on success the rest ----------------------
[ -n "$conduit_init" ] || die "--conduit-init is required"
"$conduit_init" "${conduit_args[@]}" || die "matrix-conduit-init failed; nothing else was done"
wait_ready

changed=0

# ---- 2. the bot's token and device --------------------------------------------------------
# bot_login: log in as the bot with its password file; sets bot_token and bot_device.
bot_token=""
bot_device=""
bot_login() {
  local pw
  [ -s "$bot_password_file" ] || die "$bot_password_file is missing: run matrix-conduit-init --reset $bot_user"
  pw="$(read_secret "$bot_password_file")"
  api_body POST /_matrix/client/v3/login < <(U="$bot_user" P="$pw" jq -n '{type:"m.login.password", identifier:{type:"m.id.user", user:env.U}, password:env.P, initial_device_display_name:"hermes gateway"}')
  pw=""
  [ "$HTTP_CODE" = 200 ] || die "cannot log in as $bot_user (HTTP $HTTP_CODE: $(errcode))"
  bot_token="$(jq -r '.access_token' "$work/body")"
  bot_device="$(jq -r '.device_id' "$work/body")"
}

token_valid=0
if [ -s "$access_token_file" ] && [ -s "$device_id_file" ]; then
  bot_token="$(read_secret "$access_token_file")"
  api GET /_matrix/client/v3/account/whoami "$bot_token"
  if [ "$HTTP_CODE" = 200 ] &&
    [ "$(jq -r '.user_id' "$work/body")" = "$bot_id" ] &&
    [ "$(jq -r '.device_id // empty' "$work/body")" = "$(read_secret "$device_id_file")" ]; then
    token_valid=1
    bot_device="$(read_secret "$device_id_file")"
  fi
fi

if [ "$token_valid" = 1 ]; then
  log "the bot's access token and device id are still valid"
else
  log "logging in as $bot_user"
  bot_login
  write_secret "$access_token_file" "$bot_token"
  write_secret "$device_id_file" "$bot_device"
  changed=1

  # Delete the bot's other devices (a UIA-protected call: the password goes on stdin, in the
  # second step).
  api GET /_matrix/client/v3/devices "$bot_token"
  [ "$HTTP_CODE" = 200 ] || die "cannot list the bot's devices (HTTP $HTTP_CODE)"
  others="$(jq -c --arg d "$bot_device" '[.devices[].device_id | select(. != $d)]' "$work/body")"
  if [ "$others" != "[]" ]; then
    api_body POST /_matrix/client/v3/delete_devices "$bot_token" < <(D="$others" jq -n '{devices: (env.D | fromjson)}')
    if [ "$HTTP_CODE" = 401 ]; then
      session="$(jq -r '.session' "$work/body")"
      pw="$(read_secret "$bot_password_file")"
      api_body POST /_matrix/client/v3/delete_devices "$bot_token" < <(D="$others" U="$bot_user" P="$pw" S="$session" jq -n \
        '{devices: (env.D | fromjson), auth:{type:"m.login.password", identifier:{type:"m.id.user", user:env.U}, password:env.P, session:env.S}}')
      pw=""
    fi
    [ "$HTTP_CODE" = 200 ] || die "cannot delete the bot's other devices (HTTP $HTTP_CODE: $(errcode))"
    log "deleted $(jq 'length' <<<"$others") other device(s) of $bot_user"
  fi
fi

# ---- 3. the room -------------------------------------------------------------------------
api GET "/_matrix/client/v3/directory/room/$alias_enc" "$bot_token"
if [ "$HTTP_CODE" = 200 ]; then
  room_id="$(jq -r '.room_id' "$work/body")"
elif [ "$HTTP_CODE" = 404 ]; then
  log "creating the room #$alias_localpart:$server_name"
  api_body POST /_matrix/client/v3/createRoom "$bot_token" < <(
    A="$alias_localpart" O="$operator_id" B="$bot_id" T="$third_id" jq -n '{
      name: "Hermes",
      room_alias_name: env.A,
      visibility: "private",
      preset: "private_chat",
      creation_content: {"m.federate": false},
      invite: [env.O, env.T]
    }'
  )
  [ "$HTTP_CODE" = 200 ] || die "cannot create the room (HTTP $HTTP_CODE: $(errcode))"
  room_id="$(jq -r '.room_id' "$work/body")"
  # the operator at power level 100 (the bot, as creator, keeps its own)
  api GET "/_matrix/client/v3/rooms/$(uri "$room_id")/state/m.room.power_levels" "$bot_token"
  [ "$HTTP_CODE" = 200 ] || die "cannot read the room's power levels (HTTP $HTTP_CODE: $(errcode))"
  new_levels="$(O="$operator_id" jq -c '.users[env.O] = 100' "$work/body")"
  api_body PUT "/_matrix/client/v3/rooms/$(uri "$room_id")/state/m.room.power_levels" "$bot_token" < <(printf '%s' "$new_levels")
  [ "$HTTP_CODE" = 200 ] || die "cannot set the operator's power level (HTTP $HTTP_CODE: $(errcode))"
else
  die "cannot resolve the room alias (HTTP $HTTP_CODE: $(errcode))"
fi
[ -n "$room_id" ] && [ "$room_id" != null ] || die "the room alias resolved to no room id"
room_enc="$(uri "$room_id")"

# members: print "<user id> <membership>" lines.
members() {
  api GET "/_matrix/client/v3/rooms/$room_enc/members" "$bot_token"
  if [ "$HTTP_CODE" != 200 ]; then
    # the bot is not in the room (an alias that outlived its membership): join, then retry
    api_body POST "/_matrix/client/v3/join/$room_enc" "$bot_token" < <(printf '{}')
    [ "$HTTP_CODE" = 200 ] || die "the bot cannot join the room (HTTP $HTTP_CODE: $(errcode))"
    api GET "/_matrix/client/v3/rooms/$room_enc/members" "$bot_token"
    [ "$HTTP_CODE" = 200 ] || die "cannot list the room's members (HTTP $HTTP_CODE: $(errcode))"
  fi
  jq -r '.chunk[] | select(.type == "m.room.member") | "\(.state_key) \(.content.membership)"' "$work/body"
}
listing="$(members)"
for uid in "$operator_id" "$third_id"; do
  case "$(membership_of "$uid" "$listing")" in
  # joined, invited, or left (a member who left is never re-invited)
  join | invite | leave) ;;
  *)
    log "inviting $uid"
    api_body POST "/_matrix/client/v3/rooms/$room_enc/invite" "$bot_token" < <(U="$uid" jq -n '{user_id: env.U}')
    [ "$HTTP_CODE" = 200 ] || die "cannot invite $uid (HTTP $HTTP_CODE: $(errcode))"
    ;;
  esac
done

# the third member joins once, when it holds an invitation (one who left stays out)
if [ "$(membership_of "$third_id" "$(members)")" = invite ]; then
  [ -s "$third_password_file" ] || die "$third_password_file is missing: run matrix-conduit-init --reset $third_user"
  pw="$(read_secret "$third_password_file")"
  api_body POST /_matrix/client/v3/login < <(U="$third_user" P="$pw" jq -n '{type:"m.login.password", identifier:{type:"m.id.user", user:env.U}, password:env.P}')
  pw=""
  [ "$HTTP_CODE" = 200 ] || die "cannot log in as $third_user (HTTP $HTTP_CODE: $(errcode))"
  third_token="$(jq -r '.access_token' "$work/body")"
  api_body POST "/_matrix/client/v3/join/$room_enc" "$third_token" < <(printf '{}')
  [ "$HTTP_CODE" = 200 ] || die "$third_user cannot join the room (HTTP $HTTP_CODE: $(errcode))"
  api POST /_matrix/client/v3/logout "$third_token" </dev/null
  [ "$HTTP_CODE" = 200 ] || die "could not log out the $third_user session (HTTP $HTTP_CODE)"
  third_token=""
  log "$third_user joined the room"
fi

if [ ! -s "$home_room_file" ] || [ "$(read_secret "$home_room_file")" != "$room_id" ]; then
  write_secret "$home_room_file" "$room_id"
  changed=1
fi

# ---- 4. the gateway ------------------------------------------------------------------------
if [ "$changed" = 1 ]; then
  restart_gateway
else
  log "nothing changed; the gateway was not restarted"
fi
