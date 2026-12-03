# shellcheck shell=bash disable=SC2154
# Input for the weekly self-review job: a summary of the terminal calls Hermes made in the last
# seven days, read from the tool-call log (the post_tool_call hook's JSONL). With no terminal call
# there is nothing to reduce, so the model is not woken. Read-only.

if [ -f "$TOOL_CALL_LOG" ]; then
  summary="$(jq -rs --argjson since "$(($(date +%s) - 7 * 86400))" '
    [.[] | select(.tool == "terminal" and .command != null
                  and ((.time | sub("\\.[0-9]+"; "") | fromdateiso8601) > $since))
         | (.command | split(" ")[0])]
    | group_by(.) | map({cmd: .[0], n: length}) | sort_by(-.n) | .[:20][]
    | "\(.cmd) x\(.n)"' "$TOOL_CALL_LOG" 2>/dev/null || true)"
  while IFS= read -r line; do
    [ -z "$line" ] || finding "terminal command in the last week: $line"
  done <<<"$summary"
fi

finish
