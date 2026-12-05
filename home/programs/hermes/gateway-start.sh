#!/usr/bin/env bash
# Entry of the Hermes gateway launchd agent while the dashboard or the Matrix channel is enabled.
#
# Environment (set by the module, see default.nix):
#   HERMES_GATEWAY_BIN                the hermes executable
#   HERMES_GATEWAY_COREUTILS          directory holding od and tr (optional)
# Dashboard half, present only while the dashboard is enabled:
#   HERMES_DASHBOARD_PASSWORD_FILE    file holding the scrypt password hash (mode 0600)
#   HERMES_DASHBOARD_SECRET_FILE      file holding the session signing secret (mode 0600)
#   HERMES_DASHBOARD_INIT_COMMAND     the command that creates both files
# Matrix half, present only while Matrix is enabled:
#   HERMES_MATRIX_ACCESS_TOKEN_FILE   the bot's access token (mode 0600; a secret)
#   HERMES_MATRIX_DEVICE_ID_FILE      the bot's device id (mode 0600)
#   HERMES_MATRIX_HOME_ROOM_FILE      the home room id (mode 0600)
#
# Dashboard half. The managed scope carries dashboard.public_url and dashboard.basic_auth.username
# for the whole Hermes install, and the gateway mounts the dashboard app in its own process: with a
# non-loopback public_url its login gate engages and the gateway exits at start unless a login
# provider is registered. A restart loop followed.
#
# Both credential files present: export what the dashboard agent exports, so the gateway registers
# the same bundled password provider. Either missing: log ONE line and give the gateway a random
# per-start session token instead. That registers the bundled session-token provider, which keeps
# the gate satisfied while nobody can sign in through the gateway's listener (the dashboard agent
# is the login surface). The gateway stays up either way.
#
# Matrix half. The non-secret MATRIX_* settings are in the managed .env; the token, device id and
# room id come from their files (no secret is in the store, the plist or any .env). All three
# present: export MATRIX_ACCESS_TOKEN, MATRIX_DEVICE_ID, and the room id as MATRIX_HOME_ROOM,
# MATRIX_ALLOWED_ROOMS and MATRIX_FREE_RESPONSE_ROOMS. Any missing or empty: log ONE line and start
# the gateway without Matrix (without a token the adapter does not start). Create the files with
# hermes-matrix-init, then restart this agent.
set -u
cu=${HERMES_GATEWAY_COREUTILS:+$HERMES_GATEWAY_COREUTILS/}
unset HERMES_GATEWAY_COREUTILS

if [ -n "${HERMES_DASHBOARD_PASSWORD_FILE:-}" ]; then
  if [ -s "$HERMES_DASHBOARD_PASSWORD_FILE" ] && [ -s "${HERMES_DASHBOARD_SECRET_FILE:?}" ]; then
    HERMES_DASHBOARD_BASIC_AUTH_PASSWORD_HASH=$(<"$HERMES_DASHBOARD_PASSWORD_FILE")
    HERMES_DASHBOARD_BASIC_AUTH_SECRET=$(<"$HERMES_DASHBOARD_SECRET_FILE")
    export HERMES_DASHBOARD_BASIC_AUTH_PASSWORD_HASH HERMES_DASHBOARD_BASIC_AUTH_SECRET
  else
    echo "hermes-gateway: the dashboard credential files ($HERMES_DASHBOARD_PASSWORD_FILE, $HERMES_DASHBOARD_SECRET_FILE) are missing or empty; starting with the gateway's own dashboard login disabled; create both files with: ${HERMES_DASHBOARD_INIT_COMMAND:?}, then restart this agent and the dashboard agent" >&2
    HERMES_DASHBOARD_SESSION_TOKEN=$("${cu}od" -An -N32 -tx1 /dev/urandom | "${cu}tr" -d ' \n')
    export HERMES_DASHBOARD_SESSION_TOKEN
  fi
fi

if [ -n "${HERMES_MATRIX_ACCESS_TOKEN_FILE:-}" ]; then
  matrix_missing=
  for f in "$HERMES_MATRIX_ACCESS_TOKEN_FILE" "${HERMES_MATRIX_DEVICE_ID_FILE:?}" "${HERMES_MATRIX_HOME_ROOM_FILE:?}"; do
    [ -s "$f" ] || matrix_missing="$matrix_missing $f"
  done
  if [ -z "$matrix_missing" ]; then
    MATRIX_ACCESS_TOKEN=$(<"$HERMES_MATRIX_ACCESS_TOKEN_FILE")
    MATRIX_DEVICE_ID=$(<"$HERMES_MATRIX_DEVICE_ID_FILE")
    MATRIX_HOME_ROOM=$(<"$HERMES_MATRIX_HOME_ROOM_FILE")
    MATRIX_ALLOWED_ROOMS=$MATRIX_HOME_ROOM
    MATRIX_FREE_RESPONSE_ROOMS=$MATRIX_HOME_ROOM
    export MATRIX_ACCESS_TOKEN MATRIX_DEVICE_ID MATRIX_HOME_ROOM MATRIX_ALLOWED_ROOMS MATRIX_FREE_RESPONSE_ROOMS
  else
    echo "hermes-gateway: the Matrix file(s)${matrix_missing} are missing or empty; starting the gateway without Matrix; create them with: hermes-matrix-init, then restart this agent" >&2
  fi
  unset matrix_missing
fi
unset HERMES_MATRIX_ACCESS_TOKEN_FILE HERMES_MATRIX_DEVICE_ID_FILE HERMES_MATRIX_HOME_ROOM_FILE

exec "${HERMES_GATEWAY_BIN:?}" gateway run
