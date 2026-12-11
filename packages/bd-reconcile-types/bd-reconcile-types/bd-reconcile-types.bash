# shellcheck shell=bash
# Core logic for bd-reconcile-types as testable functions, split out of
# bd-reconcile-types.sh. No top-level code: mkBashScript sources this file
# before the .sh body.
#
# The two places bd keeps the registered custom types (see the runbook
# docs/runbooks/beads-custom-issue-types.md): the config value
# (`bd config get types.custom`, a bare comma-separated list, or the literal
# text `types.custom (not set)`) and bd's own table (`bd types --json`,
# `.data.custom_types`, either JSON envelope).

# brt_normalize_config TEXT: the config value as a csv; the "(not set)" text is
# the empty list.
brt_normalize_config() {
  local v="$1"
  case "$v" in
  *"(not set)"*) v="" ;;
  esac
  printf '%s' "$v" | tr -d ' \t\r' | tr '\n' ',' | awk -F, '{ out=""; for (i = 1; i <= NF; i++) if ($i != "" && !seen[$i]++) out = out (out == "" ? "" : ",") $i; printf "%s", out }'
}

# brt_table_csv: read `bd types --json` on stdin, print the custom types as a
# csv. Accepts the bare object and the object with a data key.
brt_table_csv() {
  jq -r '(if type=="object" and has("data") then .data else . end) | (.custom_types // []) | map(tostring) | join(",")'
}

# brt_union CSV...: the union of the csv arguments, first occurrence wins,
# duplicates and empty names dropped, printed as one csv.
brt_union() {
  local a
  for a in "$@"; do
    printf '%s\n' "$a"
  done | tr ',' '\n' | awk 'NF && !seen[$0]++' | paste -sd, -
}

# brt_missing HAVE WANT: the names in the csv WANT that are absent from the csv
# HAVE, in WANT's order, as a csv.
brt_missing() {
  local have="$1" want="$2" n out=""
  local IFS=,
  for n in $want; do
    [[ -n $n ]] || continue
    case ",$have," in
    *",$n,"*) ;;
    *) out="${out:+$out,}$n" ;;
    esac
  done
  printf '%s' "$out"
}
