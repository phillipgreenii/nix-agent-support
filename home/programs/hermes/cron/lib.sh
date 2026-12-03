# shellcheck shell=bash disable=SC2154
# Wake-gate library for the Hermes check jobs (home/programs/hermes/cron). cron.nix concatenates a
# generated header (the check's name and the baked option values), this file, and one check body
# into the script copied to HERMES_HOME/scripts. It is not executable on its own.
#
# A check job runs only READ-ONLY commands, records what needs attention with `finding`, and ends
# with `finish`. When nothing needs attention `finish` prints {"wakeAgent": false} as the last line
# (cron/scheduler_prompt.py), so the model is not woken and a quiet check costs no tokens. When
# something does, it prints the findings and {"wakeAgent": true}. A set of findings identical to
# the previous wake's is not repeated until REPEAT_SECONDS have passed.
#
# Keep findings free of volatile values (ages, timestamps, counts that change on their own): the
# repeat suppression compares them as text.
set -uo pipefail

findings=()
OUT=""

finding() { findings+=("$*"); }

# try LABEL CMD...: run a read-only command; its stdout is left in $OUT. A failing command is
# itself a finding (the thing being watched cannot be read), and try returns non-zero.
try() {
  local label="$1" rc=0
  shift
  OUT="$("$@" 2>/dev/null)" || rc=$?
  if [ "$rc" -ne 0 ]; then
    finding "$label: the command failed (exit $rc)"
    OUT=""
    return 1
  fi
  return 0
}

# jcount: the number of items in the JSON on stdin (an array, or an object whose array members are
# summed, which covers the `{"data": [...]}` and `{"items": [...]}` shapes); 0 for anything else.
jcount() {
  jq 'if type == "array" then length
      elif type == "object" then ([.[] | select(type == "array") | length] | add // 0)
      else 0 end' 2>/dev/null || echo 0
}

# jitems FILTER: apply a jq filter to the JSON in $OUT and print the result; empty on a parse error.
jitems() { jq -r "$1" <<<"$OUT" 2>/dev/null || true; }

finish() {
  local fpfile="$STATE_DIR/$CHECK_NAME.fp" body fp now prev_fp="" prev_at=0
  if [ "${#findings[@]}" -eq 0 ]; then
    rm -f "$fpfile" 2>/dev/null || true
    echo '{"wakeAgent": false}'
    return 0
  fi
  body="$(printf '%s\n' "${findings[@]}")"
  fp="$(printf '%s' "$body" | cksum | cut -d' ' -f1)"
  now="$(date +%s)"
  if [ -f "$fpfile" ]; then
    read -r prev_fp prev_at <"$fpfile" || true
    if [ "$prev_fp" = "$fp" ] && [ $((now - ${prev_at:-0})) -lt "$REPEAT_SECONDS" ]; then
      echo '{"wakeAgent": false}'
      return 0
    fi
  fi
  mkdir -p "$STATE_DIR" 2>/dev/null || true
  printf '%s %s\n' "$fp" "$now" >"$fpfile" 2>/dev/null || true
  echo "Findings from the $CHECK_NAME check:"
  printf -- '- %s\n' "${findings[@]}"
  echo '{"wakeAgent": true}'
}
