#!/usr/bin/env bash
# Hermes decision-record writer: appends ONE JSON line per wake to the decision log. The agent
# runs it from its terminal tool at the end of a wake.
#
#   hermes-decision-record --finding KEY --bead ID|none --action ACTION --reason TEXT
#
#   finding   the key of the finding the wake looked at (non-empty)
#   bead      the id of the bead that already owns the finding, or `none` (non-empty)
#   action    one of the actions listed in observability.nix (none, comment, filed, handed_off,
#             notified)
#   reason    why that action (non-empty)
#
# A record missing a field, or with an action outside the vocabulary, is rejected: exit 2, a
# message on stderr, and nothing written. The ACTIONS environment variable is set by the nix
# wrapper from the one list in observability.nix.
set -euo pipefail

log_file=""
print=0
finding=""
bead=""
action=""
reason=""
while [ "$#" -gt 0 ]; do
  case "$1" in
  --log-file)
    log_file="${2:?--log-file needs a file}"
    shift 2
    ;;
  --print-log-file)
    print=1
    shift
    ;;
  --finding)
    [ "$#" -ge 2 ] || {
      echo "hermes-decision-record: --finding needs a value" >&2
      exit 2
    }
    finding="$2"
    shift 2
    ;;
  --bead)
    [ "$#" -ge 2 ] || {
      echo "hermes-decision-record: --bead needs a value" >&2
      exit 2
    }
    bead="$2"
    shift 2
    ;;
  --action)
    [ "$#" -ge 2 ] || {
      echo "hermes-decision-record: --action needs a value" >&2
      exit 2
    }
    action="$2"
    shift 2
    ;;
  --reason)
    [ "$#" -ge 2 ] || {
      echo "hermes-decision-record: --reason needs a value" >&2
      exit 2
    }
    reason="$2"
    shift 2
    ;;
  *)
    echo "hermes-decision-record: unknown argument: $1" >&2
    exit 2
    ;;
  esac
done
[ -n "$log_file" ] || {
  echo "hermes-decision-record: --log-file is required (the nix wrapper sets it)" >&2
  exit 2
}
if [ "$print" -eq 1 ]; then
  printf '%s\n' "$log_file"
  exit 0
fi

reject() {
  echo "hermes-decision-record: $1" >&2
  exit 2
}
[ -n "$finding" ] || reject "--finding is required (the finding key)"
[ -n "$bead" ] || reject "--bead is required (a bead id, or none)"
[ -n "$action" ] || reject "--action is required (one of: ${ACTIONS:?})"
[ -n "$reason" ] || reject "--reason is required"
case " ${ACTIONS:?} " in
*" $action "*) ;;
*) reject "--action $action is not one of: $ACTIONS" ;;
esac

mkdir -p "$(dirname "$log_file")"
line="$(jq -cn --arg time "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  --arg finding "$finding" --arg bead "$bead" --arg action "$action" --arg reason "$reason" '{
  time: $time,
  level: "info",
  msg: "decision",
  finding: $finding,
  bead: $bead,
  action: $action,
  reason: $reason
}')"
printf '%s\n' "$line" >>"$log_file"
