# claude-extended-tool-approver decision log retention

`asks.db` (the decision log, `~/.local/share/claude-extended-tool-approver`)
grows without bound: about 3.2 GB when measured (2026-10-30 APFS container
audit). The existing `archive` command bounds it.

The key words MUST, SHOULD and MAY are used as in RFC 2119.

## Window: 90 days

- The consumers (the identify-hook-misses skill, `show`, engine A/B replays, the
  hook-evaluation loop) work on recent behaviour: the hook rules change weekly,
  so decisions older than a quarter describe rules that no longer exist.
- Ground truth is not lost: `archive` samples fixtures BEFORE deleting, and every
  row carrying a human annotation (`correct_hook_decision`), match or miss, is
  among the sampled buckets. The fixtures file is the regression corpus.

## Behaviour

- `claude-extended-tool-approver archive --days 90 --dry-run` counts candidates
  and sample, writing and deleting nothing.
- `archive --days 90 --yes --fixtures-out <file>` samples, deletes, then `VACUUM`s.
  A real run requires `--fixtures-out`.
- `VACUUM` needs free disk space about the size of the database.
- Failure handling: every failing step (open or query under a lock, fixtures
  write, delete, `VACUUM`) exits non-zero with `error: <step>: <reason>` on
  stderr. The store opens with a 3000 ms busy timeout, so a lock held longer
  than that fails the run. The fixtures file is written to a temp file in the
  destination directory, fsynced and renamed, so the final name never exists
  empty or partial (disk full, kill) and a failed write removes its temp file.
  A sampled row whose `tool_input_json` or `tool_response` is not valid JSON
  fails the run, naming the row, before anything is written or deleted.

## Disk reclaimer

The `ceta-asks-db` registry item (nix-agent-support
`home/programs/pg-disk-reclaimer`) runs this at aggressiveness level 4, writing
fixtures to `~/.local/share/claude-extended-tool-approver/archive-fixtures/`.
Level 4 because the deletion is permanent apart from the sampled fixtures; it is
therefore behind the confirmation gate and never part of the scheduled run
(levels 1 to 3 only).
