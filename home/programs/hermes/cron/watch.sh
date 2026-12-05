# shellcheck shell=bash disable=SC2154
# The watch job body (home/programs/hermes/cron.nix prepends the baked header and lib.sh).
#
# Reads, all read-only: the stored focus plan, the attention items and today's calendar. It keeps a
# snapshot of STABLE keys under $STATE_DIR/watch and prints one line per change; it ends with the
# quiet gate when nothing changed. It holds no judgment: what a line means is the keep-on-task
# skill's business. Lines carry ids, states, names and the meeting's start time only, never ages,
# counts or free text, so an unchanged world prints nothing.
#
#   focus: plan locked (<n> items)        a plan became stored; <n> is the number of plan rows
#   focus: plan cleared                   a stored plan went away
#   focus: <key> <old state> -> <new state>
#   focus: <key> added (<state>) / focus: <key> removed     a plan row appeared or disappeared
#   attention: new <type> <id> (<rule>) / attention: cleared <type> <id> (<rule>)
#   meeting: <id> starts at <HH:MM> (<title>)   once per event, not yet started, inside the lead
#   mark: <name> plan=none|locked|unknown       first run at or after the mark's time, weekdays
#   source: <name> unavailable                  a read failed; once until it recovers
#
# The first run (no snapshot of a source) records it and prints no focus or attention line.
#
# Baked by the header: LEAD_MINUTES (the meeting window) and MARKS (one "<name> <HH:MM>" per line).
# HERMES_CHECK_NOW (epoch seconds) replaces the clock in tests. "Today" and the weekday are the
# process's local time zone.
SNAP="$STATE_DIR/watch"
mkdir -p "$SNAP" 2>/dev/null || true
NOW="${HERMES_CHECK_NOW:-$(date +%s)}"
read -r TODAY WDAY HHMM < <(jq -rn --argjson n "$NOW" '$n | localtime | strftime("%Y-%m-%d %u %H:%M")')

# put FILE: replace FILE with stdin (all or nothing).
put() {
  cat >"$1.tmp" && mv -f "$1.tmp" "$1"
}

# source_state NAME OK: a failed read is reported once, until it recovers.
source_state() {
  local name="$1" ok="$2"
  if [ "$ok" = 0 ]; then
    if ! grep -qxF "$name" "$SNAP/down" 2>/dev/null; then
      printf '%s\n' "$name" >>"$SNAP/down"
      emit "source: $name unavailable"
    fi
  else
    { grep -vxF "$name" "$SNAP/down" 2>/dev/null || true; } | put "$SNAP/down"
  fi
}

PLAN=unknown

# --- focus
if try pg-desk focus show --no-store --json &&
  cur="$(jq -r '(.stored | if type == "boolean" then tostring else error("no stored") end),
      ((.plan_rows // [])[] | "\(.key)\t\(.state // "unknown")")' <<<"$OUT" 2>/dev/null)"; then
  source_state focus 1
  new_stored="$(head -n 1 <<<"$cur")"
  new_rows="$(tail -n +2 <<<"$cur" | LC_ALL=C sort)"
  if [ "$new_stored" = true ]; then PLAN=locked; else PLAN=none; fi
  if [ -f "$SNAP/focus" ]; then
    old_stored="$(head -n 1 "$SNAP/focus")"
    old_rows="$(tail -n +2 "$SNAP/focus")"
    if [ "$old_stored" != true ] && [ "$new_stored" = true ]; then
      n=0
      [ -n "$new_rows" ] && n="$(wc -l <<<"$new_rows" | tr -d ' ')"
      emit "focus: plan locked ($n items)"
    elif [ "$old_stored" = true ] && [ "$new_stored" != true ]; then
      emit "focus: plan cleared"
    elif [ "$new_stored" = true ]; then
      while IFS= read -r l; do
        [ -n "$l" ] && emit "$l"
      done < <(awk -F'\t' '
        FILENAME == ARGV[1] { old[$1] = $2; next }
        { new[$1] = $2 }
        END {
          for (k in new) {
            if (!(k in old)) print "focus: " k " added (" new[k] ")"
            else if (old[k] != new[k]) print "focus: " k " " old[k] " -> " new[k]
          }
          for (k in old) if (!(k in new)) print "focus: " k " removed"
        }' <(printf '%s\n' "$old_rows") <(printf '%s\n' "$new_rows") | LC_ALL=C sort)
    fi
  fi
  {
    printf '%s\n' "$new_stored"
    [ -n "$new_rows" ] && printf '%s\n' "$new_rows"
  } | put "$SNAP/focus"
else
  source_state focus 0
fi

# --- attention
if try pg-desk attention list --json &&
  cur="$(jq -r '.items | if type == "array" then .[] else error("no items") end
      | "\(.type)\t\(.id)\t\(.rule)"' <<<"$OUT" 2>/dev/null | LC_ALL=C sort -u)"; then
  source_state attention 1
  if [ -f "$SNAP/attention" ]; then
    while IFS= read -r l; do
      [ -n "$l" ] && emit "$l"
    done < <(awk -F'\t' '
      FILENAME == ARGV[1] { old[$0] = 1; next }
      { new[$0] = 1; split($0, f, "\t"); line[$0] = f[1] " " f[2] " (" f[3] ")" }
      END {
        for (k in new) if (!(k in old)) print "attention: new " line[k]
        for (k in old) if (!(k in new)) { split(k, f, "\t"); print "attention: cleared " f[1] " " f[2] " (" f[3] ")" }
      }' "$SNAP/attention" <(printf '%s\n' "$cur") | LC_ALL=C sort)
  fi
  printf '%s\n' "$cur" | put "$SNAP/attention"
else
  source_state attention 0
fi

# --- calendar
if try pg-connector calendar list &&
  present="$(jq -r '.entities | if type == "array" then .[].id else error("no entities") end' <<<"$OUT" 2>/dev/null)"; then
  source_state calendar 1
  # Events not yet started that start within the lead window, declined ones skipped. Fields are
  # tab separated: id, local HH:MM, title (tabs and newlines in it flattened).
  upcoming="$(jq -r --argjson now "$NOW" --argjson lead "$LEAD_MINUTES" '
    .entities[]
    | select((.self_status // "") != "declined")
    | (.start | sub("\\.[0-9]+Z$"; "Z") | try fromdateiso8601 catch null) as $s
    | select($s != null and $s > $now and $s <= $now + $lead * 60)
    | [.id, ($s | localtime | strftime("%H:%M")), ((.title // "") | gsub("[\\t\\r\\n]+"; " "))]
    | @tsv' <<<"$OUT" 2>/dev/null)"
  announced="$(cat "$SNAP/announced" 2>/dev/null || true)"
  keep=""
  # Keep what was announced while it is still on the calendar, so an id is announced once.
  while IFS= read -r id; do
    [ -n "$id" ] && grep -qxF "$id" <<<"$announced" && keep+="$id"$'\n'
  done <<<"$present"
  while IFS=$'\t' read -r id at title; do
    [ -n "$id" ] || continue
    if ! grep -qxF "$id" <<<"$announced"; then
      emit "meeting: $id starts at $at ($title)"
      keep+="$id"$'\n'
    fi
  done <<<"$upcoming"
  printf '%s' "$keep" | put "$SNAP/announced"
else
  source_state calendar 0
fi

# --- marks: weekdays only, once per day, on the first run at or after the mark's time
if [ "$WDAY" -le 5 ]; then
  fired="$(grep -F "$TODAY " "$SNAP/marks" 2>/dev/null || true)"
  while read -r name at; do
    [ -n "$name" ] || continue
    if [[ "$HHMM" > "$at" || "$HHMM" == "$at" ]] && ! grep -qxF "$TODAY $name" <<<"$fired"; then
      emit "mark: $name plan=$PLAN"
      fired+="$TODAY $name"$'\n'
    fi
  done <<<"$MARKS"
  printf '%s' "$fired" | put "$SNAP/marks"
fi

finish
