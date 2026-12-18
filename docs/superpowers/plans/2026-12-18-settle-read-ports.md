# Settle read ports: moving the `real:no-port-read` tests off the real harness

This is the follow-up plan that the "Phase 6 amendment: the real-tier target" of
`docs/superpowers/plans/2026-11-14-settle-consumer-side-ports.md` (the "original plan") named: porting
the store reads behind the `real:no-port-read` rows would be "a separate follow-up plan". It is a plan
document only. No code changes until the operator approves it (see "Approval").

## Why

The original plan landed. Its final census
(`packages/pg-claude-code-recorder/docs/settle-test-census.md`, "Final results") reads 146 of 210
settle tests on the real harness, down from 158 of 190. The operator's rulings set the direction:

- Phillip, 2026-11-13, verbatim: "2) max extraction. i would expect that only a few tests must remain
  which require a real harness ..."
- Phillip, 2026-12-10, verbatim: "not using a real store is a goal of these changes. if we have to keep
  a test with a real store in the short term, that is acceptable."

The largest single reason a test still builds a real store is the `real:no-port-read` class of
`packages/pg-claude-code-recorder/scripts/settlecensus/subjects.tsv`: the test (or the code it drives)
reads the store directly and no port serves that read.

This plan does not assume that porting is worth it. Each group gets a value gate, and the default
outcome for a group that fails the gate is to drop it and leave its tests real.

## Evidence base

The census text and the committed subjects file disagree on the size of the class: the census and the
original plan say 34 `real:no-port-read` rows; the committed `subjects.tsv` holds 31 (the three later
Wake-guard moves, below, are a likely cause but the difference is not proven). This plan covers the
31 rows that the file holds today and Phase 0 reconciles the difference (see "Phase 0").

The reads behind the rows were traced in the non-test code of `internal/settle` (`remove.go`,
`settle.go`, `doctor*.go`, `where.go`):

| store read                                                          | where                                                     |
| ------------------------------------------------------------------- | --------------------------------------------------------- |
| `LastSeenByFile` + `FileBytesByID` in one read transaction          | `backlogFacts` (removal gauges)                           |
| `LastSeenByFile` batch                                              | `prefetchLastSeen`, `prefetchBlockerReads`, doctor        |
| registry-names query (`registryNamesQuery`), plus `SessionRefReady` | `registryNames`, `prefetchBlockerReads`, `Where`          |
| `LatestSnapshot`                                                    | `fileBytes`, removal hash gate, doctor                    |
| `OpenPointer` + `hashReader` (the copy bytes)                       | removal hash gate, `hashCopy` (the declined `CopyReader`) |
| `SegDir`, `Dir` (a path, not a read)                                | `Where`, removal run file                                 |
| `AllFiles`, `AllPaths`, `TrackFiles` (change tracker)               | `groupsFull`, `groups`                                    |
| `parse_state` raw SQL, journal replay, `AllFiles`                   | `parsedState`, doctor cycle                               |

## Goals and rules kept from the original plan

1. A port method is intent-level and returns plain values. It MUST NOT return a store handle, a
   `ReadTx` closure, a `*sql.Rows` or a `*store.Pointer`.
2. The in-memory fake stays scoped to read facts and effect order. It MUST NOT model a journal, fsync,
   flush, reopen, torn write or crash.
3. The contract suite (ADR 0123) MUST run every new method against both the real store adapter and the
   fake, and MUST NOT assert durability.
4. The crash-safety suites (`crashsweep`, `faults`, the rapid model) and the characterization suites
   stay unchanged and stay real.
5. A method is added only for a named test or production caller. A test moves; it is not duplicated.
6. This plan is the plan amendment that the original plan's "Risks" item 2 requires for any method over
   its limits. The new limits are in "Port budget" and a method beyond them needs a further amendment.

## The groups and their value gate

Gate rule. A group is KEPT only if all hold, measured in Phase 0 and again in the group's own first
packet: (a) tests moved is at least 2 per port method added; (b) at least 3 tests move; (c) no method
mirrors the store's own surface (the original plan's named risk: the wide `store.Store` read API,
`ReadTx`, the change tracker, the journal) or needs the fake to model durability. A group that fails any
condition is DROPPED, its tests stay real, and the census records the reason. "Moved" counts a test that
leaves the real harness entirely, not one that merely gets a smaller store.

Every "moves" figure is a plan-time estimate from reading the test and the code it drives, not a
measurement. Phase 0 replaces each estimate by a measured result before any port is written.

### G0. Rows made stale by the Wake store guard (no port)

A follow-up to the original plan's phase 5 made `Wake` skip `refreshRemovalGaugesIfDue` when the
Settler has no Store, which moved three rows that were real only for the nil-Store panic. Three rows
still carry the old reason in the census text and call `Wake` only:
`TestWakeReasonsAreCountedByTheirOwnTrigger`, `TestWakeReportsRunLockWaitInPhases`,
`TestWakeStopsBeforeEvaluatingWhenContextDone`. The census says the "other Wake-based rows still need
the removal pass or the removal-gauge refresh"; these three exercise neither unless a due removal is
in the fixture. Port methods: 0. Fake coverage: already serves it. Moves: 0 to 3 (estimate 3).
Value gate: KEEP, cost is a probe and a test move. If a row turns out to reach the removal pass it
joins G2 instead.

### G1. File facts batch (last-seen time and stored bytes per file)

Reads: the `LastSeenByFile` and `FileBytesByID` pair of `backlogFacts`, and the `LastSeenByFile` of
`prefetchLastSeen`. One method on `FileDirectory`:

```go
// FileFacts returns, for each file id, the newest time the recorder saw the file change
// (nanoseconds, 0 when never) and the bytes stored for it. Ids with no row are absent.
FileFacts(ctx context.Context, ids []int64) (map[int64]FileFact, error)

type FileFact struct{ LastSeenNS, StoredBytes int64 }
```

The store adapter keeps today's single read transaction (the facts are read together, as
`backlogFacts` does). Fake coverage: yes, the fake's ledger already holds per-file sizes and the
test-seeded last-seen times, so the method is a map lookup. Rows moved: `TestWakesWithoutARemovalEvent
DoNotRefreshTheRemovalGauges`, `TestRemovalGaugesRefreshOnTheFiveMinuteTimer` (both need the gauge
refresh to run, not the removal pass) and `TestLastSeenSkipsLiveAndUnchangedConversations` (the
prefilter decision of `prefetchLastSeen`). Moves: 3. Methods: 1. Ratio 3.0. Mirror risk: none, the
method is two columns of one read. Value gate: KEEP.

Stays real in this group, with the reason: `TestAppendFileLastCopyDecidesIdleWithoutSnapshotsOrTombstones`
(subject is the `files.last_copy_ns` column, a real SQL semantic; a fake would only restate the test's
own seed), `TestQuarantineRestoreRefreshesTheRemovalGaugesOnTheNextWake` (drives `restoreOne`, a real
rename of a real file, an os-semantics subject).

### G2. Removal and Where read path (registry names, snapshot size, copy hash)

Reads behind `Remove`, `Where` and the removal pass: the registry-names query, `LatestSnapshot` for a
snapshot-mode file, and the hash of the preserved copy against the original (the `CopyReader` the
original plan's phase 6 declined). Methods, each intent-level:

```go
// on FileDirectory: the latest snapshot's version, size and hash of a snapshot-mode file.
SnapshotOf(file int64) (SnapshotRow, bool, error)

// new port BlockerFacts: does a registry file still naming the session exist.
RegistryNames(ctx context.Context, sessions []string) (map[string]bool, error)

// new port CopyReader: the content hash of the first size bytes of a preserved generation.
HashCopy(file int64, gen int, size int64) (uint64, error)
```

Methods: 3 (`SnapshotOf`, `RegistryNames`, `HashCopy`). The `SessionRefReady` choice between two
registry query shapes, and `SegDir`/`Dir` (a path computed from the store directory), are adapter
details or Config values and are NOT port methods.

Rows that could move (10 of the group's 11 rows, estimate of what clears): `TestRemoveOfNothingStillRecordsARun`,
`TestRemoveRefusesWhatTheApproximateGaugeCountsAsReady`, `TestRemovalStillRefusesAHashMismatch`,
`TestDryRunReportsSkipsWithCountsByReason`, `TestLiveProcessBlocksRemoval`,
`TestRegistryNamingTheSessionBlocksRemoval`, `TestRemovalOffByDefaultAndTickNeverRemoves`,
`TestWhereBlockedByAndClear`, `TestWhereAndRemoveReturnBusyWhileTheRunLockIsHeld`,
`TestRemovalRefreshesTheGaugesOnceAndMatchesTheScan`. `TestRemoveStopsBetweenCandidatesWhenContext
Done` stays real: it removes a real original and asserts it still exists, which is a file-system
subject the fake file system would only restate.

Open point that decides the group: how many of the 10 reach `HashCopy` or `SnapshotOf` at all, and how
many also depend on real original files (`os.Chtimes`, `lstat`, `lsof`) that the fake world's file
system does not model. Estimate 5 to 9 move. The gate needs at least 6 for 3 methods.

What changed since Phase 6 declined `CopyReader`. That decision rested on "none of which a copier read
port would move" because each remaining row also had a direct store read. That reasoning is confirmed
for a `CopyReader` alone and is the reason `HashCopy` is gated here behind `RegistryNames` and
`SnapshotOf`: with G1 and the registry read ported, the hash read is the last blocker of the rows that
reach the hash step, so the `CopyReader` now has movable rows behind it. Which rows reach the hash step
is measured in the group's first packet (instrument the fake run, do not guess). If fewer than 3 reach
it, `HashCopy` is DROPPED and only `RegistryNames` and `SnapshotOf` remain; the group is then judged on
those two methods alone, and `TestRemovalStillRefusesAHashMismatch` stays real.

Mirror risk: low. `HashCopy` takes plain values and returns one number. The fake returns hashes the test
seeds; it never reads bytes. The test-quality caveat: a fake hash proves the shell's decision on a
mismatch, not that the real hash differs for same-length bytes; the real half of the contract suite and
the existing real-byte rows keep the second claim (G2 keeps no real-hash test of its own, so one thin
real test of a same-length mismatch MUST stay: `TestRemovalStillRefusesAHashMismatch` is therefore
copied as a contract case for `HashCopy` on the real adapter before its shell half moves).
Value gate: KEEP CONDITIONALLY. Proceeds only if the first packet measures at least 6 moves for 3
methods (or at least 4 for 2 methods if `HashCopy` is dropped); otherwise DROP.

### G3. Groups: incremental versus full rebuild (change tracker)

Rows: `TestGroupsIncrementalEqualsFullRebuildAcrossChanges`, `TestGroupsRebuildsFullyWhenTheTrackerReportsFull`.
The subject is the store's `FileTracker`, the rollback epoch and the equality of two real read paths
(incremental against full). A port would have to expose the tracker, which is the store's own surface,
and a fake in which every call rebuilds in full cannot show the incremental path equals the full one.
Methods: at least 2 (tracker read, epoch), moves: 2. Value gate: DROP. These two rows also match the
census class `real:sql-path-compare` in spirit; the plan RECOMMENDS relabelling them
`real:sql-path-compare` in `subjects.tsv` (a data change in Phase 0).

### G4. Blocker prefetch transaction count

Row: `TestPrefetchBlockerReadsIsOneTransactionAndMatchesPerCall`. Its subject is the number of real read
transactions the store sees (one, however many Conversations). A fake cannot count store transactions.
Methods: 0 new, moves: 0. Value gate: DROP; relabel `real:sql-path-compare` (Phase 0).

### G5. Doctor (store-direct)

Rows (9): `TestDoctorRunsFromNarrowDependencies`, `TestDoctorRollingCycleFromNarrowDependencies`,
`TestDoctorReadsLastSeenWithoutRacingTick`, `TestDoctorCleanWritesResultFileAndGauges`,
`TestBytesPerSliceZeroKeepsTheSynchronousPath`, `TestRollingCycleReplaysTheJournalOnlyEveryJournalEvery`,
`TestRollingCycleStampsTheJournalWhenOnlyOrphanRecordsDiffer`, `TestRollingIdleSliceRunsTheIdleStepOncePerSlice`,
`TestDoctorTickStopsWhenContextDone`. The doctor takes `*store.Store` and `*copier.Copier` in
`DoctorDeps` and its job is to verify the real store and copies against each other: `AllFiles`,
`LatestSnapshot`, `parse_state`, the journal replay against the index, and copy checks. A doctor port
needs at least 4 methods (file listing, snapshot, parse state, copy check), and the journal replay
(2 of the 9 rows) is a durability subject the fake MUST NOT model (rule 2), so those 2 can never move.
The remaining 7 would need the doctor's own fake copier and a doctor-side fake world, which is a second
program. Methods at least 4, moves at most 7 and realistically the 3 scheduling rows (`IdleSlice`,
`TickStopsWhenContextDone`, `BytesPerSliceZero`) that need only a seeded file list. Ratio below 2. The
original plan also scoped the doctor's own dependencies out ("`DoctorDeps` already exists"). Value gate:
DROP. Revisit only if a later census shows the doctor rows dominating real-harness wall time.

### Summary of the gate

| group | rows | port methods added                            | tests moved (estimate) | ratio            | decision                                       |
| ----- | ---- | --------------------------------------------- | ---------------------- | ---------------- | ---------------------------------------------- |
| G0    | 3    | 0                                             | 0 to 3 (3)             | n/a              | KEEP (probe, no port)                          |
| G1    | 5    | 1 (`FileFacts`)                               | 3                      | 3.0              | KEEP                                           |
| G2    | 11   | 3 (`SnapshotOf`, `RegistryNames`, `HashCopy`) | 5 to 9 (7)             | 1.7 to 3.0 (2.3) | KEEP CONDITIONALLY (measured gate, packet 2.0) |
| G3    | 2    | 2 or more                                     | 2                      | 1.0              | DROP                                           |
| G4    | 1    | 0                                             | 0                      | n/a              | DROP (relabel)                                 |
| G5    | 9    | 4 or more                                     | 3 realistic            | below 1          | DROP                                           |

Rows accounted: G0 3 + G1 5 (three move, `TestAppendFileLastCopyDecidesIdleWithoutSnapshotsOrTombstones`
and `TestQuarantineRestoreRefreshesTheRemovalGaugesOnTheNextWake` stay real) + G2 11 (ten candidates and
`TestRemoveStopsBetweenCandidatesWhenContextDone`, which stays real) + G3 2 + G4 1 + G5 9 = 31, every
row of `subjects.tsv` exactly once. The Phase 0 deliverable re-derives this table from the file so a later
edit of the file cannot leave it stale.

## Port budget

The original plan's limits were `FileDirectory` at most 4 methods, `QuietFacts` at most 4, `StageBook`
at most 16 and the effect port at most 4 per interface. This plan amends them as follows and nothing
else:

- `FileDirectory`: 2 today, up to 4 (`FileFacts`, `SnapshotOf`).
- New `BlockerFacts`: at most 1 (`RegistryNames`).
- New `CopyReader`: at most 1 (`HashCopy`).
- `StageBook`, `QuietFacts`, the effect ports: unchanged.

Worst case 4 new methods (1 for G1, 3 for G2); 1 to 2 if G2 is dropped or loses `HashCopy`, against at
most 15 tests moved (G0 3, G1 3, G2 up to 9).

## Phases

Each phase is independently landable: it is behavior preserving, and a phase that follows a failed gate
is skipped without affecting the others.

```mermaid
flowchart TD
    P0["Phase 0: reconcile and probe, no port"] --> P1["Phase 1: FileFacts (G1)"]
    P0 --> P2["Phase 2: G2 gate probe"]
    P2 -->|gate passes| P2b["Phase 2b: SnapshotOf, RegistryNames, HashCopy, migrate"]
    P2 -->|gate fails| P3
    P1 --> P3["Phase 3: re-measure and record"]
    P2b --> P3
```

### Phase 0: reconcile and probe (no production change)

- Rebuild the row-to-group table for every `real:no-port-read` row of `subjects.tsv` (31 today),
  reconcile with the 34 in the census, and relabel G3 and G4 rows `real:sql-path-compare` in
  `subjects.tsv` with their reasons (the census command reads that file).
- For G0, try each of the three rows over the fake world; those that pass with no port move in this
  phase (a test move is its own commit, as in the original plan). Others join G2.
- For G2, instrument a fake-world run of each of the 10 rows and record how many reach `HashCopy`,
  `SnapshotOf` and `RegistryNames`, and how many depend on real original files. Record the measured
  gate result in the census.
- Re-run the census; record before and after.

### Phase 1: `FileFacts` (G1)

Add `FileFacts` to `FileDirectory` with the store adapter, the fake and both halves of the contract
suite; route `backlogFacts` and `prefetchLastSeen` through it; move the three rows. The store adapter
keeps one read transaction per call and the existing integration test that pins it stays real.

### Phase 2: G2 (only if the Phase 0 measurement passes the gate)

`RegistryNames` and `SnapshotOf` first (each with contract cases), then `HashCopy` only if at least 3
rows reach it, then the migrated rows, one commit group per port. Phase 2 is skipped entirely when the
gate fails and the census records the measured numbers.

### Phase 3: re-measure and record

Re-run the census and the timing, update the "Final results" section of the census, update the "Phase 6
amendment" paragraph of the original plan to point here, and record any further group the numbers
suggest. No new ports.

## Expected after-count of real-harness tests

Before: 146 real of 210 (the original plan's final census, "Final results"). Moves do not change the
total of 210 (a test moved is not duplicated), so the count after is 210 minus fake-world tests.

| outcome                         | G0  | G1  | G2  | real after     |
| ------------------------------- | --- | --- | --- | -------------- |
| every gate fails except G1      | 0   | 3   | 0   | 146 - 3 = 143  |
| expected                        | 3   | 3   | 7   | 146 - 13 = 133 |
| best case, every estimate holds | 3   | 3   | 9   | 146 - 15 = 131 |

Expected after-count: 133 real of 210, range 131 to 143. The `real:no-port-read` class falls from 31 to
about 18, the other classes (os-semantics, archive-content, durability, crash-reopen, tagged tiers) are
untouched, so the operator's "only a few tests" aspiration is NOT reached by this plan. About 133 stay
real because of the tagged integration, crashsweep, lockorder and soak tests and real-system
subjects, and about 18 `no-port-read` rows (the doctor 9, groups 2, prefetch 1, and others) are dropped
by the gate on purpose. Assumption: the moves count is as estimated; Phase 0 and the gate packets
measure it.

## Risks

1. **Port mirrors the store.** Mitigation: the gate rule (c), the port budget, and the plain-value
   rule. `FileFacts` and `RegistryNames` are one read each; neither exposes a tracker or a transaction.
2. **Fake proves the shell, not the real read.** The contract suite runs each new method against both
   the real store and the fake, so the fake cannot drift. `HashCopy` carries the caveat above.
3. **Moved test loses a real claim.** A test that asserted both a decision and a real SQL or byte
   semantic is split, not moved whole: the real claim stays as a real test or a contract case.
4. **Estimates are off.** Every figure is gated by Phase 0 and the group's first packet; a failed gate
   drops the group at no cost beyond the probe.
5. **Behavior drift in the move.** The adapters keep today's transactions and ordering; lock order is
   unchanged (the adapters are lock-free reads under the shell's run lock, as `Dirty` and `LiveChanged`
   keep ADR 0123's lock-free rule).

## Validation per phase

- `nice -n 10 go test -p 4 -count=1 ./internal/settle/...` plain and with `-race`, and the recorder
  project through `pg-test-runner`.
- The census command (`go run ./scripts/settlecensus`) before and after, with the count line.
- The crash suites and characterization suites unchanged and passing (the original plan's command for
  the `crashsweep` tag).
- A review check: the fake has no journal, flush, `Sync`, reopen, `Recover` or crash construct.

## Out of scope

`internal/store` and `internal/copier` internals; any doctor port (G5 dropped); the change tracker
(G3 dropped); moving exported types that `serve` and `cmd` import; mutation testing; the original plan's
carve-outs (`Recover`, the `Extract` journal write).

## Critique and resolutions

(Filled in below after the independent review.)

## Approval

On approval, the operator unblocks running `plan-decompose` on this plan, one packet group per phase.
