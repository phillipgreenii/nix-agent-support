# shellcheck shell=bash
# pg-disk-reclaimer - data-driven disk-space-reclaim CLI.
#
# Entry point: help + subcommand dispatch only. cmd_list/cmd_validate/
# cmd_reclaim (pg-disk-reclaimer.bash) hold the real logic, filled in by
# later tasks in the pg2-txxyj epic.
#
# nix build already sources pg-disk-reclaimer.bash ahead of this body
# (mkBashScript's hasSupportBash injection); this guard only fires for a raw
# `bash pg-disk-reclaimer.sh` run (e.g. local bats), where nothing has
# sourced it yet.
if ! declare -F cmd_list >/dev/null 2>&1; then
  source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/pg-disk-reclaimer.bash"
fi

show_help() {
  cat <<'HELP'
pg-disk-reclaimer: Data-driven disk-space-reclaim CLI

Usage: pg-disk-reclaimer <command> [OPTIONS] [ARGS]

Commands:
  list [--aggressiveness N] [-v|--verbose]
      List reclaimable registry items
  validate [PATH]
      Validate a registry file
  reclaim --aggressiveness N [ID...] [--apply [--yes|--no]] [-v|--verbose]
      Reclaim disk space (dry-run unless --apply); --yes or --no answers
      the level 4+ confirmation without asking (needs --apply)
  auto [--apply] [--volume PATH] [--below1-gb N] [--below2-gb N] [--below3-gb N]
       [--max-level N] [--ignore-power]
      Scheduled mode: pick level 1, 2 or 3 from the free space on the Data
      volume (below N1 GiB level 1, below N2 level 2, below N3 level 3 and
      an alert; defaults 60, 45, 30), reclaim at that level (dry-run unless
      --apply), and log one JSON line with the level, free space before and
      after and bytes reclaimed. Levels 4 and 5 are never chosen. --max-level N
      (1 to 3, default 3) caps the chosen level; the alert still keys on N3.
      On battery power (`pmset -g batt` names "Battery Power") the run is
      skipped: exit 0 and one JSON line with skipped=true and reason=battery.
      An unreadable pmset result runs the reclaim. --ignore-power runs
      regardless of the power source (manual runs from a terminal).
  go-cache-trim --cache DIR --older-than-days N [--dry-run]
      Remove the entries of a Go build cache that Go's own trim rule would
      (name ends -a or -d, unused for N days plus one hour). Exit 2 when DIR
      is not a Go build cache (no README); nothing to do (exit 0) when it has
      no shard directories. Meant for registry item commands.
  go-cache-wipe --cache DIR [--dry-run]
      GOCACHE=DIR go clean -cache with the packaged go; exits 75 (skipped)
      while a go or golangci-lint process is running.

Options:
  -h, --help     Show this help message
  -v, --version  Show version information

'list' options:
  -v, --verbose  Also show items whose path does not exist on this
                 machine (skipped silently by default). This is a
                 list-only flag, unrelated to the top-level -v/--version
                 above, which is parsed before subcommand dispatch.

'reclaim' options:
  -v, --verbose  Also show a note when a selected item's path does not
                 exist on this machine (skipped silently, without
                 running its dryRunCommand/removeCommand, by default),
                 and keep very long single-line dry-run output (e.g.
                 `go clean -n -cache`'s one `rm -rf` line naming every
                 hash dir) instead of collapsing it to a summary.
                 This is a reclaim-only flag, unrelated to the top-level
                 -v/--version above, which is parsed before subcommand
                 dispatch.

  Every item reclaim runs prints a "<id>: size: <size>" line (from the
  registry item's optional sizeCommand, else `du -sk` over its path), or
  "size: unknown (<reason>, e.g. timed out after 60s)" when the size could
  not be computed in time, and the run ends with a total that sums only
  the known sizes and counts the unknown ones. The per-item size ceiling
  is PGDR_SIZE_TIMEOUT_SECONDS (default 60). A sizeCommand prints a bare
  KiB integer; only the first whitespace-delimited field of its FIRST
  output line is read. On macOS a size command (or the du default) that
  exits non-zero with "Operation not permitted" (a TCC denial: the terminal
  lacks Full Disk Access, e.g. for ~/.Trash) is reported as
  "size: unknown (no Full Disk Access)", never as the misleading 0 du
  prints; `list` likewise shows "size unavailable (no Full Disk Access)".
  A dry-run command that exits non-zero with the same denial prints
  "(dry run unavailable (no Full Disk Access))" in place of its partial
  output (e.g. the "0" of `ls -la ~/.Trash | wc -l`).

Size contract (what a printed size means):
  A size says what the number means. Each registry item MAY declare,
  as static metadata (all optional, item level):
    sizeKind         exact (default) | estimate | upper_bound | lower_bound
    sizeMethod       short tag for how the size is derived (default du)
    sizeBasis        documentation only, never printed; REQUIRED whenever
                     sizeKind is not exact (what the number measures, why
                     the approximation is acceptable, what to revisit)
    heldSizeCommand  bare KiB like sizeCommand, for data that is removable
                     but for a safety guard (e.g. a dirty or locked
                     worktree); run only after the main size succeeded,
                     under its own timeout
  Rendering ("exact" gets no suffix, so an all-exact run reads as it
  always did):
    size: 65.3G                                   exact
    size: ~972.8M (estimate: sqlite-closure)      estimate
    size: <=3.0G (upper_bound: du)                upper bound
    size: >=1.0G (lower_bound: git-scan)          lower bound
    <id>: held, not removable: 4.6G               held (omitted when 0)
  The total never merges kinds into one number: one bucket per kind,
  empty buckets omitted, held reported separately and never added in:
    total reclaimable: 65.3G exact + ~972.8M estimate (1 exact, 1 estimated, 1 unknown); held, not removable: 4.6G
  When every sized item is exact the plain "(N sized, M unknown)" total is
  printed. A held timeout or failure prints "held, not removable: unknown
  (<reason>)" and never voids the item's main size. `validate` rejects an
  unknown sizeKind, an empty sizeMethod/sizeBasis/heldSizeCommand, and a
  non-exact sizeKind without a sizeBasis.
  When an item's dry-run (or, with --apply, remove) command exits non-zero,
  the item still prints its own size and held lines but is NOT summed into
  the total (its sizes, kind bucket and held): the command did not complete,
  so the total makes no claim about it. The total says so instead of
  silently disagreeing with the per-item lines:
    total reclaimable: 1.0M (1 sized, 0 unknown); held, not removable: 1.0M; 1 item(s) failed, excluded from total
  A run where every item failed still prints that marked total.

Exit status 75 of a registry command:
  A dryRunCommand or removeCommand MAY exit 75 (EX_TEMPFAIL, never 1) to say
  "skipped, retry later". reclaim records the item as skipped, in a dry run
  and under --apply alike: it is not a failure, the run status stays 0, and
  the item's size is not added to the reclaimed total. Outcomes are ok,
  failed and skipped.

Telemetry:
  Every reclaim and auto run writes OTLP-JSON gauge files to the collector's
  file spool (<spool>/metrics) when telemetry is on: telemetry.toml
  (enabled, spool_dir) in the registry's config directory, or
  PGDR_OTEL_SPOOL_DIR for one run; OTEL_SDK_DISABLED=true forces it off. A
  write failure prints one line on stderr and never changes the exit status.

Aggressiveness scale:
  --aggressiveness N is a CEILING: every item with a variant at level <= N
  is selected, and an item with several qualifying variants runs the one
  with the highest level <= N.
    0  tidy cruft              clutter whose removal costs nothing
    1  tidy                    finished work (merged/stale worktrees)
    2  caches                  cheap caches that refill in seconds
    3  deep                    local-only refill that is expensive
    4  costly or irreversible  network refill, lost rollback/history,
                               or live shared state
    5  hardest to recover      slow, manual rebuild of user-visible state
  Under --apply, a selection that includes a variant at level >= 4 asks
  for ONE interactive confirmation (at most once per run, on the terminal)
  after printing the plan and before anything runs. The prompt names each
  such item and its size. Declining runs nothing (exit 2); no terminal runs
  nothing (exit 3). --apply --yes answers it with yes without asking and
  --apply --no answers it with no (exit 2, nothing run); they are mutually
  exclusive and need --apply. A dry run never prompts, and
  no command prompts mid-run. The authoritative definition is
  packages/pg-disk-reclaimer/pg-disk-reclaimer/docs/aggressiveness-scale.md
  in the phillipgreenii-nix-agent-support repository.

Notes:
  'validate' checks the registry's JSON schema, then does a best-effort
  check that each command string's leading command/function exists. It
  cannot validate arbitrary shell logic inside a command string (pipes,
  subshells, a later command in a `&&` chain) -- only that the first
  invoked command/function exists. A command that starts with a variable
  assignment (NAME=value) is skipped by that check.

Report bugs to: <https://github.com/phillipgreenii/phillipgreenii-nix-agent-support/issues>
HELP
}

if [[ $# -eq 0 ]]; then
  show_help
  exit 1
fi

case "$1" in
-h | --help)
  show_help
  exit 0
  ;;
esac

cmd="$1"
shift

case "$cmd" in
list)
  cmd_list "$@"
  ;;
validate)
  cmd_validate "$@"
  ;;
reclaim)
  cmd_reclaim "$@"
  ;;
auto)
  cmd_auto "$@"
  ;;
go-cache-trim)
  cmd_go_cache_trim "$@"
  ;;
go-cache-wipe)
  cmd_go_cache_wipe "$@"
  ;;
*)
  echo "pg-disk-reclaimer: unknown command '$cmd'" >&2
  show_help >&2
  exit 1
  ;;
esac
