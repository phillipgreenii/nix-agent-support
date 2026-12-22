# Settle test census

Census of the tests of `internal/settle`: which tests build a real store, copier, parser or file
system, where each baseline test goes in the settle ports plan, and the measurement table every phase
appends a row to. Everything between the census markers below is generated; nobody hand-edits it. The
`## Measurements` section at the end is hand-appended, one row per phase or packet.

## Commands

Every command runs from `packages/pg-claude-code-recorder`.

**(a) The census command.** It rewrites only the generated section below (live counts, destination
breakdown, destination table) and leaves this header and the Measurements section as they are. A re-run
keeps each baseline row (destination and subject) as phase 0 wrote it: tests added later are not rows of
the table, and the live counts and the real count are recomputed.

```bash
go run ./scripts/settlecensus
```

Two runs give identical output (`go run ./scripts/settlecensus -stdout` prints the file without writing
it, so `diff <(go run ./scripts/settlecensus -stdout) docs/settle-test-census.md` is empty after a run).
The per-test subject judgement that rules 1, 3 and 4 need is the committed input
`scripts/settlecensus/subjects.tsv` (test name, then `real:<category>`, `stage-decision` or
`ledger-effects`).

**(b) The tag-only test-listing commands.** A tag set is counted as the tests only that tag adds: the
default list is subtracted from the `-tags T` list, so the five counts sum to the total and no test is
counted twice. Default (the unit tier):

```bash
go test -list '.*' ./internal/settle | rg '^Test' | sort
```

Tag-only, for each T in `integration`, `crashsweep`, `lockorder`, `soak` (bash):

```bash
T=integration
comm -13 <(go test -list '.*' ./internal/settle | rg '^Test' | sort) <(go test -list '.*' -tags "$T" ./internal/settle | rg '^Test' | sort)
```

```bash
T=crashsweep
comm -13 <(go test -list '.*' ./internal/settle | rg '^Test' | sort) <(go test -list '.*' -tags "$T" ./internal/settle | rg '^Test' | sort)
```

```bash
T=lockorder
comm -13 <(go test -list '.*' ./internal/settle | rg '^Test' | sort) <(go test -list '.*' -tags "$T" ./internal/settle | rg '^Test' | sort)
```

```bash
T=soak
comm -13 <(go test -list '.*' ./internal/settle | rg '^Test' | sort) <(go test -list '.*' -tags "$T" ./internal/settle | rg '^Test' | sort)
```

Append `| rg -c '^Test'` to a command for its count.

**(c) The mechanical purity test of rule 2.** The closure of a test is the body of the test function
plus the body of every function declared in package settle (test or non-test file) that a body in the
set calls, by name or as a method resolved by the type checker, followed transitively. A call to a
function declared outside package settle, a call through a function-typed value, and a call through an
interface adds nothing. The program type-checks package settle with the test files of one tag set and
prints each closure body (go/printer output of the body, no comments):

```bash
go run ./scripts/settlecensus -closure TestChangedAgainstTable
go run ./scripts/settlecensus -closure TestCrashSweep -tags crashsweep
```

Condition (a) is this rg over the printed closure (no hit means (a) holds; a token match, so `os.` does
not match `pos.`):

```bash
go run ./scripts/settlecensus -closure TestChangedAgainstTable | rg -P '(^|[^A-Za-z0-9_.])(os\.|fs\.|sql\.|store\.Open|store\.Store|copier\.|settletest\.|fsx\.|newEnv\b|newRemoveEnv\b)'
```

Condition (b) is applied by the program with `go/types` to every function in the closure (the receiver,
each parameter and each result): it fails when the type is, or contains through a pointer, slice,
array, map, channel, struct field or the parameters and results of a function type, a pointer to a type
declared in `internal/store`, `internal/settletest`, `internal/copier` or `internal/fsx`, or a pointer to
`Settler` or `Doctor`; or when it is an interface type other than `error` and `fmt.Stringer`. A value of
a struct type declared in `internal/store` is plain. The `*testing.T`, `*testing.B` and `testing.TB`
parameter of the test function itself is ignored. A test is pure when (a) and (b) both hold.

**(d) The rg that fills the subject column.** For a row whose destination is `moves to core table`, the
subject is `decideAfterCheck` when this rg matches the test's printed closure, otherwise `stage-edge`;
every other row has `-`:

```bash
go run ./scripts/settlecensus -closure TestHeldToLive | rg -P 'hold\(|settleLocked|settleBytes|settleClone|check_passed|(?i:regen)'
```

## Choices the census states

- **How a test is matched to the real helpers.** A test builds a real harness when its closure (the
  transitive set above, not only its own body) matches this rg over the printed closure, so a call to
  `newEnv`, `newRemoveEnv` or `store.Open` made by a helper counts:
  `(^|[^A-Za-z0-9_.])(newEnv\b|newRemoveEnv\b|store\.Open|copier\.New|parser\.New|settletest\.RealFactory)`. A test
  whose only file-system use is `t.TempDir()` or plain `os` calls does not count by that alone. The
  real count adds the tests of the real-OS-semantics group (`real:os-semantics` in the subjects file)
  that do not match it, such as the lsof cancellation test.
- **Destination rules.** First match wins, in the order of the plan: (1) `stays real` when the test
  builds a real harness (or is `real:os-semantics`) and its subject is a "What stays real" category
  (`real:` class, or any integration, crashsweep, lockorder or soak tagged test that builds a real
  harness); (2) `already pure` when it builds none of those and the purity test holds; (3) `moves to
core table` when its class is `stage-decision`; (4) `moves to fake` when its class is
  `ledger-effects`; otherwise `unclassified`, which MUST be zero.
- **Bucket of a multi-tag file.** A test is bucketed by its file: `default` when the file is part of the
  default build, otherwise the first tag of the order `integration`, `crashsweep`, `lockorder`, `soak`
  whose build includes the file (`clone_darwin_integration_test.go` is `integration && darwin` and
  counts as `integration`; `removal_helpers_test.go`, `integration || crashsweep`, holds no test).
- **Load-average command.** `uptime`, the first of the three load averages (1 minute), read immediately
  before each timed run.
- **Per-test sum.** The sum of the `(N.NNs)` figures that `go test -v -count=1 ./internal/settle` prints
  for each top-level test, over the same run's `PASS`/`FAIL` lines (`rg -o '^--- (PASS|FAIL): \S+ \(([0-9.]+)s\)'`),
  reported beside the package time of the `ok` line.
- **Measurement.** Wall time is `nice -n 10 go test -p 4 -count=1 ./internal/settle/...` from this
  directory, plain and with `-race`, one at a time in the background, with the shared build cache; the
  baseline is re-run back to back with a phase. The count is the primary measure; a wall-time change
  inside the load noise is reported as "no change shown".

<!-- prettier-ignore-start -->
<!-- census:begin (generated by scripts/settlecensus; do not hand-edit) -->

### Live counts (tag-only, from the closure analysis)

| tag set | tests |
| --- | --- |
| default | 148 |
| integration | 56 |
| crashsweep | 4 |
| lockorder | 2 |
| soak | 1 |
| total | 211 |

Real count (live, every test function): 143

### Destination breakdown (baseline rows)

| destination | rows |
| --- | --- |
| stays real | 79 |
| already pure | 32 |
| moves to core table | 13 |
| moves to fake | 66 |
| unclassified | 0 |

unclassified: 0

### Destination table

| file | test | build tag | destination | subject |
| --- | --- | --- | --- | --- |
| barrier_test.go | TestArchiveFlushFailureRefusesRemovalAsDurabilityBarrier | default | stays real | - |
| blocker_prefetch_test.go | TestPrefetchBlockerReadsIsOneTransactionAndMatchesPerCall | default | moves to fake | - |
| changed_against_test.go | TestChangedAgainstTable | default | already pure | - |
| changed_since_settle_test.go | TestChangedSinceSettleRefreshAndRemoveNeverCallAllGenerations | default | already pure | - |
| changed_since_settle_test.go | TestChangedSinceSettleSnapshotFilesReadNoGeneration | default | moves to fake | - |
| changed_since_settle_test.go | TestChangedSinceSettleStoreErrorOrderingDifference | default | moves to fake | - |
| check_pure_test.go | TestAppendOriginalFailure | default | already pure | - |
| check_pure_test.go | TestHeldHasNewWrites | default | already pure | - |
| check_pure_test.go | TestHeldRecheckNotDue | default | already pure | - |
| check_pure_test.go | TestParseBehindFailure | default | already pure | - |
| check_pure_test.go | TestQuietAgeReached | default | already pure | - |
| check_pure_test.go | TestSnapshotFailure | default | already pure | - |
| check_pure_test.go | TestTornFactStale | default | already pure | - |
| check_pure_test.go | TestTornTailVerdict | default | already pure | - |
| clone_darwin_integration_test.go | TestRealClonefileSettleRestoresSharedBlocks | integration | stays real | - |
| counts_test.go | TestReconcileDetectsAndHealsDriftedCounts | default | moves to fake | - |
| counts_test.go | TestReconcileMetersARescuedSession | default | moves to fake | - |
| counts_test.go | TestRemovedSessionsWithNoFilesAreCountedFromStageRows | default | moves to fake | - |
| counts_test.go | TestWakeKeepsTheStageGaugesCurrent | default | moves to fake | - |
| crashpoints_test.go | TestCrashAtEveryRemovalPointConverges | crashsweep | stays real | - |
| crashpoints_test.go | TestExtractCrashPointsConverge | crashsweep | stays real | - |
| crashsweep_test.go | TestCrashSweep | crashsweep | stays real | - |
| decide_stage_test.go | TestDecideStageTable | default | already pure | - |
| dirty_test.go | TestConcurrentDirtyCallsAreSafe | default | moves to fake | - |
| dirty_test.go | TestDirtyDropsAFileThatBelongsToNoConversation | default | moves to fake | - |
| dirty_test.go | TestDirtyOnAKnownFileAddsExactlyItsSessionWithoutAStoreQuery | default | moves to fake | - |
| dirty_test.go | TestDirtyOnAnUnknownFileRebuildsOnceThenResolves | default | moves to fake | - |
| dirty_test.go | TestFileSessionFollowsAFileThatMovesBetweenConversations | default | moves to fake | - |
| dirty_test.go | TestLiveChangedIsRememberedOnceAndSignals | default | moves to fake | - |
| dirty_test.go | TestTakeDirtyRebuildCountsItsRunLockWait | default | moves to fake | - |
| dirty_test.go | TestTenDirtyCallsForOneSessionLeaveOneEntry | default | moves to fake | - |
| doctor_cycle_test.go | TestCycleDueAt | default | already pure | - |
| doctor_cycle_test.go | TestJournalDueOnlyEveryJournalEvery | default | already pure | - |
| doctor_deps_test.go | TestDoctorRollingCycleFromNarrowDependencies | default | moves to fake | - |
| doctor_deps_test.go | TestDoctorRunsFromNarrowDependencies | default | moves to fake | - |
| doctor_lastseen_test.go | TestDoctorReadsLastSeenWithoutRacingTick | default | moves to fake | - |
| doctor_missing_test.go | TestMissingBytesRepairable | default | already pure | - |
| doctor_missing_test.go | TestSourceMatchesManifest | default | already pure | - |
| doctor_rolling_test.go | TestBytesPerSliceZeroKeepsTheSynchronousPath | default | moves to fake | - |
| doctor_rolling_test.go | TestRollingCycleReplaysTheJournalOnlyEveryJournalEvery | default | moves to fake | - |
| doctor_rolling_test.go | TestRollingCycleStampsTheJournalWhenOnlyOrphanRecordsDiffer | default | moves to fake | - |
| doctor_rolling_test.go | TestRollingIdleSliceRunsTheIdleStepOncePerSlice | default | moves to fake | - |
| doctor_rolling_test.go | TestRollingRequeuesOnceThenDrops | default | already pure | - |
| doctor_test.go | TestDoctorCleanWritesResultFileAndGauges | default | moves to fake | - |
| doctor_test.go | TestDoctorSeesAJournalThatDisagreesWithTheIndex | default | stays real | - |
| due_test.go | TestDueHeapDuplicatesCollapse | default | already pure | - |
| due_test.go | TestDueHeapEmpty | default | already pure | - |
| due_test.go | TestDueHeapKindsAreIndependent | default | already pure | - |
| due_test.go | TestDueHeapOrdering | default | already pure | - |
| due_test.go | TestDueHeapPopAllDueLeavesRest | default | already pure | - |
| due_test.go | TestDueHeapPopBoundaryInclusive | default | already pure | - |
| due_test.go | TestDueHeapReplaceOnPush | default | already pure | - |
| groups_incremental_test.go | TestGroupsIncrementalEqualsFullRebuildAcrossChanges | default | moves to fake | - |
| groups_incremental_test.go | TestGroupsRebuildsFullyWhenTheTrackerReportsFull | default | moves to fake | - |
| groups_incremental_test.go | TestOnlyGroupsFullReadsAllFilesAndPaths | default | already pure | - |
| groups_tick_soak_test.go | TestSoakGroupsTickReadsOnlyWhatChanged | soak | stays real | - |
| hash_alloc_test.go | TestHashReaderReusesItsBuffer | default | already pure | - |
| lastseen_append_test.go | TestAppendFileLastCopyDecidesIdleWithoutSnapshotsOrTombstones | default | moves to fake | - |
| lastseen_batch_test.go | TestLastSeenBatchedEqualsPerFileComputation | default | moves to fake | - |
| lastseen_batch_test.go | TestLastSeenSkipsLiveAndUnchangedConversations | default | moves to fake | - |
| lastseen_batch_test.go | TestNewestBatchesUncachedFiles | default | moves to fake | - |
| lockorder_test.go | TestLockOrderDirtyAndLiveChangedTakeNoRunLock | lockorder | stays real | - |
| lockorder_test.go | TestLockOrderRunThenCopierAndNoStall | lockorder | stays real | - |
| model_sequence_test.go | TestModelSequence | crashsweep | stays real | - |
| oracle_integration_test.go | TestEventLoopMatchesTheFullScan | integration | stays real | - |
| oracle_integration_test.go | TestEventLoopMatchesTheFullScanOnSeededScripts | integration | stays real | - |
| quarantine_gauge_cache_test.go | TestGaugeQuarantineDirsWalksRarelyAndAfterARemoval | default | stays real | - |
| removal_caps_test.go | TestRemovalCap | default | already pure | - |
| removal_due_test.go | TestRemovalDueBoundaries | default | already pure | - |
| removal_due_test.go | TestRemoveOfNothingStillRecordsARun | default | moves to fake | - |
| removal_gauge_approx_test.go | TestRemoveRefusesWhatTheApproximateGaugeCountsAsReady | default | moves to fake | - |
| removal_gauge_wake_test.go | TestQuarantineRestoreRefreshesTheRemovalGaugesOnTheNextWake | default | moves to fake | - |
| removal_gauge_wake_test.go | TestRemovalGaugesRefreshOnTheFiveMinuteTimer | default | moves to fake | - |
| removal_gauge_wake_test.go | TestRemovalRefreshesTheGaugesOnceAndMatchesTheScan | default | moves to fake | - |
| removal_gauge_wake_test.go | TestWakesWithoutARemovalEventDoNotRefreshTheRemovalGauges | default | moves to fake | - |
| remove_hash_gate_test.go | TestRemovalIgnoresTheBadLineRateAndTheArchiveReparsesIdentically | default | stays real | - |
| remove_hash_gate_test.go | TestRemovalStillRefusesAHashMismatch | default | moves to fake | - |
| remove_test.go | TestCloneModeRemovalWritesAndVerifiesTheArchiveFromTheClone | default | moves to fake | - |
| remove_test.go | TestCrashAfterQuarantineWithANewProcessRestores | default | stays real | - |
| remove_test.go | TestDryRunReportsSkipsWithCountsByReason | default | moves to fake | - |
| remove_test.go | TestDryRunWorksWhileDisabledAndChangesNothing | default | moves to fake | - |
| remove_test.go | TestExdevRefusesRemovalAndLeavesTheFileUntouched | default | stays real | - |
| remove_test.go | TestFileCreatedAtTheOriginalPathIsNeverOverwritten | default | stays real | - |
| remove_test.go | TestHardLinkedFileIsSkippedAndTheOtherLinkUntouched | default | stays real | - |
| remove_test.go | TestHeldListsStableColumnsAndRemedy | default | moves to fake | - |
| remove_test.go | TestHolderFoundRestoresTheFile | default | stays real | - |
| remove_test.go | TestLiveProcessBlocksRemoval | default | moves to fake | - |
| remove_test.go | TestNewWritesAfterPendingReturnToQuiet | default | moves to core table | decideAfterCheck |
| remove_test.go | TestOrphanInTheQuarantineIsLoggedAndKept | default | stays real | - |
| remove_test.go | TestQuarantineWriteThroughAHeldDescriptorRestores | default | stays real | - |
| remove_test.go | TestQuarantinedFileCreatesNoPathRecordOrRename | default | moves to fake | - |
| remove_test.go | TestRegistryNamingTheSessionBlocksRemoval | default | moves to fake | - |
| remove_test.go | TestRemovalKeepsTheDocumentedOrderAndTheBytes | default | moves to fake | - |
| remove_test.go | TestRemovalOffByDefaultAndTickNeverRemoves | default | moves to fake | - |
| remove_test.go | TestRemovalThirtyDayBoundaryBothSides | default | moves to core table | decideAfterCheck |
| remove_test.go | TestRemovedStaysRemovedAcrossTheNextEvaluate | default | moves to core table | decideAfterCheck |
| remove_test.go | TestWhereBlockedByAndClear | default | moves to fake | - |
| remove_test.go | TestWriteBetweenRehashAndUnlinkIsACountedRace | default | stays real | - |
| remove_test.go | TestWriteThroughAHardLinkMadeAfterTheRenameIsDetected | default | stays real | - |
| remove_unrecorded_test.go | TestRemovalIgnoresAStaleRecordedScratchpadFileThatChanged | default | moves to fake | - |
| remove_unrecorded_test.go | TestRemovalLeavesAnUnrecordedScratchpadFileAndItsDirectory | default | moves to fake | - |
| runlock_ctx_test.go | TestWhereAndRemoveReturnBusyWhileTheRunLockIsHeld | default | moves to fake | - |
| runlock_yield_test.go | TestSlowRunLockWaitNamesTheHolder | default | moves to fake | - |
| runlock_yield_test.go | TestYieldRunOnlyForQueuedCallersAfterTheSlice | default | moves to fake | - |
| schedule_test.go | TestScheduleDecision | default | already pure | - |
| sessionref_test.go | TestSettleReadsThroughSessionRefEqualTheTextSessionPath | default | moves to fake | - |
| sessionref_test.go | TestSettleSessionRefQueryPlansSearchTheSessionRefIndex | default | stays real | - |
| settle_test.go | TestByteSettleBoundaryAndIdenticalReads | default | stays real | - |
| settle_test.go | TestCloneFullHashCatchesSameSizeSameTailEdit | default | moves to core table | decideAfterCheck |
| settle_test.go | TestCloneModeReclonesAndKeepsCopy | default | stays real | - |
| settle_test.go | TestCloneModeSettleReportsPrivateSizeBeforeAndAfter | default | moves to fake | - |
| settle_test.go | TestCloneWriteBetweenCheckAndCloneDiscards | default | moves to core table | decideAfterCheck |
| settle_test.go | TestGauges | default | moves to fake | - |
| settle_test.go | TestHeldRecheckIntervalAndRelease | default | moves to core table | decideAfterCheck |
| settle_test.go | TestHeldToLive | default | moves to core table | decideAfterCheck |
| settle_test.go | TestLeftoverTemporaryArchiveIsRemoved | default | moves to fake | - |
| settle_test.go | TestLiveProcessBlocks | default | moves to core table | decideAfterCheck |
| settle_test.go | TestLowSpaceDoesNotSettleEarlyAndNeverRemoves | default | moves to core table | decideAfterCheck |
| settle_test.go | TestLowSpaceDoesNotSettleEarlyInEventMode | default | moves to core table | decideAfterCheck |
| settle_test.go | TestNewWritesReturnToQuietAndTailIsAnotherSegment | default | moves to core table | decideAfterCheck |
| settle_test.go | TestOnDemandRecheck | default | moves to core table | decideAfterCheck |
| settle_test.go | TestRegistryVersionsGoIntoTheSessionArchive | default | moves to fake | - |
| settle_test.go | TestSafetyDefaultsDeleteNothingInClaudeDir | default | moves to fake | - |
| settle_test.go | TestSessionOf | default | already pure | - |
| settle_test.go | TestSettleOrderOnTheRecordingWrapper | default | moves to fake | - |
| settle_test.go | TestTickRecordsPhaseDurations | default | moves to fake | - |
| settle_test.go | TestUnparsedFileHolds | default | moves to core table | decideAfterCheck |
| shutdown_test.go | TestDoctorTickStopsWhenContextDone | default | moves to fake | - |
| shutdown_test.go | TestRemoveStopsBetweenCandidatesWhenContextDone | default | moves to fake | - |
| shutdown_test.go | TestTickStopsBetweenConversationsWhenContextDone | default | moves to fake | - |
| shutdown_test.go | TestWakeStopsBeforeEvaluatingWhenContextDone | default | moves to fake | - |
| slow_integration_test.go | TestBacklogFactsMatchPerFileReaders | integration | stays real | - |
| slow_integration_test.go | TestChangedSinceSettleEquivalentToTheAllGenerationsOracle | integration | stays real | - |
| slow_integration_test.go | TestChangedSinceSettleWorkIsBoundedByTheConversation | integration | stays real | - |
| slow_integration_test.go | TestCheckClausesFailOnTheirOwn | integration | stays real | - |
| slow_integration_test.go | TestCrashBetweenArchiveFlushAndPendingRecordRemovesNothing | integration | stays real | - |
| slow_integration_test.go | TestCrashPointsConverge | integration | stays real | - |
| slow_integration_test.go | TestDoctorAndExtractAcceptALegacyManifestWithAShortStoredGeneration | integration | stays real | - |
| slow_integration_test.go | TestDoctorDoesNotRestoreAnOutOfScopeFile | integration | stays real | - |
| slow_integration_test.go | TestDoctorFindsACorruptCopyAndStartsANewGeneration | integration | stays real | - |
| slow_integration_test.go | TestDoctorFindsAnArchiveThatDisagreesWithItsManifest | integration | stays real | - |
| slow_integration_test.go | TestDoctorIgnoresACommitInFlight | integration | stays real | - |
| slow_integration_test.go | TestDoctorReportsAnUnrecoverableMissingCopyAsANonCriticalNotice | integration | stays real | - |
| slow_integration_test.go | TestDoctorRestoresAMissingSnapshotCopyFromAMatchingSource | integration | stays real | - |
| slow_integration_test.go | TestDoctorRunRefreshesTheRemovalGaugesOnTheNextWake | integration | stays real | - |
| slow_integration_test.go | TestDoctorRunTakesOverAnOpenCycleAndTheRollingTickStandsDown | integration | stays real | - |
| slow_integration_test.go | TestDryRunRemoveYieldsRunLockInSlices | integration | stays real | - |
| slow_integration_test.go | TestEveryFileStateWriteFeedsTheDirtySet | integration | stays real | - |
| slow_integration_test.go | TestExtractRefusals | integration | stays real | - |
| slow_integration_test.go | TestExtractResetsTheQuietAge | integration | stays real | - |
| slow_integration_test.go | TestExtractRestoresByteExactAndRegistersSoTheCopierAttaches | integration | stays real | - |
| slow_integration_test.go | TestExtractRestoresSubFilesAndSnapshotFiles | integration | stays real | - |
| slow_integration_test.go | TestExtractToDirectoryNeverTouchesTheClaudeDirectory | integration | stays real | - |
| slow_integration_test.go | TestLastCountsAreThePublishedGaugeFigures | integration | stays real | - |
| slow_integration_test.go | TestLastSeenStatementCountIsConstant | integration | stays real | - |
| slow_integration_test.go | TestLsofHoldersStopsStuckLsofOnCancel | integration | stays real | - |
| slow_integration_test.go | TestMaxPerRunAndMaxPerHour | integration | stays real | - |
| slow_integration_test.go | TestPollWakeWithNoDirtyWorkReadsNothing | integration | stays real | - |
| slow_integration_test.go | TestRegistryQueryPlansStartFromTheSessionIndex | integration | stays real | - |
| slow_integration_test.go | TestRemovalDueGaugesAndLastRun | integration | stays real | - |
| slow_integration_test.go | TestRemovalGaugeRefreshStatementCountIsConstant | integration | stays real | - |
| slow_integration_test.go | TestRemovalGaugesUpdateAfterARemovalDespiteTheCache | integration | stays real | - |
| slow_integration_test.go | TestRemovalSucceedsWhileAReaderPinsTheWAL | integration | stays real | - |
| slow_integration_test.go | TestRemovedToQuietWhenAPathReappears | integration | stays real | - |
| slow_integration_test.go | TestRollingArchiveHashingUsesTheSameBudget | integration | stays real | - |
| slow_integration_test.go | TestRollingCopyReclaimedUnderTheSliceIsSkippedGone | integration | stays real | - |
| slow_integration_test.go | TestRollingCursorKeepsTheFindingsAcrossARestart | integration | stays real | - |
| slow_integration_test.go | TestRollingCycleChecksEachFileOnceAndSurvivesARestart | integration | stays real | - |
| slow_integration_test.go | TestRollingDoctorEqualsTheSynchronousOracle | integration | stays real | - |
| slow_integration_test.go | TestRollingDropsAFindingWhenTheGenerationChangesBeforeTheRecheck | integration | stays real | - |
| slow_integration_test.go | TestRollingNewCycleStartsWhenTheLastIsOlderThanIntervalMinusExpected | integration | stays real | - |
| slow_integration_test.go | TestRollingProjectionAndGauges | integration | stays real | - |
| slow_integration_test.go | TestRollingRepairsACorruptCopyWithANewGeneration | integration | stays real | - |
| slow_integration_test.go | TestRollingSliceIsDeferredWhileTheCopierIsBehind | integration | stays real | - |
| slow_integration_test.go | TestRollingSliceReleasesTheCopierLockBetweenFiles | integration | stays real | - |
| slow_integration_test.go | TestSettleHashesEachFileOnce | integration | stays real | - |
| slow_integration_test.go | TestSettleManifestRecordsTheStoredSizeOfASnapshotWhoseRowRecordsMore | integration | stays real | - |
| slow_integration_test.go | TestSettledPrefilterMatchesPerStatementEvaluation | integration | stays real | - |
| slow_integration_test.go | TestSettledPrefilterStatementCountIsConstant | integration | stays real | - |
| slow_integration_test.go | TestSettledPrefilterUsesOneReadTransaction | integration | stays real | - |
| slow_integration_test.go | TestTickReturnsStats | integration | stays real | - |
| slow_integration_test.go | TestTickTimesTheRemovalPassAndRemoveDoesNot | integration | stays real | - |
| slow_integration_test.go | TestTornTail | integration | stays real | - |
| timer_test.go | TestTickWithRemovalOffNeverCallsTheTimer | default | moves to fake | - |
| wake_integration_test.go | TestWakeCostDoesNotDependOnTheNumberOfSettledConversations | integration | stays real | - |
| wake_phases_test.go | TestWakeReportsRunLockWaitInPhases | default | moves to fake | - |
| wake_test.go | TestWakeReasonsAreCountedByTheirOwnTrigger | default | moves to fake | - |
| wakework_test.go | TestLiveDiffSessions | default | already pure | - |
| wakework_test.go | TestNotLiveSessions | default | already pure | - |
| wakework_test.go | TestWakeReasons | default | already pure | - |

<!-- census:end -->
<!-- prettier-ignore-end -->

## Measurements

| phase or packet                     | total                                                                | unit tier | real_before | real_after | moved | added_real | added_other | contract_real | contract_fake | plain time                                    | -race time                                     | load average at start                                                                       |
| ----------------------------------- | -------------------------------------------------------------------- | --------- | ----------- | ---------- | ----- | ---------- | ----------- | ------------- | ------------- | --------------------------------------------- | ---------------------------------------------- | ------------------------------------------------------------------------------------------- |
| 0 baseline                          | 190 (default 127, integration 56, crashsweep 4, lockorder 2, soak 1) | 127       | 158         | 158        | 0     | 0          | 0           | -             | -             | 10.14 s (per-test sum 10.03 s)                | 58.25 s (per-test sum 56.97 s)                 | 30.03 (plain), 30.12 (-race)                                                                |
| 1a stage-edge                       | 190 (default 127, integration 56, crashsweep 4, lockorder 2, soak 1) | 127       | 158         | 158        | 0     | 0          | 0           | -             | -             | 9.67 s                                        | 39.47 s                                        | 18.23 (plain), 17.27 (-race)                                                                |
| 1b decideAfterCheck                 | 191 (default 128, integration 56, crashsweep 4, lockorder 2, soak 1) | 128       | 158         | 158        | 0     | 0          | 1           | -             | -             | 6.52 s                                        | 33.56 s                                        | 19.78 (plain), 19.78 (-race)                                                                |
| 2a ports and store adapters         | 191 (default 128, integration 56, crashsweep 4, lockorder 2, soak 1) | 128       | 158         | 158        | 0     | 0          | 0           | -             | -             | 13.70 s                                       | 106.63 s                                       | 13.55 (plain), 12.82 (-race)                                                                |
| 2b contract suites, Seeder          | 193 (default 130, integration 56, crashsweep 4, lockorder 2, soak 1) | 130       | 158         | 160        | 0     | 2          | 0           | 10            | -             | 11.35 s (baseline 10.29 s)                    | 93.54 s (baseline 66.07 s)                     | 35.84 (plain), 32.62 (-race); baseline 49.65, 45.66                                         |
| 3 fake world, effect log            | 196 (default 133, integration 56, crashsweep 4, lockorder 2, soak 1) | 133       | 160         | 160        | 0     | 0          | 3           | 11            | 11            | 20.64 s (baseline not re-run)                 | 147.16 s (baseline not re-run)                 | 60.24 (plain), 54.77 (-race)                                                                |
| 4a QuietFacts, evaluate shell       | 197 (default 134, integration 56, crashsweep 4, lockorder 2, soak 1) | 134       | 160         | 161        | 0     | 1          | 1           | 11            | 11            | 55.08 s (settle package; baseline not re-run) | 236.26 s (settle package; baseline not re-run) | about 82 (84.71 at the end of the runs; plain and -race ran at the same time as other jobs) |
| 4b-i effect adapters, check, hold   | 199 (default 136, integration 56, crashsweep 4, lockorder 2, soak 1) | 136       | 161         | 161        | 0     | 0          | 2           | -             | -             | 9.23 s (settle package; baseline not re-run)  | 26.22 s (settle package; baseline not re-run)  | about 64 at the start of the -race run (plain run not recorded)                             |
| 4b-ii WriteArchive, settle shell    | 205 (default 142, integration 56, crashsweep 4, lockorder 2, soak 1) | 142       | 161         | 168        | 0     | 2          | 0           | -             | -             | 28.08 s (settle package; baseline not re-run) | 76.42 s (settle package; baseline not re-run)  | about 120 (host load named in the dispatch; not sampled at the start of the runs)           |
| 4c removal, extract on ports        | 205 (default 142, integration 56, crashsweep 4, lockorder 2, soak 1) | 142       | 168         | 168        | 0     | 0          | 0           | -             | -             | 10.50 s (settle package; baseline not re-run) | not run                                        | 38.56 at the start of the plain run                                                         |
| 4d Store optional, Tick on ports    | 207 (default 144, integration 56, crashsweep 4, lockorder 2, soak 1) | 144       | 168         | 167        | 2     | 0          | 1           | 13            | 13            | 19.32 s (settle package; baseline not re-run) | 80.71 s (settle package; baseline not re-run)  | 46.67 at the start of the -race run (plain run not sampled)                                 |
| 5a settle group                     | 207 (default 144, integration 56, crashsweep 4, lockorder 2, soak 1) | 144       | 167         | 162        | 5     | 0          | 0           | -             | -             | 12.28 s (settle package; baseline not re-run) | 78.85 s (settle package; baseline not re-run)  | 17.03 (plain), 18.02 (-race)                                                                |
| 5b remove group                     | 207 (default 144, integration 56, crashsweep 4, lockorder 2, soak 1) | 144       | 162         | 161        | 1     | 0          | 0           | -             | -             | 16.90 s (settle package; baseline not re-run) | 63.15 s (settle package; baseline not re-run)  | 17.77 (plain), 18.49 (-race)                                                                |
| 5c removal-due, gauge, counts group | 207 (default 144, integration 56, crashsweep 4, lockorder 2, soak 1) | 144       | 161         | 160        | 1     | 0          | 0           | -             | -             | 10.27 s (settle package; baseline not re-run) | 34.31 s (settle package; baseline not re-run)  | 15.57 (plain), 14.74 (-race)                                                                |
| 5d wake, run-lock, shutdown group   | 207 (default 144, integration 56, crashsweep 4, lockorder 2, soak 1) | 144       | 160         | 157        | 3     | 0          | 0           | -             | -             | 12.13 s (settle package; baseline not re-run) | 39.54 s (settle package; baseline not re-run)  | 23.12 (plain), 26.66 (-race)                                                                |
| 5e dirty, groups, prefetch group    | 207 (default 144, integration 56, crashsweep 4, lockorder 2, soak 1) | 144       | 157         | 149        | 8     | 0          | 0           | -             | -             | 5.65 s (settle package; baseline not re-run)  | 22.77 s (settle package; baseline not re-run)  | 7.81 (plain), 7.45 (-race)                                                                  |
| 5f doctor, last-seen group          | 207 (default 144, integration 56, crashsweep 4, lockorder 2, soak 1) | 144       | 149         | 149        | 0     | 0          | 0           | -             | -             | 10.31 s (settle package; baseline not re-run) | 26.85 s (settle package; baseline not re-run)  | 5.88 (plain), 6.11 (-race)                                                                  |
| 6 final census and timing           | 207 (default 144, integration 56, crashsweep 4, lockorder 2, soak 1) | 144       | 149         | 149        | 0     | 0          | 0           | -             | -             | 5.81 s (settle package; baseline not re-run)  | 22.37 s (settle package; baseline not re-run)  | 6.75 (plain), 7.19 (-race)                                                                  |

6 outcome and CopyReader decision: the census command left the file unchanged, so the live counts are the 5f
counts (real 149 = 149 - 0 + 0; total 207, default 144; destination breakdown of the 190 baseline rows: stays real 79,
already pure 32, moves to core table 13, moves to fake 66, unclassified 0). No test or production file changed in this
packet. The real count of 149 is above the design's target of at most 25 real tests, so a plan amendment of that target is
needed: 66 of the 149 are rows the census subjects file labels as real subjects, of which 34 are `real:no-port-read`
(reads the store directly, with no port serving it), and the remainder are the "What stays real" categories (os-semantics,
archive-content, durability, crash-reopen, sql-path-compare, claude-dir-snapshot, thin end-to-end) plus the integration,
crashsweep, lockorder and soak tagged tests. The settle package ran 5.81 s plain and 22.37 s with `-race`, one run at a
time, each at a 1-minute load average near 7 (the load was low). Against the historical phase 0 times (10.14 s and
58.25 s) that is 0.57 and 0.38, but the phase 0 code was not re-run back to back (no baseline tree was rebuilt in this
packet), so the wall-time ratio is context only and is reported as "no change shown" for this packet; the count is the
primary measure. Decision: a `CopyReader` port for `check`, `extract` and `hashCopy` is NOT worth adding. Reasons from the
numbers: the settle package already runs in under 6 s plain and 23 s under `-race`; the tests still real are held there by
direct store reads (34 `no-port-read` rows) and real-system content, none of which a copier read port would move; and a
port would serve only the copier-reading paths, which the census does not show as a remaining cost. Revisit only if a later
census shows real tests whose only reason to stay real is a copier read.

5f outcome of the 12 rows: none moved, all twelve reclassified to stays real and counted unmoved (moved 0), so
real_after 149 = 149 - 0 + 0 equals the live census; no test was added or deleted. Reasons: the doctor takes a
`*store.Store` in `DoctorDeps` and reads the store directly (the doctor is out of scope, and no port serves it), which
covers TestDoctorRunsFromNarrowDependencies, TestDoctorRollingCycleFromNarrowDependencies,
TestDoctorReadsLastSeenWithoutRacingTick, TestDoctorCleanWritesResultFileAndGauges, TestBytesPerSliceZeroKeepsTheSynchronousPath,
TestRollingCycleReplaysTheJournalOnlyEveryJournalEvery, TestRollingCycleStampsTheJournalWhenOnlyOrphanRecordsDiffer and
TestRollingIdleSliceRunsTheIdleStepOncePerSlice (all real:no-port-read). The last-seen prefetch and the per-file fallback
read the store through `LastSeenByFile` (the prefetch returns early with no Store), with no port read, so
TestAppendFileLastCopyDecidesIdleWithoutSnapshotsOrTombstones and TestLastSeenSkipsLiveAndUnchangedConversations are
real:no-port-read; TestLastSeenBatchedEqualsPerFileComputation compares the batched read to the per-file SQL oracle and
TestNewestBatchesUncachedFiles counts the real statements issued (both real:sql-path-compare). Because nothing moved, no test
file was touched and no in-package test was moved to the external package. Times are the settle package of the unit gate, each
run alone; the baseline was not re-run back to back (no test or production change, so the run is its own baseline): no change
shown.

Wake store guard follow-up: Wake now skips refreshRemovalGaugesIfDue when the Settler has no Store, as Tick does,
so a Wake over a fake world no longer panics. The three 5c/5d rows that were reclassified only for that panic moved
to the external settle_test package over the fake world (TestWakeKeepsTheStageGaugesCurrent,
TestReconcileDetectsAndHealsDriftedCounts, TestRemovedSessionsWithNoFilesAreCountedFromStageRows; the drift test
reaches the kept counts through the test-only AddKeptCount and KeptCounts wrappers), and one fake test pins the
guard (TestWakeWithNoStoreSkipsTheRemovalGaugeRefresh). Live census: real 149 - 3 = 146, default 144 + 1 = 145. The
other Wake-based rows still need the removal pass or the removal-gauge refresh and stay real.

5e outcome of the 11 rows: eight moved, three reclassified to stays real (real:no-port-read) and counted unmoved. Moved:
the eight dirty_test.go tests (TestDirtyOnAKnownFileAddsExactlyItsSessionWithoutAStoreQuery, TestDirtyOnAnUnknownFileRebuildsOnceThenResolves,
TestDirtyDropsAFileThatBelongsToNoConversation, TestTenDirtyCallsForOneSessionLeaveOneEntry, TestConcurrentDirtyCallsAreSafe,
TestFileSessionFollowsAFileThatMovesBetweenConversations, TestLiveChangedIsRememberedOnceAndSignals and
TestTakeDirtyRebuildCountsItsRunLockWait), now in the external settle_test package over the fake world with no Store; the
store query counter became a count of FileDirectory.AllFiles reads, and the rename uses a new FakeWorld.RenamePath seeding aid
(not a port method). Reclassified, with the reason: TestGroupsIncrementalEqualsFullRebuildAcrossChanges and
TestGroupsRebuildsFullyWhenTheTrackerReportsFull exercise the store's FileTracker and the incremental store read, which a
fake world with no Store does not have (every fake call rebuilds in full); TestPrefetchBlockerReadsIsOneTransactionAndMatchesPerCall
counts real read transactions of prefetchBlockerReads, which reads the store directly. real_after 149 = 157 - 8 + 0 equals the
live census. Times are the settle package of the unit gate, each run alone; the baseline was not re-run back to back, so
the times show no change.

5d outcome of the 9 rows: three moved, six reclassified to stays real (real:no-port-read) and counted unmoved. Moved:
TestSlowRunLockWaitNamesTheHolder and TestYieldRunOnlyForQueuedCallersAfterTheSlice (the run lock and the yield need no
ledger read; the unexported lock, yield and waiter members are reached through test-only wrappers in export_test.go),
and TestTickStopsBetweenConversationsWhenContextDone (a Tick over the fake world with a cancelled and a live Config.Ctx,
one fake world each), all now in the external settle_test package with no Store. Reclassified, with the reason: the
first Wake over a fake world panics on the nil Store (refreshRemovalGaugesIfDue and backlogFacts read the store with no
guard), and Where, Remove and the doctor read the store directly. TestWakeReasonsAreCountedByTheirOwnTrigger,
TestWakeReportsRunLockWaitInPhases and TestWakeStopsBeforeEvaluatingWhenContextDone call Wake;
TestWhereAndRemoveReturnBusyWhileTheRunLockIsHeld calls Where and Remove; TestRemoveStopsBetweenCandidatesWhenContextDone
calls Remove and the removal pass; TestDoctorTickStopsWhenContextDone runs the doctor over a real store.
real_after 157 = 160 - 3 + 0 equals the live census. Times are the settle package of the unit gate, each run alone; the
baseline was not re-run back to back, so the times show no change.

5c outcome of the 10 rows: one moved, nine reclassified to stays real (real:no-port-read) and counted unmoved.
Moved: TestReconcileMetersARescuedSession (the reconciliation reads stage rows and counts through the ports; now in
the external settle_test package over the fake world, event mode, no Store). Reclassified, with the reason: the
Wake pass refreshes the removal gauges through a direct store read (refreshRemovalGaugesIfDue and backlogFacts,
with no guard for a missing Store, so the first Wake over a fake world panics on the nil Store), and Remove, the
removal pass and restoreOne read the store or the real file system directly. TestWakeKeepsTheStageGaugesCurrent,
TestReconcileDetectsAndHealsDriftedCounts and TestRemovedSessionsWithNoFilesAreCountedFromStageRows call Wake;
TestRemoveOfNothingStillRecordsARun and TestRemoveRefusesWhatTheApproximateGaugeCountsAsReady call Remove;
TestQuarantineRestoreRefreshesTheRemovalGaugesOnTheNextWake, TestRemovalGaugesRefreshOnTheFiveMinuteTimer,
TestRemovalRefreshesTheGaugesOnceAndMatchesTheScan and TestWakesWithoutARemovalEventDoNotRefreshTheRemovalGauges
need the removal pass or the removal-gauge refresh. real_after 160 = 161 - 1 + 0 equals the live census. Times are
the settle package of the unit gate, each run alone; the baseline was not re-run back to back, so the times show
no change.

5b outcome of the 13 rows: one moved, twelve reclassified to stays real and counted unmoved. Moved:
TestHeldListsStableColumnsAndRemedy (Held reads the stage rows through the StageBook alone; now in the external
settle_test package over the fake world). Reclassified, with the reason: Remove, the dry run and Where read the
store directly (the registry-names query, the latest snapshot, the archive pointer, the segment directory have no
port, and the removal pass of Tick is skipped with no Store), so a fake world cannot run them without hiding a store
behind a helper. no-port-read: TestRemovalStillRefusesAHashMismatch, TestDryRunReportsSkipsWithCountsByReason,
TestLiveProcessBlocksRemoval, TestRegistryNamingTheSessionBlocksRemoval,
TestRemovalOffByDefaultAndTickNeverRemoves, TestWhereBlockedByAndClear. archive-content:
TestCloneModeRemovalWritesAndVerifiesTheArchiveFromTheClone, TestRemovalKeepsTheDocumentedOrderAndTheBytes.
claude-dir-snapshot: TestDryRunWorksWhileDisabledAndChangesNothing. os-semantics:
TestQuarantinedFileCreatesNoPathRecordOrRename, TestRemovalLeavesAnUnrecordedScratchpadFileAndItsDirectory,
TestRemovalIgnoresAStaleRecordedScratchpadFileThatChanged. real_after 161 = 162 - 1 + 0 equals the live census.
Times are the settle package of the unit gate, each run alone; the baseline was not re-run back to back, so the
times show no change.

5a count note: real_before is the previous row's real_after (167) and the live census after the change reads
real 162 = 167 - 5 + 0, so there is no drift. Moved 5 of the 11 rows of the group: the two
changed-since-settle tests (TestChangedSinceSettleStoreErrorOrderingDifference and
TestChangedSinceSettleSnapshotFilesReadNoGeneration), TestGauges, TestTickRecordsPhaseDurations and
TestTickWithRemovalOffNeverCallsTheTimer, now in the external settle_test package over the fake world with no
Store. Six rows are reclassified to stays real and counted unmoved: TestSettleReadsThroughSessionRefEqualTheTextSessionPath
(real:sql-path-compare, compares two real SQL paths), TestCloneModeSettleReportsPrivateSizeBeforeAndAfter,
TestRegistryVersionsGoIntoTheSessionArchive and TestSettleOrderOnTheRecordingWrapper (real:archive-content,
each observes what the real archive writer wrote), TestLeftoverTemporaryArchiveIsRemoved (real:crash-reopen,
a reopen and Recover over a real segment directory) and TestSafetyDefaultsDeleteNothingInClaudeDir
(real:claude-dir-snapshot: it compares a snapshot of a real Claude directory, and a fake file system showed no
removal even with removal on, so a fake version would prove nothing). Wall times are inside the load noise:
no change shown (the baseline was not re-run back to back).

4d count note: real_before is the previous row's real_after (168), but the live census of this packet's
starting tree already read real 169 and default 143: a later fix commit added one real unit-tier test
(`remove_stop_test.go`) after the 4c row. The packet converts TestSettleShellOrder_Bytes and
TestSettleShellOrder_Clone to pure fakes (moved 2) and adds one fake test, TestTickWithNoStoreReadsTheFakeLedger
(added_other 1, added_real 0); the live census after the change is real 167 = 169 - 2, so real_after is the
live figure and real_before - moved + added_real (166) does not equal it only because of that earlier drift.
contract_real and contract_fake are 13 each: the two new AllFiles cases join the 11 of the 3 row.

4b-ii count note: real_before is the previous row's real_after (161), but the live census of this
packet's starting tree (HEAD before the change, run with -stdout) already read default 140, total 203
and a real count of 166, so the previous rows were stale by 4 unit-tier tests and 5 real tests before this
packet added anything. The packet adds the two order tests (TestSettleShellOrder_Bytes and
TestSettleShellOrder_Clone, both added_real, the clone one also checking the discarded exit in a second
Settler); the live census after the change is real 168 = 166 + 2, so real_after is the live figure and
real_before + added_real (163) does not equal it only because of that earlier drift.

4a batch-read decision: the settled prefilter is the only place that reads ledger data in one read
transaction (wake and the counts already read per call), and an integration test pins it to exactly one
transaction. It therefore reads Stages, AllSettled and CopyOffsets through a StageBook bound to that one read
transaction (the transaction count stays 1, the statement count stays 3), so no per-call version was built, no
band was measured, and no 17th StageBook method (SettledAndOffsets) was added.

## Final results

Measured after every phase and the remainder docket landed, from the committed tree, on a loaded host
(1-minute load average about 36 to 38 at the start of each run; the figures are therefore pessimistic).

| measure                                                                                   | before (phase 0 baseline)            | after      | change                                                                                            |
| ----------------------------------------------------------------------------------------- | ------------------------------------ | ---------- | ------------------------------------------------------------------------------------------------- |
| settle tests that build a real store, copier or parser (live census, every test function) | 158 of 190                           | 146 of 210 | 158 - 146 = 12 fewer real; 210 - 190 = 20 more tests, of which 20 - 12 = 8 new tests are not real |
| unit tier (default tag) tests                                                             | 127                                  | 147        | +20                                                                                               |
| plain `go test`, settle package                                                           | 10.14 s (the earlier spike: 18.62 s) | 10.197 s   | no change shown                                                                                   |
| `go test -race`, settle package                                                           | 58.25 s (the earlier spike: 64.74 s) | 40.283 s   | 40.283 / 58.25 = 0.69                                                                             |

Commands: the count is `go run ./scripts/settlecensus` (real count line); the times are
`nice -n 10 go test -p 4 -count=1 ./internal/settle/...` and the same with `-race`, one run at a time.

The 12 fewer real tests are far from the plan's original target of a few real tests. The remaining 146
are the categories justified in the plan (real OS semantics, archive content, durability and
crash-reopen, tagged integration, crashsweep, lockorder and soak tests, and 34 `real:no-port-read`
tests that read the store directly with no port to serve the read). Moving the `no-port-read` rows would
need a `CopyReader` and further read ports, which the phase 6 decision declined; that is a separate
follow-up the operator would commission.

Update 2026-12-22: that follow-up is `docs/superpowers/plans/2026-12-18-settle-read-ports.md`. Its Phase 0
and Phase 3 ran (Phase 1 is not approved): the live census now reads 143 of 211 real, 158 - 143 = 15
fewer than the phase 0 baseline, the settle package takes 6.598 s plain and 23.691 s with `-race`, and
the `no-port-read` rows number 24. See "Read-ports Phase 0" and "Read-ports Phase 3" below.

Characterization and crash injection: no crash or characterization test file was edited by this
measurement. The unit tier passes plain and with `-race`, and the crash suite passes:
`go test -tags crashsweep -run 'TestCrashSweep|TestModelSequence|TestExtractCrashPointsConverge|TestCrashAtEveryRemovalPointConverges' ./internal/settle/`
printed `ok` (209.777 s).

## Read-ports Phase 0 (2026-12-22)

Phase 0 of `docs/superpowers/plans/2026-12-18-settle-read-ports.md` (repo root `docs/`): reconcile, probe
and move what needs no port. No port method was added and no production file changed.

### Census before and after

| measure                                            | before (re-run 2026-12-22)  | after Phase 0 | change                                                     |
| -------------------------------------------------- | --------------------------- | ------------- | ---------------------------------------------------------- |
| settle tests that build a real store (live census) | 147 of 211                  | 143 of 211    | 147 - 143 = 4 fewer real                                   |
| `real:no-port-read` rows in `subjects.tsv`         | 31 (the older text said 34) | 24            | 31 - 24 = 7: 4 moved to the fake, 3 relabelled (G3 and G4) |
| `real:sql-path-compare` rows in `subjects.tsv`     | 3                           | 6             | 3 + 3 = 6                                                  |

The 31 against 34: the 2026-12-12 change that guarded `Wake` against a nil Store relabelled three rows and
the census text was not regenerated; the committed file held 31 before this phase.

### The 31 rows by group (re-derived from `subjects.tsv` before Phase 0)

| group | rows | which                                                                                                                                                                                                                                                                                         | outcome of Phase 0                                                                                            |
| ----- | ---- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------- |
| G0    | 3    | `TestWakeReasonsAreCountedByTheirOwnTrigger`, `TestWakeReportsRunLockWaitInPhases`, `TestWakeStopsBeforeEvaluatingWhenContextDone`                                                                                                                                                            | all 3 passed over the fake with no port and moved, one commit each                                            |
| G1    | 5    | `TestLastSeenSkipsLiveAndUnchangedConversations`, `TestAppendFileLastCopyDecidesIdleWithoutSnapshotsOrTombstones`, `TestQuarantineRestoreRefreshesTheRemovalGaugesOnTheNextWake`, `TestRemovalGaugesRefreshOnTheFiveMinuteTimer`, `TestWakesWithoutARemovalEventDoNotRefreshTheRemovalGauges` | see the seam table                                                                                            |
| G2    | 11   | the ten candidates and `TestRemoveStopsBetweenCandidatesWhenContextDone` (stays real)                                                                                                                                                                                                         | `TestRemovalOffByDefaultAndTickNeverRemoves` passed with no port and moved; the other nine see the seam table |
| G3    | 2    | `TestGroupsIncrementalEqualsFullRebuildAcrossChanges`, `TestGroupsRebuildsFullyWhenTheTrackerReportsFull`                                                                                                                                                                                     | relabelled `real:sql-path-compare`                                                                            |
| G4    | 1    | `TestPrefetchBlockerReadsIsOneTransactionAndMatchesPerCall`                                                                                                                                                                                                                                   | relabelled `real:sql-path-compare`                                                                            |
| G5    | 9    | the doctor rows                                                                                                                                                                                                                                                                               | unchanged, dropped by the plan                                                                                |

3 + 5 + 11 + 2 + 1 + 9 = 31.

### Seams each G1 and G2 candidate reaches

Seam key. R: `RegistryNames`. F: `FileFacts` (last-seen time and stored bytes). S: `SnapshotOf`. V:
`VersionsOf`. H: `HashCopy`. C: the direct `s.cfg.Copier` calls in `remove.go` (`WithLock`,
`ReadOriginalPath`, `NewGenerationLocked`). A: the `flushArchive` segment-directory fsync. O: real original
files (`lstat`, `hashFile`, `Chtimes`, the quarantine rename). W: the nil-Store dereference at the top of
`WhereCtx`, which is a production change and not a port. D: `s.st.Dir()` and `SegDir`, plain path values
that a Config field could carry.

How it was measured: the Settler was built over the fake world with no Store and the call each row makes
(`Remove`, `Where`, `Tick`, `Wake`) was run; the first nil dereference names the first seam. The probe test
was throwaway and is not committed. Seams past the first were read from `remove.go`, `where.go`,
`settle.go` and `wake.go`, because a nil dereference stops the run at the first one. The column "how" says
which.

| row                                                                  | reaches                            | how                                                                                                                                                                                  | movable with the reduced set                                        |
| -------------------------------------------------------------------- | ---------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------------- |
| `TestRemovalOffByDefaultAndTickNeverRemoves` (G2)                    | none                               | measured: no panic over the fake                                                                                                                                                     | moved in Phase 0                                                    |
| `TestDryRunReportsSkipsWithCountsByReason` (G2)                      | R                                  | measured: first panic in `registryNames` under `blockers`                                                                                                                            | yes with R                                                          |
| `TestLiveProcessBlocksRemoval` (G2)                                  | R, F (last-seen half)              | measured: first panic in `prefetchBlockerReads`, which reads both in one transaction                                                                                                 | yes with R and F                                                    |
| `TestRemoveRefusesWhatTheApproximateGaugeCountsAsReady` (G2)         | R, F                               | read: `refreshRemovalGauges` (`backlogFacts`) then `Remove` with prefetch; the quiet age comes from `QuietFacts` over the fake, so no real `Chtimes` is needed                       | yes with R and F                                                    |
| `TestLastSeenSkipsLiveAndUnchangedConversations` (G1)                | F (last-seen half)                 | read: `prefetchLastSeen` returns at once with no Store; asserts the private `seen` map                                                                                               | yes with F or a change to the early return                          |
| `TestRegistryNamingTheSessionBlocksRemoval` (G2)                     | R, V, W, D                         | read: `Where` then `fillVersions`; `Where` panics first (measured)                                                                                                                   | only with R, V and the W guard                                      |
| `TestWhereBlockedByAndClear` (G2)                                    | R, V, W, D                         | read, same path; measured: `Where` panics at `where.go` before the lock                                                                                                              | only with R, V and the W guard                                      |
| `TestWhereAndRemoveReturnBusyWhileTheRunLockIsHeld` (G2)             | W (Where half); none (Remove half) | measured: `RemoveCtx` returns the busy error over the fake, `WhereCtx` panics before it takes the lock                                                                               | needs the W guard; stays real in Phase 0                            |
| `TestRemoveOfNothingStillRecordsARun` (G2)                           | D                                  | read: `recordRemovalRun` writes the run file under `s.st.Dir()`                                                                                                                      | no port method; needs a Config directory value, a production change |
| `TestRemovalStillRefusesAHashMismatch` (G2)                          | R, F, H, C, O                      | read: `check` hashes the copy (H), `listFiles` reads the original path through the copier (C) and hashes the real original (O)                                                       | no                                                                  |
| `TestRemovalRefreshesTheGaugesOnceAndMatchesTheScan` (G2)            | R, F, H, C, A, O                   | read: a due removal runs inside the wake, including the quarantine rename (O) and the archive flush (A)                                                                              | no                                                                  |
| `TestRemovalGaugesRefreshOnTheFiveMinuteTimer` (G1)                  | R, F, H, C, A, O                   | read: `quietRemovalWakeEnv` runs a due removal; also, with no Store `Wake` never refreshes the gauges (`wake.go`), so the test's own premise (a refresh at the reconciliation) fails | no                                                                  |
| `TestWakesWithoutARemovalEventDoNotRefreshTheRemovalGauges` (G1)     | R, F, H, C, A, O                   | read: same fixture as the row above                                                                                                                                                  | no                                                                  |
| `TestAppendFileLastCopyDecidesIdleWithoutSnapshotsOrTombstones` (G1) | none (SQL column)                  | plan: subject is `files.last_copy_ns`                                                                                                                                                | stays real                                                          |
| `TestQuarantineRestoreRefreshesTheRemovalGaugesOnTheNextWake` (G1)   | O                                  | plan: drives `restoreOne`, a real rename                                                                                                                                             | stays real                                                          |
| `TestRemoveStopsBetweenCandidatesWhenContextDone` (G2)               | O, C, A                            | plan: removes a real original and asserts it remains                                                                                                                                 | stays real                                                          |

Per seam, over the 12 candidates still real (the 13 candidates less the one that moved; the busy row is
counted at W):

| seam | rows that reach it | rows movable once it exists                                   | verdict                                                                                                                       |
| ---- | ------------------ | ------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------- |
| R    | 9                  | 3 with F (DryRun, Live, Approx); 5 with V and the W guard too | KEEP                                                                                                                          |
| F    | 7                  | 3 (Live, Approx, LastSeen)                                    | KEEP (needs new fake state: the fake holds no last-seen or stored-bytes data)                                                 |
| V    | 2                  | 2, and only with the W guard                                  | CONDITIONAL on the W guard, which is a production change                                                                      |
| S    | 0                  | 0                                                             | DROP: no row reaches it. Every candidate's files are append-mode transcripts; `SnapshotOf` serves only snapshot-mode files    |
| H    | 4                  | 0                                                             | DROP: every row that reaches it also needs C, A and real originals, so a `HashCopy` moves nothing                             |
| C, A | 4                  | 0 without both                                                | DROP: a copier-lock seam unblocks no row alone, and an archive-flush seam would model a durability step, which rule 2 forbids |

### Combined gate verdict

Gate (the plan): at least 2 moves per method added, at least 3 moves, no method that mirrors the store's
surface or models durability.

| method set                   | methods | moves (rows)                                                                           | moves per method | verdict                                                                                             |
| ---------------------------- | ------- | -------------------------------------------------------------------------------------- | ---------------- | --------------------------------------------------------------------------------------------------- |
| all five (plan worst case)   | 5       | 6 (the 4 below and the 2 Where rows), not the 12 the plan hoped for                    | 6 / 5 = 1.2      | FAILS (needs 10)                                                                                    |
| R + F                        | 2       | 4: DryRun, Live, Approx, LastSeen                                                      | 4 / 2 = 2.0      | PASSES, exactly at the bar                                                                          |
| R + F + V (with the W guard) | 3       | 6: the 4 above, Registry, Where                                                        | 6 / 3 = 2.0      | passes only if the operator also approves the W production change (a nil-Store guard in `WhereCtx`) |
| R alone                      | 1       | 1: DryRun (Live and Approx need F, because the prefetch reads both in one transaction) | 1                | FAILS gate (b), at least 3 moves                                                                    |

Chosen method set, as a recommendation for the operator's separate Phase 1 decision (Phase 1 is NOT
approved and nothing here starts it): `RegistryNames` and `FileFacts` on the fake, 4 moves. `VersionsOf`
only together with the `WhereCtx` guard. `SnapshotOf`, `HashCopy` and the copier and archive-flush seams
are dropped, and the 4 removal-running rows (`TestRemovalStillRefusesAHashMismatch`,
`TestRemovalRefreshesTheGaugesOnceAndMatchesTheScan`, `TestRemovalGaugesRefreshOnTheFiveMinuteTimer`,
`TestWakesWithoutARemovalEventDoNotRefreshTheRemovalGauges`) stay real with the reason that they execute a
real removal. Four of the 143 real tests would move with two methods, a 4 / 143 = 2.8 percent change in the
real count; whether that is worth two ports is the operator's call.

Caveats: the "how" column marks what was measured and what was read; the read rows were not run over a
complete fake fixture, so Phase 1's first packet MUST re-measure each before a method is written (the plan's
gate rule already requires it). `TestRemoveOfNothingStillRecordsARun` needs no method but a directory value
in `Config`, a production change outside this phase.

## Read-ports Phase 3 (2026-12-22)

Phase 3 of `docs/superpowers/plans/2026-12-18-settle-read-ports.md` (repo root `docs/`): re-measure and
record. No port method was added and no production or test file changed in this phase; Phase 1 is not
approved.

### Final results after the read-ports plan

Census re-run with `go run ./scripts/settlecensus` (the command left the file unchanged, so it was
already current), timings with `nice -n 10 go test -p 4 -count=1 ./internal/settle/...` plain and with
`-race`, one run at a time, at a 1-minute load average of 9.03 (plain) and 8.16 (`-race`).

| measure                                            | before the read-ports plan (2026-12-22 re-run) | after Phase 0 and 3 | change                                               |
| -------------------------------------------------- | ---------------------------------------------- | ------------------- | ---------------------------------------------------- |
| settle tests that build a real store (live census) | 147 of 211                                     | 143 of 211          | 147 - 143 = 4 fewer real                             |
| from the original phase 0 baseline                 | 158 of 190                                     | 143 of 211          | 158 - 143 = 15 fewer real; 211 - 190 = 21 more tests |
| unit tier (default tag) tests                      | 147                                            | 148                 | +1 (the earlier Final results row read 147)          |
| `real:no-port-read` rows in `subjects.tsv`         | 31                                             | 24                  | 31 - 24 = 7: 4 moved, 3 relabelled                   |
| plain `go test`, settle package                    | 10.197 s (earlier Final results)               | 6.598 s             | 6.598 / 10.197 = 0.65, inside the load noise         |
| `go test -race`, settle package                    | 40.283 s (earlier Final results)               | 23.691 s            | 23.691 / 40.283 = 0.59, inside the load noise        |

Both runs passed (`ok`), as did `internal/settle/settletest`. The earlier times were taken at a load
average near 36 to 38, so the ratios are context only: the count is the primary measure and the wall-time
change is reported as "no change shown". The 143 is still far from the original target of a few real tests.

### Further groups the numbers suggest

None beyond what Phase 0 recorded. The 24 remaining `real:no-port-read` rows are: the G1 and G2 rows that
need `RegistryNames` and `FileFacts` (4 moves, exactly at the 2-per-method bar; the operator's separate
Phase 1 decision); the two Where rows that also need `VersionsOf` and a production guard in `WhereCtx`;
the four removal-running rows that execute a real removal and stay real; and the doctor rows (G5, dropped:
below 1 move per method). Phase 1 stays unapproved; the choice between the reduced set (4 of 143 real
tests, 2.8 percent) and stopping here is the operator's.
