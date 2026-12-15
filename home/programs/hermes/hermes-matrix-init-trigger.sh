#!/usr/bin/env bash
# hermes-matrix-init-trigger: the home-manager activation step of the apply-triggered Matrix/Hermes
# init. It only compares hashes and, when the inputs changed or the last run did not succeed, asks
# launchd to run the one-shot init agent. It NEVER blocks or fails the apply: it always exits 0,
# whatever happens (no state file, launchctl missing, the agent not loaded yet on a first apply).
# It never runs the init inline.
#
#   hermes-matrix-init-trigger --inputs-file FILE --state-file FILE --label LABEL
#
# Environment: HERMES_MATRIX_LAUNCHCTL (the launchctl executable; default /bin/launchctl),
# HERMES_MATRIX_TRIGGER_UID (the uid of the gui domain; default `id -u`).
#
# The hash is the sha256 of --inputs-file, computed exactly as hermes-matrix-apply-init does, and
# compared with `inputs_hash` and `status` in the state file. Equal hash and status OK: nothing is
# done (launchctl is not called). Anything else: `launchctl kickstart gui/<uid>/<label>`, errors
# ignored.
set -u

tag="hermes-matrix-init-trigger"
inputs_file="" state_file="" label=""
while [ "$#" -gt 0 ]; do
  case "$1" in
  --inputs-file | --state-file | --label)
    [ "$#" -ge 2 ] || exit 0
    case "$1" in
    --inputs-file) inputs_file="$2" ;;
    --state-file) state_file="$2" ;;
    --label) label="$2" ;;
    esac
    shift 2
    ;;
  *) exit 0 ;;
  esac
done
{ [ -n "$inputs_file" ] && [ -n "$state_file" ] && [ -n "$label" ]; } || exit 0

want=""
if command -v sha256sum >/dev/null 2>&1; then
  want="$(sha256sum "$inputs_file" 2>/dev/null | cut -d' ' -f1)" || want=""
else
  want="$(shasum -a 256 "$inputs_file" 2>/dev/null | cut -d' ' -f1)" || want=""
fi

have="" status=""
if [ -s "$state_file" ]; then
  have="$(jq -r '.inputs_hash // empty' "$state_file" 2>/dev/null)" || have=""
  status="$(jq -r '.status // empty' "$state_file" 2>/dev/null)" || status=""
fi

if [ -n "$want" ] && [ "$have" = "$want" ] && [ "$status" = OK ]; then
  exit 0
fi

uid="${HERMES_MATRIX_TRIGGER_UID:-$(id -u 2>/dev/null)}" || uid=""
if "${HERMES_MATRIX_LAUNCHCTL:-/bin/launchctl}" kickstart "gui/$uid/$label" >/dev/null 2>&1; then
  echo "$tag: kicked $label"
else
  echo "$tag: could not kick $label (ignored; the next apply or the runbook retries)"
fi
exit 0
