#!/usr/bin/env bash
# Reconciles the gateway cron jobs nix declares with the jobs Hermes holds. Idempotent.
#
# Environment (all required):
#   HERMES_HOME        the directory Hermes owns (scripts/ is created when missing)
#   HERMES_BIN         the hermes executable
#   HERMES_CRON_SPEC   JSON file: a list of {name, schedule, prompt, enabled, deliver,
#                      script (a file to copy, or null), scriptName (its name under scripts/)}
#   HERMES_CRON_STATE  file recording what the last run applied (name, spec hash, script name)
#
# Everything goes through the `hermes cron` CLI; jobs.json is only READ (to find a job's id by its
# name) and is never written. Only the jobs the state file records, and the ones declared now, are
# touched: a job Hermes created itself (its cronjob tool) is never edited, paused or removed, and
# when a declaration is dropped only that job and its script copy are removed.
#
# Scripts are COPIED into HERMES_HOME/scripts, never symlinked: the scheduler resolves a script's
# path and refuses one that resolves outside that directory, which a link into the store does.
#
# A failing `hermes cron` call is reported and skipped (the job keeps its old record, so the next
# activation retries); it does not fail the activation.
set -uo pipefail

: "${HERMES_HOME:?}" "${HERMES_BIN:?}" "${HERMES_CRON_SPEC:?}" "${HERMES_CRON_STATE:?}"
export HERMES_HOME

scripts_dir="$HERMES_HOME/scripts"
jobs_json="$HERMES_HOME/cron/jobs.json"
failed=0

hc() {
  local out
  if ! out="$("$HERMES_BIN" cron "$@" 2>&1)"; then
    echo "hermes cron $1 failed: $out" >&2
    return 1
  fi
}

# job_field NAME FIELD: a field of the first job with that name (read-only).
job_field() {
  [ -f "$jobs_json" ] || return 0
  jq -r --arg n "$1" --arg f "$2" '[.jobs[]? | select(.name == $n) | .[$f]][0] // empty' "$jobs_json" 2>/dev/null || true
}

# copy_script SRC NAME: a regular file, replaced only when the content differs.
copy_script() {
  local src="$1" dest="$scripts_dir/$2" tmp
  if [ -f "$dest" ] && [ ! -L "$dest" ] && cmp -s "$src" "$dest"; then
    return 0
  fi
  tmp="$scripts_dir/.$2.tmp"
  cp -f "$src" "$tmp"
  chmod 0644 "$tmp"
  mv -f "$tmp" "$dest"
}

mkdir -p "$scripts_dir" "$(dirname "$HERMES_CRON_STATE")"

declare_names="$(jq -r '.[].name' "$HERMES_CRON_SPEC")"
new_state="$(mktemp)"
trap 'rm -f "$new_state"' EXIT

# state_line NAME: the recorded `hash<TAB>scriptName` of a managed job
state_line() { awk -F '\t' -v n="$1" '$1 == n { print $2 "\t" $3 }' "$HERMES_CRON_STATE" 2>/dev/null || true; }

while IFS= read -r job; do
  name="$(jq -r '.name' <<<"$job")"
  schedule="$(jq -r '.schedule' <<<"$job")"
  prompt="$(jq -r '.prompt // ""' <<<"$job")"
  deliver="$(jq -r '.deliver' <<<"$job")"
  enabled="$(jq -r '.enabled' <<<"$job")"
  src="$(jq -r '.script // ""' <<<"$job")"
  sname="$(jq -r '.scriptName // ""' <<<"$job")"
  hash="$(jq -S -c . <<<"$job" | sha256sum | cut -d' ' -f1)"
  prev="$(state_line "$name")"
  prev_hash="${prev%%$'\t'*}"
  id="$(job_field "$name" id)"

  ok=1
  if [ -n "$src" ]; then
    copy_script "$src" "$sname" || ok=0
  fi

  if [ "$ok" = 1 ]; then
    if [ -z "$id" ]; then
      args=(create --name "$name" --deliver "$deliver")
      [ -z "$sname" ] || args+=(--script "$sname")
      [ "$enabled" = true ] || args+=(--paused)
      args+=("$schedule")
      [ -z "$prompt" ] || args+=("$prompt")
      hc "${args[@]}" || ok=0
    elif [ "$prev_hash" != "$hash" ]; then
      hc edit "$id" --schedule "$schedule" --prompt "$prompt" --deliver "$deliver" --script "$sname" || ok=0
      if [ "$ok" = 1 ]; then
        now_enabled="$(job_field "$name" enabled)"
        if [ "$enabled" = true ] && [ "$now_enabled" = false ]; then
          hc resume "$id" || ok=0
        elif [ "$enabled" != true ] && [ "$now_enabled" != false ]; then
          hc pause "$id" || ok=0
        fi
      fi
    fi
  fi

  if [ "$ok" = 1 ]; then
    printf '%s\t%s\t%s\n' "$name" "$hash" "$sname" >>"$new_state"
  else
    failed=1
    if [ -n "$prev" ]; then printf '%s\t%s\n' "$name" "$prev" >>"$new_state"; fi
  fi
done < <(jq -c '.[]' "$HERMES_CRON_SPEC")

# Declarations dropped since the last run: remove that job and its script copy, nothing else.
if [ -f "$HERMES_CRON_STATE" ]; then
  while IFS=$'\t' read -r name _hash sname; do
    [ -n "$name" ] || continue
    if grep -qxF -- "$name" <<<"$declare_names"; then continue; fi
    id="$(job_field "$name" id)"
    if [ -n "$id" ] && ! hc remove "$id"; then
      failed=1
      printf '%s\t%s\t%s\n' "$name" "$_hash" "$sname" >>"$new_state"
      continue
    fi
    if [ -n "$sname" ]; then rm -f "$scripts_dir/$sname"; fi
  done <"$HERMES_CRON_STATE"
fi

mv -f "$new_state" "$HERMES_CRON_STATE"
trap - EXIT
[ "$failed" = 0 ] || echo "hermes cron: some jobs were not reconciled; the next activation retries" >&2
exit 0
