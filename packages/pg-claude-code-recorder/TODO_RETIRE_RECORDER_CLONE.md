# TODO: retire the recorder's clone copy method (decision pending)

Status: NOT decided. The clone code stays as it is until hard-link ingestion has been tested and
confirmed on macOS (operator ruling, Phillip: "i will wait until things are tested and confirmed on
osx before dropping it. it does have benifit over hardlinks, so we have to consider if it is worth
maintaing it").

This file records what retiring clone would involve so the decision can be made later with the facts
in one place. It is not a work item and nothing in it is scheduled.

## What clone is today

In clone mode the copier seeds each recorder copy with `clonefile` (APFS) or `FICLONE` (reflink
filesystems), so the copy shares blocks with the Claude original until either side changes. The
append that follows gives the copy private blocks; the settle step re-clones the copy from the
original to share them again (README, "Clone re-sharing on settle (APFS)").

On Linux ext4 clone never works (`FICLONE` returns `EOPNOTSUPP`), so the host monorepod is always in
byte mode in practice.

## What clone gives that a hard link does not

1. Independent inode. A clone is a snapshot at clone time: an in-place edit or truncation of the
   original by Claude does not touch the recorder's copy. A hard link has no isolation (both names
   are one file), so a link is only safe for files that are appended to, created once, replaced
   atomically, or rewritten in place with only growing content.
2. No shared-inode hazard for the recorder. With a link the recorder MUST NEVER write through its
   own name; with a clone a bug in the recorder cannot damage Claude's file.
3. No coupling to link count. Removal detection with a link uses the link count falling to 1; with a
   clone it uses only the path being gone.
4. Metadata independence (permissions, ownership, timestamps) after the clone is taken.

## What clone costs

- Platform code: `internal/copier/clone.go`, `clone_linux.go`, `clone_darwin.go` (the `ClonePolicy`
  seam: probe, clone, private size) and `privatescan.go`.
- The first-generation clone path in `internal/copier/batch.go`, the probe at construction and the
  "clone tail mismatch" fallback in `internal/copier/copier.go`.
- The settle re-clone variant (`settleClone` and the clone-mode full-hash check in
  `internal/settle/settle.go`). The planned lifecycle rework drops the settle step regardless of this
  decision, so this part goes away either way.
- Metrics and events: `clone_private_size_max_bytes`, `clone_private_size_total_bytes`,
  `clone_private_files_total`, `settle_clone_private_before_bytes_total`,
  `settle_clone_private_after_bytes_total`, events `clone_private`, `settle_clone_private`,
  `settle_clone_discarded`; the Grafana metrics list in `grafana/`.
- Stored rows that say `clone`: generation rows (`Method: "clone"`) and settle manifests
  (`method` is `clone` or `bytes`). A retirement MUST keep reading these rows.
- Tests: `copier/clone_test.go`, `settle/clone_darwin_integration_test.go` (real APFS, integration
  tier) and clone cases in the copier, settle and serve tests.
- It only pays off on a clone-capable filesystem, and the same-volume condition for a clone is the
  same condition a hard link has. Where a clone works, a link works too.

## Gates to meet before dropping it (RFC 2119)

1. Hard-link ingestion MUST have run on the macOS machine for a period the operator names, with
   zero dropped-bytes events and zero shrink anomalies on linked files.
2. No file kind in the registry that needs snapshot isolation (a large file edited in place) MAY
   remain on clone. At the time of writing none exists: the in-place rewriters are small and use
   plain copy.
3. The operator MUST confirm that the loss of snapshot isolation is acceptable for every linked
   kind, given the registry's declared mutation classes and the Claude-behaviour contract test.
4. An existing state directory with `clone` rows MUST still open and query after the retirement.

## What retirement would do

1. Set `copy.method` to `auto | link | copy` and remove `clone` as a choice. Keep reading old
   `clone` method values in stored rows and manifests.
2. Delete the `ClonePolicy` seam, the three platform files, `privatescan.go`, the clone first-ingest
   path and the clone tail-mismatch fallback.
3. Delete the clone metrics and events, update the README sections that describe clone and the
   Grafana list, and leave the historical investigation notes under `docs/investigations/` as they
   are.
4. Remove the clone tests and the APFS integration test; keep a test that opens a state directory
   containing `clone` rows.

## Open questions for when this is picked up

- Does the macOS run show any file where Claude edits in place that the registry missed?
- Is the byte copy fallback acceptable on macOS when a link is refused (different volume)?
- Do the clone metrics feed any dashboard or alert that must be replaced rather than deleted?
