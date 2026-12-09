# pg-disk-reclaimer

> Data-driven disk-space-reclaim CLI, driven by a registry of removable "areas".
> More information: <https://github.com/phillipgreenii/phillipgreenii-nix-agent-support>.

- List reclaimable registry items:

`pg-disk-reclaimer list`

- List reclaimable registry items up to an aggressiveness ceiling:

`pg-disk-reclaimer list --aggressiveness {{2}}`

- List, also showing items whose path does not exist on this machine (hidden by default):

`pg-disk-reclaimer list --verbose`

- Validate a registry file (schema checks plus a best-effort check that each command's leading token exists; it cannot validate pipes, subshells, or later commands in a `&&` chain; a command starting with a `NAME=value` assignment is skipped):

`pg-disk-reclaimer validate {{path/to/registry.json}}`

- Reclaim disk space up to an aggressiveness ceiling (dry-run by default):

`pg-disk-reclaimer reclaim --aggressiveness {{2}}`

- Dry-run output shows each item's reclaimable size (or `size: unknown (timed out after 60s)`, or `size: unknown (no Full Disk Access)` when macOS TCC denies reading the path, as for `~/.Trash`; `list` shows `size unavailable (no Full Disk Access)` for the same case; a dry-run command hit by the same denial prints `(dry run unavailable (no Full Disk Access))` instead of its misleading partial output) and a trailing total of the known sizes. An item's own `displayTimeoutSeconds` also raises its size ceiling. Raise the ceiling for every item with:

`PGDR_SIZE_TIMEOUT_SECONDS={{300}} pg-disk-reclaimer reclaim --aggressiveness {{3}}`

- Sizes say what they mean. An exact size is bare (`size: 65.3G`); an approximation is labeled with its kind and method (`size: ~972.8M (estimate: sqlite-closure)`, `<=` for an upper bound, `>=` for a lower bound). The total never merges kinds into one number (`total reclaimable: 65.3G exact + ~972.8M estimate (1 exact, 1 estimated, 1 unknown)`), and data that is removable but for a safety guard (a dirty worktree) is reported on its own line and total as `held, not removable: 4.6G`, never added in. An item whose dry-run (or `--apply` remove) command fails keeps its own `size:`/`held` lines but is excluded from the total's sizes, buckets and held, and the total says so (`; 1 item(s) failed, excluded from total`) rather than counting space the command never confirmed (bead pg2-c8weu). Registry items declare this with `sizeKind`, `sizeMethod`, `sizeBasis` (required when not exact) and `heldSizeCommand`; a `sizeCommand` prints a bare KiB integer and only its first output line is read. See `pg-disk-reclaimer --help`:

`pg-disk-reclaimer --help`

- Aggressiveness is a ceiling on a 0-5 scale (0 tidy cruft, 1 tidy, 2 caches, 3 deep, 4 costly or irreversible, 5 hardest to recover); under `--apply`, a selection that includes level 4 or above asks for ONE interactive confirmation, at most once per run and before anything runs, and that one answer gates the whole run (the prompt names each such item and its size; declining exits 2 and no terminal to ask on exits 3, both with nothing run; no command prompts mid-run; `--apply --yes` or `--apply --no` (mutually exclusive) answers it without asking). Full definitions: `packages/pg-disk-reclaimer/pg-disk-reclaimer/docs/aggressiveness-scale.md` in the phillipgreenii-nix-agent-support repo:

`pg-disk-reclaimer reclaim --aggressiveness {{3}}`

- Actually remove (rather than dry-run):

`pg-disk-reclaimer reclaim --aggressiveness {{2}} --apply`

- Actually remove without the level 4+ confirmation prompt (`--no` declines it instead, exit 2; the two are mutually exclusive):

`pg-disk-reclaimer reclaim --aggressiveness {{5}} --apply --yes`

- Reclaim only specific registry items (by id) instead of every qualifying item:

`pg-disk-reclaimer reclaim --aggressiveness {{2}} {{item-id}}`

- Reclaim, also showing a note when a selected item's path does not exist on this machine (hidden by default):

`pg-disk-reclaimer reclaim --aggressiveness {{2}} --verbose`

- Scheduled mode: choose level 1, 2 or 3 from the free space on the Data volume (below 60, 45, 30 GiB by default), reclaim at that level and log one JSON line (dry-run unless `--apply`; levels 4 and 5 are never chosen):

`pg-disk-reclaimer auto --apply --below1-gb {{60}} --below2-gb {{45}} --below3-gb {{30}} --max-level {{3}}`

- Scheduled mode skips its run on battery power (exit 0, one JSON line with `skipped` true and `reason` battery; an unreadable `pmset` result still runs). Run it anyway from a terminal with:

`pg-disk-reclaimer auto --apply --ignore-power`

- Scheduled mode never overlaps itself and is bounded: a second `auto` run exits 0 at once (JSON line with `skipped` true and `reason` locked) while a live run holds the lock (`$XDG_STATE_HOME/pg-disk-reclaimer/auto.lock`, override `PGDR_AUTO_LOCK_DIR`), and each item's remove command is killed after `PGDR_AUTO_ITEM_TIMEOUT_SECONDS` (default 1800; 0 disables) and recorded as failed:

`PGDR_AUTO_ITEM_TIMEOUT_SECONDS={{1800}} pg-disk-reclaimer auto --apply`

- Go build cache helpers for registry commands: remove the entries Go's own trim rule would (name ends `-a` or `-d`, unused for N days plus an hour), or wipe the cache with the packaged go (exit 75, skipped, while a go or golangci-lint process runs):

`pg-disk-reclaimer go-cache-trim --cache {{path/to/go-build}} --older-than-days {{3}} --dry-run`

- A registry command that exits 75 is reported as skipped (a retry-later outcome in a dry run and under `--apply`), not as a failure, and its size is not added to the total. Telemetry goes to the collector file spool when `telemetry.toml` enables it or for one run with:

`PGDR_OTEL_SPOOL_DIR={{path/to/otel-spool}} pg-disk-reclaimer reclaim --aggressiveness {{2}} --apply`

- The `stray-nix-gcroots` item lists user-owned out-links older than 7 days in `/nix/var/nix/gcroots/auto` that point into the store and are neither canonical roots nor inside a swept tmp root (a stray `nix build` result in a working directory or `~/.cache`). Its dry run is the list; the removal is level 4 unless the consumer sets `strayGcRoots.removeAtLevel` lower, and its size is a `gcroot-closure-delta` estimate (the KiB freed once a GC runs, 0 with no candidates):

`pg-disk-reclaimer reclaim --aggressiveness {{4}} stray-nix-gcroots`
