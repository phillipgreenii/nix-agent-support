#!/usr/bin/env bash
# Start wrapper of the Conduit launchd agent. Paths only come in through the environment (the plist
# carries no secret); the two transient secrets are read from their 0600 files at start and exported
# only while the file exists. Conduit merges CONDUIT_* variables over its config file.
#
#   MATRIX_CONDUIT_BIN                 the conduit binary
#   MATRIX_CONDUIT_DATA_DIR            database directory (created 0700)
#   MATRIX_CONDUIT_REGISTRATION_TOKEN_FILE
#   MATRIX_CONDUIT_EMERGENCY_PASSWORD_FILE
#   CONDUIT_CONFIG                     the rendered store config
#   MATRIX_CONDUIT_RESOLV_CONF         resolver config to poll (default /etc/resolv.conf)
#   MATRIX_CONDUIT_DNS_WAIT_SECONDS    wait bound in seconds (default 60)
#   MATRIX_CONDUIT_DNS_POLL_INTERVAL   seconds between polls (default 1)
set -euo pipefail
umask 077

# ANSI codes would break the Loki patterns over the log.
export NO_COLOR=1

mkdir -p "$MATRIX_CONDUIT_DATA_DIR"
chmod 0700 "$MATRIX_CONDUIT_DATA_DIR"

if [ -f "$MATRIX_CONDUIT_REGISTRATION_TOKEN_FILE" ]; then
  CONDUIT_ALLOW_REGISTRATION=true
  CONDUIT_REGISTRATION_TOKEN="$(head -n 1 "$MATRIX_CONDUIT_REGISTRATION_TOKEN_FILE")"
  export CONDUIT_ALLOW_REGISTRATION CONDUIT_REGISTRATION_TOKEN
fi
if [ -f "$MATRIX_CONDUIT_EMERGENCY_PASSWORD_FILE" ]; then
  CONDUIT_EMERGENCY_PASSWORD="$(head -n 1 "$MATRIX_CONDUIT_EMERGENCY_PASSWORD_FILE")"
  export CONDUIT_EMERGENCY_PASSWORD
fi

# Conduit builds its resolver from the system config and refuses to start when it lists no
# nameserver, which is the state right after a reboot. Wait (bounded) for one, then start Conduit
# either way: when DNS never comes up Conduit logs its own ERROR and the alert fires. The timeout
# warning below must not match the alert's `Z +ERROR ` pattern.
resolv_conf="${MATRIX_CONDUIT_RESOLV_CONF:-/etc/resolv.conf}"
wait_bound="${MATRIX_CONDUIT_DNS_WAIT_SECONDS:-60}"
poll_interval="${MATRIX_CONDUIT_DNS_POLL_INTERVAL:-1}"
start_seconds=$SECONDS
while ! grep -Eq '^nameserver[[:space:]]' "$resolv_conf" 2>/dev/null; do
  if [ $((SECONDS - start_seconds)) -ge "$wait_bound" ]; then
    echo "conduit-start: warning: no nameserver in $resolv_conf after ${wait_bound}s, starting Conduit anyway" >&2
    break
  fi
  sleep "$poll_interval"
done

exec "$MATRIX_CONDUIT_BIN"
