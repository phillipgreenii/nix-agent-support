#!/usr/bin/env bash
# matrix-conduit-init: register the local Conduit homeserver's accounts, and reset a password
# without any stored copy. Generic (no site values): every site value is an option, and the
# module's wrapper bakes its own as defaults before the caller's flags.
#
#   matrix-conduit-init [options]
#   matrix-conduit-init [options] --reset <user>
#
# Options (a later flag wins; --user repeats and keeps its order, the first user is the admin):
#   --homeserver URL        the homeserver's client-server base URL
#   --server-name NAME      the server name every user id embeds
#   --user NAME             an account (repeatable; the FIRST one registers first and is the
#                           server admin; every later one has a password file)
#   --config-dir DIR        holds registration-token, emergency-password and <user>.password
#   --restart-command CMD   run through `bash -c` to restart Conduit (default: launchctl
#                           kickstart -k of --label)
#   --label LABEL           the Conduit launchd label the default restart command kicks
#   --ready-timeout SECS    how long to wait for Conduit to answer after a restart (default 60)
#
# Secrets: none goes in argv (bodies go on curl's stdin, the bearer header in a curl config read
# from a process substitution, and jq takes values from its environment), none in a store path,
# and the first user's password is printed once and never written to a file. No `set -x`.
# Logout is always of this script's own session, never /logout/all.
set -euo pipefail
umask 077

die() {
  echo "matrix-conduit-init: $*" >&2
  exit 1
}
log() { echo "matrix-conduit-init: $*" >&2; }

homeserver=""
server_name=""
users=()
config_dir=""
restart_command=""
label=""
ready_timeout=60
reset_user=""

while [ "$#" -gt 0 ]; do
  case "$1" in
  --homeserver | --server-name | --user | --config-dir | --restart-command | --label | --ready-timeout | --reset)
    [ "$#" -ge 2 ] || die "$1 needs a value"
    case "$1" in
    --homeserver) homeserver="${2%/}" ;;
    --server-name) server_name="$2" ;;
    --user) users+=("$2") ;;
    --config-dir) config_dir="$2" ;;
    --restart-command) restart_command="$2" ;;
    --label) label="$2" ;;
    --ready-timeout) ready_timeout="$2" ;;
    --reset) reset_user="$2" ;;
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

[ -n "$homeserver" ] || die "--homeserver is required"
[ -n "$server_name" ] || die "--server-name is required"
[ "${#users[@]}" -ge 1 ] || die "at least one --user is required"
[ -n "$config_dir" ] || die "--config-dir is required"
case "$ready_timeout" in '' | *[!0-9]*) die "--ready-timeout must be whole seconds" ;; esac
if [ -z "$restart_command" ]; then
  [ -n "$label" ] || die "give --restart-command or --label"
  restart_command="launchctl kickstart -k \"gui/\$(id -u)/$label\""
fi
if [ -n "$reset_user" ]; then
  found=0
  for u in "${users[@]}"; do [ "$u" = "$reset_user" ] && found=1; done
  [ "$found" = 1 ] || die "--reset $reset_user: not one of the configured users"
fi

admin_user="${users[0]}"
token_file="$config_dir/registration-token"
emergency_file="$config_dir/emergency-password"
password_file() { printf '%s/%s.password' "$config_dir" "$1"; }

install -d -m 0700 "$config_dir"
chmod 0700 "$config_dir"
work="$(mktemp -d "${TMPDIR:-/tmp}/matrix-conduit-init.XXXXXX")"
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

errcode() { jq -r '.errcode // empty' "$work/body" 2>/dev/null || true; }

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
  log "restarting Conduit"
  bash -c "$restart_command" >/dev/null 2>&1 || die "the restart command failed"
  sleep 1
  wait_ready
}

# account_exists USER: 0 present, 1 missing.
account_exists() {
  api GET "/_matrix/client/v3/register/available?username=$1"
  case "$HTTP_CODE:$(errcode)" in
  200:*) return 1 ;;
  400:M_USER_IN_USE) return 0 ;;
  *) die "cannot tell whether account $1 exists (HTTP $HTTP_CODE: $(errcode))" ;;
  esac
}

new_password() {
  local p=""
  while [ "${#p}" -lt 24 ]; do
    p="$(head -c 64 /dev/urandom | base64 | tr -d '/+=\n' | cut -c1-24)"
  done
  printf '%s' "$p"
}

# write_secret FILE VALUE: 0600, replaced atomically.
write_secret() {
  local f="$1" tmp
  tmp="$(mktemp "$1.XXXXXX")"
  printf '%s\n' "$2" >"$tmp"
  chmod 0600 "$tmp"
  mv -f "$tmp" "$f"
}

read_secret() { head -n 1 "$1"; }

# login USER PASSWORD -> prints "access_token"; the password goes on stdin.
login() {
  # (no pipe into api_body: a pipeline stage is a subshell and would lose HTTP_CODE)
  api_body POST /_matrix/client/v3/login < <(U="$1" P="$2" jq -n '{type:"m.login.password", identifier:{type:"m.id.user", user:env.U}, password:env.P}')
  [ "$HTTP_CODE" = 200 ] || return 1
  jq -r '.access_token' "$work/body"
}

# register USER PASSWORD [admin]: the two-step registration-token flow. No device is left behind.
# Conduit grants the first account its admin privileges only on a registration that logs in (its
# register route returns early for inhibit_login), so the admin registers WITHOUT inhibit_login and
# this script logs that one session out again at once (its own session, never /logout/all); every
# other account registers with inhibit_login and never has a device.
register() {
  local session tok inhibit=true new_token=""
  [ "${3:-}" = admin ] && inhibit=false
  api_body POST /_matrix/client/v3/register < <(U="$1" P="$2" I="$inhibit" jq -n '{username:env.U, password:env.P, inhibit_login:(env.I == "true")}')
  [ "$HTTP_CODE" = 401 ] || die "registration of $1 did not start (HTTP $HTTP_CODE: $(errcode))"
  session="$(jq -r '.session' "$work/body")"
  tok="$(read_secret "$token_file")"
  api_body POST /_matrix/client/v3/register < <(U="$1" P="$2" I="$inhibit" T="$tok" S="$session" jq -n \
    '{username:env.U, password:env.P, inhibit_login:(env.I == "true"), auth:{type:"m.login.registration_token", token:env.T, session:env.S}}')
  [ "$HTTP_CODE" = 200 ] || die "registration of $1 failed (HTTP $HTTP_CODE: $(errcode))"
  if [ "$inhibit" = false ]; then
    new_token="$(jq -r '.access_token // empty' "$work/body")"
    if [ -n "$new_token" ]; then
      api POST /_matrix/client/v3/logout "$new_token" </dev/null
      [ "$HTTP_CODE" = 200 ] || die "could not log out the registration session of $1 (HTTP $HTTP_CODE)"
    fi
  fi
  log "registered @$1:$server_name"
}

# ---- cleanup ------------------------------------------------------------------------------
registration_open=0
emergency_open=0
conduit_token=""
conduit_room=""
redact_pending=()

# Redact (best effort) the events still in redact_pending, in the admin room.
redact_events() {
  local ev n=0
  [ -n "$conduit_token" ] && [ -n "$conduit_room" ] || return 0
  for ev in ${redact_pending[@]+"${redact_pending[@]}"}; do
    n=$((n + 1))
    api_body PUT "/_matrix/client/v3/rooms/$conduit_room/redact/$ev/redact-$$-$n" "$conduit_token" < <(printf '{}') || true
    [ "$HTTP_CODE" = 200 ] || log "could not redact $ev (HTTP $HTTP_CODE)"
  done
  redact_pending=()
}

finish() {
  local status=$?
  trap - EXIT
  set +e
  redact_events
  if [ -n "$conduit_token" ]; then
    api POST /_matrix/client/v3/logout "$conduit_token" </dev/null
    conduit_token=""
  fi
  if [ "$emergency_open" = 1 ] || [ "$registration_open" = 1 ]; then
    rm -f "$token_file" "$emergency_file"
    (restart_conduit) || status=1
  fi
  rm -rf "$work"
  exit "$status"
}
trap finish EXIT
trap 'exit 130' INT TERM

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
wait_ready

# ---- --reset USER -------------------------------------------------------------------------
if [ -n "$reset_user" ]; then
  account_exists "$reset_user" || die "account $reset_user does not exist: run without --reset to register it"
  emergency_open=1
  write_secret "$emergency_file" "$(new_password)"
  restart_conduit

  conduit_token="$(login conduit "$(read_secret "$emergency_file")")" || die "cannot log in as @conduit (HTTP $HTTP_CODE: $(errcode))"
  api GET "/_matrix/client/v3/directory/room/%23admins%3A$server_name" "$conduit_token"
  [ "$HTTP_CODE" = 200 ] || die "cannot resolve the admin room (HTTP $HTTP_CODE)"
  conduit_room="$(jq -r '.room_id' "$work/body")"

  cmd="@conduit:$server_name: reset-password $reset_user"
  api_body PUT "/_matrix/client/v3/rooms/$conduit_room/send/m.room.message/reset-$$" "$conduit_token" < <(B="$cmd" jq -n '{msgtype:"m.text", body:env.B}')
  [ "$HTTP_CODE" = 200 ] || die "cannot send the admin command (HTTP $HTTP_CODE: $(errcode))"
  cmd_event="$(jq -r '.event_id' "$work/body")"
  redact_pending+=("$cmd_event")

  want="Successfully reset the password for user @$reset_user:$server_name: "
  new_pw=""
  reply_event=""
  i=0
  while [ "$i" -lt 30 ]; do
    api GET "/_matrix/client/v3/rooms/$conduit_room/messages?dir=b&limit=10" "$conduit_token"
    if [ "$HTTP_CODE" = 200 ]; then
      cmd_ts="$(jq -r --arg e "$cmd_event" '[.chunk[] | select(.event_id == $e) | .origin_server_ts][0] // 0' "$work/body")"
      reply_event="$(jq -r --arg w "$want" --argjson ts "$cmd_ts" \
        '[.chunk[] | select(.sender | startswith("@conduit:")) | select(.origin_server_ts >= $ts) | select((.content.body // "") | startswith($w))][0].event_id // empty' "$work/body")"
      if [ -n "$reply_event" ]; then
        new_pw="$(jq -r --arg e "$reply_event" '.chunk[] | select(.event_id == $e) | .content.body' "$work/body")"
        new_pw="${new_pw#"$want"}"
        redact_pending+=("$reply_event")
        break
      fi
      # an error reply carries no secret: show it
      err="$(jq -r --argjson ts "$cmd_ts" --arg e "$cmd_event" '[.chunk[] | select(.sender | startswith("@conduit:")) | select(.origin_server_ts >= $ts) | select(.event_id != $e) | .content.body][0] // empty' "$work/body")"
      if [ -n "$err" ]; then
        redact_pending+=("$(jq -r --argjson ts "$cmd_ts" --arg e "$cmd_event" '[.chunk[] | select(.sender | startswith("@conduit:")) | select(.origin_server_ts >= $ts) | select(.event_id != $e) | .event_id][0]' "$work/body")")
        die "Conduit refused the reset: $err"
      fi
    fi
    sleep 1
    i=$((i + 1))
  done
  [ -n "$new_pw" ] || die "Conduit did not answer the reset command"

  if [ "$reset_user" = "$admin_user" ]; then
    printf '%s password (shown once, not stored anywhere): %s\n' "$reset_user" "$new_pw"
  else
    write_secret "$(password_file "$reset_user")" "$new_pw"
    log "wrote $(password_file "$reset_user")"
  fi
  new_pw=""
  # the trap redacts both events, logs @conduit out, deletes the emergency password and restarts
  exit 0
fi

# ---- accounts -----------------------------------------------------------------------------
# Plan first, mutate after: a stop condition must leave the registration closed and nothing half
# done. missing[] holds the names to register, in order.
missing=()
for u in "${users[@]}"; do
  if account_exists "$u"; then
    if [ "$u" != "$admin_user" ] && [ ! -e "$(password_file "$u")" ]; then
      die "account $u exists but its password file is missing: run matrix-conduit-init --reset $u"
    fi
  else
    missing+=("$u")
  fi
done

if [ "${#missing[@]}" -eq 0 ]; then
  log "every account is registered; nothing to do"
  exit 0
fi

registration_open=1
write_secret "$token_file" "$(new_password)"
restart_conduit

for u in "${missing[@]}"; do
  if [ "$u" = "$admin_user" ]; then
    pw="$(new_password)"
    register "$u" "$pw" admin
    printf '%s password (shown once, not stored anywhere): %s\n' "$u" "$pw"
    pw=""
  else
    f="$(password_file "$u")"
    if [ ! -e "$f" ]; then
      pw="$(new_password)"
      write_secret "$f" "$pw"
    fi
    # an assignment, so an unreadable file stops the run (set -e) instead of registering an empty password
    pw="$(read_secret "$f")"
    [ -n "$pw" ] || die "$f is empty"
    register "$u" "$pw"
    pw=""
  fi
done
