# shellcheck shell=bash
#
# claude-pane-status-lib: pure functions behind `claude-pane-status`.
#
# Shape (Adapter + Strategy + Reducer; no tmux, no Claude needed to test):
#
#   source (Strategy)  ->  liveness guard  ->  roll-up reducer  ->  cache  ->  reader
#   CPS_SOURCE_FN          cps_alive           cps_rollup           out dir    cps_read_window
#
# Every environment dependency is injectable so unit tests need no tmux, no Claude,
# no real /proc and no real clock:
#
#   CPS_SOURCE_FN     function that prints one row per session, fields separated by the ASCII
#                     unit separator (CPS_FS, so an empty field is kept):
#                       pid, procStart, window_id, status, name, waitingFor
#                     (default: cps_source_registry, reads Claude's sessions/*.json)
#   CPS_REGISTRY_DIR  directory holding Claude's per-process registry files
#   CPS_PROC_ROOT     /proc replacement (default /proc)
#   CPS_NOW           epoch seconds override for the clock (default: the real clock)
#   CPS_TTL           seconds a scan stays fresh (default 5)
#   CPS_EXPIRE        seconds after which a cached result is no longer shown (default 30)
#   CPS_LOCK_STALE    seconds after which a scan lock is treated as left by a dead scanner (default 15;
#                     keep it above CPS_JQ_TIMEOUT and below CPS_EXPIRE)
#   CPS_JQ_TIMEOUT    seconds a jq run may take before the scan is abandoned (default 5)
#   CPS_COLOR_{WAITING,IDLE,WORKING}, CPS_GLYPH_{WAITING,IDLE,WORKING}   rendering
#   CPS_DETAIL        glyph (default: coloured glyph only) or full (glyph, session name, waiting reason)
#
# The hot path (cps_read_window, and cps_refresh_if_due when nothing is due) uses bash
# builtins only: no forks. Forks happen only when a scan actually runs.
#
# Functions return values in globals (CPS_REPLY, CPS_NOW_VALUE) so callers never need a
# command substitution (which forks) on the hot path.

# cps_now: sets CPS_NOW_VALUE to the epoch seconds (CPS_NOW wins when set).
# shellcheck disable=SC2034  # CPS_NOW_VALUE is read by the sourcing script
cps_now() {
  if [[ -n ${CPS_NOW:-} ]]; then
    CPS_NOW_VALUE=$CPS_NOW
  else
    printf -v CPS_NOW_VALUE '%(%s)T' -1
  fi
}

# cps_severity STATUS: sets CPS_REPLY to 3 (waiting), 1 (working) or 2 (anything else).
# Unknown and empty values are 2 on purpose: a value this code has never seen must look
# like it needs attention, never like it is safely working.
cps_severity() {
  case ${1:-} in
  waiting) CPS_REPLY=3 ;;
  busy) CPS_REPLY=1 ;;
  *) CPS_REPLY=2 ;;
  esac
}

# cps_sanitize TEXT: sets CPS_REPLY to TEXT with control characters replaced by a space and
# every '#' doubled, because tmux interprets '#' sequences in #() output.
cps_sanitize() {
  local s=${1:-}
  s=${s//[[:cntrl:]]/ }
  s=${s//#/##}
  CPS_REPLY=$s
}

# cps_render SEVERITY NAME WAITING_FOR: sets CPS_REPLY to the tmux-styled label.
cps_render() {
  local sev=$1 name=$2 wf=$3 color glyph text
  cps_sanitize "$name"
  name=$CPS_REPLY
  cps_sanitize "$wf"
  wf=$CPS_REPLY
  # Glyph only unless CPS_DETAIL=full: the window list is narrow, so the name and the
  # waiting reason are opt-in.
  if [[ ${CPS_DETAIL:-glyph} != full ]]; then
    name=""
    wf=""
  fi
  case $sev in
  3)
    color=${CPS_COLOR_WAITING:-#f38ba8}
    glyph=${CPS_GLYPH_WAITING:-⏸}
    text="$glyph${name:+ $name}${wf:+ $wf}"
    ;;
  1)
    color=${CPS_COLOR_WORKING:-#a6e3a1}
    glyph=${CPS_GLYPH_WORKING:-⚙}
    text="$glyph${name:+ $name}"
    ;;
  *)
    color=${CPS_COLOR_IDLE:-#f9e2af}
    glyph=${CPS_GLYPH_IDLE:-✓}
    text="$glyph${name:+ $name}"
    ;;
  esac
  CPS_REPLY="#[fg=$color]$text#[default]"
}

# cps_alive PID PROCSTART: succeeds when PID exists and its start time (field 22 of
# /proc/PID/stat) equals PROCSTART, so a recycled pid or a stale file does not count.
cps_alive() {
  local pid=${1:-} want=${2:-} root=${CPS_PROC_ROOT:-/proc} stat rest
  local -a f
  [[ $pid =~ ^[0-9]+$ && $want =~ ^[0-9]+$ ]] || return 1
  [[ -r $root/$pid/stat ]] || return 1
  stat=$(<"$root/$pid/stat") || return 1
  # The command name (field 2) may contain spaces and parentheses; skip past the LAST ') '.
  rest=${stat##*) }
  read -ra f <<<"$rest"
  [[ ${f[19]:-} == "$want" ]]
}

# Row separator: the ASCII unit separator. Tab would be IFS whitespace, so `read` would collapse
# an empty field (an unnamed session) and shift the fields after it.
CPS_FS=$'\037'

# cps_jq_rows FILE...: one row per registry file with a tmux binding, under a time limit so a
# hung jq cannot hold the scan (and tmux's status job) forever.
cps_jq_rows() {
  # shellcheck disable=SC2016  # the $m in the jq program is a jq variable, not a shell one
  timeout "${CPS_JQ_TIMEOUT:-5}" jq -r '
    select(type == "object" and (.tmux | type) == "string")
    | (.tmux | capture("^[^:]*:(?<w>@[0-9]+)\\.") // empty) as $m
    | [(.pid | tostring), (.procStart | tostring), $m.w, (.status // ""), (.name // ""), (.waitingFor // "")]
    | join("\u001f")
  ' "$@"
}

# cps_source_registry DIR: the default source. Prints one row per registry file in DIR that
# carries a tmux binding. A missing or empty DIR is not an error: Claude is simply not in use.
# One jq over all files is the fast path. A single corrupt file makes that run fail for every
# file, so on a parse failure it falls back to one jq per file and keeps the sessions that do
# parse. A timeout or a missing jq fails the scan instead (no per-file retries of a hung tool).
cps_source_registry() {
  local dir=${1:-} f rows rc
  local -a files
  [[ -d $dir ]] || return 0
  shopt -s nullglob
  files=("$dir"/*.json)
  shopt -u nullglob
  ((${#files[@]})) || return 0
  rc=0
  rows=$(cps_jq_rows "${files[@]}" 2>/dev/null) || rc=$?
  if ((rc == 0)); then
    [[ -z $rows ]] || printf '%s\n' "$rows"
    return 0
  fi
  if ((rc == 124 || rc == 127)); then
    return "$rc"
  fi
  for f in "${files[@]}"; do
    rows=$(cps_jq_rows "$f" 2>/dev/null) || continue
    [[ -z $rows ]] || printf '%s\n' "$rows"
  done
  return 0
}

# cps_rollup OUT NOW: scans via CPS_SOURCE_FN, keeps live sessions, reduces to the most
# urgent session per window and publishes win-<id> files plus a stamp into OUT. A failing
# source publishes nothing (the previous results age out through CPS_EXPIRE).
cps_rollup() {
  local out=$1 now=$2 rows pid ps win status name wf sev w f tmp
  local -A best text
  if ! rows=$("${CPS_SOURCE_FN:-cps_source_registry}" "${CPS_REGISTRY_DIR:-}"); then
    return 1
  fi
  while IFS=$CPS_FS read -r pid ps win status name wf; do
    [[ -n $win ]] || continue
    cps_alive "$pid" "$ps" || continue
    cps_severity "$status"
    sev=$CPS_REPLY
    if ((sev > ${best[$win]:-0})); then
      best[$win]=$sev
      cps_render "$sev" "$name" "$wf"
      text[$win]=$CPS_REPLY
    fi
  done <<<"$rows"

  mkdir -p "$out" || return 1
  tmp=$out/.tmp.$$
  for w in "${!text[@]}"; do
    printf '%s\n' "${text[$w]}" >"$tmp" && mv -f "$tmp" "$out/win-$w"
  done
  for f in "$out"/win-*; do
    [[ -e $f ]] || continue
    w=${f##*/win-}
    [[ -n ${text[$w]+x} ]] || rm -f "$f"
  done
  printf '%s\n' "$now" >"$tmp" && mv -f "$tmp" "$out/stamp"
}

# cps_refresh_if_due OUT NOW: runs cps_rollup when the stamp is older than CPS_TTL and this
# process wins the lock. Losing the lock is normal (another call is scanning).
cps_refresh_if_due() {
  local out=$1 now=$2 lm
  if cps_attempt_fresh "$out" "$now"; then
    return 0
  fi
  mkdir -p "$out" 2>/dev/null || return 0
  if ! mkdir "$out/lock" 2>/dev/null; then
    # Contended path only (forking is fine here): reclaim a lock a dead scanner left behind.
    lm=$(stat -c %Y "$out/lock" 2>/dev/null) || return 0
    if ((now - lm > ${CPS_LOCK_STALE:-15})); then
      rmdir "$out/lock" 2>/dev/null || return 0
      mkdir "$out/lock" 2>/dev/null || return 0
    else
      return 0
    fi
  fi
  cps_scan_locked "$out" "$now"
  rmdir "$out/lock" 2>/dev/null || true
}

# cps_attempt_fresh OUT NOW: succeeds when a scan was attempted less than CPS_TTL seconds ago.
# The attempt time is kept apart from the stamp (the last SUCCESSFUL scan): a source that keeps
# failing is retried once per TTL, not on every call, while the stamp stops advancing so the
# cached labels still fade out through CPS_EXPIRE.
cps_attempt_fresh() {
  local out=$1 now=$2 m=0
  if [[ -r $out/attempt ]]; then
    read -r m <"$out/attempt" || m=0
  fi
  [[ $m =~ ^[0-9]+$ ]] || m=0
  ((now - m < ${CPS_TTL:-5}))
}

# cps_scan_locked OUT NOW: the work done while holding the lock. The attempt time is checked
# again here, because another caller may have finished a scan between this caller's first check
# and its taking the lock; without that, callers spread over a few milliseconds scan in turn.
cps_scan_locked() {
  local out=$1 now=$2
  if cps_attempt_fresh "$out" "$now"; then
    return 0
  fi
  # In place and without truncating, so a reader never sees an empty file.
  printf '%s\n' "$now" 1<>"$out/attempt"
  cps_rollup "$out" "$now" || true
}

# cps_read_window OUT WINDOW NOW: prints the cached label for WINDOW, or nothing when there
# is none or the cache is older than CPS_EXPIRE (so a scanner that stopped working fades
# out instead of leaving a stale colour on screen).
cps_read_window() {
  local out=$1 win=$2 now=$3 m line=
  [[ -r $out/stamp ]] || return 0
  read -r m <"$out/stamp" || return 0
  [[ $m =~ ^[0-9]+$ ]] || return 0
  if ((now - m > ${CPS_EXPIRE:-30})); then
    return 0
  fi
  if [[ -r $out/win-$win ]]; then
    IFS= read -r line <"$out/win-$win" || true
  fi
  printf '%s' "$line"
}
