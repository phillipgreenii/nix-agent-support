#!/usr/bin/env bash
# hermes-matrix-apply-init: the apply-triggered, change-gated, non-blocking Matrix/Hermes first-run
# init. A one-shot launchd job runs it after `pn workspace apply`; it runs once, never loops
# (apart from the bounded wait for the homeserver), never retries and never blocks the apply: the
# next apply, or the operator running the runbook commands, is the retry.
#
#   hermes-matrix-apply-init --inputs-file FILE --matrix-init CMD --conduit-init CMD
#                            --config-dir DIR --admin-user NAME [options]
#
# What it does, in order:
#   1. Takes the mkdir lock (non-blocking, stale after 15 minutes by mtime) unless the caller
#      already holds it (HERMES_MATRIX_LOCK_HELD=1); exports HERMES_MATRIX_LOCK_HELD=1 to
#      everything it runs. A held lock is skipped with one log line; the stored hash is untouched.
#   2. Input-hash gate: sha256 of --inputs-file against `inputs_hash` in the state file. When equal
#      and the stored status is OK it exits 0 silently (no log line, no action).
#   3. Waits up to --wait-seconds for the homeserver (`--matrix-init --check` exit 4 means not
#      answering). Still not answering: records INCOMPLETE `homeserver-not-answering`.
#   4. Check-then-act. Exit 0 healthy; exit 3 lists defects. A leftover registration-token or
#      emergency-password file is a defect only when older than 10 minutes (a manual run owns a
#      fresh one); `password-file-missing:<admin>` is not a defect (the admin password is never
#      stored); `password-file-missing:<other>` is repaired with `--conduit-init --reset <other>
#      --unattended` (it prints nothing and writes the file); any other defect runs
#      `--matrix-init --unattended`. An unknown exit code records INCOMPLETE and acts on nothing.
#   5. Dashboard step (only with --dashboard-init): `--check`; on exit 3 `--unattended`, whose
#      stdout is the password file's PATH. The path is recorded in the state file; the value is
#      never read, printed or logged.
#   6. Final `--matrix-init --check`, state file, one RESULT line, notifications.
#
# State file (--state-file, default $XDG_STATE_HOME/hermes-matrix-init/state.json, 0600 in a 0700
# directory, no secret): status (OK or INCOMPLETE), reasons, inputs_hash (the hash of the last
# SUCCESSFUL run only), at, operator_login_pending, dashboard_password_file (path only).
# operator_login_pending is read from the operator-login-issued marker at the end of a run: it is
# true while the marker (an empty file next to --config-dir) is absent.
#
# The log (stdout and stderr) gets one line per step and, last, exactly one line
#   hermes-matrix-apply-init: RESULT incomplete=<0|1> reasons=<comma list|none> inputs_hash=<hash> at=<timestamp>
# Nothing is printed for an unchanged, healthy run. No password ever reaches the log.
#
# Notifications: `pg-osx-notify post --source hermes-matrix-init --id <key>` with fixed text and no
# secret, for an incomplete run, for a run that registered the admin (operator login pending) and
# for a run that generated the dashboard password.
#
# Options:
#   --inputs-file FILE        the rendered, non-secret config inputs (required)
#   --matrix-init CMD         the hermes-matrix-init executable (required)
#   --conduit-init CMD        the matrix-conduit-init executable (required)
#   --dashboard-init CMD      the hermes-dashboard-init-auth executable (omit: no dashboard step)
#   --config-dir DIR          holds registration-token, emergency-password (required)
#   --admin-user NAME         the admin account (bare name; required)
#   --marker-file FILE        the operator-login-issued marker (default: next to --config-dir)
#   --state-file FILE         the state file
#   --notify-bin CMD          the notifier (default pg-osx-notify)
#   --wait-seconds N          how long to wait for the homeserver (default 120)
#   --poll-seconds N          pause between homeserver polls (default 2)
#   --leftover-minutes N      age at which a leftover registration file is a defect (default 10)
#
# Environment: HERMES_MATRIX_LOCK_DIR (default $XDG_STATE_HOME/hermes-matrix-init/lock),
# HERMES_MATRIX_LOCK_HELD, HERMES_MATRIX_APPLY_INIT_NOW (a fixed timestamp for tests).
set -euo pipefail
umask 077

tag="hermes-matrix-apply-init"
log() { echo "$tag: $*"; }
die() {
  echo "$tag: $*" >&2
  exit 2
}

inputs_file="" matrix_init="" conduit_init="" dashboard_init="" config_dir="" admin_user=""
marker_file="" state_file="" notify_bin="pg-osx-notify"
wait_seconds=120 poll_seconds=2 leftover_minutes=10

while [ "$#" -gt 0 ]; do
  case "$1" in
  --inputs-file | --matrix-init | --conduit-init | --dashboard-init | --config-dir | --admin-user | --marker-file | --state-file | --notify-bin | --wait-seconds | --poll-seconds | --leftover-minutes)
    [ "$#" -ge 2 ] || die "$1 needs a value"
    case "$1" in
    --inputs-file) inputs_file="$2" ;;
    --matrix-init) matrix_init="$2" ;;
    --conduit-init) conduit_init="$2" ;;
    --dashboard-init) dashboard_init="$2" ;;
    --config-dir) config_dir="$2" ;;
    --admin-user) admin_user="$2" ;;
    --marker-file) marker_file="$2" ;;
    --state-file) state_file="$2" ;;
    --notify-bin) notify_bin="$2" ;;
    --wait-seconds) wait_seconds="$2" ;;
    --poll-seconds) poll_seconds="$2" ;;
    --leftover-minutes) leftover_minutes="$2" ;;
    esac
    shift 2
    ;;
  -h | --help)
    sed -n '2,/^set -euo/p' "$0" | sed '$d' | sed 's/^# \{0,1\}//'
    exit 0
    ;;
  *) die "unknown argument: $1" ;;
  esac
done

for v in inputs_file matrix_init conduit_init config_dir admin_user; do
  [ -n "${!v}" ] || die "--${v//_/-} is required"
done
for v in wait_seconds poll_seconds leftover_minutes; do
  case "${!v}" in '' | *[!0-9]*) die "--${v//_/-} must be whole seconds/minutes" ;; esac
done
[ -r "$inputs_file" ] || die "cannot read --inputs-file $inputs_file"

state_dir_default="${XDG_STATE_HOME:-$HOME/.local/state}/hermes-matrix-init"
[ -n "$state_file" ] || state_file="$state_dir_default/state.json"
[ -n "$marker_file" ] || marker_file="$(dirname "$config_dir")/operator-login-issued"
lock_dir="${HERMES_MATRIX_LOCK_DIR:-$state_dir_default/lock}"
token_file="$config_dir/registration-token"
emergency_file="$config_dir/emergency-password"

now() { echo "${HERMES_MATRIX_APPLY_INIT_NOW:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"; }

# ---- lock: only the outermost entry takes it -------------------------------------------------
if [ "${HERMES_MATRIX_LOCK_HELD:-}" != 1 ]; then
  mkdir -p "$(dirname "$lock_dir")"
  if ! mkdir "$lock_dir" 2>/dev/null; then
    if [ -n "$(find "$lock_dir" -maxdepth 0 -mmin +15 2>/dev/null)" ]; then
      rmdir "$lock_dir" 2>/dev/null || true
    fi
    if ! mkdir "$lock_dir" 2>/dev/null; then
      log "SKIPPED another Matrix init holds the lock ($lock_dir); the stored hash is unchanged"
      exit 0
    fi
  fi
  trap 'rmdir "$lock_dir" 2>/dev/null || true' EXIT
fi
export HERMES_MATRIX_LOCK_HELD=1

# ---- input-hash gate -------------------------------------------------------------------------
if command -v sha256sum >/dev/null 2>&1; then
  new_hash="$(sha256sum "$inputs_file" | cut -d' ' -f1)"
else
  new_hash="$(shasum -a 256 "$inputs_file" | cut -d' ' -f1)"
fi
stored_hash="" stored_status="" stored_dashboard=""
if [ -s "$state_file" ]; then
  stored_hash="$(jq -r '.inputs_hash // empty' "$state_file" 2>/dev/null || true)"
  stored_status="$(jq -r '.status // empty' "$state_file" 2>/dev/null || true)"
  stored_dashboard="$(jq -r '.dashboard_password_file // empty' "$state_file" 2>/dev/null || true)"
fi
if [ -n "$stored_hash" ] && [ "$stored_hash" = "$new_hash" ] && [ "$stored_status" = OK ]; then
  exit 0
fi

# ---- helpers ---------------------------------------------------------------------------------
reasons=()
add_reason() {
  local r
  for r in ${reasons[@]+"${reasons[@]}"}; do [ "$r" != "$1" ] || return 0; done
  reasons+=("$1")
}

notify() {
  # notify KEY TITLE BODY: fixed text, no secret; replace-by-key. A failing notifier never fails the run.
  "$notify_bin" post --source hermes-matrix-init --group hermes --id "$1" --title "$2" --body "$3" >/dev/null 2>&1 ||
    log "notification $1 failed (ignored)"
}

# run_check: runs `matrix-init --check`; sets check_rc and check_out.
check_rc=0 check_out=""
run_check() {
  check_rc=0
  check_out="$("$matrix_init" --check 2>&1)" || check_rc=$?
}

# fresh_leftover: true when every leftover registration file present is younger than the limit.
leftovers_old=0
scan_leftovers() {
  leftovers_old=0
  local f
  for f in "$token_file" "$emergency_file"; do
    if [ -e "$f" ]; then
      if [ -n "$(find "$f" -maxdepth 0 -mmin "+$leftover_minutes" 2>/dev/null)" ]; then leftovers_old=1; fi
    fi
  done
}

# parse_defects: reads check_out; fills real_defects (acted on), reset_users (non-admin password
# files to repair) and registered_admin. A fresh leftover and the admin's password-file-missing
# are not defects.
real_defects=() reset_users=() registered_admin=0
parse_defects() {
  real_defects=() reset_users=()
  scan_leftovers
  local line name
  while IFS= read -r line; do
    [ -n "$line" ] || continue
    case "$line" in
    leftover-registration-file)
      if [ "$leftovers_old" = 1 ]; then real_defects+=("$line"); fi
      ;;
    password-file-missing:*)
      name="${line#password-file-missing:}"
      if [ "$name" != "$admin_user" ]; then reset_users+=("$name"); fi
      ;;
    account-missing:* | token-invalid | derived-file-missing:* | room-missing | member-missing:*)
      real_defects+=("$line")
      if [ "$line" = "account-missing:$admin_user" ]; then registered_admin=1; fi
      ;;
    *) ;; # not a defect line (the check prints nothing else; ignore noise)
    esac
  done <<<"$check_out"
}

write_state() {
  # write_state STATUS INPUTS_HASH PENDING DASHBOARD_FILE
  local dir tmp
  dir="$(dirname "$state_file")"
  mkdir -p "$dir"
  chmod 0700 "$dir" 2>/dev/null || true
  tmp="$(mktemp "$dir/state.XXXXXX")"
  jq -n --arg status "$1" --arg reasons "$(
    IFS=,
    echo "${reasons[*]:-}"
  )" --arg hash "$2" --arg at "$(now)" --argjson pending "$3" --arg dash "$4" \
    '{status: $status, reasons: ($reasons | split(",") | map(select(. != ""))), inputs_hash: $hash, at: $at,
      operator_login_pending: $pending, dashboard_password_file: $dash}' >"$tmp"
  chmod 0600 "$tmp"
  mv -f "$tmp" "$state_file"
}

finish() {
  # finish: the end of every acting run. Reads the marker, writes the state and the RESULT line,
  # posts the notifications. Exits 0: this job never fails the apply.
  local incomplete=0 status=OK keep_hash="$new_hash" pending=true reason_list="none"
  if [ "${#reasons[@]}" -gt 0 ]; then
    incomplete=1 status=INCOMPLETE keep_hash="$stored_hash"
    reason_list="$(
      IFS=,
      echo "${reasons[*]}"
    )"
  fi
  if [ -e "$marker_file" ]; then pending=false; fi
  write_state "$status" "$keep_hash" "$pending" "$dashboard_path"
  log "RESULT incomplete=$incomplete reasons=$reason_list inputs_hash=$new_hash at=$(now)"
  if [ "$incomplete" = 1 ]; then
    notify hermes-matrix-init-incomplete "Matrix/Hermes init incomplete" \
      "Run hermes-matrix-init --check to see why, then hermes-matrix-init to repair."
  fi
  if [ "$registered_admin" = 1 ] && [ "$pending" = true ]; then
    notify hermes-matrix-init-operator-login "Matrix operator login pending" \
      "The admin account was registered with a discarded password. Run matrix-conduit-init --reset <admin> to get your login password."
  fi
  if [ "$dashboard_generated" = 1 ]; then
    notify hermes-matrix-init-dashboard-password "Hermes dashboard password generated" \
      "The password is in $dashboard_path (mode 0600). Run hermes-dashboard-init-auth --rotate to change it."
  fi
  exit 0
}

dashboard_path="$stored_dashboard"
dashboard_generated=0
dashboard_step() {
  [ -n "$dashboard_init" ] || return 0
  local rc=0 out=""
  "$dashboard_init" --check >/dev/null 2>&1 || rc=$?
  case "$rc" in
  0) return 0 ;;
  3)
    rc=0
    out="$("$dashboard_init" --unattended 2>/dev/null)" || rc=$?
    if [ "$rc" != 0 ]; then
      log "dashboard init failed (exit $rc)"
      add_reason dashboard-init-failed
      return 0
    fi
    # stdout is the password file's path only; keep the last line, never read the file
    dashboard_path="$(printf '%s\n' "$out" | tail -n 1)"
    dashboard_generated=1
    log "dashboard password file generated at $dashboard_path"
    ;;
  *)
    log "dashboard check exited $rc"
    add_reason dashboard-check-failed
    ;;
  esac
}

# ---- bounded wait for the homeserver, then check-then-act ------------------------------------
log "inputs changed or last run incomplete: checking"
waited=0
run_check
while [ "$check_rc" = 4 ] && [ "$waited" -lt "$wait_seconds" ]; do
  sleep "$poll_seconds"
  waited=$((waited + poll_seconds))
  run_check
done

case "$check_rc" in
4)
  log "homeserver not answering after ${waited}s"
  add_reason homeserver-not-answering
  finish
  ;;
0 | 3) ;;
*)
  log "matrix-init --check exited $check_rc; acting on nothing"
  add_reason "check-exit-$check_rc"
  finish
  ;;
esac

parse_defects
if [ "${#reset_users[@]}" -gt 0 ]; then
  for u in "${reset_users[@]}"; do
    rc=0
    "$conduit_init" --reset "$u" --unattended >/dev/null 2>&1 || rc=$?
    if [ "$rc" = 0 ]; then log "reset the password file of $u"; else
      log "password-file reset of $u failed (exit $rc)"
      add_reason "password-file-missing:$u"
    fi
  done
fi
if [ "${#real_defects[@]}" -gt 0 ]; then
  log "defects: ${real_defects[*]}; running hermes-matrix-init --unattended"
  rc=0
  init_out="$("$matrix_init" --unattended 2>&1)" || rc=$?
  if [ -n "$init_out" ]; then printf '%s\n' "$init_out" | sed "s/^/$tag: init: /"; fi
  if [ "$rc" != 0 ]; then
    log "hermes-matrix-init --unattended exited $rc"
    add_reason init-failed
  fi
fi

dashboard_step

# ---- final check -----------------------------------------------------------------------------
run_check
case "$check_rc" in
0) ;;
3)
  ra="$registered_admin"
  parse_defects
  registered_admin="$ra"
  for l in ${real_defects[@]+"${real_defects[@]}"}; do add_reason "$l"; done
  for u in ${reset_users[@]+"${reset_users[@]}"}; do add_reason "password-file-missing:$u"; done
  ;;
4) add_reason homeserver-not-answering ;;
*) add_reason "check-exit-$check_rc" ;;
esac
finish
