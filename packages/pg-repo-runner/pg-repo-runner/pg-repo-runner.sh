# shellcheck shell=bash
# pg-repo-runner - the facade of the pg-router-managed async runners (bead
# pg2-zj2v7m, F1). This entry point owns argument parsing, the subcommand
# dispatch and the kernel sequence; the steps themselves are the rr_* functions
# in pg-repo-runner.bash. The role bodies landed one bead at a time: F2 (bead
# pg2-j0itft) is the `tips` source and the `verify` role (runner B), F5 and F6 the
# `sync` role (runner A), F8 (bead pg2-xg9ppr) the `workspace-tips` source and the
# `build` role (runner C).
#
# nix build already sources pg-repo-runner.bash ahead of this body
# (mkBashScript's hasSupportBash injection); this guard only fires for a raw
# `bash pg-repo-runner.sh` run (local bats), where nothing sourced it.
if ! declare -F rr_log >/dev/null 2>&1; then
  # shellcheck disable=SC1091  # sibling file resolved at runtime, by design
  source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/pg-repo-runner.bash"
fi

# The binaries the kernel uses arrive as local variables the nix build injects
# (absolute store paths); a raw run has none, so each falls back to its bare
# name. `export` is what lets shellcheck see these as used by
# pg-repo-runner.bash, which the built script only `source`s from the store.
# PG_REPO_RUNNER_GIT_BIN replaces the git binary (a test seam: the sync suite
# records every git call through a wrapper that execs the real git).
export RR_GIT_BIN="${PG_REPO_RUNNER_GIT_BIN:-${RR_GIT_BIN:-git}}"
export RR_JQ_BIN="${RR_JQ_BIN:-jq}"
export RR_TQ_BIN="${RR_TQ_BIN:-tq}"
export RR_DATE_BIN="${RR_DATE_BIN:-date}"
export RR_TIMEOUT_BIN="${RR_TIMEOUT_BIN:-}"
export RR_NICE_BIN="${RR_NICE_BIN:-nice}"
# PG_REPO_RUNNER_NIX_BIN replaces the nix binary (a test seam, like the load
# average one: the bats suites use it to count and classify nix runs).
export RR_NIX_BIN="${PG_REPO_RUNNER_NIX_BIN:-${RR_NIX_BIN:-}}"
export RR_NIX_LOG_WRAPPED_BIN="${RR_NIX_LOG_WRAPPED_BIN:-}"
# pn is an ambient runtime dependency (it is not in this flake); the workspace build
# resolves it from the PATH of the run. PG_REPO_RUNNER_PN_BIN replaces it (a test seam).
export RR_PN_BIN="${PG_REPO_RUNNER_PN_BIN:-${RR_PN_BIN:-pn}}"
# bd is resolved from the ambient PATH (like every bd-calling script
# here; the machine wrapper carries the tracker guards). The PG_REPO_RUNNER_* names
# are the test seams for the failure-surfacing step: a real bd on a throwaway
# tracker. The notifier seam is PG_OSX_NOTIFY_BIN, read directly by rr_notify.
export RR_BD_BIN="${PG_REPO_RUNNER_BD_BIN:-${RR_BD_BIN:-bd}}"
# ccpool (its `emit-gauge` command) carries the best-effort OTLP gauges, injected by
# absolute store path; empty in a raw run, which emits nothing. PG_REPO_RUNNER_CCPOOL_BIN
# replaces it (a test seam: the metrics suite records the calls with a fake).
export RR_CCPOOL_BIN="${PG_REPO_RUNNER_CCPOOL_BIN:-${RR_CCPOOL_BIN:-}}"
# pg-origin-guard gates the sync fetch (`check --repo <clone>`: exit 0 available, 3
# origin unavailable, anything else a fault). Resolved from the ambient PATH like bd;
# a machine without it runs no guard. PG_REPO_RUNNER_ORIGIN_GUARD_BIN replaces it (a
# test seam: the sync suite stubs it with exit 0, 3, 1 and the retired 75).
export RR_ORIGIN_GUARD_BIN="${PG_REPO_RUNNER_ORIGIN_GUARD_BIN:-${RR_ORIGIN_GUARD_BIN:-pg-origin-guard}}"
# The check exit code for an unavailable origin: the shared x/exitcode Unavailable (the
# pg-origin-guard README exit table: 0 available, 3 unavailable, 1 internal, 2 usage, 7 config).
RR_ORIGIN_GUARD_UNAVAILABLE=3

# The bare tool names the kernel still uses (sha256sum, nproc, sort -z, find,
# sed, mktemp, ps, ...) must not depend on the caller's PATH: pg-router runs this
# under /usr/bin:/bin:/usr/sbin:/sbin (BSD tools; no sha256sum, no nproc). The
# nix build injects RR_TOOLS_PATH (the store bin dirs of coreutils, findutils,
# gnused and ps), prepended here so one GNU toolset answers every bare name. A
# raw run has none and uses the PATH it was given.
if [[ -n ${RR_TOOLS_PATH:-} ]]; then
  export PATH="$RR_TOOLS_PATH:$PATH"
fi
# A launchd job has no profile directories on PATH, so a bare `pn` would not be found:
# resolve it to an absolute path once, for every pn call of the run.
rr_resolve_pn

# Exit status of a "not now" answer: pg-router re-offers the item.
RR_EXIT_BUSY=9

show_help() {
  cat <<'HELP'
pg-repo-runner: Kernel and facade of the pg-router-managed async repo runners

Usage: pg-repo-runner COMMAND [OPTIONS]

Commands:
  tips [--repo KEY]
                   Source: emit one JSONL item per allow-listed repo (verify on)
                   whose primary tip has no check verdict. A repo that cannot be
                   read (not a plain key, not in pn-workspace.toml, path check,
                   branch or ref) is a FAILURE: logged "tips: FAILED", the other
                   repos still print, and the run exits 1. --repo KEY handles only
                   that repo: a key outside the allow-list exits 2, a key with
                   verify off prints nothing and exits 0
  workspace-tips  Source: emit the workspace tip tuple (workspace@<hash>) once
                   it has been unchanged for the quiet window and has no build
                   verdict
  verify           Role: check the repo tip named by PG_ROUTER_ITEM_ID
                   (<repo>@<sha>) with an immutable-snapshot nix flake check
  sync             Role: sync the repo named by PG_ROUTER_ITEM_ID (same): fetch,
                   classify, fast-forward a behind clone, surface divergence,
                   and for a repo with push = true (never by default) the gated,
                   dry-run-first push of the verified tip (never rebases or resets)
  build            Role: build the whole workspace at the tip tuple named by
                   PG_ROUTER_ITEM_ID (workspace@<hash>) in a throwaway workforest
                   set, with pn workspace build
  status           Print the verdict store, the lease and the kill switch

Options:
  -h, --help       Show this help message
  -v, --version    Show version information

The roles run the kernel steps in this order, and stop at the first that fails:

  1. resolve   PG_ROUTER_ITEM_ID is "<key>" or "<key>@<sha>"; <key> MUST be in
               the config allow-list (repos.<key>) AND a repo key of
               <workspace_root>/pn-workspace.toml. Otherwise exit 2.
  2. path      The real path of <workspace_root>/<key> MUST equal
               <real workspace_root>/<key> and be the top level of a git
               repository (a symlink, a plain directory or a path outside the
               workspace is refused). Otherwise exit 2. (verify and sync only.)
  3. enabled   repos.<key>.verify (for verify) or repos.<key>.sync (for sync)
               MUST be true; if not, the run is skipped and exits 0.
  4. kill      A file <state dir>/push.disabled, or the file named by the
               config key kill_switch, exists: exit 9.
  5. load      The 1-minute load average MUST be strictly below the threshold
               (thresholds.max_load, else the core count): otherwise exit 9.
  5b. disk     verify and build only: the free space of the nix store's disk
               MUST be at least thresholds.min_free_gib (default 40 GiB, 0 =
               off): otherwise exit 9.
  6. lease     One lease file in the state dir (lease), shared by verify and
               build; sync has its own (lease-sync), so a long verify cannot
               starve it. Taken without waiting. Held by a live process: exit
               9. A dead owner (or a recycled pid) is reclaimed.
  7. act       The role body.

verify, in its act step: <sha> MUST exist (else the run is skipped, exit 0); if
the repo's primary branch no longer points at <sha> a "superseded" verdict is
stored and no nix runs; otherwise it runs

  nice -n <level> pg-nix-log-wrapped nix flake check --keep-going --no-write-lock-file \
      "git+file://<canonical path>?rev=<sha>"

(an immutable commit: no working tree is read) and stores a check verdict:
green on exit 0, red on any other non-zero exit, with the measured duration and
the sampled 1-minute load in the record. A signal exit (128 + n) is a
malfunction: exit 1, no verdict, pg-router retries. A verdict that already
exists for <sha> ends the run at once (exit 0, no nix). verify needs a sha.

sync, in its act step (it publishes nothing unless repos.<key>.push is true): the canonical clone
MUST be steady (no core.worktree, on the primary branch, an empty
`git status --porcelain`, no rebase, merge, cherry-pick or revert in progress),
else the repo is skipped this pass ("yielded: canonical not steady") and never
repaired. Then `pg-origin-guard check --repo <clone>` (exit 3 records `origin-unavailable` and
fetches nothing; any other non-zero exit records `fetch-failed`), then `git fetch origin <primary>` (a remote-tracking ref update only)
and the classification of `git rev-list --left-right --count
origin/<primary>...<primary>`: 0,0 nothing; behind only `git merge --ff-only
origin/<primary>` (a refusal is recorded, not retried this pass); ahead only the
count is recorded, and the push step below may run; diverged files ONE deduplicated bead
"diverged, reconcile it with the reconcile-repo skill" (closed when
a later pass finds it no longer diverged). A fetch that fails is recorded and
exits 0. The result of every pass is in the sync record that `status` prints.

The push step (ADR 0108; only for a repo whose repos.<key>.push is exactly true, which
nothing in this repository sets): the command is exactly
`git -C <canonical clone> push origin <verified-sha>:refs/heads/<primary>`, never with
a force flag, a + refspec, a deletion, another ref, --tags, --mirror or --no-verify,
and never pn workspace push|update|apply. It runs only when, in the same pass: no kill
switch is present; a check verdict green over the locked inputs exists for exactly the
primary tip (and that tip is still the tip right before the push); the canonical
precheck passed; origin/<primary> is an ancestor of the tip. Otherwise the record says
`ahead` with "push withheld: <reason>". A tip that is red while a repos.<key>.consumes
sibling has unpublished commits is "blocked, needs sibling push and relock: run pn
workspace push" (a needs-relock transition). DRY RUN is the default: the pass records
`push-dry-run` and logs the range it WOULD push, pushing nothing, until the flag file
<state dir>/push-live/<repo> exists or repos.<key>.dry_run is false. A real push
records `pushed` and one audit line (repo, remote, old and new remote sha, verdict
reference, time) in push-audit.jsonl, the run log and stderr; a refused push is
`push-rejected`, never forced, never retried in the pass.

workspace-tips and build (runner C; the allow-list needs repos.<key>.build = true for EVERY
repo key of pn-workspace.toml, because the set holds them all): workspace-tips reads the
primary tip of each repo, hashes the sorted "repo=sha" lines and prints one JSONL item
`workspace@<sha256>` only when no build verdict exists for that hash AND the tuple has been
unchanged for the quiet window (thresholds.quiet_window, default 900 s = 3 ticks of 5 minutes):
the first sight of a tuple, or any tip change, restarts the window, so a burst of landings
yields one event. build, in its act step, removes every leftover `runner-build-*` set or branch
(a crashed run's; the prefix is reserved) first, then creates a set at the current tips

  PN_WORKSPACE_ROOT=<workspace_root> pn workspace workforest add runner-build-<utc> \
      refs/heads/<primary> --no-hooks

checks that the set's tips hash to the item (else the set is removed and no verdict is stored),
runs, in the set and under nice,

  PN_WORKSPACE_ROOT=<set dir> nice -n <level> pn workspace build

(pn is NOT prefixed with pg-nix-log-wrapped: it wraps its own nix call), stores a `build`
verdict keyed by the hash (green on exit 0, red on any other exit; exit 75, pn's lock is
held, is "busy" (9); 69, 126, 127, a signal exit, a hook-trust refusal and a wsid collision
are malfunctions (1) with no verdict), and removes the set (`pn workspace workforest remove
--force`, a prune, `git branch -D`) whatever the verdict. A red build is a `build-red`
transition (one bead). The canonical clones' working trees and refs are never written, and
nothing is pushed.

Failure surfacing (config [surface] enabled = true; off otherwise): a TRANSITION,
never a steady state, files ONE P1 bead (the repo's label from surface.repo_labels,
metadata runner = pg-repo-runner) in the tracker surface.tracker_dir and posts ONE
macOS notification: a repo's tip going red, diverged, push blocked: needs relock,
a red build. A repeated report files nothing more (a newer red sha is only
commented on the bead). A later tip that descends from the red one and is green
comments on the runner's OWN bead with the green verdict and closes it; a bead
without the marker is never touched. A bead or notification that could not be
delivered stays owed and is retried on the next run; the runner never files in
another tracker, and it never reverts, resets, edits or pushes a repo.

Exit codes:
  0  the run completed, whatever the verdict (a red check exits 0)
  9  busy: not now (kill switch, load, lease held); pg-router re-offers the item
  2  usage error or a refusal
  1  malfunction (unreadable config, no load reading, state directory unusable;
     for tips also: at least one repo could not be read)

status [--json] [--repo KEY]:
  Prints every stored verdict (optionally one repo's), whether the lease is free,
  held or stale, whether a kill file is present, the open failure transitions and
  the last sync result of each repo. --json prints only the
  verdicts, as one JSON array. It reads the state directory and nothing else.

Files and environment:
  $XDG_CONFIG_HOME/pg-repo-runner/config.toml   the config the home module renders
                                                (override: PG_REPO_RUNNER_CONFIG)
  $XDG_STATE_HOME/pg-repo-runner/               state dir: run.log, lease,
                                                verdicts/<repo>/<sha>.<kind>.json,
                                                push-audit.jsonl, push-live/<repo>
  PG_ROUTER_ITEM_ID    the item pg-router offers; the roles read the repo from it
  PG_REPO_RUNNER_LOADAVG   replaces the 1-minute load reading (test seam)
  PG_REPO_RUNNER_LOADAVG_FILE  file whose first line replaces the load reading (test seam; wins over LOADAVG)
  PG_REPO_RUNNER_LOAD_SAMPLE_INTERVAL  seconds between load samples during a check (default 30)
  PG_REPO_RUNNER_MAX_LOAD  replaces the load threshold
  PG_REPO_RUNNER_MIN_FREE_GIB  replaces the free-disk threshold (thresholds.min_free_gib, default 40; 0 = off)
  PG_REPO_RUNNER_FREE_GIB  replaces the free-disk reading (test seam)
  PG_REPO_RUNNER_NCPU      replaces the core count used as the default threshold
  PG_REPO_RUNNER_NIX_BIN   replaces the nix binary (test seam)
  PG_REPO_RUNNER_GIT_BIN   replaces the git binary (test seam)
  PG_REPO_RUNNER_BD_BIN    replaces the bd binary (default: bd on PATH)
  PG_REPO_RUNNER_CCPOOL_BIN      replaces the ccpool that emits the gauges (test seam)
  PG_REPO_RUNNER_CCPOOL_TIMEOUT  seconds one gauge call may take (default 10)
  PG_OSX_NOTIFY_BIN              replaces the pg-osx-notify CLI (test seam)
  PG_REPO_RUNNER_RETRY_WINDOW   seconds an emitted tip item stays offered
                                (else thresholds.retry_window, else 3600)
  PG_REPO_RUNNER_CHECK_TIMEOUT  wall-clock cap in seconds on one nix flake check
                                (else repos.<key>.check_timeout, else
                                thresholds.check_timeout, else 3600; 0 = off);
                                a check over it is a red verdict marked timedOut
  PG_REPO_RUNNER_CHECK_INTERVAL seconds between two finished checks of one repo;
                                verify settles a tip (exit 0, no verdict) inside it,
                                and tips withholds the repo (else
                                thresholds.check_interval, else 3600; 0 = off)

Report bugs to: <https://github.com/phillipgreenii/phillipgreenii-nix-agent-support/issues>
HELP
}

die() {
  rr_err "$1"
  rr_log "exit=${2:-1} $1"
  exit "${2:-1}"
}

# decline MESSAGE: the "not now" answer. The lease, if any, is released by the
# EXIT trap; pg-router re-offers the item until it expires.
decline() {
  rr_err "busy: $1"
  rr_log "exit=$RR_EXIT_BUSY busy: $1"
  exit "$RR_EXIT_BUSY"
}

# --- run metrics (best effort, see the metrics section of pg-repo-runner.bash) --

RR_EXIT_CLEANUP=()
RR_M_REPO=""
RR_BUSY_LOAD=""

# rr_metrics_trap ROLE: installs the one EXIT trap of a role run. It runs the
# cleanup the role registered (RR_EXIT_CLEANUP: lease release, throwaway set), then
# emits the run's gauges. The exit status of the run is never changed.
rr_metrics_trap() {
  RR_M_ROLE="$1"
  RR_M_T0="$(rr_epoch)"
  trap 'rr_role_exit $?' EXIT
}

# shellcheck disable=SC2329  # invoked by the EXIT trap of rr_metrics_trap
rr_role_exit() {
  local rc="$1" fn
  trap - EXIT
  for fn in "${RR_EXIT_CLEANUP[@]}"; do "$fn" || true; done
  rr_m_run_emit "$RR_M_ROLE" "$RR_M_REPO" "$rc" "$RR_M_T0" || true
  return 0
}

# --- role bodies ------------------------------------------------------------

# early_verify: before the admission steps. A verdict that is already stored for
# the item's sha means the work is done (Idempotent Receiver): the run ends with
# exit 0 and starts no nix, whatever the load or the lease. Returns 0 to end the
# run, 1 to carry on.
# shellcheck disable=SC2329  # invoked indirectly as "early_$role"
early_verify() {
  if rr_verdict_exists "$RR_ITEM_REPO" "$RR_ITEM_SHA" check && ! rr_check_recheck_due "$RR_ITEM_REPO" "$RR_ITEM_SHA"; then
    rr_log "exit=0 skipped: a check verdict for $RR_ITEM_REPO@$RR_ITEM_SHA is already stored"
    return 0
  fi
  return 1
}

# rr_verify_override REPO SHA ROOT: the second check of a red locked check. Runs
#   pn workspace flake-check --no-build --rev SHA REPO
# (pn's own evaluation-only check of one commit with the repo's workspace siblings
# pinned to their local clones: the override set pn workspace flake-check uses), and
# stores it as a check verdict with inputs=override. Exit 0 is green, pn's exit 10 is
# red; any other exit (a signal, 1, 2, 126, 127) did not run to a result: no verdict.
# Never gates anything: the push gate reads the locked verdict only (ADR 0108).
# shellcheck disable=SC2329  # called by act_verify, which is itself invoked indirectly
rr_verify_override() {
  local repo="$1" sha="$2" root="$3" olog started finished rc=0 res cls reason="" extra
  olog="$RR_STATE_DIR/logs/$repo/$sha.override.log"
  started="$(rr_now)"
  rr_resolve_pn
  if rr_pn_missing; then
    mkdir -p "$(dirname "$olog")"
    printf 'prerequisite missing: pn (%s) is not on the service PATH and not in a profile bin directory; the sibling-override check cannot run\n' "$RR_PN_BIN" >"$olog"
    rr_log "override check: prerequisite missing: pn ($RR_PN_BIN) not found on PATH or in a profile bin dir; no verdict (see $olog)"
    return 1
  fi
  local -a cap=()
  rr_cap_pre "$(($(rr_check_cap "$repo") / 4))"
  cap=("${RR_CAP_PRE[@]}")
  PN_WORKSPACE_ROOT="$root" rr_run_cancellable "${cap[@]}" "${RR_NICE_BIN:-nice}" -n "$(rr_nice_level)" \
    env -u GIT_DIR -u GIT_WORK_TREE -u GIT_COMMON_DIR -u GIT_INDEX_FILE -u GIT_PREFIX -u GIT_OBJECT_DIRECTORY \
    "${RR_PN_BIN:-pn}" workspace flake-check --no-build --rev "$sha" "$repo" >"$olog" 2>&1 || rc=$?
  finished="$(rr_now)"
  case "$rc" in
  0) res=green ;;
  10) res=red ;;
  *)
    rr_log "override check: pn exit $rc is not a result (output in $olog); no verdict"
    return 1
    ;;
  esac
  rr_log "override check: $repo@$sha is $res with the sibling overrides (pn exit $rc), output in $olog"
  # the class the pair supports: green alone would read skew, but when every
  # overridden input resolves to the locked revision the locked inputs are not behind
  cls=defect
  if [[ $res == green ]]; then
    cls=skew
    if rr_override_revs_identical "$olog"; then
      cls=defect
      reason='the sibling overrides resolve to the same revisions as the locked inputs, so this is not lock skew'
    fi
  fi
  # shellcheck disable=SC2016  # jq program, not shell: $-names are jq variables
  extra="$(rr_jq -nc --arg c "$cls" --arg r "$reason" '{class: $c} + (if $r == "" then {} else {classReason: $r} end)')" || return 1
  rr_verdict_write "$repo" "$sha" check "$res" override "$started" "$finished" "$rc" "$olog" "$extra" || return 1
}

# act_verify: runner B. The precheck is only that the sha exists; the canonical
# working tree is never read (the check runs on an immutable git snapshot).
# shellcheck disable=SC2329  # invoked indirectly as "act_$role"
act_verify() {
  local repo="$RR_ITEM_REPO" root branch full tip url log rc cap timedout=0 t0 t1 started finished load0 load1 extra now left cls reason failed n=0 environmental recheck=0 loadsum
  root="$(rr_cfg '.workspace_root // empty')"

  # precheck: the sha exists as a commit
  if ! full="$(rr_git -C "$RR_REPO_PATH" rev-parse --verify -q "${RR_ITEM_SHA}^{commit}")"; then
    rr_log "skipped: $RR_ITEM_SHA is not a commit of $repo"
    return 0
  fi
  # the full sha is the verdict key (an abbreviated item sha resolves here)
  # a locked red that only timed out is checked once more (see rr_check_recheck_due)
  if rr_check_recheck_due "$repo" "$full"; then
    recheck=1
    rr_log "re-check: the stored verdict for $repo@$full only timed out; checking the tip again"
  elif rr_verdict_exists "$repo" "$full" check; then
    rr_log "skipped: a check verdict for $repo@$full is already stored"
    return 0
  fi

  # latest wins: only the current tip of the primary branch is checked
  branch="$(rr_repo_branch "$root" "$repo")" || {
    rr_err "cannot read the primary branch of '$repo' from pn-workspace.toml"
    return 1
  }
  tip="$(rr_tip_of "$RR_REPO_PATH" "$branch")" || {
    rr_err "the primary branch refs/heads/$branch of '$repo' does not exist"
    return 1
  }
  if [[ $tip != "$full" ]]; then
    now="$(rr_now)"
    rr_verdict_write "$repo" "$full" check superseded locked "$now" "$now" 0 "" || return 1
    rr_log "superseded: the tip of $branch is $tip, not $full; no nix run"
    return 0
  fi

  # throttle: at most one finished check per repo per interval. The item is
  # SETTLED (exit 0) with NO verdict: a "not now" decline (exit 9) would keep this
  # item at the head of pg-router's per-handler queue and hold every other repo's
  # tip behind it while the lease is free. tips emits nothing for the repo while
  # the window is open and offers the then-newest tip once it has passed, so a
  # later run checks whatever is the tip by then.
  if left="$(rr_check_throttle_wait "$repo")"; then
    rr_log "throttled: a check of $repo finished less than $(rr_check_interval)s ago; $left s left; item settled with no verdict, tips offers the tip again after the window"
    return 0
  fi

  [[ -n ${RR_NIX_BIN:-} ]] || {
    rr_err "no nix binary is configured (RR_NIX_BIN)"
    return 1
  }
  log="$RR_STATE_DIR/logs/$repo/$full.check.log"
  mkdir -p "$RR_STATE_DIR/logs/$repo" || return 1
  url="$(rr_snapshot_url "$RR_REPO_PATH" "$full")"

  started="$(rr_now)"
  t0="$(rr_epoch)"
  load0="$(rr_loadavg1)" || load0=""
  rr_log "check start: nix flake check --keep-going --no-write-lock-file $url (load $load0)"
  rc=0
  cap="$(rr_check_cap "$repo")"
  # the load is sampled while the check runs, not only at its start and end
  RR_EXIT_CLEANUP+=(rr_load_sampler_stop)
  rr_load_sampler_start
  RR_NIX_CAP="$cap" rr_nix_run flake check --keep-going --no-write-lock-file "$url" >"$log" 2>&1 || rc=$?
  rr_load_sampler_stop
  t1="$(rr_epoch)"
  # 124 is the cap's TERM; 137 is its --kill-after KILL, but a nix killed by a stray
  # SIGKILL also exits 137, so 137 counts as a timeout only once the cap has elapsed
  if ((cap > 0 && (rc == 124 || (rc == 137 && t1 - t0 >= cap)))); then
    timedout=1
    rc=124
    printf 'check timed out after %ss\n' "$cap" >>"$log"
  fi
  finished="$(rr_now)"
  load1="$(rr_loadavg1)" || load1=""
  ((! timedout)) || rr_log "check timed out after ${cap}s: $repo@$full (the process group was killed)"
  rr_log "check end: exit=$rc after $((t1 - t0))s (load $load1), output in $log"

  if ((! timedout)) && rr_signal_exit "$rc"; then
    rr_err "nix was killed by signal $((rc - 128)) (exit $rc): a malfunction, no verdict is stored"
    return 1
  fi

  # The duration and the load are the calibration input for thresholds.max_load:
  # the 1-minute load average sampled when the check started and when it ended.
  loadsum="$(rr_load_summary "$load0" "$load1")" || loadsum='{}'
  # shellcheck disable=SC2016  # jq program, not shell: $-names are jq variables
  extra="$(rr_jq -nc --argjson d "$((t1 - t0))" --arg l0 "$load0" --arg l1 "$load1" --argjson s "$loadsum" \
    '{durationS: $d, loadStart: ($l0 | tonumber? // null), loadEnd: ($l1 | tonumber? // null)} + $s')" || return 1
  if ((recheck)); then
    extra="$(rr_jq -c '. + {recheck: true}' <<<"$extra")" || return 1
  fi
  if ((timedout)); then
    # a hung or slow check is red, not error (error would be re-offered every retry
    # window and re-run for the full cap each time); no sibling-override check
    extra="$(rr_jq -c '. + {timedOut: true}' <<<"$extra")" || return 1
    rr_verdict_write "$repo" "$full" check red locked "$started" "$finished" "$rc" "$log" "$extra" || return 1
    rr_surface_raise "$repo" red "$full" "$RR_TIMEOUT_DETAIL_PREFIX ${cap}s: the check exceeded the cap, hung or slow, not a failing check; exit $rc, log $log" ||
      rr_log "surface: raising the red transition failed for $repo@$full"
  elif ((rc == 0)); then
    rr_verdict_write "$repo" "$full" check green locked "$started" "$finished" "$rc" "$log" "$extra" || return 1
    # surfacing never changes the exit status of the run: a failure stays owed
    rr_surface_green "$repo" "$RR_REPO_PATH" "$full" \
      "Green verdict for $repo@$full (nix flake check, finished $finished, log $log). $( ((recheck)) && echo 'This is the re-check of the tip whose check timed out.' || echo 'This tip descends from the red one.')" \
      "$( ((recheck)) && echo recheck)" ||
      rr_log "surface: green handling failed for $repo@$full"
  elif rr_locked_enospc_only "$log" && n="$(rr_enospc_attempts_bump "$repo" "$full")" && ((n <= $(rr_enospc_retries))); then
    # environmental: the disk was full and no check attribute failed. No verdict is
    # stored (the tip stays unverified, tips offers it again once the disk has
    # recovered); the retry count bounds it, then the red is stored as for any other.
    rr_log "check: $repo@$full failed only with 'No space left on device' (attempt $n of $(rr_enospc_retries)); no verdict, the tip is offered again (log $log)"
    decline "the check of $repo@$full ran out of disk space (attempt $n of $(rr_enospc_retries)); retried when offered again"
  else
    # every failed attribute of the run (--keep-going), for the verdict, the bead text and the gauges
    failed="$(rr_failed_checks "$log")" || failed='[]'
    # shellcheck disable=SC2016  # jq program, not shell: the f is a jq variable
    extra="$(rr_jq -c --argjson f "$failed" '. + {failedChecks: $f}' <<<"$extra")" || return 1
    environmental=""
    if rr_locked_enospc_only "$log"; then
      environmental=enospc
      # shellcheck disable=SC2016  # jq program, not shell: the a is a jq variable
      extra="$(rr_jq -c --argjson a "${n:-0}" '. + {environmental: "enospc", enospcAttempts: $a}' <<<"$extra")" || return 1
    fi
    rr_verdict_write "$repo" "$full" check red locked "$started" "$finished" "$rc" "$log" "$extra" || return 1
    # a red locked check is classified by the same check over the sibling overrides
    # (signal only: the override verdict never opens the push gate)
    # a build or test failure is invisible to the evaluation-only override check, so
    # it is read unclassified with that reason and the override check is not run
    reason=""
    if [[ -n $environmental ]]; then
      reason='the disk was full and no check attribute failed (retries exhausted)'
      rr_log "override check: skipped for $repo@$full: $reason"
    elif rr_locked_build_failure "$log"; then
      reason='build/test failure; the evaluation-only override check cannot classify it'
      rr_log "override check: skipped for $repo@$full: $reason"
    else
      rr_verify_override "$repo" "$full" "$root" || rr_log "override check: no verdict for $repo@$full"
      reason="$(rr_override_reason "$repo" "$full")"
    fi
    cls="$(rr_override_class "$repo" "$full")"
    rr_surface_raise "$repo" red "$full" "$(rr_override_text "$cls" "$reason"), red check verdict, exit $rc$(rr_failed_checks_text "$failed"), log $log" ||
      rr_log "surface: raising the red transition failed for $repo@$full"
  fi
  rr_surface_flush_repo "$repo" || true
  return 0
}
# shellcheck disable=SC2329  # invoked indirectly as "act_$role"
act_sync() {
  local repo="$RR_ITEM_REPO" root branch path reason pre_counts pre_behind counts behind ahead tip detail rc

  path="$RR_REPO_PATH"
  root="$(rr_cfg '.workspace_root // empty')"
  branch="$(rr_repo_branch "$root" "$repo")" || {
    rr_err "cannot read the primary branch of '$repo' from pn-workspace.toml"
    return 1
  }
  rr_git check-ref-format "refs/heads/$branch" || {
    rr_err "the primary branch name of '$repo' is not a valid ref name: $branch"
    return 1
  }

  # 1. precheck, read-only: a canonical clone that is not steady is skipped this
  # pass and never repaired (R-3).
  if reason="$(rr_sync_steady "$path" "$branch")"; then :; else
    rr_sync_record "$repo" "$branch" yielded "" "" "" "canonical not steady: $reason" || return 1
    rr_log "sync: $repo yielded: canonical not steady: $reason"
    return 0
  fi

  # 2. fetch: a remote-tracking ref update only. The counts read BEFORE it are
  # the stale ones (kept in the record), the classification below re-reads.
  pre_counts="$(rr_sync_counts "$path" "$branch")" || pre_counts=""
  pre_behind="${pre_counts%%[[:space:]]*}"
  # pg-origin-guard first: an unavailable origin (exit 3: no valid cert, nobody
  # present, an open breaker) is not a failed fetch and is recorded as its own outcome.
  rc=0
  rr_origin_guard "$path" || rc=$?
  if ((rc == RR_ORIGIN_GUARD_UNAVAILABLE)); then
    rr_sync_record "$repo" "$branch" origin-unavailable "" "" "$pre_behind" "pg-origin-guard reports the origin unavailable; no fetch" || return 1
    rr_log "sync: $repo origin-unavailable (pg-origin-guard exit $rc); no fetch, the next pass retries"
    return 0
  elif ((rc != 0)); then
    rr_sync_record "$repo" "$branch" fetch-failed "" "" "$pre_behind" "pg-origin-guard check exited $rc; no fetch" || return 1
    rr_log "sync: $repo fetch-failed (pg-origin-guard check exited $rc)"
    return 0
  fi
  if ! rr_sync_fetch "$path" "$branch"; then
    rr_sync_record "$repo" "$branch" fetch-failed "" "" "$pre_behind" "git fetch origin $branch failed" || return 1
    rr_log "sync: $repo fetch-failed (not a malfunction of the runner: the next pass retries)"
    return 0
  fi

  # 3. classify, from the refs the fetch just updated
  if ! counts="$(rr_sync_counts "$path" "$branch")"; then
    rr_sync_record "$repo" "$branch" no-remote-ref "" "" "$pre_behind" "origin/$branch does not exist after the fetch" || return 1
    rr_log "sync: $repo has no origin/$branch after the fetch"
    return 0
  fi
  read -r behind ahead <<<"$counts"
  tip="$(rr_tip_of "$path" "$branch")" || {
    rr_err "the primary branch refs/heads/$branch of '$repo' does not exist"
    return 1
  }

  if ((behind == 0 && ahead == 0)); then
    rr_sync_record "$repo" "$branch" in-sync 0 0 "$pre_behind" "" || return 1
    rr_log "sync: $repo in sync"
    rr_sync_not_diverged "$repo" "$tip" "in sync with origin/$branch"
  elif ((behind > 0 && ahead == 0)); then
    rc=0
    rr_git -C "$path" merge --ff-only --quiet "refs/remotes/origin/$branch" >/dev/null 2>&1 || rc=$?
    if ((rc == 0)); then
      tip="$(rr_tip_of "$path" "$branch")" || tip=""
      rr_sync_record "$repo" "$branch" fast-forwarded "$behind" 0 "$pre_behind" "now at $tip" || return 1
      rr_log "sync: $repo fast-forwarded $behind commit(s) to $tip"
      rr_sync_not_diverged "$repo" "$tip" "fast-forwarded to origin/$branch"
    else
      rr_sync_record "$repo" "$branch" ff-refused "$behind" 0 "$pre_behind" "git merge --ff-only exited $rc; not retried this pass" || return 1
      rr_log "sync: $repo ff-refused (merge --ff-only exit $rc); not retried this pass"
    fi
  elif ((behind == 0 && ahead > 0)); then
    # A push candidate. The push step (rr_push_step, ADR 0108) records the count and
    # does nothing else unless repos.<key>.push is true and every gate holds.
    rr_push_step "$repo" "$path" "$branch" "$tip" "$ahead" "$pre_behind" || return 1
    rr_sync_not_diverged "$repo" "$tip" "ahead of origin/$branch only"
  else
    detail="behind $behind, ahead $ahead of origin/$branch"
    rr_sync_record "$repo" "$branch" diverged "$behind" "$ahead" "$pre_behind" "$detail" || return 1
    rr_log "sync: $repo diverged ($detail); surfaced, not touched"
    rr_surface_raise "$repo" diverged "$tip" "$detail" ||
      rr_log "surface: raising the diverged transition failed for $repo"
  fi
  # a bead or notification still owed from an earlier pass is finished here
  rr_surface_flush_repo "$repo" || true
  return 0
}

# rr_sync_not_diverged REPO TIP EVIDENCE: the repo is not diverged any more;
# closes the runner's own open diverged bead, if there is one.
# shellcheck disable=SC2329  # called by act_sync, which is itself invoked indirectly
rr_sync_not_diverged() {
  rr_surface_resolve "$1" diverged "$2" "No longer diverged: $3 (tip $2)." ||
    rr_log "surface: resolving the diverged transition failed for $1"
}

# early_build: a build verdict already stored for the item's tuple means the work is
# done (Idempotent Receiver): exit 0, no pn, whatever the load or the lease.
# shellcheck disable=SC2329  # invoked indirectly as "early_$role"
early_build() {
  if rr_verdict_exists workspace "$RR_ITEM_SHA" build; then
    rr_log "exit=0 skipped: a build verdict for workspace@$RR_ITEM_SHA is already stored"
    return 0
  fi
  return 1
}

# rr_ws_exit_cleanup: the EXIT trap of the build role: a run that ends (an error, a
# signal) while its throwaway set exists removes it. A SIGKILL cannot run this; the
# leftover removal of the next run covers that.
# shellcheck disable=SC2329  # run from the EXIT trap string
rr_ws_exit_cleanup() {
  [[ -n ${RR_WS_SET:-} ]] || return 0
  rr_ws_remove_set "$RR_WS_ROOT" "$RR_WS_SET" || rr_log "workspace: set $RR_WS_SET is still there; the next run removes it"
  RR_WS_SET=""
}

# rr_ws_finish_set: removes this run's set now, on a path that ends the run.
# shellcheck disable=SC2329  # called by act_build, which is itself invoked indirectly
rr_ws_finish_set() {
  [[ -n ${RR_WS_SET:-} ]] || return 0
  if rr_ws_remove_set "$RR_WS_ROOT" "$RR_WS_SET"; then
    rr_log "workspace: removed the set $RR_WS_SET"
  else
    rr_log "workspace: set $RR_WS_SET is still there; the next run removes it"
  fi
  RR_WS_SET=""
}

# act_build: runner C. See the help text for the sequence. The throwaway set is the
# only tree anything runs in; the canonical clones are read (refs) and, for the set's
# own branch, written and cleaned up, never their working trees.
# shellcheck disable=SC2329  # invoked indirectly as "act_$role"
act_build() {
  local root hash="$RR_ITEM_SHA" name setdir addlog log started finished t0 t1 load0 load1
  local rc key head got="" extra tips_json now ok=1 text
  root="$(rr_cfg '.workspace_root // empty')"
  RR_WS_ROOT="$root"

  # 1. resolve against the allow-list and read the current tips (read-only)
  if ! rr_ws_collect "$root"; then
    rr_err "workspace build refused: $RR_WS_WHY"
    rr_log "refused: $RR_WS_WHY"
    return 2
  fi
  mkdir -p "$RR_STATE_DIR/logs/workspace" || return 1

  # 2. leftovers of a crashed run (we hold the lease, so no other run is alive)
  rr_ws_remove_leftovers "$root" "$RR_RUN_EPOCH" ||
    rr_log "workspace: a leftover could not be removed; carrying on"

  # 3. latest wins: only the current tuple is built
  if [[ $RR_WS_HASH != "$hash" ]]; then
    now="$(rr_now)"
    # shellcheck disable=SC2016  # jq program, not shell: $-names are jq variables
    extra="$(rr_jq -nc --arg by "$RR_WS_HASH" '{supersededBy: $by}')" || return 1
    rr_verdict_write workspace "$hash" build superseded override "$now" "$now" 0 "" "$extra" || return 1
    rr_log "superseded: the tip tuple is now $RR_WS_HASH, not $hash; no pn run"
    return 0
  fi

  # 4. the throwaway set, at the current tips
  name="$(rr_ws_set_name "$RR_RUN_EPOCH")"
  setdir="$root/.workforests/$name"
  addlog="$RR_STATE_DIR/logs/workspace/$hash.add.log"
  RR_WS_SET="$name"
  rc=0
  PN_WORKSPACE_ROOT="$root" rr_pn workspace workforest add "$name" "refs/heads/$RR_WS_BRANCH" --no-hooks >"$addlog" 2>&1 || rc=$?
  if ((rc != 0)); then
    rr_err "creating the set $name failed (pn exit $rc), output in $addlog"
    rr_ws_finish_set
    return 1
  fi
  rr_log "workspace: created the set $name"

  # 5. the set holds exactly the tuple the item names (a tip may have moved between
  # the read in step 1 and the creation)
  while IFS='=' read -r key _; do
    [[ -n $key ]] || continue
    if ! head="$(rr_git -C "$setdir/$key" rev-parse --verify -q HEAD)"; then
      rr_err "the set has no readable repo '$key' at $setdir/$key"
      rr_ws_finish_set
      return 1
    fi
    got+="$key=$head"$'\n'
  done <<<"$RR_WS_TIPS"
  got="$(printf '%s' "$got" | LC_ALL=C sort)"
  if [[ "$(printf '%s\n' "$got" | sha256sum | cut -d' ' -f1)" != "$hash" ]]; then
    rr_log "workspace: a tip moved while the set was created; no build, no verdict (the next tuple is offered again)"
    rr_ws_finish_set
    return 0
  fi

  # 6. the build, in the set, nothing wrapped around pn
  log="$RR_STATE_DIR/logs/workspace/$hash.build.log"
  started="$(rr_now)"
  t0="$(rr_epoch)"
  load0="$(rr_loadavg1)" || load0=""
  rr_log "build start: pn workspace build in $setdir (load $load0)"
  rc=0
  (
    cd "$setdir" || exit 1
    PN_WORKSPACE_ROOT="$setdir" "${RR_NICE_BIN:-nice}" -n "$(rr_nice_level)" \
      env -u GIT_DIR -u GIT_WORK_TREE -u GIT_COMMON_DIR -u GIT_INDEX_FILE -u GIT_PREFIX -u GIT_OBJECT_DIRECTORY \
      "${RR_PN_BIN:-pn}" workspace build
  ) >"$log" 2>&1 || rc=$?
  t1="$(rr_epoch)"
  finished="$(rr_now)"
  load1="$(rr_loadavg1)" || load1=""
  rr_log "build end: exit=$rc after $((t1 - t0))s (load $load1), output in $log"

  # 7. classify: only a build that ran is a verdict
  text="$(<"$log")"
  if ((rc == 75)); then
    rr_err "busy: pn holds its build/apply lock elsewhere (exit 75); the item is re-offered"
    rr_ws_finish_set
    return "$RR_EXIT_BUSY"
  fi
  if rr_signal_exit "$rc" || ((rc == 69 || rc == 126 || rc == 127)); then
    rr_err "pn did not run to a result (exit $rc): a malfunction, no verdict is stored"
    ok=0
  elif ((rc != 0)) && [[ $text == *"not trusted"* ]]; then
    rr_err "pn refused the set: its hooks are not trusted (run pn workspace allow on the workspace root): a malfunction, no verdict"
    ok=0
  elif ((rc != 0)) && [[ $text == *"must be unique per machine"* ]]; then
    rr_err "pn refused the set: its workspace id is already registered to the canonical workspace (wsid check): a malfunction, no verdict"
    ok=0
  fi
  if ((! ok)); then
    rr_ws_finish_set
    return 1
  fi

  # 8. the verdict, keyed by the tuple, then surfacing, then the set goes
  tips_json="$(rr_ws_tips_json "$RR_WS_TIPS")" || {
    rr_ws_finish_set
    return 1
  }
  # shellcheck disable=SC2016  # jq program, not shell: $-names are jq variables
  extra="$(rr_jq -nc --argjson d "$((t1 - t0))" --arg l0 "$load0" --arg l1 "$load1" \
    --argjson tips "$tips_json" --arg set "$name" --arg branch "$RR_WS_BRANCH" \
    '{durationS: $d, loadStart: ($l0 | tonumber? // null), loadEnd: ($l1 | tonumber? // null),
      tips: $tips, set: $set, branch: $branch}')" || {
    rr_ws_finish_set
    return 1
  }
  if ((rc == 0)); then
    rr_verdict_write workspace "$hash" build green override "$started" "$finished" "$rc" "$log" "$extra" || {
      rr_ws_finish_set
      return 1
    }
    rr_surface_resolve workspace build-red "$hash" \
      "Green workspace build for workspace@$hash (pn workspace build, finished $finished, log $log)." ||
      rr_log "surface: resolving the build-red transition failed for workspace@$hash"
  else
    rr_verdict_write workspace "$hash" build red override "$started" "$finished" "$rc" "$log" "$extra" || {
      rr_ws_finish_set
      return 1
    }
    rr_surface_raise workspace build-red "$hash" "red workspace build, exit $rc, tips: $(tr '\n' ' ' <<<"$RR_WS_TIPS"), log $log" ||
      rr_log "surface: raising the build-red transition failed for workspace@$hash"
  fi
  rr_surface_flush_repo workspace || true
  rr_ws_finish_set
  return 0
}

# --- the kernel sequence ----------------------------------------------------

# run_role ROLE SCOPE: SCOPE is `repo` (the item names a repo) or `workspace`.
run_role() {
  local role="$1" scope="$2" root item key rc kill load max lease_path
  # shellcheck disable=SC2034  # read by rr_log in pg-repo-runner.bash
  RR_ROLE="$role"
  rr_metrics_trap "$role"
  rr_init_state || die "cannot create the state directory" 1
  rr_load_config || die "cannot load the config" 1
  root="$(rr_cfg '.workspace_root // empty')"
  [[ -n $root && -d $root ]] || die "config workspace_root is missing or not a directory" 1
  # the start of THIS run: a runner-build- set older than it is a crashed run's leftover
  RR_RUN_EPOCH="$(rr_epoch)"

  if [[ $scope == repo ]]; then
    # 1. resolve
    item="${PG_ROUTER_ITEM_ID:-}"
    [[ -n $item ]] || die "PG_ROUTER_ITEM_ID is not set" 2
    rr_parse_item_id "$item" || die "malformed PG_ROUTER_ITEM_ID: $item" 2
    key="$RR_ITEM_REPO"
    RR_M_REPO="$key"
    rr_repo_listed "$key" || die "repo '$key' is not in the allow-list" 2
    rc=0
    rr_workspace_has_key "$root" "$key" || rc=$?
    case "$rc" in
    0) ;;
    1) die "repo '$key' is not a repo key of pn-workspace.toml" 2 ;;
    *) die "cannot read $root/pn-workspace.toml" 1 ;;
    esac
    # 2. path
    rr_path_check "$root" "$key" || die "path check failed: $root/$key is not the top level of a git repository at that exact real path" 2
    # 3. enabled
    if ! rr_repo_flag "$key" "$role"; then
      rr_log "exit=0 skipped: $role is not enabled for '$key'"
      exit 0
    fi
    if [[ $role == verify && -z $RR_ITEM_SHA ]]; then
      die "verify needs an item id <repo>@<sha>, got: $item" 2
    fi
    # 3b. idempotent receiver: a role may end the run when its work is stored
    if declare -F "early_$role" >/dev/null && "early_$role"; then
      exit 0
    fi
  else
    # workspace scope (build): the item is `workspace@<sha256 of the tip tuple>`. The
    # allow-list and path checks run in the role body, over every repo of the set,
    # before anything is created.
    item="${PG_ROUTER_ITEM_ID:-}"
    [[ -n $item ]] || die "PG_ROUTER_ITEM_ID is not set (build needs workspace@<hash>)" 2
    if ! rr_parse_item_id "$item" || [[ $RR_ITEM_REPO != workspace || ! $RR_ITEM_SHA =~ ^[0-9a-f]{64}$ ]]; then
      die "build needs an item id workspace@<64 hex digits>, got: $item" 2
    fi
    RR_M_REPO="$RR_ITEM_REPO"
    if declare -F "early_$role" >/dev/null && "early_$role"; then
      exit 0
    fi
  fi

  # 4. kill switch
  if kill="$(rr_kill_switch_active)"; then
    decline "kill switch present: $kill"
  fi
  # 5. load
  load="$(rr_loadavg1)" || die "cannot read the 1-minute load average" 1
  max="$(rr_max_load)" || die "cannot determine the load threshold" 1
  if ! rr_load_admits "$load" "$max"; then
    # shellcheck disable=SC2034  # read by rr_m_run_emit in pg-repo-runner.bash
    RR_BUSY_LOAD="$load"
    decline "1-minute load $load is not below $max"
  fi
  # 5b. free disk: a check or build can realize a whole toolchain closure (tens
  # of GiB), so verify and build decline while the store's disk is nearly full
  if [[ $role != sync ]]; then
    min_free="$(rr_min_free_gib)" || die "cannot determine the free-disk threshold" 1
    if ((min_free > 0)) && free="$(rr_free_gib)" && ((free < min_free)); then
      decline "free disk $free GiB is below $min_free GiB"
    fi
  fi
  # 6. lease
  # sync has its own single-flight lease, so a long verify holding the shared one
  # cannot starve it (sync reads verdicts and pushes; it starts no nix)
  lease_path="$RR_LEASE"
  [[ $role != sync ]] || lease_path="$RR_LEASE_SYNC"
  rc=0
  rr_lease_acquire "$lease_path" || rc=$?
  case "$rc" in
  0) ;;
  1) decline "the lease is held by another run" ;;
  *) die "cannot use the state directory $RR_STATE_DIR" 1 ;;
  esac
  if [[ $scope == workspace ]]; then
    # a signal ends the run through the EXIT trap, which removes the throwaway set
    RR_EXIT_CLEANUP=(rr_ws_exit_cleanup rr_lease_release)
  else
    RR_EXIT_CLEANUP=(rr_lease_release)
  fi
  # a cancelled run stops its capped child's process group, then ends through the EXIT trap
  trap 'rr_cancel 143' TERM
  trap 'rr_cancel 130' INT
  trap 'rr_cancel 129' HUP

  # 7. act
  rr_log "admitted"
  rc=0
  "act_$role" || rc=$?
  rr_log "exit=$rc"
  exit "$rc"
}

# --- tips (the source of runner B) -----------------------------------------

# tips_one KEY: one repo of the allow-list (verify on). Prints its JSONL record
# when its primary tip has no check verdict; prints nothing when it has one.
# Returns 1, after logging "tips: FAILED '<key>': <reason>", when the repo cannot
# be read (not a plain key, not in pn-workspace.toml, path check, branch, ref).
tips_one() {
  local key="$1" branch tip rc left load max
  if ! rr_valid_key "$key"; then
    rr_log "tips: FAILED '$key': not a plain repo key"
    return 1
  fi
  rc=0
  rr_workspace_has_key "$TIPS_ROOT" "$key" || rc=$?
  if ((rc != 0)); then
    rr_log "tips: FAILED '$key': not a repo key of pn-workspace.toml (or the file is unreadable)"
    return 1
  fi
  if ! rr_path_check "$TIPS_ROOT" "$key"; then
    rr_log "tips: FAILED '$key': $TIPS_ROOT/$key is not the top level of a git repository at that exact real path"
    return 1
  fi
  branch="$(rr_repo_branch "$TIPS_ROOT" "$key")" || {
    rr_log "tips: FAILED '$key': cannot read its branch"
    return 1
  }
  if ! tip="$(rr_tip_of "$RR_REPO_PATH" "$branch")"; then
    rr_log "tips: FAILED '$key': refs/heads/$branch does not exist"
    return 1
  fi
  RR_TIP_SHA="$tip"
  if rr_verdict_exists "$key" "$tip" check; then
    RR_TIP_UNV=0
    # a tip whose check only timed out is offered once more, but only while the
    # load is under the threshold (a declined item would hold the queue)
    rr_check_recheck_due "$key" "$tip" || return 0
    load="$(rr_loadavg1)" && max="$(rr_max_load)" && rr_load_admits "$load" "$max" || return 0
  else
    RR_TIP_UNV=1
  fi
  # inside the verify throttle window nothing is emitted: an offered item would be
  # settled without a check, and a still-unverified tip is not a failure
  if left="$(rr_check_throttle_wait "$key")"; then
    rr_log "tips: $key@$tip withheld, a check of $key finished less than $(rr_check_interval)s ago; $left s left"
    return 0
  fi
  # shellcheck disable=SC2016  # jq program, not shell: $-names are jq variables
  rr_jq -nc --arg repo "$key" --arg sha "$tip" --arg branch "$branch" \
    --arg at "$TIPS_AT" --arg exp "$TIPS_EXPIRES" \
    '{id: ($repo + "@" + $sha), type: "repo-tip", title: ($repo + " tip"),
      metadata: {repo: $repo, sha: $sha, branch: $branch}, at: $at, expiresAt: $exp}' ||
    die "cannot emit the item for '$key'" 1
}

# tips_probe KEY: tips_one, noting the outcome for the gauges (RR_TIPS_RESULTS holds
# one `key<TAB>ok<TAB>unverified<TAB>tip-sha` line per repo processed).
RR_TIPS_RESULTS=""
tips_probe() {
  local key="$1" rc=0 ok=1
  RR_TIP_UNV=""
  RR_TIP_SHA=""
  tips_one "$key" || rc=$?
  ((rc == 0)) || ok=0
  RR_TIPS_RESULTS+="$(printf '%s\t%s\t%s\t%s' "$key" "$ok" "$RR_TIP_UNV" "$RR_TIP_SHA")"$'\n'
  return "$rc"
}

# run_tips [--repo KEY]: one JSONL record per allow-listed repo (verify on) whose
# primary tip has no check verdict, on stdout and nothing else. The id carries the
# sha, so a re-emit is the same event and a new tip is a new one; expiresAt is the
# retry window. "Tips without a verdict" is derived state, so a crash resumes by
# construction. A repo that fails the resolve or the path check is a FAILURE: it
# is logged ("tips: FAILED"), the remaining repos are still processed and the
# healthy ones still print, and the run exits 1 at the end (pg-router discards the
# stdout of a failed query, so the deployment runs one query per repo). With
# --repo KEY only that repo is processed: a key outside the allow-list is a
# refusal (exit 2), a key whose verify is not true prints nothing and exits 0. A
# repo that already has a verdict is not a failure. Not subject to the kill
# switch, the load check or the lease: it only reads refs and the store.
run_tips() {
  local key keys only="" failed=0 now_e
  while (($# > 0)); do
    case "$1" in
    --repo)
      [[ $# -ge 2 && -n $2 ]] || die "tips --repo needs a repo key" 2
      [[ -z $only ]] || die "tips takes --repo only once" 2
      only="$2"
      shift 2
      ;;
    *) die "tips takes no arguments except --repo KEY" 2 ;;
    esac
  done
  # shellcheck disable=SC2034  # read by rr_log in pg-repo-runner.bash
  RR_ROLE=tips
  rr_init_state || die "cannot create the state directory" 1
  rr_load_config || die "cannot load the config" 1
  TIPS_ROOT="$(rr_cfg '.workspace_root // empty')"
  [[ -n $TIPS_ROOT && -d $TIPS_ROOT ]] || die "config workspace_root is missing or not a directory" 1
  now_e="$(rr_epoch)"
  TIPS_AT="$(rr_iso_at "$now_e")"
  TIPS_EXPIRES="$(rr_iso_at "$((now_e + $(rr_retry_window)))")"
  if [[ -n $only ]]; then
    rr_repo_listed "$only" || die "tips --repo: '$only' is not in the allow-list" 2
    if rr_repo_flag "$only" verify; then
      tips_probe "$only" || failed=1
    fi
  else
    keys="$(rr_cfg '(.repos // {}) | to_entries | map(select(.value.verify == true) | .key) | sort | .[]')" ||
      die "cannot read the allow-list" 1
    while IFS= read -r key; do
      [[ -n $key ]] || continue
      tips_probe "$key" || failed=1
    done <<<"$keys"
  fi
  # the gauges: after everything is read, before the exit; never touches stdout or the status
  rr_m_tips_emit >/dev/null 2>&1 || true
  if ((failed != 0)); then
    rr_log "tips: done, at least one repo FAILED"
    exit 1
  fi
  rr_log "tips: done"
  exit 0
}

# --- workspace-tips (the source of runner C) -------------------------------

# run_workspace_tips: the Debounce in front of the workspace build. Reads the tip tuple
# (rr_ws_collect), and prints ONE JSONL item `workspace@<hash>` on stdout, nothing else,
# only when (a) no build verdict is stored for that hash and (b) the tuple has been
# unchanged for the quiet window. The state is one file, $STATE/workspace-tips.json
# ({hash, since}): the first sight of a tuple, and every change of it, restarts the
# window and emits nothing, so a burst of landings yields one event for the final
# tuple. It re-emits the same id on every later tick until a verdict exists (the id is
# the de-duplication key; the item expires after the retry window). A tuple that is
# not a valid build input (a repo not opted in, no tip) emits nothing and says why in
# the run log. Not subject to the kill switch, the load check or the lease: it reads
# refs and writes only its own state file.
run_workspace_tips() {
  local root now_e at expires hash prev since quiet tmp tips_json state
  [[ $# -eq 0 ]] || die "workspace-tips takes no arguments" 2
  # shellcheck disable=SC2034  # read by rr_log in pg-repo-runner.bash
  RR_ROLE=workspace-tips
  rr_metrics_trap workspace-tips
  rr_init_state || die "cannot create the state directory" 1
  rr_load_config || die "cannot load the config" 1
  root="$(rr_cfg '.workspace_root // empty')"
  [[ -n $root && -d $root ]] || die "config workspace_root is missing or not a directory" 1
  if ! rr_ws_collect "$root"; then
    rr_log "workspace-tips: not emitting: $RR_WS_WHY"
    exit 0
  fi
  hash="$RR_WS_HASH"
  if rr_verdict_exists workspace "$hash" build; then
    rr_log "workspace-tips: a build verdict for workspace@$hash is already stored"
    exit 0
  fi
  now_e="$(rr_epoch)"
  state="$RR_STATE_DIR/workspace-tips.json"
  prev=""
  since=0
  if [[ -f $state ]]; then
    prev="$(rr_jq -r '.hash // ""' "$state" 2>/dev/null)" || prev=""
    since="$(rr_jq -r '.since // 0' "$state" 2>/dev/null)" || since=0
  fi
  [[ $since =~ ^[0-9]+$ ]] || since=0
  if [[ $prev != "$hash" ]]; then
    tmp="$(mktemp "$RR_STATE_DIR/.workspace-tips.XXXXXX")" || die "cannot write the debounce state" 1
    # shellcheck disable=SC2016  # jq program, not shell: $-names are jq variables
    if ! rr_jq -nc --arg h "$hash" --argjson s "$now_e" '{hash: $h, since: $s}' >"$tmp" || ! mv -f "$tmp" "$state"; then
      rm -f "$tmp"
      die "cannot write the debounce state" 1
    fi
    rr_log "workspace-tips: the tip tuple is now workspace@$hash; the quiet window starts"
    exit 0
  fi
  quiet="$(rr_quiet_window)"
  if ((now_e - since < quiet)); then
    rr_log "workspace-tips: workspace@$hash has been quiet for $((now_e - since))s of $quiet; waiting"
    exit 0
  fi
  at="$(rr_iso_at "$now_e")"
  expires="$(rr_iso_at "$((now_e + $(rr_retry_window)))")"
  tips_json="$(rr_ws_tips_json "$RR_WS_TIPS")" || die "cannot render the tips" 1
  # shellcheck disable=SC2016  # jq program, not shell: $-names are jq variables
  rr_jq -nc --arg hash "$hash" --arg branch "$RR_WS_BRANCH" --argjson tips "$tips_json" \
    --arg at "$at" --arg exp "$expires" \
    '{id: ("workspace@" + $hash), type: "workspace-tips", title: "workspace tips",
      metadata: {hash: $hash, branch: $branch, tips: $tips}, at: $at, expiresAt: $exp}' ||
    die "cannot emit the workspace item" 1
  rr_log "workspace-tips: emitted workspace@$hash"
  exit 0
}

# --- status -----------------------------------------------------------------

run_status() {
  local json=0 repo="" verdicts lease kill="" transitions syncs
  while [[ $# -gt 0 ]]; do
    case "$1" in
    --json) json=1 ;;
    --repo)
      [[ $# -ge 2 ]] || die "--repo needs a value" 2
      repo="$2"
      shift
      ;;
    *) die "status: unknown argument: $1" 2 ;;
    esac
    shift
  done
  [[ -z $repo ]] || rr_valid_key "$repo" || die "status: bad repo key: $repo" 2
  rr_init_state || die "cannot create the state directory" 1
  verdicts="$(rr_verdicts_json "$repo")" || die "cannot read the verdict store" 1
  if ((json)); then
    printf '%s\n' "$verdicts"
    exit 0
  fi
  printf 'state dir: %s\n' "$RR_STATE_DIR"
  if [[ -e $RR_STATE_DIR/push.disabled || -L $RR_STATE_DIR/push.disabled ]]; then
    kill="$RR_STATE_DIR/push.disabled"
  fi
  printf 'kill switch: %s\n' "${kill:-absent}"
  local label lpath
  for label in lease lease-sync; do
    lpath="$RR_STATE_DIR/$label"
    if lease="$(readlink "$lpath" 2>/dev/null)"; then
      if rr_owner_alive "$lease"; then
        printf '%s: held by %s\n' "$label" "$lease"
      else
        printf '%s: stale (%s)\n' "$label" "$lease"
      fi
    else
      printf '%s: free\n' "$label"
    fi
  done
  if [[ $(rr_jq 'length' <<<"$verdicts") -eq 0 ]]; then
    printf 'verdicts: none\n'
  else
    printf 'verdicts:\n'
    rr_jq -r '.[] | [.repo, .sha[0:12], .kind, .result, .inputs, .finishedAt] + (if (.failedChecks // []) | length > 0 then ["failed: " + (.failedChecks | join(","))] else [] end) | @tsv' <<<"$verdicts"
  fi
  transitions="$(rr_surface_records_json)" || transitions='[]'
  if [[ -n $repo ]]; then
    # shellcheck disable=SC2016  # jq program, not shell: $-names are jq variables
    transitions="$(rr_jq -c --arg r "$repo" 'map(select(.repo == $r))' <<<"$transitions")"
  fi
  # shellcheck disable=SC2016  # jq program, not shell: $-names are jq variables
  transitions="$(rr_jq -c 'map(select(.state == "open"))' <<<"$transitions")"
  if [[ $(rr_jq 'length' <<<"$transitions") -eq 0 ]]; then
    printf 'open transitions: none\n'
  else
    printf 'open transitions:\n'
    rr_jq -r '.[] | [.repo, .kind, .lastSha[0:12], (.bead | if . == "" then "bead-pending" else . end), (if .notified then "notified" else "notify-pending" end)] | @tsv' <<<"$transitions"
  fi
  syncs="$(rr_sync_records_json)" || syncs='[]'
  if [[ -n $repo ]]; then
    # shellcheck disable=SC2016  # jq program, not shell: $-names are jq variables
    syncs="$(rr_jq -c --arg r "$repo" 'map(select(.repo == $r))' <<<"$syncs")"
  fi
  if [[ $(rr_jq 'length' <<<"$syncs") -eq 0 ]]; then
    printf 'sync: none\n'
  else
    printf 'sync:\n'
    rr_jq -r '.[] | [.repo, .outcome, ("behind " + (.behind | tostring)), ("ahead " + (.ahead | tostring)), ("behind-before-fetch " + (.behindBeforeFetch | tostring)), .at] | @tsv' <<<"$syncs"
  fi
  exit 0
}

# --- dispatch ---------------------------------------------------------------

cmd=""
while [[ $# -gt 0 ]]; do
  case "$1" in
  -h | --help)
    show_help
    exit 0
    ;;
  -*)
    rr_err "unknown option: $1"
    exit 2
    ;;
  *)
    cmd="$1"
    shift
    break
    ;;
  esac
done
[[ -n $cmd ]] || {
  rr_err "no command given (see --help)"
  exit 2
}

case "$cmd" in
tips) run_tips "$@" ;;
workspace-tips) run_workspace_tips "$@" ;;
verify | sync)
  [[ $# -eq 0 ]] || die "$cmd takes no arguments" 2
  run_role "$cmd" repo
  ;;
build)
  [[ $# -eq 0 ]] || die "build takes no arguments" 2
  run_role build workspace
  ;;
status) run_status "$@" ;;
*)
  rr_err "unknown command: $cmd (see --help)"
  exit 2
  ;;
esac
