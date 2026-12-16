# pg-desk matter Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or
> superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`)
> syntax for tracking.

**Goal:** Add the `matter` entity to `pg-desk`: a small record with typed links stored in its own
facts, the `pg-desk matter` verbs, export and import, `status` and `doctor` reporting, and the
agent skill and rule that make agents read a matter and add links without being told which kinds
to check.

**Architecture:** A matter is an `entity` row of type `matter` whose facts hold title,
description, status, tags, external refs and `links[]`. All matter writes run inside one store
transaction object (`MatterTxn`) under one group lock; it writes the row, its `derived:matter`
xref rows and its change record together. A read builder assembles the matter view from the facts
plus reverse lookups. Every all-entity walk skips the type.

**Tech Stack:** Go (module `packages/pg-desk`), cobra, SQLite through `pg-sqlite`
(`modernc.org/sqlite`), `github.com/phillipgreenii/x/exitcode`, Nix checks, a Claude marketplace
plugin.

**Spec:** `docs/superpowers/specs/2026-11-18-pg-desk-matter-design.md` (approved 2026-12-16) and
`docs/adr/0138-a-matter-is-a-pg-desk-owned-entity-whose-links-live-in-its-own-facts.md`. The
behavior doc written in Task 1 becomes the source of truth and wins on disagreement.

## Global Constraints

- Public repository: no employer-specific names, hosts, keys or real people in code, tests,
  comments or docs. Test data uses `acme/api`, `ABC-9`, `example-actor`, `example.com`.
- No bead ids anywhere in the repository (code, docs, commit messages).
- Behavior docs land first (Task 1); a later task that finds the doc wrong edits it in the same
  commit.
- Exit codes are the shared `x/exitcode` values only: 0, 1 (unexpected only), 2 `Usage`,
  3 `Unavailable`, 4 `NotFound`, 7 `Config`, 9 `Busy`, 11 `Conflict`.
- JSON contracts: `pg-desk.matter/v1`, `pg-desk.matter-list/v1`, `pg-desk.matter-export/v1`,
  `pg-desk.matter-import/v1`, additive-only, each with `contract` and `verb`; `pg-desk.view/v1`
  gains `known` on links.
- `show`, `list` and `history` open the store with `deskStoreOpenReadOnly` and never call the
  network. `export` writes one `meta` key and is a writing verb.
- The matter verbs emit nothing over OpenTelemetry or Prometheus, like every CLI verb but `serve`.
- `internal/store` MUST NOT import `internal/matter`; store tests build `XrefLink` literals.
- Every test is a unit test: one process, real SQLite in `t.TempDir()`, no build tag. Tests that
  drive `rootCmd` run serially (it holds shared flag state); concurrency tests drive the
  `applyMatterWrite` core with separate store handles.
- Go test runs: `cd packages/pg-desk && nice -n 10 go test -p 4 <pkgs>`, with
  `GOCACHE=/Volumes/gitrepos/build_tmp/shared/go-build` when `go env GOCACHE` differs. A
  whole-module run (`./...`) goes through `bgrun NAME -- …` and `bgwait NAME --timeout 540`.
- Commit through the hooks (`git add -A`, `pg-hooks fix`, `git commit`); never `--no-verify`.

## Review Focus

1. **Ref spellings.** An agent writes `17`, `matter:17`, `MATTER:17` or `17` with surrounding
   spaces; a PR as `123`, `#123`, `acme/api#123` or its URL. Every verb taking a ref accepts the
   same spellings and refuses `#17` and `017` with 2. Pinned in Task 2 (`TestParseIDSpellings`)
   and Task 6 (`TestMatterRefSpellingsEveryVerb`).
2. **Two agents linking at once.** Two `matter add 17 pr:123` race; one writes, the other reports
   `already_present` and exits 0; the facts hold one link. Pinned in Task 6
   (`TestApplyMatterWriteConcurrentSameLink`).
3. **Hand-edited or foreign export.** An unknown facts field, an unknown contract version, CRLF
   line endings, a trailing blank line. Unknown fields and versions are 2 naming them; CRLF and a
   trailing newline are accepted. Pinned in Task 8 (`TestImportTolerance`).
4. **Awkward titles and tags.** A title with a newline, a 201-character title, an emoji tag, an
   upper-case tag. Newline and over 200 characters are 2; tags are lowercased; anything outside
   `[a-z0-9-]` is 2. Pinned in Task 2 (`TestFactsValidateEdges`).
5. **A matter whose members are all unknown.** After an import into a fresh store, `show` lists
   every member with `known` false and a `not_stored[]` refresh remedy and exits 0, and
   `list --member` still finds the matter. Pinned in Task 7 (`TestShowAllMembersUnknown`).

---

## File Structure

| Path (under `packages/pg-desk` unless rooted)                                                                   | Responsibility                                                                  |
| --------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------- |
| `/docs/behavior/pg-desk/matter.md`                                                                              | New behavior doc, `INV-MATTER-*`                                                |
| `/docs/behavior/pg-desk/{README,store-schema,links,show,history,attention,changes,config,operator-commands}.md` | Edits named in the spec                                                         |
| `internal/matter/` (`id.go`, `facts.go`, `links.go`)                                                            | Pure model: ids, targets, facts, validation, link set ops, row stubs            |
| `internal/store/changelog.go`                                                                                   | Factor `writeEntityTx` out of `writeEntity`                                     |
| `internal/store/matter.go`                                                                                      | `MatterTx`, `MatterTxn`, counter, lock, listing, export meta                    |
| `internal/store/{entity.go,entity_focus.go,cursor.go}`                                                          | Listing exclusion, prune exemption                                              |
| `internal/classify/local.go`                                                                                    | Skip `matter` ends in `LinkRecords` and `PropagationRecords`                    |
| `internal/pipeline/links.go`                                                                                    | `source_type` `matter` and id normalization                                     |
| `internal/changes/title.go`                                                                                     | `TitleFromFacts` case for `matter`                                              |
| `internal/matterview/build.go`                                                                                  | The read: direct, reached, related, matters around                              |
| `internal/config/config.go`                                                                                     | `matter.reach_cap`                                                              |
| `pkg/deskapi/{matter.go,view.go}`, `schemas/`, `testdata/golden/`                                               | Contracts, `known`, goldens                                                     |
| `cmd/pg-desk/matter*.go`                                                                                        | The `matter` group and its verbs                                                |
| `cmd/pg-desk/{link.go,show_typed.go,doctor.go,status.go,verbs_schema2_test.go}`                                 | Remedy, typed show, refresh skip, doctor, status, verb classes                  |
| `share/pg-desk/safe-verbs.txt`, `share/tldr/pages.common/pg-desk-matter.md`, `default.nix`                      | Verb registry and tldr                                                          |
| `/home/programs/pg-desk/default.nix`, `/tests/pg-desk-tldr-registration.nix`                                    | tldr registration                                                               |
| `/packages/claude-extended-tool-approver/internal/{cmddesc/registry_workplace.go,embeddedspecs/data/*}`         | Approver model, embedded spec, help hash                                        |
| `/claude-marketplace/pg-desk/`                                                                                  | Plugin and `matter` skill                                                       |
| `/claude-marketplace/pg-claude-extended-tool-approver/.claude-plugin/plugin.json`                               | `"uses": ["pg-desk"]`                                                           |
| `/home/programs/agent-rules/pgii-agent-rules.md`                                                                | Always-on rule                                                                  |
| `/flake.nix`                                                                                                    | `binaryOwners` (the marketplace already includes all of `./claude-marketplace`) |

---

### Task 1: Behavior docs

**Files:**

- Create: `docs/behavior/pg-desk/matter.md`
- Modify: the docs in the File Structure row; `README.md`'s scope, docs table and its "Telemetry
  declaration" (a "Matter verbs" bullet: no OTel or Prometheus, change-log records only, no actor)

**Interfaces:**

- Produces: invariants written `**INV-MATTER-<n>.**`, cited by test comments in Tasks 2 to 9; the
  list of all-entity walks the exclusion covers (Task 4's table copies it).

- [ ] **Step 1:** Write `matter.md` from the spec's Design section: stories, journeys and RFC 2119
      invariants, one per testable rule (ids, facts, columns, versions and kinds, history, relations,
      derived rows, duplicates and absences including mixed refs, targets, PR repository limit,
      `source` join, generic-verb refusal, pipeline exclusion, the read, finding, changing, closed
      rules, lock and its 5 s wait, export and its `meta` time, import checks and precedence and its
      answer, flags, exit codes, remedies, `status` and `doctor` lines). No code paths.
- [ ] **Step 2:** Edit the other docs as the spec lists. `operator-commands.md`'s move-aside
      runbook gains: export matters, move the store aside, import into the new store before agents
      resume, check `status`.
- [ ] **Step 3:** Run `pg-hooks run pre-commit docs/behavior/pg-desk/*.md`. Expected: exit 0.
- [ ] **Step 4:** Commit `docs(pg-desk): behavior docs for the matter entity`.

### Task 2: The pure matter model

**Files:**

- Create: `internal/matter/id.go`, `facts.go`, `links.go`, and a `_test.go` for each

**Interfaces:**

- Consumes: `store.XrefLink` (type only)
- Produces:
  - `const EntityType = "matter"`
  - `type ID int64`; `func ParseID(s string) (ID, error)`; `func (id ID) Ref() string` (`"matter:17"`); `func (id ID) String() string` (`"17"`)
  - `type Relation string`; `RelIncludes = "includes"`, `RelParent = "parent"`, `RelRelated = "related"`
  - `type Target struct{ Type, ID string }` (JSON `{"type","id"}`); `func (t Target) Ref() string`
  - `func ParseTarget(s string, ticketPatterns []string) (Target, error)` — `matter:` targets via `ParseID`; `issue:` keys matching a pattern case-insensitively are upper-cased; `pr:` ids are left for the caller to resolve
  - `type Link struct{ Relation Relation; Target Target }`
  - `type ExternalRef struct{ URL, Label string }`
  - `type Facts struct{ Title, Description, Status string; Tags []string; ExternalRefs []ExternalRef; Links []Link; CreatedAt, CreatedBy, ClosedAt, ClosedBy, CloseReason string }`, marshalled under a top-level `"matter"` key; `func DecodeFacts(b []byte) (Facts, error)` uses `DisallowUnknownFields`
  - `func NormalizeTag(s string) (string, error)`
  - `type ValidationError struct{ Field, Msg string }`; `func (f Facts) Validate() error` (the per-line checks)
  - `func (f *Facts) AddLink(l Link) bool`, `RemoveLink(l Link) bool`, `AddTag(t string) bool`, `RemoveTag(t string) bool`, `AddRef(r ExternalRef) bool`, `RemoveRef(url string) bool`, `SetParent(p *ID) bool` (true when changed)
  - `func CanonicalRelated(a, b ID) (owner, other ID)` (owner is the lower id)
  - `func LinkRows(f Facts) []store.XrefLink` — stubs with only `ToType`, `ToID`, `Relation`, `Evidence: "facts"`; the store stamps the rest

- [ ] **Step 1: Failing tests.**
  - `TestParseIDSpellings`: `17`, `matter:17`, `MATTER:17`, `" 17 "` → 17; `0`, `-1`, `017`, `#17`, `x`, `matter:` → error.
  - `TestIDNeverTicketShaped`: for each pattern in `internal/config/testdata/config.example.yaml`'s `ticket_patterns`, `ticketkey.MatchesShape` is false for `17`, `matter:17` and `MATTER:17`.
  - `TestParseTarget` (patterns `["ABC-[0-9]+"]`; the match upper-cases the input before `ticketkey.MatchesShape`, which is case-sensitive): `issue:abc-9` → `ABC-9`; `issue:bd-x1y` unchanged; `thread:C1/1.5` unchanged; `widget:1` → error; `matter:017` → error.
  - `TestFactsRoundTrip`: marshal then decode equals input; an unknown field → error naming it.
  - `TestFactsValidateEdges`: title with `\n` → `title`; 201 runes → `title`; 200 ok; `NormalizeTag("Ops")` → `ops`; `🚀` → `tags`; two parents → `links`; relation `blocks` → `links`; `includes` of a `matter` → `links`; `parent` of a non-matter → `links`; status `done` → `status`; closed fields while open → `status`.
  - `TestLinkSetOps`: add twice → true then false; remove absent → false; tags stay sorted and unique; `SetParent` same value → false.
  - `TestCanonicalRelated`: `(9,4)` → `(4,9)`.
  - `TestLinkRows`: one stub per link, fields copied, `Repo`/`FromID`/`Origin` empty.
- [ ] **Step 2:** Run `nice -n 10 go test -p 4 ./internal/matter/`. Expected: FAIL (undefined).
- [ ] **Step 3:** Implement. Tags match `^[a-z0-9][a-z0-9-]{0,39}$` after `strings.ToLower`;
      titles are 1 to 200 runes with no `\r` or `\n`.
- [ ] **Step 4:** Run the tests. Expected: PASS.
- [ ] **Step 5:** Commit `feat(pg-desk): pure matter model`.

### Task 3: The store transaction, counter, lock and pruning exemption

**Files:**

- Modify: `internal/store/changelog.go` (extract `writeEntityTx(ctx, tx, e, expectedVersion, explicitVersion, firstSeenAt, …)` from `writeEntity`, which keeps its behavior by calling it), `internal/store/cursor.go` (`PruneChangeLog`)
- Create: `internal/store/matter.go`, `internal/store/matter_test.go`

**Interfaces:**

- Consumes: `ReplaceDerivedXrefsTx`, `AppendChangeLogTx`, `NewLocker`
- Produces:
  - `const EntityTypeMatter = "matter"`; meta keys `matter.last_id`, `matter.last_export_at`
  - `func (s *Store) MatterTx(ctx context.Context, repo string, fn func(t *MatterTxn) error) error` — one write transaction; commits when `fn` returns nil, rolls back otherwise
  - `type MatterWrite struct{ ID int64; Facts json.RawMessage; ExpectedVersion int64; ImportVersion int64; FirstSeenAt string; Kind string; Active bool; Links []XrefLink; At string }` (`ID` 0 allocates; `ImportVersion` > 0 writes at that version; `Kind` empty writes no record)
  - `func (t *MatterTxn) Get(id int64) (Entity, bool, error)`
  - `func (t *MatterTxn) List() ([]Entity, error)` (numeric id order)
  - `func (t *MatterTxn) Write(w MatterWrite) (id, version int64, err error)` — allocates the id when 0, writes the row (`repo`, `as_of` = `At`, `content_hash` = sha256 of facts, `active`, `first_seen_at` = `FirstSeenAt` or `At`, `hydrated_at`/`backend`/`watched`/`list_fp` NULL, `stale` 0), stamps each link with `Repo`, `FromType` `matter`, `FromID`, `Origin` `derived:matter`, `FirstSeen`/`LastConfirmed` = `At`, replaces the derived rows, appends the record (origin `pg-desk`) at the new version
  - `func (t *MatterTxn) ReplaceRows(id int64, links []XrefLink, at string) error` (rows only; no version, no record)
  - `func (t *MatterTxn) RaiseCounter(atLeast int64) error`; `func (t *MatterTxn) Counter() (int64, error)`
  - `func (t *MatterTxn) LinksTo(repo, toType, toID string) ([]XrefLink, error)`
  - `func (s *Store) ListMatters(ctx context.Context, repo string) ([]Entity, error)` and `func (s *Store) MatterCounter(ctx context.Context) (int64, error)` (read-only callers)
  - `func (s *Store) SetMatterExportedAt(ctx context.Context, at string) error`; `func (s *Store) MatterExportedAt(ctx context.Context) (string, bool, error)`
  - `func MatterLock(st *Store, repo string, timeout time.Duration) (unlock func(), err error)` — `NewLocker(LockerOptions{LockDir: filepath.Dir(st.Path()), Timeout: timeout}).Lock(repo, "matter", "*")`

- [ ] **Step 1: Failing tests** (all `package store`, `XrefLink` literals):
  - `TestMatterWriteAllocatesIDs`: three writes → 1, 2, 3; a fourth inside a `fn` that then returns an error → counter stays 3; the next → 4.
  - `TestMatterWriteColumns`: every column as listed; version 1; one record of the given kind.
  - `TestMatterWriteKinds`: kinds `matter_updated`, `matter_closed`, `matter_reopened` each append one record and bump the version; `Kind` empty appends none.
  - `TestMatterWriteImportVersion`: `ImportVersion` 7 and `FirstSeenAt` X → row at 7, `first_seen_at` X, one `matter_imported` record at 7.
  - `TestMatterWriteStampsLinks`: a create (`ID` 0) with two stub links → rows carry the new id, repo, origin and time; a second write with one link removes the other; another entity's rows untouched.
  - `TestMatterReplaceRowsOnly`: rows rewritten; version and change log unchanged.
  - `TestMatterTxOneTransaction`: three `Write` calls then an error → no row, no record, counter unchanged.
  - `TestMatterConcurrentCreates`: two `*Store` handles on one file, each `MatterLock` + `MatterTx` in a goroutine → ids 1 and 2.
  - `TestMatterLockTimeout`: holder + second `MatterLock` with 10 ms → `errors.Is(err, ErrLockTimeout)`.
  - `TestMatterExportedAt`: unset → not found; set → read back.
  - `TestPruneKeepsMatterRecords`: old `matter` and `pr` records, no consumer → only the `pr` ones are pruned.
- [ ] **Step 2:** Run `nice -n 10 go test -p 4 ./internal/store/ -run 'Matter|PruneKeeps'`. Expected: FAIL.
- [ ] **Step 3:** Implement. `PruneChangeLog`'s DELETE gains `AND entity_type <> 'matter'`. The
      counter is read and written with `SELECT`/`INSERT … ON CONFLICT DO UPDATE` on `meta` inside the
      transaction.
- [ ] **Step 4:** Run `nice -n 10 go test -p 4 ./internal/store/`. Expected: PASS,
      `TestFreshStoreShape` unchanged.
- [ ] **Step 5:** Commit `feat(pg-desk): matter transaction, counter and lock in the store`.

### Task 4: Keep matters out of the pipeline

**Files:**

- Modify: `internal/store/entity.go` (`ListEntities`, `ListEntityFlow`), `internal/store/entity_focus.go` (`ListEntitiesForFocus` and its fallback), `internal/classify/local.go`, `cmd/pg-desk/show_typed.go` (`refreshForShow`), `internal/changes/title.go`
- Test: a `matter_exclusion_test.go` in each of `internal/store`, `internal/pipeline`, `internal/changes`, `internal/attention`, `internal/metrics`, `internal/gather`, `internal/focus`, `internal/dependency` and `cmd/pg-desk` (the walk functions are mostly unexported, so each package tests its own)

**Interfaces:**

- Consumes: `MatterTx`
- Produces: the three listings never return `matter`; `CountEntities` still counts it; `LinkRecords` and `PropagationRecords` return no target of type `matter`; `TitleFromFacts` returns a matter's title

- [ ] **Step 1: Failing tests** (the spec's negative controls):
  - `TestListingsSkipMatter`: the three listings omit a stored open matter; `CountEntities` includes it.
  - `TestPipelineAppendsNothingOnMatter` (`internal/pipeline`): persisting a bead whose link set gains, then loses, `source → matter:1`, and a member PR's change through `entity_change` and `feed_row`, append no `change_log` row with `entity_type = 'matter'` (assert on rows).
  - `TestMatterWriteAppendsNothingOnMembers`: a matter write with `includes` links appends no row for the members.
  - `TestObserveSkipsMatter` (`internal/changes`): no due entry and no metric series labelled `matter`.
  - `TestAttentionSkipsMatter`: `attention.Project` yields no view and no trace for it.
  - `TestWalksSkipMatter`, one table per package over that package's callers in Task 1's walk list (`gatherStackParents`, `resetReplay`, `diffListed`, `sweep`, `reconcileLocal`, `unflaggedInstance`, `recordListedUnflagged`, `backfillBackend`, `focusProbeEntity`, `typedOpenList`, `doctorIssueGates`, `baselineOpenMembers`, `doctorIssueStatusCategory`, `WatchedEntitiesFromStore`, `OrphanEntities`, `focus.Repair`, `OwningEntityIDs`, `NewIssueDependents`, `(*dependency.Context).index`), each run over a store holding one matter and asserting the matter is not in its output or effects.
  - `TestShowRefreshSkipsMatter`: `pr show --refresh` with an including matter → the connector fake is not called for it; no hydration recorded.
  - `TestTitleFromFactsMatter`.
- [ ] **Step 2:** Run the new tests. Expected: FAIL.
- [ ] **Step 3:** Add `AND entity_type <> 'matter'` to the three listing queries; filter `matter`
      ends in the two classify functions; `continue` on a `matter` link in `refreshForShow`; add the
      `matter` case to `TitleFromFacts`.
- [ ] **Step 4:** Run the whole module through `bgrun pgdesk-t4 -- bash -c 'cd packages/pg-desk && nice -n 10 go test -p 4 ./...'` and `bgwait pgdesk-t4 --timeout 540`. Expected: `DONE exit=0`.
- [ ] **Step 5:** Commit `feat(pg-desk): keep matters out of the gather pipeline`.

### Task 5: The read model and `matter.reach_cap`

**Files:**

- Create: `internal/matterview/build.go`, `build_test.go`; `pkg/deskapi/matter.go`; `pkg/deskapi/schemas/matter.schema.json`, `matter-list.schema.json`
- Modify: `internal/config/config.go`, `internal/config/testdata/config.example.yaml`

**Interfaces:**

- Consumes: `matter.Facts`, `ListXrefLinksFrom`, `ListXrefLinksTo`, `cfg.RepoRemotes()`, the resolvers in `internal/dependency`
- Produces:
  - config: `type MatterConfig struct{ ReachCap *int }` (YAML key `reach_cap`) as `Config.Matter` (YAML key `matter`); `const DefaultMatterReachCap = 20`; `func (c *Config) MatterReachCap() int`; validation `matter.reach_cap %d must be positive`
  - deskapi: `MatterContract = "pg-desk.matter/v1"`, `MatterListContract = "pg-desk.matter-list/v1"`;
    `type ExternalRef struct{ URL, Label string }`;
    `type MatterHead struct{ ID int64; Ref, Title, Description, Status string; Tags []string; ExternalRefs []ExternalRef; CreatedAt, CreatedBy, ClosedAt, ClosedBy, CloseReason string }`;
    `type MatterRef struct{ ID int64; Ref, Title, Status string; Tags []string }`;
    `type Member struct{ Type, ID, Title, State, URL, SnapshotAt string; Stale, Known, Truncated bool; Via *Via }`;
    `type Via struct{ From, Relation, Direction string }`;
    `type NotStored struct{ Type, ID, Remedy string }`;
    `type Counts struct{ Direct, Reached, Related, NotStored int }`;
    `type Change struct{ Ref, Result string }`;
    `type MatterView struct{ Contract, Verb string; Version int64; Matter MatterHead; Parent *MatterRef; Children, Related []MatterRef; Members, RelatedItems []Member; NotStored []NotStored; Counts Counts; AsOf string; Changes []Change }` (JSON keys snake_case; `changes` omitted when empty);
    `type MatterListItem struct{ MatterRef; Parent \*int64; Members int }`; `type MatterList struct{ Contract, Verb string; Matters []MatterListItem }`
  - `type Reader interface{ /* the store methods Build calls */ }`; `func Build(ctx context.Context, r Reader, cfg *config.Config, repo string, e store.Entity, depth int) (*deskapi.MatterView, error)`
  - `func MembersOf(ctx context.Context, r Reader, cfg *config.Config, repo string, e store.Entity) (direct, reached []deskapi.Member, err error)`

- [ ] **Step 1: Failing tests.**
  - `TestBuildDirect`: `includes` targets and a bead whose `source` is the matter are direct.
  - `TestBuildReachedRelations`: table over `work`, `jira`, `source`, `mentions`, external `references`, both directions → reached with `via`.
  - `TestBuildRelatedItems`: stored `depends_on`; a PR stack dependency and a bead blocking dependency derived at read time; a member's `parent` → `RelatedItems`, not members.
  - `TestBuildDepthZero`; `TestBuildNoSecondHop`.
  - `TestBuildHubCap`: 20 `jira` links from one member are kept; 21 → none by that relation and `Truncated`.
  - `TestBuildIncomingAcrossRepos`: an issue member with an incoming `jira` row from a PR in a second configured repository → reached.
  - `TestBuildMatterEndNotReached`: the bead's `source` back to the matter is not a member.
  - `TestBuildMattersAround`: parent; children from rows; related from either side; none expanded.
  - `TestBuildOrder`: direct first, then type, then id; `via` chosen by relation order then id.
  - `TestBuildCycleEnds`: two members linking each other → finite.
  - `TestBuildReadsFacts`: with the derived rows deleted by hand, direct members still come from the facts.
  - `TestReachCapConfig`: missing → 20; `0` and `-1` → validation error.
  - `TestMatterContractGoldens` (`pkg/deskapi`): `MatterView` and `MatterList` round-trip their goldens under `testdata/golden/` and validate against their schemas, as `TestGoldenView` does for the view.
- [ ] **Step 2:** Run `nice -n 10 go test -p 4 ./internal/matterview/ ./internal/config/ ./pkg/deskapi/`. Expected: FAIL.
- [ ] **Step 3:** Implement. Incoming lookups call `ListXrefLinksTo` once per configured
      repository; outgoing lookups use the member's own repository.
- [ ] **Step 4:** Run the tests. Expected: PASS.
- [ ] **Step 5:** Commit `feat(pg-desk): matter read model and reach cap`.

### Task 6: The `matter` group: write verbs

**Files:**

- Create: `cmd/pg-desk/matter.go` (group, ref parsing, error mapping, JSON output, lock helper), `cmd/pg-desk/matter_write.go`, `cmd/pg-desk/matter_write_test.go`, `cmd/pg-desk/matter_help_test.go`
- Modify: `cmd/pg-desk/main.go` (register), `cmd/pg-desk/link.go` (remedy line on a `matter:` end), `cmd/pg-desk/verbs_schema2_test.go` (`verbClasses` for the eight verbs), `share/pg-desk/safe-verbs.txt` (regenerated)

**Interfaces:**

- Consumes: Tasks 2, 3 and 5; `actorFor`, `resolveJSONOutput`, `resolvePRRef`, `openDeskStore`, `exitcode`
- Produces:
  - `func newMatterCmd() *cobra.Command` with `create`, `update`, `add`, `remove`, `relate`, `unrelate`, `close`, `reopen` (Tasks 7 and 8 add the rest)
  - `var matterLockTimeout = store.LockDefaultTimeout` (test seam)
  - `type matterError struct{ code int; msg, remedy string }` with `ExitCode() int`
  - `func parseMatterTarget(cfg *config.Config, s string) (matter.Target, error)` — `pr:` through `resolvePRRef`, refusing a non-primary repository with 2 and the remedy `matter links take PRs in <primary> only; record it with: pg-desk matter update <n> --add-ref <url>`
  - `type matterMutation func(f *matter.Facts, t *store.MatterTxn) ([]deskapi.Change, error)`
  - `func applyMatterWrite(ctx context.Context, st *store.Store, cfg *config.Config, id matter.ID, kind string, mutate matterMutation) (*deskapi.MatterView, error)` — takes `MatterLock`; inside one `MatterTx` reads, mutates, validates and writes (or writes nothing when no change is `added`/`removed`/`updated`), doing every in-transaction read (the cycle check, closed sides, `source` members through `LinksTo`) through `MatterTxn`; after the commit, still under the lock, builds the view with `changes[]` and `version` (the store pool has one connection, so `matterview.Build` MUST NOT run inside the transaction)
  - `func printMatter(cmd *cobra.Command, verb string, v *deskapi.MatterView) error` (JSON or human text)

- [ ] **Step 1: Failing tests** (serial, through `rootCmd` with the open seams, JSON via `PG_DESK_OUTPUT=json`, unless named otherwise):
  - `TestMatterCreate`: title, description, `--add-tag`, `--parent`, `--add`, `--add-ref` (and the `--tag`/`--ref` aliases) → the view with `verb` `create`, `changes[]`, one `matter_created`, exit 0.
  - `TestMatterKindsPerVerb`: `update` (one `matter_updated`), `close`, `reopen` each one record; an `update` that changes nothing → none.
  - `TestMatterAllOrNothing`: one bad ref in `create --add`, `add` and `relate` → 2, every bad ref named, nothing written, counter unchanged.
  - `TestMatterActor`: `create`/`close` use `cfg.Actor`; `--actor` overrides; neither → 7 with the remedy; `add --actor x` → 2.
  - `TestMatterRefSpellingsEveryVerb`: the Review Focus 1 table over `show`, `add`, `remove`, `relate`, `update --parent`, `create --add` (PR spellings: `pr:123`, `pr:#123`, `pr:acme/api#123`, the URL; `pr:other/repo#5` with `other/repo` configured → 2 and the remedy).
  - `TestMatterDuplicates`: repeat `add`; `relate 9 4` after `relate 4 9`; the same parent; `--add-tag` present; `--add-ref` present; `add` of a `source` member; `add 1 <present> <new>` → each 0, `already_present` for the present ones, `added` for the new one, no record for an all-present call.
  - `TestMatterAbsences`: `remove` absent; `remove 1 <absent> <present>` (nothing removed); `unrelate` absent; `--remove-tag`/`--remove-ref` absent; `--no-parent` with none; missing matter; missing `matter` target → each 4.
  - `TestMatterClosedRefusesEveryWrite`: a table over `update`, `add`, `remove`, `relate`, `unrelate`, `close` on a closed matter → 11; `reopen` → 0.
  - `TestMatterConflicts`: parent self and descendant → 11; closed parent → 11; `remove` of a `source`-only member → 11 with its remedy; `relate`/`unrelate` with a closed side → 11.
  - `TestMatterClosedRules`: close keeps links; an open child leaves a closed parent; closing a parent leaves children open; reopen removes the closed fields.
  - `TestMatterRelateEitherSide`: `unrelate 9 4` removes a link stored on 4.
  - `TestMatterNextWriteRewritesRows`: tamper a row; any `update` → rows equal facts again.
  - `TestMatterLockBusy`: hold `MatterLock`; set `matterLockTimeout` to 10 ms; `add` → 9, nothing written.
  - `TestApplyMatterWriteConcurrentSameLink` (not through `rootCmd`): two goroutines call `applyMatterWrite` on two store handles adding `pr:123` → one link; one result `added`, one `already_present`.
  - `TestGenericLinkRefusesMatter`: `pr link add pr:123 matter:1` and `link remove` → 2 with the remedy text `use pg-desk matter add`; rows unchanged.
  - `TestMatterHelpDocumentsExitCodes`: group and each leaf help list the codes the verb can return (0, 2, 3, 4, 7, 9, 11 as applicable) and an example, and no code it cannot return, as `focus_help_test.go` checks.
  - `TestMatterVerbsAbsent`: `link`, `refresh`, `open`, `annotate`, `annotation-items`, `suppress`, `unsuppress`, `changes`, `changes-ack`, `consumer`, `hide`, `unhide`, `wip` are not registered under `matter`.
- [ ] **Step 2:** Run `nice -n 10 go test -p 4 ./cmd/pg-desk/ -run 'Matter|GenericLink'`. Expected: FAIL.
- [ ] **Step 3:** Implement. Register the group directly, not through `typedEntityTypes`.
- [ ] **Step 4:** Add the eight verbs to `verbClasses` (all writes), run with
      `PG_DESK_UPDATE_SAFE_VERBS=1` once, then run `./cmd/pg-desk/` without it. Expected: PASS.
- [ ] **Step 5:** Commit `feat(pg-desk): matter write verbs`.

### Task 7: Read verbs, typed show and the `source` join

**Files:**

- Create: `cmd/pg-desk/matter_read.go`, `cmd/pg-desk/matter_read_test.go`, `cmd/pg-desk/testdata/matter_show.golden.json`, `matter_show.golden.txt`, `matter_list.golden.json`
- Modify:
  - `internal/pipeline/links.go`
  - `pkg/deskapi/view.go` (a `Known bool` field on `Link`, JSON key `known`, always present) and
    `pkg/deskapi/schemas/view.schema.json`
  - the view contract goldens under `pkg/deskapi/testdata/golden/`
  - `cmd/pg-desk/show_typed.go`
  - `cmd/pg-desk/open_test.go`: `withOpenSeams` also sets `deskStoreOpenReadOnly`, opening
    `store.OpenReadOnly` on the `Path()` of the store `openFresh()` returned
  - `cmd/pg-desk/verbs_schema2_test.go` and `share/pg-desk/safe-verbs.txt` (the three read verbs,
    read-only)

**Interfaces:**

- Consumes: `matterview.Build`, `matterview.MembersOf`, `deskStoreOpenReadOnly`
- Produces: `show`, `list`, `history`; `sourceEntityTypes` includes `matter`; `func normalizeMatterSourceID(id string) (string, bool)`

- [ ] **Step 1: Failing tests.**
  - `TestMatterShowGolden`: the spec's sketch data → golden JSON and golden human text.
  - `TestMatterReadVerbsReadOnly`: `show`, `list` and `history` with a connector fake that fails if called; the store file bytes are identical before and after.
  - `TestMatterList`: default `open`; `--tag a --tag b` needs both; `--parent`; `--member` direct and reached; `--member` on an item whose only matter is closed finds it (default `all`); golden JSON.
  - `TestMatterHistory`: newest first; includes `matter_imported` (seeded through `MatterTx`); `--limit 1`; `--json`; missing → 4.
  - `TestShowAllMembersUnknown`: every member not stored → `known` false, `not_stored[]` with the `pg-desk <type> refresh <id>` remedy, exit 0; `list --member` on one of them finds the matter.
  - `TestSourceTypeMatter`: `source_id` `17` and `matter:17` → link to `matter:17`; `017` and `x` → none; metadata removed → gone.
  - `TestTypedShowListsMatters`: `pr show`, `issue show` and `thread show` each list a matter that includes the item directly, with its title, and not one that only reaches it; a bead's `source` to a missing matter shows `known` false.
- [ ] **Step 2:** Run the new tests. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Regenerate the typed-show goldens with `PG_DESK_UPDATE_GOLDEN=1`, then copy each
      regenerated `cmd/pg-desk/testdata/show_*.golden.json` over its `pkg/deskapi/testdata/golden/view_*.json`
      twin (`TestProducerGoldensAreTheContractGoldens` requires them equal); the diff MUST add only `known`. Classify the three verbs and
      regenerate the safe verbs. Run `./cmd/pg-desk/ ./pkg/deskapi/ ./internal/pipeline/`, then the
      consumers of `pkg/deskapi`: `bgrun deskapi-consumers -- bash -c 'cd packages/pg-decider && nice -n 10 go test -p 4 ./... && cd ../pg-router && nice -n 10 go test -p 4 ./...'` and `bgwait deskapi-consumers --timeout 540`. Expected: PASS and `DONE exit=0`.
- [ ] **Step 5:** Commit `feat(pg-desk): matter show, list and history; source join; known on view links`.

### Task 8: Export and import

**Files:**

- Create: `cmd/pg-desk/matter_export.go`, `matter_import.go`, `matter_export_test.go`, `cmd/pg-desk/testdata/matter_export.golden.jsonl`, `matter_import.golden.json`; `pkg/deskapi/schemas/matter-export.schema.json`, `matter-import.schema.json`
- Modify: `pkg/deskapi/matter.go`; `cmd/pg-desk/verbs_schema2_test.go` and `share/pg-desk/safe-verbs.txt` (both verbs are writes)

**Interfaces:**

- Consumes: `MatterTx` (`List`, `Get`, `Write`, `ReplaceRows`, `RaiseCounter`, `Counter`), `SetMatterExportedAt`, `matter.DecodeFacts`, `Facts.Validate`
- Produces: `MatterExportContract = "pg-desk.matter-export/v1"` (header `{"contract","counter"}`, lines `{"id","version","facts"}`); `MatterImportContract = "pg-desk.matter-import/v1"`, `type MatterImport struct{ Contract, Verb string; DryRun bool; Outcome string; Inserted, Skipped []int64; Problems []ImportProblem }`, `type ImportProblem struct{ Line int; ID int64; Field string; Code int; Msg string }`; `export [--output FILE]`, `import FILE [--dry-run]`

- [ ] **Step 1: Failing tests.**
  - `TestExportStable`: two exports byte-identical; sorted by id; golden; `matter.last_export_at` set.
  - `TestExportStampPrecedesRead`: a matter write injected between the export's stamp time and its
    read (through a test hook in `matter_export.go`) is counted as changed since by `status`.
  - `TestExportStampFailure`: the `matterExportStamp` package variable in `matter_export.go`
    (default: the store's `SetMatterExportedAt`) set to one that fails → exit 0, the file
    complete, one stderr line `export written; could not record its time: …`.
  - `TestExportImportRoundTrip`: export, import into an empty store → same facts, ids, versions, counter, rows, `first_seen_at` equal to each matter's `created_at`, one `matter_imported` each.
  - `TestImportIdempotent`: re-import → `nothing_to_do`, exit 0, no record.
  - `TestImportOrderIndependent`: a child before its parent in the file → ok.
  - `TestImportChecks`: table — bad JSON, bad tag, unknown relation, two parents, a PR outside the primary repository → 2; an id twice, `related` on the higher id, `related` on both sides, differing facts (remedy names both versions), a parent cycle → 11; a missing matter target → 4; a mixed file → the first of 2, 4, 11; every case writes nothing and lists every problem in `problems[]`.
  - `TestImportRepairsRows`: tamper a row; import the same file → rows rewritten, no record, no version bump.
  - `TestImportClosedParent`: a closed parent with an open child is accepted.
  - `TestImportDryRun`: same answer with `dry_run` true; nothing written.
  - `TestImportTolerance`: CRLF and a trailing newline ok; an unknown facts field and `pg-desk.matter-export/v2` → 2 naming them.
  - `TestImportAnswerGolden`.
  - `TestMatterVerbSet`: the group's registered subcommands equal the spec's thirteen.
- [ ] **Step 2:** Run the tests. Expected: FAIL.
- [ ] **Step 3:** Implement. Import parses and checks the whole file, then runs one `MatterTx`
      under `MatterLock`; export takes the time, reads with `ListMatters`,
      writes the file, then calls `SetMatterExportedAt` with the time taken first; a stamp failure is
      the stderr line and exit 0.
- [ ] **Step 4:** Classify both verbs and regenerate the safe verbs; run `./cmd/pg-desk/ ./pkg/deskapi/`. Expected: PASS.
- [ ] **Step 5:** Commit `feat(pg-desk): matter export and import`.

### Task 9: `status`, `doctor` and the invariant trace

**Files:**

- Modify: `cmd/pg-desk/status.go`, `cmd/pg-desk/doctor.go`
- Create: `cmd/pg-desk/matter_status_test.go`, `internal/matter/doc_conformance_test.go`

**Interfaces:**

- Consumes: `ListMatters`, `MatterCounter`, `MatterExportedAt`, `matter.LinkRows`, `ListXrefLinksFrom`, the change log's last `matter_imported`
- Produces: the spec's `matters:` status line; a `matter:` doctor block (gate: link-row consistency; report: the status line); `TestMatterInvariantsAreTraced`

- [ ] **Step 1: Failing tests.**
  - `TestStatusMatterLine`: no matters → `matters: none, last id 0`; two open, one closed, an import and an export with one later change → the full line with `(1 changed since)`; after an import and no export → `last export never (3 not exported)`; `entities:` still includes matters.
  - `TestDoctorMatterBlock`: clean → `ok (3 matters)`; a tampered row → `FAIL matter:2 link rows disagree with its facts` with the remedy, and doctor's exit as for any failed gate.
  - `TestMatterInvariantsAreTraced`: modeled on `TestFocusInvariantsAreTraced`, resolving `docs/behavior/pg-desk/matter.md` the same way it resolves `focus.md`, with `\*\*INV-MATTER-(\d+)\.\*\*` and `INV-MATTER-(\d+)\b`; every defined id is cited by a test.
- [ ] **Step 2:** Run them. Expected: FAIL.
- [ ] **Step 3:** Implement; cite any uncited invariant in the test that proves it, or fix the doc.
- [ ] **Step 4:** Run the module through `bgrun pgdesk-t9 -- bash -c 'cd packages/pg-desk && nice -n 10 go test -p 4 ./...'` and `bgwait pgdesk-t9 --timeout 540`; then `bgrun pgdesk-check -- nix build --no-link .#checks.aarch64-darwin.pg-desk-go-tests` and `bgwait pgdesk-check --timeout 540`. Expected: `DONE exit=0` for both.
- [ ] **Step 5:** Commit `feat(pg-desk): matter status line, doctor block and invariant trace`.

### Task 10: Registries: tldr and the tool approver

**Files:**

- Create: `packages/pg-desk/share/tldr/pages.common/pg-desk-matter.md`
- Modify: `packages/pg-desk/default.nix`, `home/programs/pg-desk/default.nix` (`programs.tldr.customPages.pg-desk-matter`), `tests/pg-desk-tldr-registration.nix`, `packages/claude-extended-tool-approver/internal/cmddesc/registry_workplace.go` (`zrPgDeskSchema`), `internal/embeddedspecs/data/pg-desk.json`, `internal/embeddedspecs/data/help-hashes.json`, and an approver test file for the new cases

**Interfaces:**

- Consumes: the verb list and flags of Tasks 6 to 8
- Produces: the approver auto-approves `pg-desk matter show|list|history`; models `export` as a write with `--output` as `PathTruncate`, `import FILE` as `PathRead`, and the other verbs as writes

- [ ] **Step 1:** Write the tldr page (create, add, show, list --member, close, history, export,
      import) in the focus page's style; register it as `pg-desk-focus` is.
- [ ] **Step 2:** Add the schema entries and a test asserting `pg-desk matter show 1` is approved
      as read-only, `pg-desk matter export --output /tmp/x` is a truncating write, and
      `pg-desk matter import f` reads `f`. Regenerate the embedded spec with
      `CETA_EMBEDDEDSPECS_WRITE=1`. Then build
      `bgrun ceta-drift -- nix build --no-link .#checks.aarch64-darwin.claude-extended-tool-approver-spec-help-drift`,
      `bgwait ceta-drift --timeout 540`, and record the live `pg-desk` help hash it reports in
      `help-hashes.json`; rebuild until `DONE exit=0`.
- [ ] **Step 3:** Run the approver's tests (`nice -n 10 go test -p 4 ./...` in
      `packages/claude-extended-tool-approver`) and build
      `bgrun pgdesk-tldr -- nix build --no-link .#checks.aarch64-darwin.test-pg-desk-tldr-registration`
      then `bgwait pgdesk-tldr --timeout 540`. Expected: PASS and `DONE exit=0`.
- [ ] **Step 4:** Commit `feat(pg-desk): register matter verbs with tldr and the tool approver`.

### Task 11: The skill, its plugin and the always-on rule

**Files:**

- Create: `claude-marketplace/pg-desk/.claude-plugin/plugin.json`
  (`{"name":"pg-desk","description":"…","version":"0.1.0","defaultEnabled":true,"requires":["pg-desk"]}`),
  `claude-marketplace/pg-desk/skills/matter/SKILL.md`
- Modify: `flake.nix` (add `pg-desk pg-desk` to `binaryOwners`; the marketplace already takes the
  whole `./claude-marketplace` directory, so the plugin needs no other registration),
  `claude-marketplace/pg-claude-extended-tool-approver/.claude-plugin/plugin.json`
  (`"uses": ["pg-desk"]`), `home/programs/agent-rules/pgii-agent-rules.md`

**Interfaces:**

- Consumes: `matter.md`'s verbs, JSON and exit codes
- Produces: skill `pg-desk:matter`; the always-on rule

- [ ] **Step 1:** Write `SKILL.md` with the spec's five rules, including: `list --member` covers
      all statuses and a closed match is offered for reopening; the exact `bd` metadata for a bead
      (`bd create --metadata '{"source_type":"matter","source_id":"<n>"}'` or
      `bd update <id> --set-metadata source_type=matter --set-metadata source_id=<n>`) and that it
      appears after the next gather or `pg-desk issue refresh <id>`; read `changes[]` rather than
      re-reading; branch on 0 (`already_present` is success), 4, 11, and 9 (retry once). Its
      description names the triggers: a matter, a PR, a ticket, a bead, a thread, or an idea or
      problem the operator describes.
- [ ] **Step 2:** Add the rule, worded as the spec's "The skill and its trigger" states it
      (attended: any reference to a piece of work; unattended: a brief that names `matter:<n>`; no
      match means carry on without a matter).
- [ ] **Step 3:** Build
      `bgrun plugin-parity -- nix build --no-link .#checks.aarch64-darwin.test-claude-plugin-binary-default-parity`
      and `bgwait plugin-parity --timeout 540`. Expected: `DONE exit=0`.
- [ ] **Step 4:** Commit `feat(pg-desk): matter skill and always-on rule`.

### Task 12: Implementation review and land check

- [ ] **Step 1:** Run four independent reviews of the branch (operator instruction 2026-11-18),
      each a fresh reviewer given the spec, ADR 0138, `matter.md` and the diff, not the implementer's
      summary: completeness, correctness, user experience, test coverage. Fix every blocker and
      should-fix; re-review until none remain.
- [ ] **Step 2:** `pg-hooks run pre-land`. Expected: exit 0.

## Not in this plan

- Search, find-or-create, suggestions, plans and focus selecting matters, new linkable kinds
  (spec, Later phases).
- A fuller history, cross-repository link rows, and shell completion of matter ids.
