# Settle behind consumer-side ports and fakes, so only a few tests need the real harness

Status: approved by the operator, Phillip, 2026-12-04 ("approve"). Package:
`packages/pg-claude-code-recorder/internal/settle`. Follows
`docs/superpowers/plans/2026-11-10-settle-split.md` and the rule in
`docs/adr/0123-recorder-settle-is-split-into-components-behind-consumer-side-interfaces-and-proven-by-crash-injection.md`
(a fake store MUST pass a contract suite that is also run against the real store). Citations were
re-checked against the code on 2026-12-05. One step is already in the code: the pure `decideStage`
(phase 1, first half, see "Phase 1"). Nothing else in this plan is implemented yet.

## Why

The operator ruled on 2026-11-13 (Phillip, verbatim): "2) max extraction. i would expect that only a
few tests must remain which require a real harness and those should only be there to verify that the
real system behaves as we expect. the business logic should be contained such that most of the
interactions can be done via mocks/fakes."

Today `Settler` holds a concrete `*store.Store` and a concrete `*copier.Copier` (`Config.Store`,
`Config.Copier`). Reading the non-test sources of the package as they are now:

- the settle, remove, extract, wake, where, dirty and counts code call about 35 distinct `Store`
  members (`Stage`, `Stages`, `SettledOf`, `Generation`, `Generations`, `CopyOffsets`, `OpenPointer`,
  `CopyPath`, `CommitCtx`, `CommitFullCtx`, `ReadTxCtx`, `Read` (raw SQL), `Reader`, `TornTailOf` and
  more; counted from the non-test sources with `rg`, so phase 0 re-counts it) and 8 `Copier` methods (`WithLock`, `CloneMode`, `ReadOriginalPath`, `NewGenerationLocked`,
  `ReclaimLocked`, `ReplaceCopyLocked`, `ClonePolicy`, `SetOnFileChange`);
- every durable write goes through one wide commit (`CommitCtx` for a journal write, `CommitFullCtx`
  for a full flush) of a `*store.Rec` whose `Rec.T` discriminates the meaning (stage clear, held, settled, removed), so a test cannot assert the intent, only the row;
- the stage machine's transition table is already pure: `decideStage` in `decide_stage.go` (with
  `TestDecideStageTable`) reads facts through closures and `Settler.evaluate` is its shell, and the
  predicates `quietAgeReached`, `heldHasNewWrites` and `heldRecheckNotDue` live in `check_pure.go`.
  What is not pure and has no table test is the second half: `settleLocked` and `hold` interleave
  reads, decisions and commits (failures mean hold, regeneration means a new generation, a passing
  held row clears, else settle), and nothing returns a decision value for them;
- the package has 190 `Test` functions in 56 test files across all build tags (measured: a count of
  `func Test` over `*_test.go`), of which 127 are in the default build (`go test -list '.*'`, the
  unit tier) and 63 sit behind tags: `integration` 56 (52 in `slow_integration_test.go`, 2 in
  `oracle_integration_test.go`, 1 in `wake_integration_test.go`, 1 in
  `clone_darwin_integration_test.go`), `crashsweep` 4, `lockorder` 2, `soak` 1. An earlier hand count
  of about 147 real-harness tests (about 130 also running `invariants.Check` at cleanup) was taken
  against a 179-test state, before the slowest tests moved behind the `integration` tag, the test
  environments restored a prebuilt store template and skipped the invariants check for a store that
  never committed; it is stale. Phase 0 below measures the real-harness count with a mechanical
  method, because "builds a real store" MUST be reproducible before it is used as a baseline. The
  wall times quoted by the previous plan (18.6 s plain and 64.7 s with `-race`, on a quiet host)
  predate those moves and are historical context only.

The goal is that business logic (the transition table, ordering of effects, which reads are needed
when) is tested against plain values and fakes in milliseconds, and the real store, copier and file
system are exercised only where their own semantics are the thing under test.

## Goals

- The transition decisions of the stage machine MUST be pure functions, `decideStage` (done) and
  `decideAfterCheck`, each with a table test and no store, copier or clock.
- `Settler` MUST depend on small consumer-side ports declared in package `settle`, not on
  `*store.Store` or `*copier.Copier` for the decisions and effects listed below. The concrete types
  stay as the production adapters and the daemon wiring stays unchanged.
- Every fake MUST pass the contract suite that also runs against the real store (ADR 0123).
- The number of settle tests that need a real store, copier or parser MUST fall from the baseline to
  the short list in "What stays real", and that number MUST be reported per phase.
- Behavior MUST NOT change: the write order of byte and clone mode, `Recover` under the run lock, the
  removal order, lock order (run lock, then copier lock), the six `Hooks`, and the 15 distinct `faults.At`
  points (16 call sites; `settle.after-commit` is used by both settle modes) all stay as the previous
  plan lists them.

## Patterns

Ports and Adapters, declared consumer-side as `settle.Parser` and `settle.FreeSpace` already are;
Functional Core with an Imperative Shell (`decideStage` is the core; `Settler.evaluate` becomes the
shell that gathers facts, calls the core and performs the returned effect); Interface Segregation
(four small ports, not one mirror of the store); a Test Double (a hand-written in-memory Fake plus a
recording Spy, the effect log) admitted only through a Contract Test, which is ADR 0123's rule;
Lazy Evaluation of facts (a fact is a function, so a branch that does not need it never pays for it).

## Design

### Where the ports sit

```mermaid
flowchart LR
    subgraph settle ["package settle (consumer)"]
        Shell["Settler.evaluate: shell"]
        Core["decideStage(facts): pure core, exists"]
        Shell -->|"facts (lazy)"| Core
        Core -->|"stageDecision"| Shell
    end
    Shell -->|reads and intent writes| SB["StageBook"]
    Shell -->|reads| FD["FileDirectory"]
    Shell -->|lazy reads| QF["QuietFacts"]
    Shell -->|effects| EP["ArchiveWriter / CopyRemover"]
    SB -.->|adapter| Store["store.Store"]
    FD -.->|adapter| Store
    QF -.->|adapter| Copier["copier.Copier + Store"]
    EP -.->|adapter| Copier
    SB -.->|test double| Fake["in-memory fake + effect log"]
    FD -.-> Fake
    QF -.-> Fake
    EP -.-> Fake
    Contract["one contract suite"] -->|runs against| Store
    Contract -->|runs against| Fake
```

Each port is declared in a new non-test file in `internal/settle` (`ports.go`), so the consumer owns
the shape. The adapters (`ports_store.go`) are thin forwarding types over `*store.Store` and
`*copier.Copier`. Ports return plain values (structs, slices, bools), never a `ReadTx` closure, a
`*sql.Rows`, a `*store.Pointer` or a store handle: a port that hands out a handle forces the fake to
implement the store's lifetime rules.

### The ports

The signatures below are the design to approve; names MAY be adjusted in review but the size limits
in "Risks" MUST hold.

```go
// StageBook is the stage and settle ledger: what stage a session is in and what was settled.
type StageBook interface {
	// Reads (8). A read takes no ctx, as the store's Reader reads take none today; the
	// store adapter wraps the Reader and the fake has nothing to cancel.
	Stage(session string) (StageRow, bool, error)
	Stages(stages ...string) ([]StageRow, error)
	SettledOf(session string) (SettledRow, bool, error)
	AllSettled() (map[string]SettledRow, error)
	CopyOffsets() (map[FileGen]int64, error)
	Generation(file int64, gen int) (GenRow, error) // ErrNotFound (settle's own sentinel) when absent
	TornTailOf(file int64, gen int) (TornRow, bool, error)
	ArchivedTo(file int64, gen int) (int64, error) // end of the archived range of one generation, 0 when none

	// Intent-level writes (8). Every write takes the request ctx (the adapter passes it to
	// store.CommitCtx or store.CommitFullCtx). The durability class is fixed per method, as the call
	// sites fix it today, and only the two methods whose call sites use both classes take a
	// Durability argument: ClearStage (journal in evaluate, full after an extract) and
	// CommitRemovalPending (journal or full by call site). CommitHeld and both torn-tail commits are
	// always journal; CommitExtracting, CommitSettled and CommitRemoved are always full.
	ClearStage(ctx context.Context, session, reason string, at time.Time, d Durability) error
	CommitHeld(ctx context.Context, session string, since time.Time, reason string, failures []Failure) error // journal
	CommitExtracting(ctx context.Context, session string, at time.Time, plan []byte) error                    // full
	CommitRemovalPending(ctx context.Context, session string, at time.Time, pending []byte, d Durability) error
	CommitSettled(ctx context.Context, s SettledCommit) error // full flush: manifest, ranges, method
	CommitRemoved(ctx context.Context, r RemovedCommit) error // full flush: pending list plus the path-close records, atomically
	CommitTornReset(ctx context.Context, file int64, gen int, at time.Time) error                // journal
	CommitTornFact(ctx context.Context, file int64, gen int, from, to int64, at time.Time) error // journal
}

// FileDirectory answers "what files does this session have, where, in which mode".
type FileDirectory interface {
	FilesOf(session string) ([]FileRow, error) // id, current path, mode, current generation, last size
	SessionsOfFile(file int64) ([]string, error)
}

// QuietFacts are the facts about quietness, each read on demand.
type QuietFacts interface {
	// Newest is the original's mtime, else the last time the recorder saw the file change.
	// Two adapters exist: one reading the per-tick seen cache under the run lock (settle), one
	// reading through the store without it (doctor), as lastSeen and lastSeenFromStore do today. The store read batches the files the cache lacks into one read transaction (lastSeenBatchFromStore); the port keeps that batch.
	Newest(ctx context.Context, files []FileRow) time.Time
	OriginalSize(f FileRow) (int64, bool)
	TailMatches(f FileRow, copyOffset int64) bool
}

// ArchiveWriter and CopyRemover are the effect port: the file-system side effects only.
// Both are the *Locked operations: the SHELL owns Copier.WithLock; adapters never take it.
type ArchiveWriter interface {
	// WriteArchive writes and verifies the archive segment (byte mode) or the temporary clone
	// (clone mode) and returns what the commit needs. It does NOT commit and does NOT delete.
	// In clone mode it does NOT write the clone manifest file (WriteCloneManifest does, after
	// ReplaceCopy). A clone settle that discards (see SettledCommit.Discarded) returns no error.
	WriteArchive(ctx context.Context, c ConvFiles, mode SettleMode) (SettledCommit, error)
	NewGeneration(f FileRow, reason string) error // copier.NewGenerationLocked, from the original's path
	// ReplaceCopy is copier.ReplaceCopyLocked, clone mode only: it swaps the temporary clone that
	// WriteArchive returned in SettledCommit.Clones for the preserved copy of the generation.
	ReplaceCopy(f FileRow, gen int, tmp string) error
	// WriteCloneManifest writes the manifest file of a clone settle (the writeManifestFile step
	// that today follows the copy replacements). It is clone mode only, takes the SettledCommit
	// that WriteArchive returned (its Session and Manifest), and is called after every ReplaceCopy
	// and before CommitSettled, so the order stays today's. Byte mode writes its manifest inside
	// WriteArchive and never calls it.
	WriteCloneManifest(ctx context.Context, sc SettledCommit) error
}
type CopyRemover interface {
	// RemoveCopies is copier.ReclaimLocked per covered generation, in the given order, and
	// idempotent: it removes the copy file of a generation whose committed bytes are all archived
	// and the stored bytes of an archived snapshot version. There is NO mode argument: the mode
	// does not change the operation. Byte settle calls it after CommitSettled; clone settle never
	// calls it (it replaces the copy through ReplaceCopy); removal and extract reclaim nothing.
	RemoveCopies(ctx context.Context, covered []FileGen) error
}
```

The value types are plain structs in `ports.go`, owned by `settle`, and defined in "The value
types" below. `SettleMode` (`Bytes` or `Clone`) and `Durability` (`Journal` or `Full`) are string
or int enums in the same file. This is
the full method list: `StageBook` has 16 methods, and each is named by a current call site in
`evaluate`, `hold`, `settleBytes`, `settleClone`, `check`, `Remove`, `Extract` or `Wake`. The
`restore_conflict` hold in removal is a `CommitHeld`.

The shell derives `covered` from data it already holds, never from a mode: after a byte settle it
is the `FileGen` of each `RangeRec` in the committed `SettledCommit.Ranges`, in range order, with
duplicates kept and no dedupe (today's `reclaim` calls `ReclaimLocked` once per range, and a
generation with several ranges is reclaimed once per range; `ReclaimLocked` is idempotent, so the
adapter repeats it harmlessly and the byte-settle `covered=` Detail lists a pair once per range); the
shell drops a `FileGen` whose file is not among the conversation's files before the call, as
`reclaim` skips it today. The `settle.partial-delete` fault point fires inside the real
`RemoveCopies` adapter's loop, right after the first element of `covered` has been reclaimed (the
shell does not fire it, because `RemoveCopies` is one port call and the point must leave the later
copies undeleted, as `reclaim` does after `i == 0` today); the fake never fires it. Removal and
extract reclaim nothing (escalation triage, 2026-12-11): the only other reclaim is the `Recover`
crash-recovery loop that reads `AllRanges`, which is not ported in this plan. `StageBook` stays at
16 methods and every limit in "Risks" is unchanged.

### The value types

Derived from the store row types and the current call sites; fields not listed here are not part
of the port. Times are `time.Time` at the port (the adapter converts from and to the store's
nanosecond integers). A type is added to `ports.go` in phase 2, except where noted.

```go
type FileGen struct { File int64; Gen int } // key of a generation; the map key of CopyOffsets

type FileRow struct { // from store.File; Source and Mode as the store spells them
	ID       int64
	Source   string
	Mode     string // "append", "snapshot" or "link"
	CurGen   int    // generation of an append file, latest version of a snapshot file
	LastSize int64
	Link     string
	State    string // "ok", "copy_mismatch" or "deleted"
	Paths    []string // current paths (store CurrentPaths)
}

type StageRow struct { // from store.StageRow
	Session string
	Stage   string // "settled", "held", "extracting", "removal_pending" or "removed" (the store's constants)
	Reason  string
	Since   time.Time
	Detail  string // the failures' JSON for a held row, the plan or pending bytes for the others
}

type SettledRow struct { // from store.Settled
	Session  string
	Seq      int
	At       time.Time
	Method   string // "bytes" or "clone"
	Manifest []byte
}

type GenRow struct { // from store.Generation
	File        int64
	Gen         int
	Method      string
	Reason      string
	Start       time.Time
	CopyOffset  int64
	ParseOffset int64
	TailHash    uint64
	TailLen     int
}

type TornRow struct { // from store.TornTail
	File, Off, Len int64
	Gen            int
	At             time.Time
}

type Failure struct { // exists in settle.go today and is reused unchanged: the port does not copy it
	File   int64  `json:"file"`
	Path   string `json:"path"`
	Reason string `json:"reason"`
	Detail string `json:"detail,omitempty"`
}

type ConvFiles struct { // from the unexported conv: the session's files and the paths relative to the Claude directory
	Session string
	Files   []FileRow
	Rel     map[int64]string // file id to relative path
}

type SettledCommit struct { // what CommitSettled writes and WriteArchive returns
	Session  string
	At       time.Time
	Method   string          // "bytes" or "clone"
	Manifest []byte          // the marshalled store.Manifest
	Ranges   []RangeRec      // archived ranges (File, Gen, From, To, Seg); empty in clone mode
	Clones   map[FileGen]string // clone mode: temporary clone path per generation, input of ReplaceCopy; never persisted
	Discarded bool // clone mode: WriteArchive discarded the settle at one of its three no-error exits; never persisted
}

type RemovedCommit struct { // what CommitRemoved writes: one atomic full flush
	Session    string
	At         time.Time
	Plan       []byte      // the removal plan JSON, the Val of the "removed" stage row
	PathCloses []PathClose // one per current path of each removed file, as Remove builds them
}

type PathClose struct{ File int64; Path string }
```

`RangeRec` is the existing `store.RangeRec` shape (File, Gen, From, To, Seg), copied as a `settle`
value so the port does not import the store. The file fields of
`FileRow` that the store carries and the settle code does not read (`Dev`, `Ino`, `Birth`,
`FirstHash`, `FirstSeen`, `DeletedNS`) are not ported.

Decisions that the design settles:

- `StageBook` is the only port that persists decisions. Its writes are intent-named (`CommitHeld`,
  `CommitSettled`, `CommitRemoved`, `ClearStage`) so a test asserts "held, with reason X, since T",
  not "a `Rec` with `T == TStage` and `State == "held"`". The adapter owns the `store.Rec` encoding,
  including `At: since` for an unchanged hold and the `Val` JSON of the failures, exactly as `hold`
  builds it today.
- Context and durability are decided as the code does today: reads take no `ctx`; every write takes
  the request `ctx`; `Durability` is an argument only of `ClearStage` and `CommitRemovalPending`.
- `ClearStage` MUST be idempotent: clearing a session with no row is a no-op that returns nil. This is
  a contract-suite case. Its `reason` is not persisted by the real store (the stage row is deleted),
  so the contract cannot read it back; it is carried so the shell's `setReason` and the effect log see
  it. `Durability` is an argument because the same clear is journal-only in `evaluate` and a full
  flush after an extract (`CommitRemovalPending` likewise, by call site in removal).
- `FileDirectory` exposes `FileRow` as a small value type owned by `settle` (not `store.File`), so a
  test builds a file in one literal. The adapter converts from `store.File`.
- `QuietFacts` is the only lazy-read port: `Newest` is called only on the branches that need it
  (see below), and `TailMatches` only when sizes agree and a tail exists, as `appendOriginalFailure`
  already takes a function for that reason.
- The effect port is split in two (`ArchiveWriter`, `CopyRemover`) so the removal path, which never
  archives, does not depend on archive writing. Lock ownership stays where it is today: the shell
  (`evaluate`, `Remove`, `Extract`) calls `Copier.WithLock`, and `settleLocked`, `settleBytes` and
  `settleClone` run inside it. The effect-port adapters are the `*Locked` copier operations and MUST NOT
  take the lock again; the pure core and the fakes never see the lock. The shell, not an adapter, calls
  `CommitSettled` between `WriteArchive` and `RemoveCopies` in byte mode, so "archive, then commit,
  then remove" is a sequence of shell calls the effect log can assert. The clone settle keeps today's
  order, so the `fsx.Recorder` operation list stays identical: `WriteArchive`, then `ReplaceCopy` per
  clone, then `WriteCloneManifest`, then `CommitSettled` (operator, 2026-12-10: "1 A"; the manifest
  write moved out of `WriteArchive` into its own method for this). `settleClone` has three no-error
  discard exits (the clone failed, its size differs from the committed offset, its hash differs from
  the preserved copy); there the real adapter returns `SettledCommit.Discarded` set (operator,
  2026-12-10: "2 discarded bool on SettltedCommit", sic), and the shell returns `(false, nil)` and
  calls nothing after `WriteArchive`. `WriteArchive` includes the manifest build and
  the ranges (the work of `manifest`, `Snapshots` and `registryVersions`), which is why those raw-SQL
  reads stay behind it in the real adapter; the fake returns a canned `SettledCommit`, so the fake
  proves ordering and the shell's decisions, not the archive's content (the real tier does).
- The raw-SQL reads in `settle.go` (`parsedState`, `registryVersions`, the `Read()` queries) and the
  byte-level `OpenPointer` reads in `check` and `extract` are NOT ported in phase 1 to 3. They are
  the largest remaining real-store dependency, and whether a `CopyReader` port is worth it is
  decided at the value gate (phase 6) from measured numbers, not by default.

### `decideStage` and lazy facts

`decideStage` (in `decide_stage.go`, already in the code) holds the transition table that `evaluate`
carries; it returns a `stageDecision` value and performs no read and no write. Its shape today, which
this plan adopts in place of the earlier sketch (names MAY still be adjusted in review):

```go
// stageFacts: the plain fields are cheap values; each func field is a fact that costs a read.
type stageFacts struct {
	Live, HasRow bool
	Row          store.StageRow // meaningful only when HasRow
	Force        bool
	Now          time.Time
	After        time.Duration // settle.after
	Recheck      time.Duration // held.recheck

	ChangedSinceSettle func() bool      // only read for a settled row
	Newest             func() time.Time // only read when the table needs quietness
	PathReappeared     func() bool      // only read for a row in stage removed
	CheckedAt          func() time.Time // the shell's checkedAt[session], guarded by s.mu
}

type stageDecision struct {
	Clear   string  // reason to clear the stage row first ("process", "path_reappeared", "new_writes"), "" for none
	Proceed bool    // run the settle check under the copier lock
	WasHeld bool    // the check starts from a held row (a pass then clears with "check_passed")
	Out     Outcome // the outcome to return when no settle is attempted
}

func decideStage(session string, f stageFacts) stageDecision
```

There is no low-space fact: the quiet-age gate has no low-space override any more (the settler's
`LowSpace()` still exists, and the daemon's backfill reads it, but the stage table does not).

What stays in the shell (`Settler.evaluate`), unchanged and in this order: reading the row and
building the facts' closures; performing `Clear` through `clearStage` (the `StageBook.ClearStage`
port call, with its `setReason` side effect); recording `checkedAt[session] = now` under `s.mu` when
`Proceed` is true; calling `Parser.Drain`; taking `Copier.WithLock`; and calling `settleLocked`. A
"process" clear happens only when the session has a row, which a table row pins.

There are two pure functions, not one. `decideStage` covers `evaluate` up to "run the check". The
second, `decideAfterCheck(CheckFacts) CheckDecision`, does not exist yet; it covers what
`settleLocked` and `hold` decide once the check has run: failures present means hold, and the hold is
a no-op that keeps the old `since` when reason and detail are unchanged; regenerations present means
start a new generation and stay Quiet; a held row that now passes means clear with "check_passed";
otherwise settle in the mode the copier reports. `settleLocked` recomputes `newest` for the check's
`quiet` argument (`quietAgeReached`); that second read belongs to the shell and is passed in
`CheckFacts`, and `decideStage` does not own it. The keep-since and no-op-hold logic is therefore
tested as a table, not as a contract case.

The transition table that `decideStage` implements (it is the one `evaluate` had, plus the still-removed skip):

```mermaid
stateDiagram-v2
    [*] --> Live: live process
    Settled --> Live: live process
    Held --> Live: live process
    Removed --> Removed: still removed, nothing back on disk, skip
    Removed --> Quiet: path reappeared (clear "path_reappeared")
    RemovalPending --> RemovalPending: skip, in progress
    Extracting --> Extracting: skip, in progress
    Settled --> Settled: unchanged since settle, skip
    Settled --> Quiet: changed since settle (clear "new_writes")
    Held --> Quiet: newest after hold (clear "new_writes")
    Held --> Held: recheck not due, skip
    Quiet --> Quiet: quiet age below settle.after, skip
    Quiet --> Check: quiet age reached
    Held --> Check: recheck due
    Check --> Settled: check passes (decideAfterCheck)
    Check --> Held: check fails (decideAfterCheck)
```

The second function's types, in the same style. Phase ordering: `decideAfterCheck` lands in phase 1,
before the `settle` value types exist (phase 2), so its types use the store types that
`decideStage` already uses today (`store.StageRow`, `store.File`). Phase 2 retypes `Row` to
`*StageRow` and `Regen` to `[]FileRow` as part of introducing those types, in the same commit group
as the adapter, with the table test edited only for the type names. `Newest` is the value the shell
reads through `QuietFacts.Newest` (the cheap fact of the shell, not a closure, because the check
needs it unconditionally); `decideAfterCheck` does not compute quietness, it only carries it.

```go
type CheckFacts struct {
	Row       *store.StageRow // the current stage row (nil when none): hold reads Stage, Reason, Detail, SinceNS
	Fails     []Failure       // from check; FailsJSON is its marshalled form
	FailsJSON string
	Regen     []store.File // files whose full hash differs from the original's (clone mode)
	WasHeld   bool
	Clone     bool      // Copier.CloneMode()
	Newest    time.Time // the shell's second newest read (settleLocked recomputes it for the check's quiet argument)
	Now       time.Time
}

type CheckDecision struct {
	Action     string    // "hold", "regen", "settle-bytes", "settle-clone"
	ClearFirst string    // "check_passed" when a held row now passes, else ""
	CommitHold bool      // false for a no-op hold (same reason and detail)
	Since      time.Time // the hold's since: the old row's when it was already held, else Now
	Reason     string    // the first failure's reason, for the Outcome
}
```

`hold` stays a read-modify-write on the `StageBook` (`Stage`, then `CommitHeld`); it is not atomic
across the two calls, as today, and the run lock covers it.

The two `Check` edges belong to `decideAfterCheck`; every other edge belongs to `decideStage`.

Laziness is part of the contract of `decideStage`, and it is testable: a table row for a settled,
unchanged session supplies a `Newest` that fails the test if called, because the real `newest` costs
one `stat` per file and, for a file with no cached last-seen time, a store read. The shell supplies facts as closures over the ports; the fake supplies counters.
After `decideStage` returns, the shell acts on the `stageDecision` as described above.

### The shared effect-log fake

One in-memory world implements the ports and appends every call that changes state or has an
effect to a single ordered log, so cross-port order can be asserted without a real store.

```go
// Call is one entry of the log. All four fields are plain strings so a test compares a whole
// slice with one literal.
type Call struct {
	Port    string // the interface name, from the table below
	Method  string // the Go method name, exactly as in the interface
	Session string // the session argument; "" for a call that has none (see the table)
	Detail  string // a stable, human-readable summary, one format per method (table below)
}
type EffectLog struct{ Calls []Call }
type FakeWorld struct{ Log *EffectLog; /* maps for stage rows, settled rows, files */ }
```

Where each piece is declared (the phases compile in order): `Call` and the `EffectLog` type, with its
two methods `Append(Call)` and `Snapshot() []Call` (a copy of `Calls`, in append order), are declared
in `settletest` by phase 2b, together with `World`, because `World.Log` has the type `*EffectLog`.
They carry no fake behavior: the real-store world leaves `Log` nil, and nothing in phase 2 appends.
Phase 3 declares only `FakeWorld` and the in-memory fake backend, which fill and append to the
`EffectLog` that phase 2b declared.

What is logged: every `StageBook` write, every `ArchiveWriter` and `CopyRemover` method, and
every `QuietFacts` method (so the laziness of facts and the order of reads against writes are
assertable). Reads of `StageBook` and `FileDirectory` are NOT logged. A call is appended when it
is made, before it returns, whether or not it returns an error. `Session` is the session argument
where the method has one, `ConvFiles.Session` for `WriteArchive`, and the empty string otherwise.
`Detail` is space-separated `key=value` pairs in the order below; a time is
`time.Time.UTC().Format(time.RFC3339Nano)`; `<d>` is `journal` or `full`; `<mode>` is `bytes` or
`clone` (the string values of `Durability` and `SettleMode`); counts are decimal; a pair with no
value is written `key=` (so `covered=` for an empty list). This table is the whole vocabulary:

| Port            | Method                 | Session                 | Detail                                                              |
| --------------- | ---------------------- | ----------------------- | ------------------------------------------------------------------- |
| `StageBook`     | `ClearStage`           | the session             | `reason=<reason> durability=<d>`                                    |
| `StageBook`     | `CommitHeld`           | the session             | `since=<time> reason=<reason> failures=<n>`                         |
| `StageBook`     | `CommitExtracting`     | the session             | `at=<time> plan_bytes=<n>`                                          |
| `StageBook`     | `CommitRemovalPending` | the session             | `at=<time> pending_bytes=<n> durability=<d>`                        |
| `StageBook`     | `CommitSettled`        | `SettledCommit.Session` | `at=<time> method=<mode> ranges=<n> clones=<n>`                     |
| `StageBook`     | `CommitRemoved`        | `RemovedCommit.Session` | `at=<time> path_closes=<n>`                                         |
| `StageBook`     | `CommitTornReset`      | `""`                    | `file=<id> gen=<n> at=<time>`                                       |
| `StageBook`     | `CommitTornFact`       | `""`                    | `file=<id> gen=<n> from=<n> to=<n> at=<time>`                       |
| `ArchiveWriter` | `WriteArchive`         | `ConvFiles.Session`     | `mode=<mode> files=<n>`                                             |
| `ArchiveWriter` | `NewGeneration`        | `""`                    | `file=<id> reason=<reason>`                                         |
| `ArchiveWriter` | `ReplaceCopy`          | `""`                    | `file=<id> gen=<n> tmp=<tmp>`                                       |
| `ArchiveWriter` | `WriteCloneManifest`   | `SettledCommit.Session` | `manifest_bytes=<n>`                                                |
| `CopyRemover`   | `RemoveCopies`         | `""`                    | `covered=<file>:<gen>,<file>:<gen>` in call order (duplicates kept) |
| `QuietFacts`    | `Newest`               | `""`                    | `files=<n>`                                                         |
| `QuietFacts`    | `OriginalSize`         | `""`                    | `file=<id>`                                                         |
| `QuietFacts`    | `TailMatches`          | `""`                    | `file=<id> offset=<n>`                                              |

`Port` is the exact string in the first column and `Method` the exact string in the second.

What it is for: asserting "ClearStage(new_writes) happens before the check, the archive is written
before `CommitSettled`, copies are removed after `CommitSettled`" as an ordered slice; for a clone
settle, `WriteArchive`, `ReplaceCopy` per clone, `WriteCloneManifest`, then `CommitSettled`. That ordering
is the crash-safety order the package comment states, and it is exactly what today's tests check by
building a real store and a recorder.

What it is NOT for: it does not model the journal, the database, fsync, or a crash. A write to the
fake is atomic and instantly durable. See Risks.

### The contract suite

One suite, `RunStageBookContract(t, factory)`, lives in a package `internal/settle/settletest`
together with the fake and the effect log. `settletest` imports `settle` for the port and value types,
and only test files import `settletest` (nothing in production does). Tests that use the fake and are
written as in-package tests today (`package settle`) MUST move to an external `settle_test` package
to import it; that move is mechanical and belongs to phase 5. The suite runs twice (`World` is defined after the case list):

- `TestStageBookContract_Real` builds a real `store.Store` in a `t.TempDir()` behind the adapter;
- `TestStageBookContract_Fake` builds the in-memory fake.

The cases (each MUST pass on both):

1. commit then read round trip: `CommitHeld`, `CommitSettled` and `CommitRemoved` are each visible to
   `Stage`, `Stages` and `SettledOf` exactly as written (reason, since, failures, manifest, ranges);
2. `ClearStage` is idempotent and leaves no row; clearing after `CommitSettled` keeps the settled
   record readable through `SettledOf` where the real store keeps it, and the suite pins whichever
   the real store does;
3. a second `CommitHeld` with a later `since` overwrites `since` (the store upserts; keeping the old
   `since` is the shell's job, tested in `decideAfterCheck`, not here);
4. `AllSettled` and `CopyOffsets` agree with the per-session readers (`SettledOf`, `Generation`) for
   the same data;
5. the manifest bytes round trip unchanged through `CommitSettled` and `SettledOf` (how a corrupt
   manifest is judged is `changedAgainst`, shell code, with its own pure test);
6. `Generation` returns the port's `ErrNotFound` (a `settle` sentinel; the store adapter maps
   `store.ErrNotFound` to it, and `changedAgainst`'s caller follows in phase 4) whenever no row
   exists for the `{file, gen}` pair: an absent file, and also a file that is present (placed
   through the `Seeder`) whose generation was never put. The real store answers it with one
   `WHERE file_id=? AND gen=?` query that returns no row, so the answer does not depend on the
   file. `Stage` of an absent session returns `ok == false`, not an error.

7. `CommitExtracting` and `CommitRemovalPending` round trip through `Stage` (stage, plan or pending
   bytes); `CommitTornReset` and `CommitTornFact` round trip through `TornTailOf`; `ArchivedTo` agrees
   with the ranges written by `CommitSettled`.

`World` is the value `factory(t)` returns: the ports under test, bundled so one factory serves both
suites, declared in `settletest` (phase 2b declares it with the real-store backend, `Seeder`, and the
minimal `Call` and `EffectLog` types above; phase 3 adds only the fake backend):

```go
type World struct {
	Book  settle.StageBook     // the StageBook under test
	Files settle.FileDirectory // the FileDirectory under test
	Log   *EffectLog           // nil for the real-store world; the fake world's ordered effect log
}
```

The real-store world fills `Book` and `Files` with `settle.NewStoreStageBook` and
`settle.NewStoreFileDirectory` over one `store.Store` in `t.TempDir()` and leaves `Log` nil. The fake
world fills them with the in-memory fake, which implements both interfaces over the same maps, and sets
`Log`. A contract case never reads `Log`.

Seeding. Files, paths and generations are created by the ingest and copier paths, not by any port,
so the suite cannot create them through a port. The `factory` therefore returns two values,
`factory(t) (world World, seed Seeder)`, where `Seeder` is test scaffolding in `settletest`:
`PlaceFile(session string, f FileRow)` and `PutGeneration(g GenRow)`. The real backend implements it by
committing `store.Rec`s (file, path-close and generation records) through `CommitFullCtx`; the fake
writes its maps. `Seeder` is not a port: it is exempt from the 16-method limit and from "no fake method
without a contract case". The real-store seeding is what keeps the fake honest, because the contract
proves the fake reads what the real store holds after the same seed. `PutGeneration` MUST be called
after `PlaceFile` for the same file on both backends (a generation belongs to a file). `ArchivedTo` is
checked against ranges written only through `CommitSettled`, never through the `Seeder`. Cases 4, 6 and 7 and the
`FileDirectory` suite use it.

`FileDirectory` has its own suite, `RunFileDirectoryContract`, run the same two ways: `FilesOf`
returns the files placed in a session with their path, mode, generation and last size, and
`SessionsOfFile` returns every session a file is placed in, and an unknown id or session returns an
empty list, not an error.

Admission rule by port. `StageBook` and `FileDirectory` carry state, so each fake method MUST have a
contract case, and the fake is extended in the same commit as the suite. `QuietFacts`, `ArchiveWriter`
and `CopyRemover` have no ledger state: their fakes are stateless recorders that return canned values
and append to the effect log, so there is nothing to contract-test, and the three recorders MUST NOT
be required to pass any contract case (decided: none; each has one small unit test of its own in
`settletest` that a call appends the expected `Call` entry and returns the canned value); their real adapters are covered by
the real tier (the thin end-to-end settles, the removal real-OS tests). A fake of these three MUST NOT
hold state beyond the canned answers and the log. Phase 3 builds the `StageBook` and `FileDirectory`
fakes; phase 4a builds the `QuietFacts` recorder, 4b the effect-port recorders.

The adapters are exported through constructors, `settle.NewStoreStageBook(*store.Store) StageBook`
and `settle.NewStoreFileDirectory(*store.Store) FileDirectory`, because `TestStageBookContract_Real`
lives in the external `settle_test` package (it must import both `settle` and `settletest`). Phase 2
therefore introduces the external test package; phase 5 only moves the other tests into it.

## What stays real

Not ported, and so real in every world: the `Recover` crash-recovery loop (it reads `AllRanges` and
stays on the store), and the journal write `Extract` makes once per restored file, a
`s.st.CommitCtx(ctx, recs...)` of a `store.TIdent` and a `store.TPath` record (extract.go, where
the restored file's identity and path are recorded). That write is an explicit carve-out: it stays on
the store, outside the ports, like the `Recover` loop; `StageBook` gets no method for it and stays at
16 methods. A fake-world `Extract` test therefore runs the real store for that write, or stops
before it.

Only tests where the real system's own semantics are the thing under test keep a real store, copier,
parser or file system. These are the real tier. The original expectation was a short list of at most
25 tests; the Phase 6 amendment (below, "Phase 6 amendment: the real-tier target") replaces that
number with the measured final count, 149 real tests of 207 (the phase 6 row of
`packages/pg-claude-code-recorder/docs/settle-test-census.md`), down from the phase 0 baseline of 158:

- Durability and crash-reopen: any test that closes and reopens the store, depends on journal versus
  database durability, or checks `invariants.Check` over a real database. This includes the
  `crashsweep`-tagged crash injection (`crashsweep_test.go`, `crashsweep_fs_test.go`,
  `crashpoints_test.go`: scenarios stop after file-system operation i, reopen, `Recover`,
  `invariants.Check`) and the tests that arm `faults.At` points (`crashpoints_test.go`, and the
  `integration`-tagged `slow_integration_test.go` and `remove_test.go` uses).
- The rapid model-based sequence test (`model_sequence_test.go`, `crashsweep` tag).
- Real OS semantics: hard links, `EXDEV`, real `clonefile` on darwin
  (`clone_darwin_integration_test.go`), the real `lsof` probes in removal, quarantine rename,
  and `oracle_integration_test.go`.
- The contract suite's real half, and one thin end-to-end settle per mode (byte and clone) through
  the real store, copier and parser, to prove the adapters wire up.
- Real archive content and real SQL paths (reconcile of 2026-12-11): a test whose subject is what the
  real archive writer writes (archive bytes, the clone's private size before and after, the registry
  versions in the session archive, the order of the archive writes on the recording wrapper), or that
  compares two real SQL paths, observes the real system and keeps a real store: the fake "proves
  ordering and the shell's decisions, not the archive's content (the real tier does)". These four
  census rows are real-tier rows and are reclassified to `stays real` (Phase 5, reclassification):
  `TestSettleReadsThroughSessionRefEqualTheTextSessionPath`,
  `TestCloneModeSettleReportsPrivateSizeBeforeAndAfter`, `TestRegistryVersionsGoIntoTheSessionArchive`
  and `TestSettleOrderOnTheRecordingWrapper`.
- `lockorder` (`go-deadlock`) and the `soak` and `integration` tagged tests, unchanged. Their
  gates: `crashsweep` runs in `integration-checks.pg-claude-code-recorder-crashsweep-tests`, `soak`
  in `integration-checks.pg-claude-code-recorder-soak` (both on demand, outside `checks`),
  `lockorder` in the unit-tier check `checks.<system>.pg-claude-code-recorder-lockorder-tests`
  (`-race`, seconds), and `integration` in the recorder's integration checks.

Everything else (the stage transition cases, held rechecks, rate limits, ordering of writes and
removals, wake work sets, counts and gauges that read only through the ports) MUST move to the pure
core and the fake. A test moves; it is not duplicated, so the baseline falls rather than grows.

### Phase 6 amendment: the real-tier target

The target of at most 25 real tests is replaced by the measured Phase 6 count: 149 real tests of 207
(default 144, integration 56, crashsweep 4, lockorder 2, soak 1). The phase 0 baseline was 158 real
tests, so the whole run moved 9 tests off the real harness (packets 5a to 5e). The census classified
66 rows `moves to fake` and 13 `moves to core table`; the Phase 5 reclassification kept the rest on
the real harness, each for a stated reason. The count is justified per category, from the census
subjects file (`packages/pg-claude-code-recorder/scripts/settlecensus/subjects.tsv`) and the census
table:

- The subjects file labels 66 tests as real subjects (the Phase 6 note's count; the file at that
  commit holds 65 `real:*` entries), by category:
  - `real:no-port-read`, 34: the test reads the store directly (for example the raw-SQL `parse_state`
    read, the doctor and last-seen reads, the prefetch blocker reads, the rolling-cycle journal
    replay) and no port serves that read. The Phase 6 packet ruled a `CopyReader` port "not worth
    adding"; ports for these reads are not part of this plan.
  - `real:os-semantics`, 13: hard links, `EXDEV`, `clonefile`, the real `lsof` probes, quarantine
    rename (the "Real OS semantics" bullet of "What stays real").
  - `real:archive-content`, 5, and `real:sql-path-compare`, 3: the real archive writer's content and
    the comparison of real SQL paths (the "Real archive content and real SQL paths" bullet).
  - `real:durability`, 3, and `real:crash-reopen`, 2: close and reopen, journal versus database
    durability, `invariants.Check` over a real database (the "Durability and crash-reopen" bullet).
  - `real:thin-e2e`, 3: the contract suite's real half and the thin end-to-end settles per mode.
  - `real:claude-dir-snapshot`, 2: the test snapshots a real Claude directory, a real file-system
    subject.
- The tests whose real tier follows from their build tag: `integration` (56), `crashsweep` (4),
  `lockorder` (2) and `soak` (1), unchanged by this plan (the last bullet of "What stays real"). A
  tagged test that also carries a subject label above is counted in both lists, so these category
  counts justify the 149 and are not an additive breakdown of it.
- The remainder: default-tier tests that build a real harness and are named by the other bullets of
  "What stays real" (the rapid model, the four archive rows, the `Recover` and `Extract` journal
  carve-outs, the contract suite's real half).

Reducing the real tier remains a goal. The operator ruling of Phillip, 2026-12-10, verbatim: "not
using a real store is a goal of these changes. if we have to keep a test with a real store in the
short term, that is acceptable." The 149 is that short-term acceptance, not a new goal. Porting the
reads behind the `real:no-port-read` rows, like a `CopyReader` port, was a separate follow-up plan,
not part of this one: `docs/superpowers/plans/2026-12-18-settle-read-ports.md` (the read-ports plan).
Its Phase 0 and Phase 3 ran on 2026-12-22 (Phillip, 2026-12-22, verbatim: "phase 0 and 3 for now"):
the real count read 143 of 211 and the `real:no-port-read` rows fell from 31 to 24, with no port
added. Phase 1 (the ports) is not approved. The measured numbers are in the "Read-ports Phase 3"
section of the census.

## Risks

1. **A fake that models durability gives a false green.** If the fake simulated the journal, the
   database, flush or a crash, the crash-safety claim would be proven against the fake's model of the
   store rather than the store. Mitigation: the fake MUST be scoped to read facts (what the ledger
   returns) and effect order (the call log). It MUST NOT implement a journal, fsync, torn write,
   reopen or crash. Every test about durability, crash, reopen or `Recover` MUST stay on the real
   store, and the `crashsweep`, `faults` and rapid tests MUST NOT be moved onto the fake. The
   contract suite MUST NOT assert durability properties, because the fake cannot have them; those
   stay in `internal/store`'s own tests. A review check for each phase: the fake contains no journal,
   flush, reopen, recover or crash construct (a grep for `journal`, `flush`, `Sync`, `Recover` and
   `crash` is a review aid, not a gate).
2. **Ports that mirror the store.** The package uses about 45 distinct store methods; a port that copies them
   makes the fake a second store and moves the cost without removing it. Mitigation: ports are
   intent-level and small. Limits: `StageBook` at most 16 methods (the list above), `FileDirectory` at most 4,
   `QuietFacts` at most 4, the effect port at most 4 per interface; a method is added only for a
   named test or production caller, not "for completeness". A port MUST NOT return a `ReadTx`
   closure, a handle or a `*sql.Rows`. Adding a method over the limit needs a plan amendment.
3. **Behavior drift in the move.** The write order is the safety order. Mitigation: each phase is
   behavior preserving; the unmoved real tier (above) plus the crash-injection tier run unchanged in
   every phase; moves are mechanical and test edits that a move forces go in a separate commit, as
   in the previous plan.
4. **Lock order.** The shell keeps `Copier.WithLock` and the run lock; the adapters are the `*Locked`
   operations and MUST NOT take either; the pure core and the fakes MUST NOT take the run lock or the
   copier lock. The run-lock wait of `Where` and `Remove` honours the request's deadline and returns
   `ErrRunBusy` when it passes; the shell keeps that wait and the ports take the request's `ctx`
   (`TestWhereAndRemoveReturnBusyWhileTheRunLockIsHeld` pins it). `Dirty` and `LiveChanged` stay lock-free as ADR 0123 requires,
   and the `lockorder` tier runs after every phase that touches the adapters.

## Phases

Each phase is one commit group that passes its own validation and MAY land on its own, because each
is behavior preserving (the previous plan landed as one set; this one does not need to, since the
ports are additive until phase 4a, where `Settler` starts consuming them with the real adapters as the
default). Order follows dependency, not value.

```mermaid
flowchart TD
    P0["Phase 0: baseline and per-test destination table"] --> P1["Phase 1: pure decideStage and decideAfterCheck with lazy facts"]
    P1 --> P2["Phase 2: StageBook, FileDirectory ports, adapters, contract suite (real half)"]
    P2 --> P3["Phase 3: in-memory fake and effect log passing the contract suite"]
    P3 --> P4a["Phase 4a: QuietFacts and the evaluate shell on ports"]
    P4a --> P4b["Phase 4b: settle and hold commits, effect ports"]
    P4b --> P4c["Phase 4c: removal, extract and torn-tail commits on ports"]
    P4c --> P4d["Phase 4d: Config.Store optional, Tick, refresh and groups reads on ports"]
    P4d --> P5["Phase 5: migrate tests, one census file group per packet"]
    P5 --> P6["Phase 6: re-measure, value gate for CopyReader, ADR amendment"]
```

### Phase 0: baseline and classification (no production change)

- Add a test-helper census (a script or a `go test -list` plus an `rg` count kept in
  `packages/pg-claude-code-recorder/docs/` or the plan's measurement section) that classifies each of
  the 190 settle tests (127 in the default build, 63 behind the `integration`, `crashsweep`,
  `lockorder` and `soak` tags) as real (builds `newEnv`, `newRemoveEnv`, `store.Open` or a real
  copier or parser) or not, reproducibly. The census lists each test with its build tag, and the
  unit-tier baseline is the default-build subset.
- Record the baseline: `go test -list '.*' ./internal/settle` count per tag set (default,
  `integration`, `crashsweep`, `lockorder`, `soak`), the real count, and wall time, plain and `-race`.
  A tag set is counted as tag-only, not default-plus-tag: `-tags integration` is run with the
  default build's tests listed out of it (the tests that only the tag adds), so the five counts sum
  to the 190 total and no test is counted twice. (The "Measurement per phase" command that lists
  with a tag therefore subtracts the default list, or the census lists the tag-only set by its
  `//go:build` line.)
- The census MUST output a per-test destination table with the columns file, test name, build tag,
  destination and subject. The scope of the table is the tests present at the phase 0 baseline (the
  190 above): tests that a later packet adds are not rows of it and are accounted for as
  `added` in the Measurements table (see "Measurement per phase"); a later re-run keeps the
  `destination` and `subject` of each baseline row as phase 0 wrote it, except a row that Phase 5
  reclassified to `stays real` (the Phase 5 reclassification rule), whose new destination the census
  keeps. `subject` has a closed set of
  values: `stage-edge`, `decideAfterCheck`, or `-` (not applicable). It is filled by one rule, applied
  after the destination is chosen: a row whose destination is not `core table` gets `-`; for a
  `core table` row the subject is `decideAfterCheck` when the test's closure (as defined in rule 2)
  mentions any of `hold(`, `settleLocked`, `settleBytes`, `settleClone`, `check_passed` or a
  case-insensitive `regen`, and otherwise `stage-edge`. The census file header states this rule's
  exact `rg` command. Phase 1a claims the rows with subject `stage-edge` and phase 1b the rows with
  subject `decideAfterCheck`; no other packet of the plan claims a row of destination `core table`.
  That table is the input of phase 5: phase 5 packets are defined as "one census-listed file group
  each". The table is the file
  `packages/pg-claude-code-recorder/docs/settle-test-census.md`, written by the phase 0 packet's
  census command (the implementer runs it and commits its output; nobody hand-edits it, and a later
  phase re-runs it to refresh it). Each test has exactly one destination, chosen by the first rule
  that matches, in this order:
  1. **stays real** if it builds a real store, copier, parser or file system AND its subject is one
     of the "What stays real" categories (durability, crash or reopen, `faults.At`, rapid, real OS
     semantics, the contract's real half, the two thin end-to-end settles, real archive content or
     real SQL paths, a row that Phase 5 reclassified to `stays real`, or a `lockorder`,
     `soak` or `integration` tagged test);
  2. **already pure** if it builds none of those (no `newEnv`, `newRemoveEnv`, `store.Open`, real
     copier or parser) and is pure by this mechanical test. The scope is ONE set, the test's
     closure: the body of the test function itself, plus the body of every function declared in
     package `settle` (in a test or a non-test file) that a body in the set calls by name, followed
     transitively without a depth limit (a call to a function or method declared outside package
     `settle`, and a call through a function-typed value, adds nothing to the set; the closure
     ends there). Both conditions are checked over that closure and over nothing else:
     (a) no body in the closure mentions any of the identifiers `os.`, `fs.`, `sql.`, `store.Open`,
     `store.Store`, `copier.`, `settletest.`, `fsx.`, `newEnv` and `newRemoveEnv` (a token match,
     so `os.` does not match `pos.`); the test FILE as a whole is not scanned, so an unrelated test
     in the same file does not disqualify this one; and
     (b) every function in the closure, including the test function but ignoring its
     `*testing.T`, `*testing.B` and `testing.TB` parameter, takes and returns plain values, defined
     as: no parameter, no result and no receiver whose type is, or contains (through a pointer, slice,
     array, map, channel, struct field, or the parameters and results of a function type), a pointer
     to a type declared in package `store`, `settletest`, `copier` or `fsx`, or a pointer to
     `Settler` or `Doctor`; and no parameter, result or receiver of interface type other than
     `error` and `fmt.Stringer` (a value of a struct type declared in `store`, such as
     `store.StageRow`, is plain). The census command applies it with the Go AST (a stated
     `go run` program or `go vet`-style tool kept next to the census) plus a stated `rg` for (a);
     the exact commands are in the census file header, below, and two people running them
     classify identically. The set of pure
     functions at the time of writing (`decideStage`, `decideAfterCheck` once it exists,
     `quietAgeReached`, `heldHasNewWrites`, `heldRecheckNotDue`, `appendOriginalFailure`,
     `changedAgainst` with a value-returning `offset` closure, `tornFactStale`) is an example, not
     the definition: the mechanical test is the definition. A test matching this rule stays as is
     and does not move;
  3. **moves to core table** if its subject is a transition or decision of the stage machine or of
     `decideAfterCheck` (a stage edge, held recheck, keep-since, regeneration, the quiet-age gate)
     and any read it needs is a plain fact: it becomes a table row;
  4. **moves to fake** otherwise, if everything it needs from the real harness is ledger reads and
     the order of effects (ordering of writes and removals, wake work sets, counts and gauges that
     read only through the ports).
     The four rules are a total, first-match function: the census applies them in the order written
     and a test takes the destination of the FIRST rule it satisfies, whatever later rules it also
     satisfies. In particular a test whose subject is a stage-machine transition or decision (rule 3)
     and that also needs only ledger reads and effect order (rule 4) goes to **core table**, because
     rule 3 is listed first; a test that is pure by rule 2 is never moved; a test that satisfies
     rule 1 stays real even when its logic could be a table row. If the table row of a rule 3 test
     would need a fact the core does not take as a plain value, the test fails rule 3's own
     condition ("any read it needs is a plain fact") and falls through to rule 4.
     A test that matches none of the four is a census failure: it is listed as `unclassified`, and the
     packet MUST NOT finish until the count of `unclassified` is zero (by classification, or by a plan
     amendment that adds a rule).
- The census file header MUST state, verbatim and runnable from `packages/pg-claude-code-recorder`,
  (a) the exact census command (the script or `rg` pipeline that produces the destination table, with
  its arguments), (b) the exact tag-only test-listing commands for each tag set (for each tag `T` in
  `integration`, `crashsweep`, `lockorder`, `soak`: the `go test -list '.*' -tags T ./internal/settle`
  run with the default list subtracted, for example by `comm -13` over the two sorted lists), (c) the
  mechanical purity test of rule 2 (the closure program and the `rg` for its condition (a)), and (d)
  the `rg` that fills the `subject` column. A later phase re-runs the header's commands unchanged to refresh the
  file and its "Measurements" table.
- Acceptance: the census is committed and reproducible by one command; the header states the commands
  above; the baseline table is filled in; every settle test appears in the destination table exactly
  once.

### Phase 1: pure `decideStage` and `decideAfterCheck`

- Already done in the code: `decideStage` (`decide_stage.go`), `evaluate` as its shell, the reused
  predicates `quietAgeReached`, `heldHasNewWrites`, `heldRecheckNotDue`, and `TestDecideStageTable`
  (`decide_stage_test.go`). The first packet of this phase MUST audit that table against the diagram
  above, add a row for any edge it lacks (the still-removed skip, the "process clear only with a row"
  case, the `Outcome.Reason` on a recheck skip, the laziness of `Newest`, `ChangedSinceSettle`,
  `PathReappeared` and `CheckedAt`), and record which tests, if any, still exercise the stage table
  through a real store and move them (not copy them) to the table. This packet (1a) claims only the census rows of destination `core table` with subject
  `stage-edge`; a test is claimed by at most one packet of the plan.
- Still to do: extract `decideAfterCheck(CheckFacts) CheckDecision` into `decide_check.go`;
  `settleLocked` and `hold` become shells over it. The shell keeps `setReason`, `checkedAt`, `Drain`
  and the lock, as in "The ports". Table tests cover the `Check` edges, the keep-since no-op hold
  and the regeneration and held-clears cases. No store, no clock, no copier. This packet (1b) claims
  only the census rows of destination `core table` with subject `decideAfterCheck` (a `Check` edge,
  keep-since, regeneration, held clears); it MUST NOT claim a test packet 1a claimed.
- Acceptance: observable behavior is unchanged (the existing stage tests pass untouched); at least
  one table row per diagram edge; tests that only exercised the transition table through a real store
  are moved (not copied) to the table tests, and the moved count is recorded in the "Measurements"
  table (1a and 1b each append a row with its own `moved`, and each row satisfies
  `real_after = real_before - moved`).

### Phase 2: `StageBook` and `FileDirectory`, adapters, contract suite

- Add `ports.go` (interfaces and value types) and `ports_store.go` (adapters over `*store.Store`).
  `Settler` is not yet switched; the adapters are used only by the contract suite. Packet 2a introduces
  the value types and retypes `CheckFacts` (see "The second function's types"), so it touches
  `decide_check.go`, its test, and `settle.go` (the sites that build `CheckFacts`) besides the new files.
  Packet 2b adds the real-store contract run, and declares in `settletest` the `World` type, `Call`
  and the `EffectLog` type with its `Append` and `Snapshot` methods (no fake behavior; see "The shared
  effect-log fake").
  Retyping `CheckFacts.Row` to `*StageRow` in 2a also changes the body of `decideAfterCheck`, which
  reads `Row.SinceNS` for the keep-since rule and now reads `Row.Since` (a `time.Time`), not only the
  table test's type names.
- Add `RunStageBookContract`, `RunFileDirectoryContract`, the `Seeder` and their real-store run. The
  external `settle_test` package cannot reach the unexported helpers of `package settle`
  (`newEnv` and others); the contract test builds its own store, and phase 5 MUST export or duplicate
  the helpers it needs for moved tests.
- Acceptance: the contract suite passes against the real store; the interface size limits in Risks
  hold; no production caller changed, and each adapter has a compile-time assertion
  (`var _ StageBook = (*storeBook)(nil)`) behind the exported constructors; the real-half contract run
  is in the external `settle_test` package. Packet 2b's measurement row satisfies
  `real_after = real_before + added_real` (the test functions it adds that build a real store,
  here `TestStageBookContract_Real` and the real run of the `FileDirectory` suite) and reports
  `contract_real` (the number of contract cases, subtests, of both suites run against the real store).

### Phase 3: in-memory fake and the shared effect log

- Add the fake for `StageBook` and `FileDirectory` (with its `Seeder`), which fills the `EffectLog`
  and `Call` types that phase 2b already declared; run
  `RunStageBookContract` and `RunFileDirectoryContract` against it.
- Add one fake-only test, `TestFakeEffectLogDetails`, that drives each of the eight `StageBook`
  writes against the fake and pins the exact `Detail` string of each against the table of "The
  shared effect-log fake". It builds no real store: in the phase 3 row it counts as `added_other` 1 and
  `added_real` 0.
- Acceptance: both suites pass against the real store and the fake; the fake contains none of the forbidden
  durability constructs (the grep check in Risks); the fake has no method without a contract case; the measurement row satisfies
  `real_after = real_before` (the fake adds no real-harness test function) and reports
  `contract_real` and `contract_fake`. Contract cases are counted separately from `real`: the unit of
  `real` is the test function, so a case (a subtest of the suite) that phase 3 adds to the shared
  suite changes `contract_real` and `contract_fake` and never `real_after`.

### Phase 4: `Settler` on ports (four packets, in order)

`Config.Store` and `Config.Copier` stay as the production wiring, so `serve` and `cmd` are unchanged;
`Config` gains optional port overrides for tests. Every sub-phase has the same acceptance base: all
existing tests pass without edits, except the type-name edits of `decide_stage_test.go` and the
`heldHasNewWrites` signature edit of `check_pure_test.go` that 4a owns (the real adapters are the default); the `crashsweep`,
`integration` and `lockorder` tiers pass unchanged (the `faults.At` tests run inside the `crashsweep` and
`integration` gates; there is no separate faults tier or gate); the operation list recorded by `fsx.Recorder` for a byte settle and
a clone settle (and, from 4c, a removal and an extract) is identical before and after the sub-phase.

- **4a, `QuietFacts` and the evaluate shell.** Moving `evaluate` onto `StageBook.Stage` retypes
  `stageFacts.Row` from `store.StageRow` (with `SinceNS`) to the `settle` `StageRow` (with
  `Since time.Time`); this packet owns that retype, the `SinceNS`-to-`Since` conversion at every use
  (including the `heldHasNewWrites` call, which takes the held row's since time), and the type-name
  edits of `decide_stage_test.go` (`decideStage` table test), in a separate test-edit commit.
  Files touched by 4a include `check_pure.go`: `heldHasNewWrites` changes its second parameter from
  `sinceNS int64` to `since time.Time` (`newest.After(since)`), and `check_pure_test.go` is edited for
  that signature.
  The `QuietFacts` recorder built in this packet implements all three methods (`Newest`,
  `OriginalSize`, `TailMatches`); only `Newest` is adapted in 4a, while `OriginalSize` and
  `TailMatches` (called from `check` through `appendOriginalFailure`) move in 4b with `check`.
  Add `QuietFacts` (both `Newest` adapters) and the
  `StageBook`/`FileDirectory` reads and `ClearStage` in `evaluate`, `wake` and `where`. A port read takes no ctx, so
  `where.go`'s reads (`Stages`, `Stage`, `SettledOf`), which run on `s.st.WithContext(ctx)` today, keep
  their deadline by construction: `WhereCtx` and `HeldCtx` build their `StageBook` for the call with
  an unexported adapter constructor over that ctx-bound reader (the exported
  `NewStoreStageBook(*store.Store)` stays the default for the shared one), so the deadline
  binding is not lost for the real adapter; a `Config` override replaces it and ignores the ctx, as
  the fake has nothing to cancel. The ledger reads
  of `changedAgainst` and its caller (`Stages`, `CopyOffsets`, `Generation`, the `ChangedSinceSettle`
  fact built in `evaluate`) and the ledger reads of the counts code (`ArchivedTo`, `TornTailOf` in
  `counts.go`) move in 4a, onto `StageBook`, and the `Generations` read of `sessionFacts` in
  `counts.go` becomes a loop of `Generation(file, gen)` for `gen` 1 up to `FileRow.CurGen` (an
  `ErrNotFound` generation is skipped), because `StageBook` has no `Generations` method; the
  `Generations` reads of `settle.go` (the manifest build and `settleBytes`' archive loop) sit inside
  `WriteArchive` and stay on the store inside the real adapter; `changedAgainst` itself stays a pure function of its
  `offset` closure. The two
  `Newest` adapters get distinct constructors (a run-lock one over the `seen` cache, a store-only one
  for the doctor, which MUST NOT take the run lock; the store-only adapter has no consumer in this plan
  because the doctor is out of scope, so it is constructed and unit-tested only; that one unit test
  builds a real store, so it counts in 4a's row as `added_real` 1 and `added_other` 0). Where `wake` and the counts read per-session
  ledger data in one read transaction today, this packet MUST either keep a batch read on `StageBook`
  (the method is named `SettledAndOffsets(sessions []string) (map[string]SettledRow, map[FileGen]int64, error)`;
  it is added by this plan against the 16-method limit, which becomes 17 only if the measurement
  below fails) or show by measurement that per-call reads do not regress the pass. The decision
  rule, using the plan's own method (count first, wall time secondary, each run alone, baseline back
  to back, plain and `-race`): build the per-call version first, run the wake pass over a fixture of
  at least 200 sessions (the packet records the size it picked), and compare the pass's wall time
  and its read transaction count to the batch baseline. The noise width is measured, not assumed:
  run the batch baseline twice back to back and take `band = |t1 - t2| / min(t1, t2)`. The
  regression bound is `per-call time / batch time <= 1 + band`; a result inside the bound is
  reported as "no regression shown", a result above it is a regression. Per-call reads are accepted
  only when the time stays inside the bound in both the plain and the `-race` run AND the read
  transactions per pass do not grow beyond what the batch version used. Otherwise keep the batch
  method and add it as the 17th `StageBook`
  method (the Risks limit is amended in the same commit). If `SettledAndOffsets` is added, the store
  adapter, the `settletest` fake and a contract case (it agrees with `AllSettled` and `CopyOffsets`
  for the same data) are extended in the same commit group.
- **4b, settle and hold.** Add `ArchiveWriter` and `CopyRemover` and their adapters; move
  `settleLocked`, `settleBytes`, `settleClone`, `hold` and the torn-tail commits onto `CommitHeld`,
  `CommitSettled`, `CommitTornReset`, `CommitTornFact`, `WriteArchive`, `RemoveCopies`. The shell keeps
  the order and the lock. The ledger reads of `check` (`Generation`, `TornTailOf`, the torn-tail
  reset and fact commits it makes) move in 4b onto `StageBook`, and the `QuietFacts` calls of `check`
  (`OriginalSize` and `TailMatches`, through `appendOriginalFailure`) move onto the port in 4b;
  the hold read-modify-write of `hold` (`s.st.Stage(c.session)` before
  `CommitHeld`) moves in 4b onto `StageBook.Stage`; `dirty.go` is not touched by any packet: it stays on the store and `Dirty` stays lock-free; the `ArchivedTo` reads of the byte
  archive code (`settleBytes` and the registry versions) stay inside the real `WriteArchive` adapter,
  not on the shell. `Config` gains optional overrides for `ArchiveWriter` and `CopyRemover` (nil means
  the real adapter over `Config.Copier`), so a test can supply a recorder.
  This packet commits the shell effect-log order test: a fake-world byte settle and a clone settle
  whose `EffectLog` snapshot is compared with the exact ordered `Call` slice of the crash-safety order
  (`ClearStage` before the check, `WriteArchive` before `CommitSettled`, `RemoveCopies` after
  `CommitSettled`; for clone, `WriteArchive`, `ReplaceCopy` per clone, `WriteCloneManifest`, then
  `CommitSettled`, per the operator's ruling of 2026-12-10, "1 A"). The clone manifest write moves out
  of `WriteArchive` into the fourth `ArchiveWriter` method, `WriteCloneManifest`, which the shell
  calls; `SettledCommit` gains `Discarded bool`, set by the real adapter at each of `settleClone`'s
  three no-error discard exits, on which the shell returns `(false, nil)` and calls no port after
  `WriteArchive`. The test builds each Settler over a temporary real store and Copier only because
  `settle.New` needs a concrete `*store.Store`; every port it asserts on is a `settletest` recorder and
  nothing is asserted against the real store. It is a required committed test, not a throwaway check.
  Its measurement row counts the byte and the clone case as two test functions, both `added_real`, so
  `added_real` is 2 and `added_other` is 0 for that test (operator, 2026-12-10: "not using a real store
  is a goal of these changes. if we have to keep a test with a real store in the short term, that is
  acceptable."). No wide `Store` interface with a mock is added, because it would rebuild the
  dependency this plan removes. Packet 4d converts these two tests to pure fakes (no real store or
  Copier) once `Config.Store` is optional (operator, 2026-12-10, as above; reconcile of 2026-12-11).
- **4c, removal and extract.** Move `Remove` and `Extract` onto `CommitRemovalPending`,
  `CommitRemoved`, `CommitExtracting`, the `restore_conflict` `CommitHeld` and `ClearStage` with the
  right `Durability`. Removal and extract reclaim nothing (escalation triage, 2026-12-11), so this packet adds no `covered` loop and no `RemoveCopies` call. The `ArchivedTo` and `Generation` reads of the removal code (`remove.go`) move in
  4c onto `StageBook`, and so do the other ledger reads of these two files: the `Stages` reads of
  `remove.go` and the `Stage` and `SettledOf` reads of `extract.go` (the `RemovedCommit.PathCloses`
  the removal builds come from `FileRow.Paths`, which `FileDirectory.FilesOf` returns from the
  store's `CurrentPaths`). `Extract` keeps one write on the store, the `store.TIdent` and
  `store.TPath` journal records it commits per restored file (see "What stays real"): that is
  a carve-out, outside the ports, like the `Recover` loop. Acceptance for 4c: `Remove` and `Extract` write durably only
  through `CommitRemovalPending`, `CommitRemoved`, `CommitExtracting`, `CommitHeld` and `ClearStage`,
  except for that one `Extract` journal write, which stays on `s.st.CommitCtx`.
- **4d, `Config.Store` optional, and the `Tick`, `refresh` and `groups` reads on ports** (reconcile of
  2026-12-11, after packet 5a found that 9 of its 11 census rows could not reach the fake: `settle.New`
  builds the `Settler` from a required `*store.Store` (`st: cfg.Store` and `fs: cfg.Store.FS()`), and
  `Tick`, `refresh`, `groups` and `Recover` read `s.st` directly, so a fake `StageBook` never reaches
  them; operator, 2026-12-10, verbatim: "not using a real store is a goal of these changes. if we have
  to keep a test with a real store in the short term, that is acceptable."). This is a production
  packet and the only one of phase 4 whose purpose is test reach: it lands before any phase 5 move.
  `Config.Store` becomes optional: with a nil `Store`, `settle.New` builds a `Settler` from `Config.Book`
  and `Config.Files` (and the `Quiet`, `ArchiveWriter` and `CopyRemover` overrides of 4a and 4b), takes
  its file system from a `Config` override that the packet adds (the field name is the implementer's
  choice; a `Settler` built with a `Store` keeps `Store.FS()` as today), builds no `Doctor` and skips the
  doctor step of `Tick` (the doctor is out of scope and keeps its own `DoctorDeps`). With a `Store` set, behaviour is unchanged.
  The reads of `New`'s startup stage scan, of `Tick`, of `refresh` and of `groups` go through
  `StageBook` and `FileDirectory`: the `Stages` reads (the startup scan, `Tick`'s read and `refresh`'s
  read) and the `CopyOffsets` read of `refresh` use the existing `StageBook` methods; the `AllFiles`
  and `AllPaths` reads of `groupsFull` become one new `FileDirectory` method, `AllFiles() ([]FileRow,
error)`, which returns every file with its current paths (`FileRow.Paths`), in file id order; its
  named caller is `Tick` (through `groupsFull`). `StageBook` stays at 16 methods; `FileDirectory` goes
  from 2 to 3 of its 4 allowed methods, and the contract suite gains the cases for the new method
  (adapter, `settletest` fake, real and fake runs, in the same commit group). The `Recover` crash
  recovery loop (it reads `AllRanges`, `AllFiles` and `SettledOf`) and the raw-SQL `parse_state` read
  stay on the store, as "What stays real" states, and are skipped when no store is configured (a
  `Settler` without a `Store` makes `Recover` return nil without reading anything). The packet
  inventories every other read of the store reachable from `New`, `Tick`, `refresh` and `groups` (the
  named reads above are the ones the escalation of 2026-12-11 verified; the file tracker of the
  incremental `groups` path, the per-file last-seen and snapshot reads and `s.st.Dir()` are further
  store uses on those paths): it adds no port method beyond the one named (Risks 2), so a read that
  neither an existing `StageBook` method nor `FileDirectory.AllFiles` serves stays on the store, is
  skipped or takes a stated no-store behaviour when no store is configured, and is listed in the
  packet's report with the Phase 5 rows it keeps real (Phase 5, rule for a row that cannot drop its
  real harness). `dirty.go` is not touched (it stays on the store; `Dirty` stays lock-free).
  Acceptance for 4d: every existing test passes without edits other than the two converted tests below;
  the tagged tiers pass unchanged; a `Settler` built with no `Store` and the fake world completes a
  `Tick` over fake ledger reads; the two 4b shell effect-log order tests (the byte settle and the clone
  settle, `TestSettleShellOrder_Bytes` and `TestSettleShellOrder_Clone`) are converted to pure fakes
  (no real store and no Copier, every port a `settletest` recorder, no assertion against a real store),
  so that they stop counting as `added_real`: in 4d's Measurements row they are counted as `moved` 2
  (they leave the real count), and `real_after = real_before - moved + added_real` holds with
  `added_real` counting only the tests 4d adds that build a real harness.

### Phase 5: migrate tests to the fake

- Move tests from the real harness to the fake plus effect log, one census-listed file group per
  packet, each packet a commit group: stage transitions through the table tests, ordering through the
  effect log, removal sequencing, wake and counts that need only ledger reads. Tests on the real-tier
  list stay. In-package tests that adopt `settletest` move to the external `settle_test` package (a
  mechanical move, in its own commit). Phase 5 packets run after packet 4d: a moved test builds its
  `Settler` through the `Config` overrides of 4a, 4b and 4d (`Book`, `Files`, `Quiet`,
  `ArchiveWriter`, `CopyRemover`, no `Store`), and the first Phase 5 packet (5a) exports the shared
  in-package helpers the moved tests need from `package settle` once (or duplicates them once), so
  later packets reuse them and none redoes the export.
- **Reclassification (a row that cannot drop its real harness).** A census row of destination
  `moves to fake` stays in the real harness when, at the moment its Phase 5 packet takes it up, the
  test still needs a real store, copier, parser or file system: it asserts the real archive writer's
  content or compares real SQL paths (the four rows named in "What stays real"), or it reaches a read
  that stays on the store after packet 4d (the `Recover` loop, the raw-SQL `parse_state` read, the
  reads 4d lists as kept, `dirty.go`, which stays on the store, or the doctor, which is out of scope).
  The packet MUST NOT move it, and MUST NOT hide an empty or fake-looking store behind a helper to
  make a census pattern match. It reclassifies the row to `stays real` with a stated reason, by
  changing that test's class in the census's committed per-test input (to `real:<category>`, the
  category naming the reason, for example `archive-content` or `no-port-read`) and re-running the
  census, and it counts the test in its own Measurements row as unmoved (it adds nothing to `moved`),
  so `real_after = real_before - moved + added_real` still holds. The operator ruling of 2026-12-10
  allows a real store in the short term. A row whose test can run on the fake after 4d is moved, not
  reclassified. The final real count that Phase 6 reports includes reclassified rows, and the target
  of at most 25 real tests is replaced by the measured count of 149 real tests of 207 (see "Phase 6
  amendment: the real-tier target").
- The `real_before` of the first Phase 5 packet is the `real_after` of the last Phase 4 row of the
  Measurements table (the 4d row), never a re-count from memory; when a re-run of the census shows a
  different number than that row (a test added to the package since), the packet writes the drift and
  its cause in its row.
- Acceptance: each packet states its before and after counts from the census; no test is deleted
  without a stated replacement; tests that move keep their intent and name or are renamed in a
  separate commit; each row that did not move is listed with its reclassification reason.

### Phase 6: re-measure, value gate, record

- Re-run the census and timing. Decide from the numbers whether a `CopyReader` port (for `check`,
  `extract`, `hashCopy`) is worth adding; if so it is a separate follow-up plan, not part of this one.
- Update the `settle` package comment (the `// Package settle` comment, wherever the package
  declares it) and amend ADR 0123's "No such fake exists yet" sentence (it spans two lines of the ADR
  text, and the ADR's later statement that a fake store is a future cost is checked for staleness
  too) to point at the first fake, in one commit. This edit does not read the re-measurement, so
  the two Phase 6 packets MAY land in either order after phase 5.
- Acceptance: the final measurement table is filled in; the ADR text is accurate.

## Measurement per phase

Method (the same in every phase, so the numbers are comparable to the baseline):

- Count: `cd packages/pg-claude-code-recorder && go test -list '.*' ./internal/settle | rg -c '^Test'`
  for the unit-tier total (add `-tags <tag>` for each tagged tier; the `integration` run adds the
  tests of that tag to the default ones; subtract the default list to get the tag-only count the
  baseline uses), and the phase 0 census command for real-harness tests. Report both, plus the
  per-destination breakdown (real, core table, fake).
- Wall time: from `packages/pg-claude-code-recorder`, `nice -n 10 go test -p 4 -count=1
./internal/settle/...`, plain and `-race`, each run once at a time and in the background
  (`bgrun`, `bgwait`), with the shared build cache the environment exports as `GOCACHE` (a private
  `GOCACHE` only after the documented cache error: "not in std", "cannot open file ... -d" or
  missing `go-build` entries, and then once, for that run). Record the 1-minute load average at the start of each
  run, as the previous plan did, and write down the package time and the per-test sum.
- Because host load changed measured times by 2 to 3 times in the previous plan, a phase result
  MUST be reported as a ratio against a baseline re-run on the same host at the same session
  ("baseline, then phase, back to back"), not against the historical 18.6 s and 64.7 s alone. The
  historical numbers are only context.
- The count is the primary measure (it does not depend on load); wall time is secondary and a wall
  time that is inside the load noise MUST be reported as "no change shown", not as a win.

Every phase reports plain and `-race` times (the validation requires both), each run alone, the
baseline re-run immediately before it. The agent that finishes the phase records the "before" values
(from the previous phase's report, re-run on the day) and the "after" values.

Where it is recorded: in ONE place, the file
`packages/pg-claude-code-recorder/docs/settle-test-census.md`, in a "Measurements" table at its end
with one row per phase and packet (columns: phase or packet, total, unit tier, `real_before`,
`real_after`, `moved`, `added_real`, `added_other`, `contract_real`, `contract_fake`, plain time,
`-race` time, load average at start). The phase 0 packet creates
the table with the baseline row; each later packet appends its own row in its own commit. A packet's
`real_before` is the `real_after` of the previous row of that table (never a re-count from memory),
and its `real_after` is `real_before - moved + added_real` after the census is re-run, so the two must agree or
the packet has a bug.
The census scope and the `added` columns: the destination table covers only the tests present at the
phase 0 baseline, and `real` counts every test function in the package at the time of the run that
builds a real store, copier, parser or file system by the census's own test of that (so it includes added
tests). A test function a packet adds (the contract runs, the fake and recorder unit tests of phases 3,
4a and 4b, any other) is not classified by rules 1 to 4; the packet counts it in its own row:
`added_real` for each added test function that builds a real store, copier, parser or file system
(directly or through a helper, as in rule 2's closure) and `added_other` for every other added test
function. `contract_real` and `contract_fake` are the numbers of contract cases (`t.Run` subtests of
`RunStageBookContract` and `RunFileDirectoryContract`) that passed in the real run and the fake run
of that row; they are never part of `real`, `moved`, `added_real` or `added_other`, and a row that
does not run the suites writes `-` for them. `unclassified` is counted over baseline rows only and
MUST reach zero in phase 0; added tests cannot make it nonzero. The unit of `moved` is the TEST FUNCTION (one `func Test...` counts once,
however many subtests or table rows it has): a test moved to a table row or the fake counts as one
moved test, and a test that is split into several counts as one moved plus the new ones in the
total. The packet report cites the row; it does not restate the numbers anywhere else.

| Phase | Count reported                                                                                                            | Expected direction                                         |
| ----- | ------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------- |
| 0     | 190 total (127 unit tier), real count by census                                                                           | baseline, no change                                        |
| 1     | table rows added; `real_after = real_before - moved`                                                                      | real count falls by exactly the moved tests                |
| 2     | `contract_real`; `real_after = real_before + added_real`                                                                  | total up by the suite only; real count up by `added_real`  |
| 3     | `contract_real` and `contract_fake`; `real_after = real_before`                                                           | total up slightly; real count unchanged                    |
| 4a-4c | real count unchanged (no test edits); recorded operation list identical                                                   | no change; the order check is exact                        |
| 4d    | the two 4b order tests leave the real count (`moved` 2); `real_after = real_before - moved + added_real`                  | real count falls by 2 plus any added test that is not real |
| 5     | per packet `real_after = real_before - moved + added_real`; reclassified rows are unmoved; final count against the target | falls packet by packet, less the reclassified rows         |
| 6     | final census, final times, ratio to the same-day baseline                                                                 | 149 real tests of 207 (amended target)                     |

## Validation per phase

From `packages/pg-claude-code-recorder`, niced and in the background:
`go test -p 4 ./internal/settle/... ./internal/serve/... ./internal/store/... ./internal/copier/...`,
the same with `-race`, `go vet ./...`, `go vet -tags integration ./...`, and the tagged tiers
(`integration`, `crashsweep` and `lockorder`; the `faults.At` tests run inside the `crashsweep` and `integration` gates, and there is no separate faults gate) after each of phases
2, 4a, 4b, 4c, 4d and 5, each through its own gate named in "What stays real". Pre-commit hooks pass on
the changed files. The tagged tiers MUST NOT be pulled into the unit gate.

## Invariants every phase MUST preserve

The list in the previous plan, unchanged: byte-mode and clone-mode write order, `Recover` under the
run lock, lock order (run lock, then copier lock; `Dirty` and `LiveChanged` never take the run lock),
removal order, the six `Hooks` and the 15 distinct `faults.At` points. In addition: no port method takes or
returns a store handle, and the fake never claims a durability property.

## Out of scope

Changes to `internal/store` or `internal/copier` internals; a `CopyReader` port (decided at phase 6);
moving the exported types that `serve` and `cmd` import; the doctor's own dependencies (`DoctorDeps`
already exists); mutation testing.

## Approval

On approval, the operator unblocks running `plan-decompose` on this plan, one packet group per
phase, and wiring the resulting docket as a blocker of the settle maximum-extraction feature work.
