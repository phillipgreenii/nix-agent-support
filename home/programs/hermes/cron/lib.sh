# shellcheck shell=bash disable=SC2154,SC2034
# Wake-gate library for the Hermes watch job (home/programs/hermes/cron). cron.nix concatenates a
# generated header (the job's name and the baked option values), this file, and the job body into
# the script copied to HERMES_HOME/scripts. It is not executable on its own.
#
# A job body runs only READ-ONLY commands, records each change with `emit`, and ends with
# `finish`. When nothing changed `finish` prints {"wakeAgent": false} as the last line
# (cron/scheduler_prompt.py), so the model is not woken and a quiet run costs no tokens; otherwise
# it prints every line and {"wakeAgent": true}, so one run wakes the model at most once.
set -uo pipefail

lines=()
OUT=""

emit() { lines+=("$*"); }

# try CMD...: run a read-only command; its stdout is left in $OUT. Returns non-zero (and clears
# $OUT) when the command fails; the caller decides what a failed read means.
try() {
  OUT="$("$@" 2>/dev/null)" || {
    OUT=""
    return 1
  }
}

finish() {
  if [ "${#lines[@]}" -eq 0 ]; then
    echo '{"wakeAgent": false}'
    return 0
  fi
  printf '%s\n' "${lines[@]}"
  echo '{"wakeAgent": true}'
}
