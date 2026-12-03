#!/usr/bin/env bash
# Entry of the Hermes dashboard launchd agent.
#
# Environment (set by the module, see default.nix):
#   HERMES_DASHBOARD_BIN              the hermes executable
#   HERMES_DASHBOARD_PORT             the loopback port
#   HERMES_DASHBOARD_PASSWORD_FILE    file holding the scrypt password hash (mode 0600)
#   HERMES_DASHBOARD_SECRET_FILE      file holding the session signing secret (mode 0600)
#   HERMES_DASHBOARD_INIT_COMMAND     the command that creates both files
#
# A non-loopback dashboard.public_url engages the dashboard's login gate, and the dashboard
# exits at start without a login provider. While either credential file is missing this logs ONE
# line and exits 0: the agent's KeepAlive restarts only an unsuccessful exit, so there is no
# restart loop. Create the files and kickstart the agent to start it.
set -u

for f in "${HERMES_DASHBOARD_PASSWORD_FILE:?}" "${HERMES_DASHBOARD_SECRET_FILE:?}"; do
  if [ ! -s "$f" ]; then
    echo "hermes-dashboard: not starting, the credential file $f is missing or empty; create both files with: ${HERMES_DASHBOARD_INIT_COMMAND:?}, then restart this agent" >&2
    exit 0
  fi
done

HERMES_DASHBOARD_BASIC_AUTH_PASSWORD_HASH=$(<"$HERMES_DASHBOARD_PASSWORD_FILE")
HERMES_DASHBOARD_BASIC_AUTH_SECRET=$(<"$HERMES_DASHBOARD_SECRET_FILE")
export HERMES_DASHBOARD_BASIC_AUTH_PASSWORD_HASH HERMES_DASHBOARD_BASIC_AUTH_SECRET

exec "${HERMES_DASHBOARD_BIN:?}" dashboard --host 127.0.0.1 --port "${HERMES_DASHBOARD_PORT:?}" --no-open
