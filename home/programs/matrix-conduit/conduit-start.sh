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

exec "$MATRIX_CONDUIT_BIN"
