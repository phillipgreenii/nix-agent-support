# shellcheck shell=bash disable=SC2154
# The egress check (design 7.4): lists the non-loopback connections of the Hermes processes and
# their children (the claude children) and flags any outside the expected hosts. Read-only
# commands: ps and lsof.

psfile="$(mktemp)"
lsoffile="$(mktemp)"
trap 'rm -f "$psfile" "$lsoffile"' EXIT

if ! ps -axo pid=,ppid=,command= >"$psfile" 2>/dev/null; then
  finding "egress: ps failed"
else
  # lsof exits non-zero when it finds no connection at all, which is not a failure here.
  lsof -nP -iTCP -sTCP:ESTABLISHED -F pcn >"$lsoffile" 2>/dev/null || true
  args=(--ps "$psfile" --lsof "$lsoffile")
  for host in $EGRESS_ALLOWED_HOSTS; do args+=(--allow "$host"); done
  [ -z "${HERMES_EGRESS_RESOLVE_MAP:-}" ] || args+=(--resolve-map "$HERMES_EGRESS_RESOLVE_MAP")
  if ! flagged="$("$PYTHON" -I "$EGRESS_CLASSIFIER" "${args[@]}" 2>/dev/null)"; then
    finding "egress: the classifier failed"
  else
    while IFS= read -r line; do
      [ -z "$line" ] || finding "unexpected connection of a Hermes process: ${line#FLAGGED }"
    done <<<"$flagged"
  fi
fi

finish
