#!/usr/bin/env bash
# Hermes notifications (design 7.7): the only way the agent reaches the operator.
#
#   hermes-notify post --key KEY --title TITLE [--subtitle S] [--body B] [--bead ID]
#                      [--person-blocker] [--time-sensitive]
#   hermes-notify digest [--window-seconds N]
#
# `post` posts through `pg-osx-notify post --source hermes --group hermes --id KEY`:
#   - KEY (the finding key) is required; a call without one is refused (exit 2). A persisting
#     condition keeps its key, so a changed finding replaces its banner instead of stacking.
#   - `--level active` only when the caller passes --person-blocker or --time-sensitive; else passive.
#   - `--url` is the bead's link (BEAD_URL_TEMPLATE, `{id}` replaced) when --bead is given and the
#     template is set, else the dashboard URL when one is configured.
#   - nothing is posted, and the suppression is recorded, when KEY matches an owner pattern (a tool
#     that already notifies for it), when the same KEY with the same content was posted inside the
#     dedupe window, or when the rate cap is reached (active posts are exempt when configured).
# Every post, suppression and failure is appended to the notification log, which `digest` and the
# decision-record tooling count. `digest` posts ONE passive notification summarising the last
# window from the decision records and the notification log.
#
# Environment (set by the nix wrapper from the module options; the checks override them):
#   NOTIFY_BIN OWNERS DEDUPE_SECONDS RATE_MAX RATE_WINDOW_SECONDS RATE_EXEMPT_ACTIVE
#   DASHBOARD_URL BEAD_URL_TEMPLATE STATE_DIR NOTIFY_LOG DECISIONS_LOG HERMES_NOTIFY_NOW
set -euo pipefail

die() {
  echo "hermes-notify: $1" >&2
  exit 2
}

: "${NOTIFY_LOG:?}" "${DECISIONS_LOG:?}" "${STATE_DIR:?}"
NOTIFY_BIN="${PG_OSX_NOTIFY_BIN:-${NOTIFY_BIN:-pg-osx-notify}}"
now="${HERMES_NOTIFY_NOW:-$(date +%s)}"

# record MSG EVENT KEY BEAD LEVEL REASON: append one JSONL record.
record() {
  mkdir -p "$(dirname "$NOTIFY_LOG")"
  jq -cn --arg msg "$1" --arg event "$2" --arg key "$3" --arg bead "$4" --arg lvl "$5" --arg reason "$6" \
    --argjson epoch "$now" \
    '{time: ($epoch | strftime("%Y-%m-%dT%H:%M:%SZ")), level: "info", msg: $msg, event: $event, key: $key, bead: $bead,
      notify_level: $lvl, reason: $reason, epoch: $epoch}' >>"$NOTIFY_LOG"
}

cmd="${1:-}"
[ -n "$cmd" ] || die "usage: hermes-notify post|digest ..."
shift

case "$cmd" in
post)
  key="" title="" subtitle="" body="" bead="" active=0
  while [ "$#" -gt 0 ]; do
    case "$1" in
    --key | --title | --subtitle | --body | --bead)
      [ "$#" -ge 2 ] || die "$1 needs a value"
      case "$1" in
      --key) key="$2" ;;
      --title) title="$2" ;;
      --subtitle) subtitle="$2" ;;
      --body) body="$2" ;;
      --bead) bead="$2" ;;
      esac
      shift 2
      ;;
    --person-blocker | --time-sensitive)
      active=1
      shift
      ;;
    *) die "unknown argument: $1" ;;
    esac
  done
  [ -n "$key" ] || die "--key is required (the finding key); a notification without one is refused"
  [[ "$key" =~ ^[A-Za-z0-9._:/@=+-]+$ ]] || die "--key may hold only letters, digits and ._:/@=+-"
  [ -n "$title" ] || die "--title is required"
  if [ -n "$bead" ] && ! [[ "$bead" =~ ^[A-Za-z0-9._-]+$ ]]; then die "--bead is not a bead id"; fi

  lvl=passive
  [ "$active" -eq 1 ] && lvl=active
  beadrec="${bead:-none}"

  url=""
  if [ -n "$bead" ] && [ -n "${BEAD_URL_TEMPLATE:-}" ]; then
    url="${BEAD_URL_TEMPLATE//\{id\}/$bead}"
  elif [ -n "${DASHBOARD_URL:-}" ]; then
    url="$DASHBOARD_URL"
  fi

  # owner skip
  for pat in ${OWNERS:-}; do
    # shellcheck disable=SC2254
    case "$key" in
    $pat)
      record notification suppressed "$key" "$beadrec" "$lvl" "owner"
      echo "hermes-notify: suppressed $key (an owner tool already notifies)"
      exit 0
      ;;
    esac
  done

  hash="$(printf '%s\n' "$title" "$subtitle" "$body" "$lvl" "$url" | cksum | cut -d' ' -f1)"
  mkdir -p "$STATE_DIR"
  state="$STATE_DIR/notify-state.tsv"

  # dedupe: same key, same content, inside the window
  if [ -f "$state" ]; then
    while IFS=$'\t' read -r k h t; do
      if [ "$k" = "$key" ] && [ "$h" = "$hash" ] && [ $((now - t)) -lt "${DEDUPE_SECONDS:-0}" ]; then
        record notification suppressed "$key" "$beadrec" "$lvl" "duplicate"
        echo "hermes-notify: suppressed $key (unchanged inside the dedupe window)"
        exit 0
      fi
    done <"$state"
  fi

  # rate cap: posted finding notifications inside the window (active ones are not counted when exempt)
  if [ "${RATE_MAX:-0}" -gt 0 ] && ! { [ "$lvl" = active ] && [ "${RATE_EXEMPT_ACTIVE:-1}" = 1 ]; }; then
    recent=0
    if [ -f "$NOTIFY_LOG" ]; then
      recent="$(jq -cR 'fromjson? // empty' "$NOTIFY_LOG" | jq -s --argjson since "$((now - ${RATE_WINDOW_SECONDS:-3600}))" \
        --arg exempt "${RATE_EXEMPT_ACTIVE:-1}" \
        '[.[] | select(.msg == "notification" and .event == "posted" and .epoch > $since
            and ($exempt != "1" or .notify_level != "active"))] | length')"
    fi
    if [ "$recent" -ge "$RATE_MAX" ]; then
      record notification suppressed "$key" "$beadrec" "$lvl" "rate_cap"
      echo "hermes-notify: suppressed $key (rate cap of $RATE_MAX per ${RATE_WINDOW_SECONDS:-3600}s reached)"
      exit 0
    fi
  fi

  args=(post --title "$title" --id "$key" --group hermes --source hermes --level "$lvl")
  [ -n "$subtitle" ] && args+=(--subtitle "$subtitle")
  [ -n "$body" ] && args+=(--body "$body")
  [ -n "$url" ] && args+=(--url "$url")
  rc=0
  "$NOTIFY_BIN" "${args[@]}" || rc=$?
  if [ "$rc" -ne 0 ]; then
    record notification failed "$key" "$beadrec" "$lvl" "pg-osx-notify exit $rc"
    echo "hermes-notify: pg-osx-notify failed (exit $rc)" >&2
    exit "$rc"
  fi
  record notification posted "$key" "$beadrec" "$lvl" "posted"
  if [ -f "$state" ]; then awk -F'\t' -v k="$key" '$1 != k' "$state" >"$state.tmp"; else : >"$state.tmp"; fi
  printf '%s\t%s\t%s\n' "$key" "$hash" "$now" >>"$state.tmp"
  mv -f "$state.tmp" "$state"
  ;;

digest)
  window=86400
  while [ "$#" -gt 0 ]; do
    case "$1" in
    --window-seconds)
      [ "$#" -ge 2 ] || die "--window-seconds needs a value"
      window="$2"
      shift 2
      ;;
    *) die "unknown argument: $1" ;;
    esac
  done
  since=$((now - window))
  dec='{}'
  if [ -f "$DECISIONS_LOG" ]; then
    dec="$(jq -cR 'fromjson? // empty' "$DECISIONS_LOG" | jq -s --argjson since "$since" \
      '[.[] | select((.time | fromdateiso8601? // 0) > $since)]
       | {filed: ([.[] | select(.action == "filed")] | length),
          updated: ([.[] | select(.action == "comment")] | length),
          forward: ([.[] | select(.action == "handed_off")] | length)}')"
  fi
  notes='{}'
  if [ -f "$NOTIFY_LOG" ]; then
    notes="$(jq -cR 'fromjson? // empty' "$NOTIFY_LOG" | jq -s --argjson since "$since" \
      '[.[] | select(.msg == "notification" and .epoch > $since)]
       | {sent: ([.[] | select(.event == "posted")] | length),
          suppressed: ([.[] | select(.event == "suppressed")] | length)}')"
  fi
  filed="$(jq -r '.filed // 0' <<<"$dec")"
  updated="$(jq -r '.updated // 0' <<<"$dec")"
  forward="$(jq -r '.forward // 0' <<<"$dec")"
  sent="$(jq -r '.sent // 0' <<<"$notes")"
  suppressed="$(jq -r '.suppressed // 0' <<<"$notes")"
  body="Beads filed: $filed. Beads updated: $updated. Items moved forward: $forward. Notifications sent: $sent ($suppressed suppressed)."
  args=(post --title "Hermes daily digest" --body "$body" --id hermes-digest --group hermes --source hermes --level passive)
  [ -n "${DASHBOARD_URL:-}" ] && args+=(--url "$DASHBOARD_URL")
  rc=0
  "$NOTIFY_BIN" "${args[@]}" || rc=$?
  if [ "$rc" -ne 0 ]; then
    record digest failed hermes-digest none passive "pg-osx-notify exit $rc"
    echo "hermes-notify: pg-osx-notify failed (exit $rc)" >&2
    exit "$rc"
  fi
  record digest posted hermes-digest none passive "$body"
  echo "$body"
  ;;
*) die "unknown command: $cmd (post or digest)" ;;
esac
