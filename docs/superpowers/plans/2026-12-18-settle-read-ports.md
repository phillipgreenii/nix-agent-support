# Settle read ports: moving the `real:no-port-read` tests off the real harness

This is the follow-up plan that the "Phase 6 amendment: the real-tier target" of
`docs/superpowers/plans/2026-11-14-settle-consumer-side-ports.md` (the "original plan") named: porting
the store reads behind the `real:no-port-read` rows would be "a separate follow-up plan". It is a plan
document only.

## Approval status (operator ruling, 2026-12-22)

Phillip, 2026-12-22, verbatim: "phase 0 and 3 for now". Only Phase 0 (reconcile and probe) and
Phase 3 (re-measure and record) are approved. Phase 1 and any later phase are NOT approved: after
Phase 0 measures, Phase 1 goes back to the operator as its own decision, and no port is written
before that approval.

## Why

The original plan landed. Its final census
(`packages/pg-claude-code-recorder/docs/settle-test-census.md`, "Final results") read 146 of 210
settle tests on the real harness, down from 158 of 190. The live census, re-run on 2026-12-22 with
`go run ./scripts/settlecensus`, reads 147 of 211: the 2026-12-17 change that added
`remove_stop_test.go` added one real-harness test. Phase 0 re-runs the generator and its numbers
replace these. The operator's rulings set the direction:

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

The census text and the committed subjects file differ on the size of the class: the census and the
original plan say 34 `real:no-port-read` rows; the committed `subjects.tsv` holds 31. The cause is
known: the 2026-12-12 change "settle: guard Wake against a nil Store; move three counts tests to the
fake" relabelled three rows, and the census text was not regenerated. This plan covers the 31 rows
that the file holds today.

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

The nil-store guard now exists in `wake.go` (`Wake` skips the removal-gauge refresh when the Settler
has no Store; the 2026-12-12 change). The census kept three rows real only because `Wake` panicked
with no store. They call `Wake` only:
`TestWakeReasonsAreCountedByTheirOwnTrigger`, `TestWakeReportsRunLockWaitInPhases`,
`TestWakeStopsBeforeEvaluatingWhenContextDone`. These three exercise neither the removal pass nor the gauge refresh unless a due removal is in the
fixture, and all three seed through the real env today (`e.seed`, `e.tick`, `e.write`, `e.ingest`),
so each needs a fake-world rewrite. Port methods: 0. Fake coverage: already serves it. Moves: all 3
likely, now the point estimate (2026-12-22 review; the earlier point estimate of 1 predated reading
the guard in `wake.go`). `TestWhereAndRemoveReturnBusyWhileTheRunLockIsHeld` (listed under G2)
probably moves with no port too, because `WhereCtx` reads the store only after the run lock; Phase 0
probes it with G0. Only what Phase 0 proves is counted. Value gate: KEEP, cost is a probe and a test
move. A row that reaches the gauge refresh or the removal pass joins the combined
G1+G2 gate below instead.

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
`backlogFacts` does). Fake coverage: NOT yet. The fake holds no last-seen or stored-bytes state (2026-12-22 review), so
`FileFacts` needs new fake state that tests seed, not a lookup over what exists.

Overlap with `QuietFacts.Newest`. `Newest` already serves "the original's mtime, else the last time the
recorder saw the file change", and the `seen` prefetch (`prefetchLastSeen`, which already returns when
there is no Store) is only a store-side batching optimisation of that read. Phase 1 therefore first
tries to serve the last-seen half through `Newest` and adds `FileFacts` only for the bytes half
(`backlogFacts`, a gauge-only read); if the last-seen half needs no new method, `FileFacts` shrinks to
`StoredBytes` alone. The mirror-risk claim is: two columns of one read, no handle; it holds only for
the shape above.

Rows that could move: `TestLastSeenSkipsLiveAndUnchangedConversations` (the prefilter decision of
`prefetchLastSeen`; it asserts the private `seen` cache, so it needs a test-only accessor, and today
runs over a real store) is the only row plausibly served by G1 alone. Its preferred route (serve it through
`QuietFacts.Newest`) fails as things stand, because `prefetchLastSeen` returns early with no store,
so the row needs a port method or a change to that early return. `TestWakesWithoutARemovalEventDoNotRefreshTheRemovalGauges`
and `TestRemovalGaugesRefreshOnTheFiveMinuteTimer` build their fixture with `quietRemovalWakeEnv`
(`removal_gauge_wake_test.go`), which seeds a settled Conversation with removal on and runs wakes of a
due removal. They therefore also need G2's registry, snapshot and hash reads and real original files,
and they read the private `removalGaugeRefreshes` counter. They depend on G2. Moves by G1 alone: 1;
with G2: up to 3. Value gate: G1 does NOT stand alone (1 test fails gate (b)); it is gated TOGETHER
with G2 as one program (see "Combined gate" below).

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

Plus one the first draft missed: `WhereCtx` (`where.go`) calls `s.st.WithContext` directly and
`fillVersions` runs raw SQL (the parser-version and Claude-version queries, through `SessionRefReady`);
`TestRegistryNamingTheSessionBlocksRemoval` asserts `ClaudeCodeVersion` and `ParserVersion`, and
`TestWhereBlockedByAndClear` goes through the same `Where`:

```go
// on BlockerFacts: the parser version and the recorder-seen Claude Code version of a session.
VersionsOf(ctx context.Context, session string) (SessionVersions, error)
```

Two more seams the first draft and its critique missed (2026-12-22 review): `remove.go` calls the
concrete copier directly (`s.cfg.Copier.WithLock`, near lines 294, 474, 523 and 578), bypassing the
nil-safe helpers in `settle.go`, and `flushArchive` (near line 852) reads the store's segment
directory and runs a full fsync. G2 needs at least one more seam for each: a copier-lock seam, and
either an archive-flush seam or a decision that the rows reaching it stay real because the flush is
a durability subject the fake MUST NOT model (rule 2). Phase 0 counts the rows each seam blocks, and
the combined gate below is less likely to pass with them.

Methods: 4 (`SnapshotOf`, `RegistryNames`, `VersionsOf`, `HashCopy`), plus the seams above once Phase 0
sizes them. The `SessionRefReady` choice
between two registry query shapes is an adapter detail, and `SegDir`/`Dir` (a path computed from the
store directory) is a Config value; neither is a port method. Without `VersionsOf` the two Where-driven
rows cannot move, which Phase 0 confirms.

Most rows below seed through `e.seed`, `e.write` and `e.ingest`, which are real, assert on the real file
system (`e.exists`) and on the run file in the state directory, so each needs a fake-world rewrite with
a fake file system, not only a port.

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
system does not model. Estimate 4 to 9 move (point estimate 6; the lower bound reflects the real-file
dependence above). See "Combined gate" for the threshold.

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
Value gate: gated together with G1 (below).

#### Combined gate for G1 and G2

G1 and G2 share their fixtures and rows (the gauge rows run a due removal), so they are gated as one
program with up to 5 methods (`FileFacts`, `SnapshotOf`, `RegistryNames`, `VersionsOf`, `HashCopy`) and
up to 12 moves (G1 3, G2 9). The gate is the plan's rule: moved at least 2 per method added, so 10 moves
for 5 methods, 8 for 4, 6 for 3. Methods whose measured rows do not clear are dropped one at a time
(`HashCopy` first if fewer than 3 rows reach it, then `VersionsOf` if fewer than 2 Where rows would
move). The plan's point estimate (7 moves: G1 1, G2 6) does NOT clear 5 methods (needs 10) and is only
borderline for 3 (needs 6). The honest expectation is therefore that the program is kept in a REDUCED
form, probably `RegistryNames` and `SnapshotOf` with the rows that need nothing else, or dropped
entirely; the plan commits to whichever the Phase 0 measurement supports and does not pre-judge it.
The operator can prefer to stop at Phase 0 and Phase 1 (probe and G0) and decline the rest.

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

| group | rows | port methods added                                          | tests moved (estimate)   | ratio     | decision                                                                                                                                       |
| ----- | ---- | ----------------------------------------------------------- | ------------------------ | --------- | ---------------------------------------------------------------------------------------------------------------------------------------------- |
| G0    | 3    | 0                                                           | 0 to 3 (3)               | n/a       | KEEP (probe, no port)                                                                                                                          |
| G1    | 5    | 1 (`FileFacts`)                                             | 1 alone, up to 3 with G2 | see G1+G2 | gated with G2                                                                                                                                  |
| G2    | 11   | 4 (`SnapshotOf`, `RegistryNames`, `VersionsOf`, `HashCopy`) | 4 to 9 (6)               | see G1+G2 | gated with G1: combined 7 moves expected, needs 6 to 10 by method count; KEEP ONLY IN REDUCED FORM OR DROP, decided by the Phase 0 measurement |
| G3    | 2    | 2 or more                                                   | 2                        | 1.0       | DROP                                                                                                                                           |
| G4    | 1    | 0                                                           | 0                        | n/a       | DROP (relabel)                                                                                                                                 |
| G5    | 9    | 4 or more                                                   | 3 realistic              | below 1   | DROP                                                                                                                                           |

Rows accounted: G0 3 + G1 5 (three move, `TestAppendFileLastCopyDecidesIdleWithoutSnapshotsOrTombstones`
and `TestQuarantineRestoreRefreshesTheRemovalGaugesOnTheNextWake` stay real) + G2 11 (ten candidates and
`TestRemoveStopsBetweenCandidatesWhenContextDone`, which stays real) + G3 2 + G4 1 + G5 9 = 31, every
row of `subjects.tsv` exactly once. The Phase 0 deliverable re-derives this table from the file so a later
edit of the file cannot leave it stale.

## Port budget

The original plan's limits were `FileDirectory` at most 4 methods, `QuietFacts` at most 4, `StageBook`
at most 16 and the effect port at most 4 per interface. This plan amends them as follows and nothing
else:

- `FileDirectory`: 3 today (`FilesOf`, `SessionsOfFile`, `AllFiles`), the original cap is 4. This plan
  RAISES the cap to 5 and adds at most 2 (`FileFacts`, `SnapshotOf`). If the operator does not accept a
  cap of 5, `SnapshotOf` moves to `BlockerFacts` instead.
- New `BlockerFacts`: at most 2 (`RegistryNames`, `VersionsOf`).
- New `CopyReader`: at most 1 (`HashCopy`).
- `StageBook`, `QuietFacts`, the effect ports: unchanged.

Worst case 5 new methods (G1 1, G2 4); fewer if the combined gate drops some; against at most 15 tests
moved (G0 3, G1+G2 up to 12).

## Phases

Each phase is independently landable: it is behavior preserving, and a phase that follows a failed gate
is skipped without affecting the others.

```mermaid
flowchart TD
    P0["Phase 0: reconcile and probe, move G0 rows, no port"] -->|combined gate passes| P1["Phase 1: ports of the reduced G1+G2 set and their rows"]
    P0 -->|combined gate fails| P3
    P1 --> P3["Phase 3: re-measure and record"]
```

### Phase 0: reconcile and probe (no production change)

- Rebuild the row-to-group table for every `real:no-port-read` row of `subjects.tsv` (31 today),
  reconcile with the 34 in the census, and relabel G3 and G4 rows `real:sql-path-compare` in
  `subjects.tsv` with their reasons (the census command reads that file).
- For G0, try each of the three rows over the fake world; those that pass with no port move in this
  phase (a test move is its own commit, as in the original plan). Others join G2.
- For G1 and G2, instrument a fake-world run of each candidate row (the 10 G2 rows, the 3 G1 rows) and
  record, per row, which of `HashCopy`, `SnapshotOf`, `RegistryNames`, `VersionsOf`, `FileFacts` it
  reaches and whether it depends on real original files. Evaluate the combined gate and record the
  measured result and the chosen method set in the census.
- Re-run the census; record before and after.

Phase 0 ran on 2026-12-22 and its measured results are in the census section "Read-ports Phase 0"
(`packages/pg-claude-code-recorder/docs/settle-test-census.md`): the real count went 147 to 143 of 211,
the three G0 Wake rows and `TestRemovalOffByDefaultAndTickNeverRemoves` moved with no port,
`TestWhereAndRemoveReturnBusyWhileTheRunLockIsHeld` did not (`WhereCtx` dereferences the nil Store before it
takes the run lock), and the combined gate passes only in the reduced form `RegistryNames` plus `FileFacts`
(4 moves, 2 per method). `SnapshotOf` and `HashCopy` fail the gate. Phase 1 still awaits the operator.

### Phase 1: the reduced G1+G2 port set (NOT APPROVED: awaits a separate operator decision after Phase 0 measures)

Only if the Phase 0 measurement passes the combined gate AND the operator approves.

Each port method is its own commit group with the store adapter, the fake and both halves of the
contract suite, then the rows it unblocks move in a separate commit, so a stop after any group leaves a
landed, consistent state. Order: `RegistryNames`, `SnapshotOf`, `FileFacts` (or `QuietFacts.Newest`
reuse, per the G1 overlap note), `VersionsOf`, `HashCopy`. A method whose measured rows do not clear
the combined gate is dropped and its rows stay real. The store adapter keeps today's one read
transaction per batch, and the integration test that pins it stays real.

### Phase 3: re-measure and record

Re-run the census and the timing, update the "Final results" section of the census, update the "Phase 6
amendment" paragraph of the original plan to point here, and record any further group the numbers
suggest. No new ports.

## Expected after-count of real-harness tests

Before: 147 real of 211 (the live census, 2026-12-22; the original plan's final census read 146 of
210). Moves do not change the total (a test moved is not duplicated), so the count after is the total
minus fake-world tests. The table below keeps the original arithmetic from 146, written before the
2026-12-12 relabel and the added test were counted; Phase 0 re-derives it from the live count, and
until then read each row as "147 minus the moves". With G0 now at 3 the expected row moves from 8 to
10 and the "about 23" below becomes about 21.

| outcome                               | G0  | G1+G2 | real after     |
| ------------------------------------- | --- | ----- | -------------- |
| worst case: the combined gate fails   | 0   | 0     | 146 - 0 = 146  |
| expected (G0 1, G1+G2 reduced form 7) | 1   | 7     | 146 - 8 = 138  |
| best case, every estimate holds       | 3   | 12    | 146 - 15 = 131 |

Expected after-count: 138 real of 210, range 131 to 146. The `real:no-port-read` class falls from 31 to
about 23 expected (31 - 8), the other classes (os-semantics, archive-content, durability, crash-reopen,
tagged tiers) are untouched, so the operator's "only a few tests" aspiration is NOT reached by this
plan. The rows dropped on purpose are G3 2, G4 1, G5 9 and the stay-real rows of G1 and G2 (3), 15 in
all. Assumption: the moves count is as estimated; Phase 0 and the gate measure it. The honest summary
for the approver is: this plan moves about 8 of 146 (5%), and may move none.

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

An independent reviewer (a fresh general-purpose subagent, read-only, given the repo root and this
plan) checked the row accounting, the arithmetic, and the reads and test subjects against the code. The
row accounting (31 rows once each) and the arithmetic held. Findings and resolutions:

| #   | severity | finding                                                                                                                  | resolution                                                                                                                                                                                          |
| --- | -------- | ------------------------------------------------------------------------------------------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1   | high     | `FileDirectory` has 3 methods today (`FilesOf`, `SessionsOfFile`, `AllFiles`), not 2; adding two breaks the cap of 4     | Corrected to 3; the plan now explicitly raises the cap to 5, with the fallback of moving `SnapshotOf` to `BlockerFacts` ("Port budget")                                                             |
| 2   | high     | Two of the three G1 rows use `quietRemovalWakeEnv`, which runs a due removal, so they need G2 and read a private counter | G1 no longer stands alone (1 move alone); G1 and G2 are gated as one program ("Combined gate")                                                                                                      |
| 3   | high     | `FileFacts` overlaps `QuietFacts.Newest`; the prefetch is only batching                                                  | G1 now tries `Newest` first and keeps `FileFacts` only for the bytes half                                                                                                                           |
| 4   | high     | G2 omitted `Where`'s `WithContext` and `fillVersions` raw SQL                                                            | Added `VersionsOf` (4th G2 method); rows needing it are named                                                                                                                                       |
| 5   | high     | G2 rows rest on real files, the real file system and the run file; 7 moves passed the gate of 6 by one                   | Plan now states each row needs a fake-world and fake file-system rewrite; G2 estimate lowered to 4 to 9 (point 6); gate recomputed per method count; honest expectation is a reduced form or a drop |
| 6   | medium   | G0 evidence thin, but counted at 3                                                                                       | Estimate lowered to a point of 1; only what Phase 0 proves is counted                                                                                                                               |
| 7   | medium   | Dangling "packet 2.0"                                                                                                    | Removed; the combined gate is evaluated in Phase 0                                                                                                                                                  |
| 8   | medium   | 34 versus 31 left open; "31 to about 18" weakened                                                                        | Phase 0 reconciles it; the claim now reads 31 to about 23 expected, with the stay-real and dropped rows named                                                                                       |
| 9   | small    | Best case 15 inconsistent with table; table title wrong                                                                  | After-count table rebuilt (worst 146, expected 138, best 131)                                                                                                                                       |

The reviewer did not run any test; the plan's estimates remain estimates until Phase 0 measures them.

## Approval

Phase 0 and Phase 3 are approved (see "Approval status" at the top) and are filed directly as work
items, not through `plan-decompose` (about 3 to 4 packets, below its useful floor). Phase 1 and later
phases await a separate operator approval, asked as a question once Phase 0 has measured; until that
answer no port is written.
