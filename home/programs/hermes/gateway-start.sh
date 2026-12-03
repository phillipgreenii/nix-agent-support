#!/usr/bin/env bash
# Entry of the Hermes gateway launchd agent while the dashboard is enabled.
#
# Environment (set by the module, see default.nix):
#   HERMES_GATEWAY_BIN                the hermes executable
#   HERMES_DASHBOARD_PASSWORD_FILE    file holding the scrypt password hash (mode 0600)
#   HERMES_DASHBOARD_SECRET_FILE      file holding the session signing secret (mode 0600)
#   HERMES_DASHBOARD_INIT_COMMAND     the command that creates both files
#
# The managed scope carries dashboard.public_url and dashboard.basic_auth.username for the whole
# Hermes install, and the gateway mounts the dashboard app in its own process: with a non-loopback
# public_url its login gate engages and the gateway exits at start unless a login provider is
# registered. A restart loop followed.
#
# Both credential files present: export what the dashboard agent exports, so the gateway registers
# the same bundled password provider. Either missing: log ONE line and give the gateway a random
# per-start session token instead. That registers the bundled session-token provider, which keeps
# the gate satisfied while nobody can sign in through the gateway's listener (the dashboard agent
# is the login surface). The gateway stays up either way.
set -u
cu=${HERMES_GATEWAY_COREUTILS:+$HERMES_GATEWAY_COREUTILS/}
unset HERMES_GATEWAY_COREUTILS

if [ -s "${HERMES_DASHBOARD_PASSWORD_FILE:?}" ] && [ -s "${HERMES_DASHBOARD_SECRET_FILE:?}" ]; then
  HERMES_DASHBOARD_BASIC_AUTH_PASSWORD_HASH=$(<"$HERMES_DASHBOARD_PASSWORD_FILE")
  HERMES_DASHBOARD_BASIC_AUTH_SECRET=$(<"$HERMES_DASHBOARD_SECRET_FILE")
  export HERMES_DASHBOARD_BASIC_AUTH_PASSWORD_HASH HERMES_DASHBOARD_BASIC_AUTH_SECRET
else
  echo "hermes-gateway: the dashboard credential files ($HERMES_DASHBOARD_PASSWORD_FILE, $HERMES_DASHBOARD_SECRET_FILE) are missing or empty; starting with the gateway's own dashboard login disabled; create both files with: ${HERMES_DASHBOARD_INIT_COMMAND:?}, then restart this agent and the dashboard agent" >&2
  HERMES_DASHBOARD_SESSION_TOKEN=$("${cu}od" -An -N32 -tx1 /dev/urandom | "${cu}tr" -d ' \n')
  export HERMES_DASHBOARD_SESSION_TOKEN
fi

exec "${HERMES_GATEWAY_BIN:?}" gateway run
