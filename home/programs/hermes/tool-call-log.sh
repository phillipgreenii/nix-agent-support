#!/usr/bin/env bash
# Hermes post_tool_call shell hook: appends ONE JSON line per tool call to the tool-call log.
#
#   tool-call-log.sh --log-file FILE            (stdin: Hermes's hook payload)
#   tool-call-log.sh --log-file FILE --print-log-file
#
# The payload is what Hermes's own serializer produces (`hook_event_name`, `tool_name`,
# `tool_input`, `session_id`, `cwd`, `extra`). The line carries the contract of the observability
# stack's JSONL sources (`time` in RFC 3339 UTC, `level`, `msg`) and the fields of this log:
#
#   tool          the tool's name
#   command       the terminal command (tool_input.command), or null for a tool without one
#   session       Hermes's session id
#   tool_call_id  Hermes's id for the call, or null
#   duration_ms   the call's duration, or null
#
# Subprocess calls made inside an execute_code script are not seen; the execute_code call is.
# The hook never writes to stdout (Hermes would read a decision from it) and never blocks a call.
set -euo pipefail

log_file=""
print=0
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
  *)
    echo "tool-call-log: unknown argument: $1" >&2
    exit 2
    ;;
  esac
done
[ -n "$log_file" ] || {
  echo "tool-call-log: --log-file is required" >&2
  exit 2
}
if [ "$print" -eq 1 ]; then
  printf '%s\n' "$log_file"
  exit 0
fi

mkdir -p "$(dirname "$log_file")"
line="$(jq -c --arg time "$(date -u +%Y-%m-%dT%H:%M:%SZ)" '{
  time: $time,
  level: "info",
  msg: "tool_call",
  tool: (.tool_name // "unknown"),
  command: ((.tool_input.command? // null) | if type == "string" then .[0:2000] else null end),
  session: (.session_id // ""),
  tool_call_id: (.extra.tool_call_id? // null),
  duration_ms: (.extra.duration_ms? // null)
}')"
# one write per line, so concurrent hooks never interleave
printf '%s\n' "$line" >>"$log_file"
