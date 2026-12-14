# pg-desk Attention Narrow Inputs Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make attention evaluation (and so `GET /api/v1/dashboard`, the menu-bar feed and `pg-desk attention`) read only small stored per-entity values instead of decoding every entity's full facts on each request.

**Architecture:** Raw per-entity fields come from the existing trigger-maintained projection `entity.focus_facts` (widened, with a shape version that re-projects once and that readers check). The one Go-derived value attention needs, the CI rollup state, is stored with each interpretation (`interpretation.ci_state` plus `ci_state_as_of`), written by the single interpretation path and invalidated by the existing stamp and heartbeat catch-up. Attention, the dependency index, the issue-dependents scan and their other callers switch from `ListEntities` to `ListEntitiesForFocus`.

**Tech Stack:** Go, SQLite as already used by `internal/store`, the package's existing test helpers (`UpsertEntityForTest`, `ExecForTest`).

**Spec:** `docs/superpowers/specs/2026-12-14-pg-desk-attention-narrow-inputs-design.md`

## Global Constraints

- All paths are relative to the repo root; Go commands run from `packages/pg-desk`.
- Run Go tests as `nice -n 10 go test -p 4 <pkgs>` with `GOCACHE=/Volumes/gitrepos/build_tmp/shared/go-build` when `go env GOCACHE` is not already that path. A whole-module run takes minutes: give the Bash call a 600000 ms timeout or run it in the background.
- Behavior docs under `docs/behavior/pg-desk/` are the source of truth and change in this same branch (Task 1 lands first).
- Additive store steps MUST follow the existing ensure-step contract: run from `Open`, idempotent, guarded by `pragma table_info`, tolerant of a concurrent opener, never touch `user_version`, leave a file with no table alone.
- No commit message, comment or doc in the repo may contain a bead id.
- The attention verdicts MUST NOT be stored; only their inputs are.
- `INV-ATTNEVAL-2` (one `Evaluate` for every surface), `INV-ATTNEVAL-6` (an unreadable store is an error, not an all-clear) and `INV-REINTERPRET-1` (one interpretation path) MUST keep holding.
- Commit with hooks; never `--no-verify`. `git add` new files before any `pg-hooks run`.

## Review Focus

1. **A read-only open of an old-shape file** (`pg-desk attention`, the `pg-desk-attention` plugin, both via `OpenReadOnly`, which never runs the ensure step): `ListEntitiesForFocus` MUST fall back to full facts until the projection is at the current shape. Test in Task 2.
2. **An interpretation row whose CI state is missing or stale** (NULL from before the column, or rewritten by an older binary that leaves `ci_state` untouched): attention MUST use the full facts of that one PR, and only for an own, open, non-draft PR. Tests in Tasks 3 and 5.
3. **Parity between the narrow and the full path**: for the same stored entities, `Evaluate` over the narrow reads MUST return the same items and suppressions as over full facts (stack grouping and dependency suppression included). Test in Task 5.
4. **CI state agreement**: `Interpret(...).CIState` MUST equal `DerivePRAttentionFacts(...).CIState` for the same facts and config, including `review_exempt_checks` set. Test in Task 3.
5. **A dashboard request the client abandons, or a server shutting down**: the build MUST stop at its next store read. Test in Task 6.

---

### Task 1: Behavior docs and ADR amendment

**Files:**

- Modify: `docs/behavior/pg-desk/attention.md`, `docs/behavior/pg-desk/interpret.md`, `docs/behavior/pg-desk/store-schema.md`
- Modify: the focus behavior doc that describes health ranking's dependents and issue availability (find it with `rg -l 'health' docs/behavior/pg-desk/ | rg -i focus`)
- Modify: `docs/adr/0081-entity-attention-evaluated-at-read-time-in-pg-desk.md`

**Interfaces:** none (docs only). Later tasks implement exactly what these docs say.

- [ ] **Step 1: attention.md.** In "Which parts are fresh at read time", replace "Only the own-PR CI rule re-derives its fact at read time, from the stored CI facts." with: the own-PR CI rule reads the CI rollup state stored with the interpretation, so a change to the CI check configuration reaches the attention feed when the interpretation is re-derived, the same moment it reaches the panels. In step 1 "Project", say the projector reads the stored interpretation row and the entity's narrow stored projection, never the full facts, except that an own, open, non-draft PR whose interpretation carries no current CI state reads that one PR's full facts until it is re-interpreted. Add `INV-ATTNEVAL-7` (with a fresh uuid comment like its siblings): "The evaluator MUST NOT read an entity's full facts, except for the CI state of an own, open, non-draft PR whose interpretation row carries no CI state computed for that row's as-of time."
- [ ] **Step 2: interpret.md.** Where the stored interpretation fields are listed, add the CI rollup state (`none`, `unknown`, `pending`, `success`, `failure`): the rollup the attention CI rule reads, after the `check_interpreters` exclusions and never softened by `review_exempt_checks`, stored with the as-of time it was computed for.
- [ ] **Step 3: store-schema.md.** Document `interpretation.ci_state` and `interpretation.ci_state_as_of` (TEXT, NULL for a row written before the columns existed; the state is trusted only when `ci_state_as_of` equals the row's `as_of`). Document that the entity's narrow projection carries the keys in Task 2 Step 3, has a shape version (meta key `entity_focus_shape`), is re-projected once in one transaction when a binary with a newer shape opens the store (a one-time rewrite of every entity row, hundreds of MB through the WAL, at the first `Open` after the upgrade), and that a reader falls back to full facts while the stored shape is older than its own.
- [ ] **Step 4: focus doc.** State that health ranking's PR dependents (stacked PRs) and an issue's dependency availability are read from the narrow projection, which now carries the head and base branches and the issue dependencies (until now those were absent from it, so those signals were empty).
- [ ] **Step 5: ADR 0081.** Append `## Amendment 2026-12-14: attention reads narrow stored inputs`: decision 3 stands (verdicts at read time); the rule inputs are the stored interpretation row (now including the CI rollup state) and the narrow trigger projection; the read-time CI re-derivation is retired because it read the same stored facts, so it was never fresher than hydration and it let the feed and the panels disagree after a config edit. Cite the operator direction (Phillip, 2026-12-14) by quoting "we don't need to store the attention" and "what we should store is the processing and enrichment of the PRs".
- [ ] **Step 6: Commit**

```bash
git add docs/behavior/pg-desk docs/adr/0081-entity-attention-evaluated-at-read-time-in-pg-desk.md
git commit -m "pg-desk docs: attention reads narrow stored inputs and a stored CI state"
```

### Task 2: Widen the narrow projection with a shape version

**Files:**

- Modify: `packages/pg-desk/internal/store/entity_focus.go`
- Test: `packages/pg-desk/internal/store/entity_focus_test.go` (extend; update the exact-document assertions near lines 58-62 for the new keys, which read as JSON null when absent)

**Interfaces:**

- Produces: `Store.ListEntitiesForFocus(ctx) ([]Entity, error)` (unchanged signature) returns `Facts` documents carrying, in addition to today's keys: `pr_show.draft`, `pr_show.branch`, `pr_show.base`, `issue_show.status_changed_at`, `issue_show.operator_updated_at`, and top-level `issue_deps`.
- Produces: `const entityFocusShape = 2` and `const entityFocusShapeKey = "entity_focus_shape"` (meta value is the decimal string).

- [ ] **Step 1: Write the failing tests**

`TestListEntitiesForFocus_CarriesAttentionKeys`: seed a `pr` entity whose facts have `pr_show: {state:"open", draft:true, branch:"feat", base:"main", merged:false, title:"t"}` and an `issue` entity whose facts have `issue_show: {state:"In Progress", status_changed_at:"2026-12-01T00:00:00Z", operator_updated_at:"2026-12-02T00:00:00Z"}` and `issue_deps: {"ids":["X-1"]}` (the shape `classify` reads). Assert the decoded projection carries `pr_show.draft == true`, `branch == "feat"`, `base == "main"`, both issue timestamps and `issue_deps.ids == ["X-1"]`.

`TestEnsureEntityFocusStorage_ReprojectsOldShape`: open a store and seed the two entities. Simulate an old-shape file with `ExecForTest`: drop both focus triggers and recreate them under the same names with an old, narrower document (only `pr_show.state`), set every row's `focus_facts` to that narrower document, and delete the `entity_focus_shape` meta row. Close and reopen with `Open`. Assert every row carries the new keys and the meta value is `"2"`. Then change the PR's `branch` to `"feat2"` through `UpsertEntityForTest` and assert the projection reads `"feat2"` (proves the triggers were rebuilt, not just left as created).

`TestEnsureEntityFocusStorage_CurrentShapeDoesNotReproject`: open, set one row's `focus_facts` to `'{"sentinel":1}'` with `ExecForTest`, reopen; the sentinel survives.

`TestEnsureEntityFocusStorage_NewerShapeIsLeftAlone`: set the meta value to `"3"`, reopen; no row is rewritten (sentinel survives) and the meta still reads `"3"`.

`TestListEntitiesForFocus_ReadOnlyOldShapeFallsBack`: build the old-shape file as above, close, open it with `OpenReadOnly`, and assert `ListEntitiesForFocus` returns the full facts (equal to `ListEntities`), so `draft`/`branch` are present.

- [ ] **Step 2: Run to see them fail**

Run: `nice -n 10 go test -p 4 ./internal/store/ -run 'TestListEntitiesForFocus_|TestEnsureEntityFocusStorage_'`
Expected: FAIL.

- [ ] **Step 3: Implement**

- Add the six keys to `entityFocusDoc` (`draft`, `branch`, `base` in `pr_show`; `status_changed_at`, `operator_updated_at` in `issue_show`; top-level `'issue_deps', <facts> -> '$.issue_deps'`) and extend its doc comment's key list and reader list (`attention.Project`, the dependency index and issue dependents, focus health).
- In `ensureEntityFocusStorage`, the column add and `CREATE INDEX IF NOT EXISTS entity_focus` run in EVERY case, before the shape check (a fresh or legacy store has no meta row and takes the upgrade path, and still needs the index). Then read the meta value and parse it as an integer (absent or unparsable counts as 1). When it is below `entityFocusShape`, run in ONE transaction that takes the write lock first (`BEGIN IMMEDIATE`, or the store's existing write-transaction helper if it does that): re-read the meta inside the transaction and stop if another opener already upgraded; `DROP TRIGGER IF EXISTS` both triggers; create them; `UPDATE entity SET focus_facts = <doc(facts)>` over all rows; set the meta to `entityFocusShape`; commit. When it is equal, keep today's path (create triggers IF NOT EXISTS, backfill NULL rows). When it is above, touch nothing. Reuse the DDL builders; do not duplicate the expression.
- In `ListEntitiesForFocus`, also fall back to `ListEntities` when the meta shape is below `entityFocusShape` (the read-only case) or the meta row cannot be read.

- [ ] **Step 4: Run the store package**

Run: `nice -n 10 go test -p 4 ./internal/store/`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add packages/pg-desk/internal/store
git commit -m "pg-desk store: widen the narrow entity projection for attention, with a shape version"
```

### Task 3: Store the CI rollup state with the interpretation

**Files:**

- Modify: `packages/pg-desk/internal/interpret/interpret.go` (field `CIState` on `Interpretation`, set from the `ci` rollup near line 355)
- Modify: `packages/pg-desk/internal/store/interpretation.go`, `interpretation_write.go`, `schema.go`, and a new `interpretation_ci_state.go` (ensure step and guard)
- Modify: `packages/pg-desk/internal/store/store.go` (call the ensure step after `ensureInterpretationStamp`)
- Modify: `packages/pg-desk/internal/pipeline/entity.go` (`interpretationRow` copies the field)
- Modify: `packages/pg-desk/internal/store/testdata/schema2-shape.golden` (gains the two columns) and any struct-equality test of interpretation rows that the new field breaks
- Test: `packages/pg-desk/internal/interpret/attention_facts_test.go`, `packages/pg-desk/internal/store/interpretation_ci_state_test.go`, `packages/pg-desk/internal/pipeline/entity_test.go` (extend or create)

**Interfaces:**

- Produces: `interpret.Interpretation.CIState string`, JSON tag `ci_state`.
- Produces: `store.Interpretation.CIState string` ("" means none or stale). Columns `interpretation.ci_state TEXT` and `interpretation.ci_state_as_of TEXT`. The writers store `ci_state` and set `ci_state_as_of` to the row's `AsOf`. The readers (`ListInterpretations`, `GetInterpretation`) return `CIState` only when `ci_state_as_of = as_of`, else "" (and "" when the columns are absent).
- Produces: `ensureInterpretationCIState(ctx, s *Store) error`, modelled on `ensureInterpretationStamp`; `schema.go` creates both columns on a fresh store.

- [ ] **Step 1: Write the failing tests**

`TestInterpret_CIStateMatchesAttentionFacts` (interpret, table-driven over the package's existing PR fixtures plus one with a failing check, one with a check excluded by `check_interpreters`, and one where `review_exempt_checks` covers the failing check): `Interpret(facts, clock, cfg).CIState == DerivePRAttentionFacts(json(facts), cfg).CIState`; the exempt case is `"failure"` in both.

`TestInterpretationCIState_RoundTrip` (store): write `CIState: "failure"` through `WriteInterpretation`, read back `"failure"` via both readers; a row with `CIState: ""` stores NULL and reads `""`.

`TestInterpretationCIState_StaleWhenAsOfMoved` (store): write `CIState: "failure"` with `AsOf: T1`, then rewrite the row's `as_of` to `T2` and its other columns with `ExecForTest` while leaving `ci_state` untouched (what an older binary's named-column upsert does); both readers return `""`.

`TestEnsureInterpretationCIState_AddsColumnsToOldStore` (store): drop both columns with `ExecForTest`, reopen; the columns exist and old rows read `""`.

`TestInterpretationRow_CopiesCIState` (pipeline): `interpretationRow` of `interpret.Interpretation{CIState: "pending"}` yields `CIState == "pending"`.

- [ ] **Step 2: Run to see them fail**

Run: `nice -n 10 go test -p 4 ./internal/interpret/ ./internal/store/ ./internal/pipeline/ -run 'CIState'`
Expected: FAIL (field undefined).

- [ ] **Step 3: Implement** the field, the columns (ensure step, column guard, select-list guard, write columns: copy the `interp_version` pattern), the as-of check in the readers, and the copy in `interpretationRow`. `StampConfig` is unchanged (no new config field is read). Do not add `ci_state` to the dashboard row or the corpus output.

- [ ] **Step 4: Run the three packages plus the golden test**

Run: `nice -n 10 go test -p 4 ./internal/interpret/ ./internal/store/ ./internal/pipeline/`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add packages/pg-desk/internal/interpret packages/pg-desk/internal/store packages/pg-desk/internal/pipeline
git commit -m "pg-desk: store the CI rollup state with each interpretation"
```

### Task 4: Dependency reads use the narrow projection

**Files:**

- Modify: `packages/pg-desk/internal/dependency/dependency.go` (`Reader` interface, `(*Context).index`), `issue_dependents.go`
- Modify: `packages/pg-desk/internal/attention/attention.go` (add `ListEntitiesForFocus` to `attention.Reader`, KEEP `ListEntities` until Task 5, because `Evaluate` passes its reader to `dependency.NewStackSource` and `dependency.NewResolver`)
- Modify: `packages/pg-desk/internal/focus/rank.go` (`memReader` implements `ListEntitiesForFocus`), `packages/pg-desk/internal/changes/dependants.go`, and every test fake implementing either reader (find with `rg -n 'func \(.*\) ListXrefLinksTo|func \(.*\) ListInterpretations' packages/pg-desk --type go`)
- Test: `packages/pg-desk/internal/dependency/narrow_reads_test.go`; extend the focus test that compares `Load` with `LoadForHealth` (find with `rg -n 'LoadForHealth' packages/pg-desk/internal/focus/*_test.go`)

**Interfaces:**

- Consumes: Task 2's projection keys `pr_show.{state,merged,branch,base}`, `issue_show.deps`, `issue_deps`.
- Produces: `dependency.Reader` gains `ListEntitiesForFocus(ctx context.Context) ([]store.Entity, error)` and drops `ListEntities`. `attention.Reader` gains `ListEntitiesForFocus` (keeps `ListEntities` for now). `*store.Store` satisfies both.

- [ ] **Step 1: Write the failing tests**

`TestDependency_ReadsOnlyNarrowProjection`: a reader wrapping a real store whose `ListEntities` calls `t.Fatal`. Seed a two-PR stack (`B.base == A.branch`) and an issue with `issue_show.deps` and `issue_deps: {"ids":[...]}`. `DependenciesOf`/`DependentsOf` return the edges the existing stack test expects, and the issue-dependents result marks the issue available, without the fatal firing.

Extend the focus `Load`-versus-`LoadForHealth` comparison with a stacked pair and an issue carrying `issue_deps`, asserting both loaders give the same dependents and availability.

- [ ] **Step 2: Run to fail**

Run: `nice -n 10 go test -p 4 ./internal/dependency/ ./internal/focus/ -run 'NarrowProjection|LoadForHealth'`
Expected: `TestDependency_ReadsOnlyNarrowProjection` FAILS. The extended focus comparison already PASSES here (Task 2 widened the projection focus health reads); it is a regression guard, not a red test.

- [ ] **Step 3: Implement**: both dependency scans call `ListEntitiesForFocus`; decoding is unchanged (same shape). Update `memReader`, the changes engine caller and fakes so they provide `ListEntitiesForFocus` (fakes return what their `ListEntities` returned).

- [ ] **Step 4: Run the dependent packages**

Run: `nice -n 10 go test -p 4 ./internal/dependency/ ./internal/attention/ ./internal/focus/ ./internal/changes/ ./internal/links/ ./cmd/...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add packages/pg-desk/internal packages/pg-desk/cmd
git commit -m "pg-desk dependency: read the narrow entity projection, not full facts"
```

### Task 5: Attention reads the narrow projection and the stored CI state

**Files:**

- Modify: `packages/pg-desk/internal/attention/attention.go` (drop `ListEntities` from `Reader`), `project.go` (`Project`, `View.PRFacts`, `View.IssueFacts`)
- Modify: `packages/pg-desk/internal/interpret/attention_facts.go`, `issue_attention_facts.go`
- Modify: test fakes implementing `attention.Reader`
- Test: `packages/pg-desk/internal/attention/narrow_inputs_test.go`, `packages/pg-desk/internal/interpret/attention_facts_test.go`, `issue_attention_facts_test.go`

**Interfaces:**

- Consumes: Task 2 projection; Task 3 `store.Interpretation.CIState`; Task 4 readers.
- Produces: `interpret.PRAttentionFactsFromStored(projectedFacts string, ciState string) (PRAttentionFacts, error)`: decodes `pr_show` from the projected document with `decodePRShow` (so `Open` and `Draft` match `DerivePRAttentionFacts`) and takes `CIState` from the argument. It returns the same "no pr_show" error as `DerivePRAttentionFacts` when the section is absent OR every one of its members is JSON null (the projection always writes the section).
- Produces: `DeriveIssueAttentionFacts` treats an `issue_show` whose members are all null as absent (same error as today's missing section).
- Produces: `attention.Reader` without `ListEntities`; `GetEntity` stays (fallback).

- [ ] **Step 1: Write the failing tests**

`TestPRAttentionFactsFromStored_MatchesDerive` (interpret): for each fixture of Task 3's table, read the projection back through a real store's `ListEntitiesForFocus`; `PRAttentionFactsFromStored(projection, Interpret(...).CIState)` equals `DerivePRAttentionFacts(facts, cfg)`. A projection of facts with no `pr_show` returns an error.

`TestDeriveIssueAttentionFacts_AllNullSectionIsAbsent` (interpret): `{"issue_show":{"state":null,"assignee":null}}` returns the missing-section error.

`TestEvaluate_ReadsNoFullFacts` (attention): a reader wrapping a real store whose `ListEntities` and `GetEntity` call `t.Fatal`. Seed own open PRs with a current stored CI state (one `"failure"`, one `"success"`), a stacked pair, and an issue in progress with a past due date. `Evaluate` returns the CI-failing item for the failure PR only, the expected issue items, and the fatal never fires.

`TestEvaluate_FallsBackForMissingCIState` (attention): an own, open, non-draft PR whose interpretation has no current CI state and whose full facts carry a failing check raises `pr.own-ci-failing`, with exactly one `GetEntity` call, for that PR. A closed PR, a draft PR and a non-own PR without CI state cause no `GetEntity` call. A `GetEntity` error makes `Evaluate` return an error (INV-ATTNEVAL-6), not an empty result.

`TestEvaluate_NarrowMatchesFull` (attention): seed a realistic mix (own and team PRs, a stack whose base PR is open, a dependency-suppressed PR, a Jira-linked group, hidden and WIP annotations, issues due soon and in progress). Run `Evaluate` on the real store, and on a reader whose `ListEntitiesForFocus` returns full facts and whose interpretation rows carry no CI state (forcing the fallback). Assert equal items, order and suppression traces.

- [ ] **Step 2: Run to fail**

Run: `nice -n 10 go test -p 4 ./internal/attention/ ./internal/interpret/ -run 'FromStored|AllNullSection|ReadsNoFullFacts|FallsBack|NarrowMatchesFull'`
Expected: FAIL.

- [ ] **Step 3: Implement**

- `Project` reads `ListEntitiesForFocus`. For each PR view it keeps the row's `CIState`. When that is "" and the view is own (`OwnPR()`), and the projection says open and non-draft, `Project` itself calls `GetEntity` and `DerivePRAttentionFacts`, stores the result on the view, and returns any read error from `Project` (and so from `Evaluate`). No context is kept on `View`.
- `View.PRFacts()` returns the precomputed facts when present, else `PRAttentionFactsFromStored(v.Entity.Facts, v.ciState)`.
- `View.IssueFacts()` keeps calling `DeriveIssueAttentionFacts`, now over the projection.
- Drop `ListEntities` from `attention.Reader`; update fakes.

- [ ] **Step 4: Run the attention consumers**

Run: `nice -n 10 go test -p 4 ./internal/attention/ ./internal/interpret/ ./internal/httpapi/ ./internal/connector/... ./cmd/...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add packages/pg-desk/internal packages/pg-desk/cmd
git commit -m "pg-desk attention: read the narrow projection and the stored CI state"
```

### Task 6: The dashboard build follows the request and the server

**Files:**

- Modify: `packages/pg-desk/internal/httpapi/server.go` (`dashboardHandler`)
- Test: `packages/pg-desk/internal/httpapi/server_test.go` (extend)

**Interfaces:** `dashboardHandler(ctx, st, cfg)` keeps its signature; the build uses a context cancelled when EITHER the request's context or the server context `ctx` ends (for example `context.WithCancel(r.Context())` plus `context.AfterFunc(ctx, cancel)`, with the stop function and cancel deferred).

- [ ] **Step 1: Write the failing tests**

`TestDashboardHandler_StopsWhenRequestCancelled`: handler over a seeded store with a live server context; a request whose context is already cancelled gets HTTP 500 with body `{"error":"store read failed"}` (today 200).

`TestDashboardHandler_StopsWhenServerContextCancelled`: handler built with an already-cancelled server context; a request with a live context gets HTTP 500.

- [ ] **Step 2: Run to fail**

Run: `nice -n 10 go test -p 4 ./internal/httpapi/ -run 'TestDashboardHandler_Stops'`
Expected: the request-cancel test FAILS (200).

- [ ] **Step 3: Implement** the merged context.

- [ ] **Step 4: Run the package**

Run: `nice -n 10 go test -p 4 ./internal/httpapi/`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add packages/pg-desk/internal/httpapi
git commit -m "pg-desk serve: stop a dashboard build when its request or the server ends"
```

### Final check (after all tasks)

- [ ] Run the whole module's unit tier from `packages/pg-desk`: `nice -n 10 go test -p 4 ./...` (background or a 600000 ms timeout; expect PASS), then `nix build --no-link .#checks.aarch64-darwin.pg-desk-go-tests` through `bgrun` (it has run over 7 minutes under `-race`).
- [ ] Post-deploy measurement is a separate gated bead (it needs the deployed binary on the live host), not a task here.
