# pg-desk matter index Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or
> superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`)
> syntax for tracking.

**Goal:** Make `pg-desk matter show` a progressive-disclosure index (a one-line note on each link
or ref the matter holds, the item's own text as the fallback) and make `matter:<n>` a universal
identifier through the always-on rule MT-1 and the matter skill.

**Architecture:** A matter's own `links[]` and `external_refs[]` entries gain note fields
(`note`, `note_by`, `note_at`), named to fit a later general link contract. Membership stays the
union of the matter's own links and the rows that point at the matter (a bead's `source`
metadata, a child's `parent` link); a row the matter holds shows its note, any other row its
fallback line. Notes are written with `--note` and `--clear-note` on the verbs that create or
already hold the link, inside the existing `applyMatterWrite` transaction. Related links become
per side.

**Tech Stack:** Go (module `packages/pg-desk`), cobra, SQLite through `pg-sqlite`,
`github.com/phillipgreenii/x/exitcode`, Nix checks, the `pg-desk` Claude marketplace plugin.

**Spec:** `docs/superpowers/specs/2026-12-17-pg-desk-matter-index-design.md` (approved
2026-12-17), as amended by the operator rulings below, which Task 1 writes into the design and the
behavior doc. After Task 1 the behavior doc `docs/behavior/pg-desk/matter.md` is the source of truth
and wins on disagreement.

## Operator rulings that supersede the design

All from Phillip, 2026-12-17, in the planning session, verbatim:

1. "a matter only tracks things for which it links to. its a direct link. there wouldnt' be a note
   for pr:130 if that isn't linked directly from the matter." and "an agent could follow hops, but
   a matter will only hold links/refrences for direct connections and only notes for those."
2. "we get caught up that beads can link to a matter. that can stay, but i the way we need to think
   aobut it is optional. ie, when determing links for a matter, it should consider pulling from the
   entities and from itself. ie, a bead might link to a matter and the matter might link to the
   bead. if there is matter-> entity, then it should be checked for a note. if only
   entity->matter, then we can use the fall back for the description. if no note on matter ->
   entity, then it can use fallback."
3. "a link can only be on the entity side or the matter side or both. each side is responsible for
   managing their own fields. i would not object to an agent who sees a link/ref only on the entity
   side to also create the matter side link in order to specify fields."
4. On each matter holding its own related link (shown if either side holds one, the note on the
   holder's link, amending ADR 0138's stored-once rule with no migration): "yes".
5. On a general link contract across pg-desk and pg-connector: discuss it later in a separate
   design session; this work proceeds meanwhile.
6. On the design's standalone `note` verb: "if we don't need note subacommand, then lets continue
   without it".
7. On whether `relate` and `unrelate` write the other matter's link: "just one side each. the
   descrition on either side would be different, so we keep them separate".

What they change in the design:

- **Where a note lives.** On a `links[]` or `external_refs[]` entry of the matter's own facts. No
  separate `notes[]` list, no "shown" rule, no hidden notes, no `notes_hidden`, no doctor line.
- **What carries a note.** Every link and ref the matter holds: an `includes` member, the parent,
  a related matter whose link this matter holds, an external ref. A row the matter does not hold (a
  bead joined only through its `source` metadata, a child, a related matter that holds the only
  link, a reached member, a related item) shows the fallback line.
- **No `note` verb.** The matter group keeps its thirteen verbs. `--note <text>` and
  `--clear-note` go on `add`, `relate` and `update`, for the one target the call names (on `update`,
  exactly one `--add-ref` or one `--parent`; other change flags such as `--title` or `--add-tag`
  MAY go with it, and then the call is not note-only). A note is
  set on the call that creates the link, or on a call whose link is `already_present`, so a note
  can never be set on a target the matter does not link to.
- **Closed matters.** A call with `--note` or `--clear-note` is accepted on a closed matter when it
  changes nothing but the note (the link or ref is already present); anything else stays `11`. This
  keeps the design's ruling that a note may be written on a closed matter.
- **A note goes with its link.** Removing a link or ref removes its note; there is nothing left
  over.
- **`add` writes the matter's side for a bead that already points at the matter.** Today it
  answers `already_present` and writes nothing (INV-MATTER-15, INV-MATTER-19); it then writes the
  `includes` link and answers `added`.
- **Related links are per side.** `relate n m` writes `n`'s link to `m` when `n` holds none, even
  when `m` already holds one to `n`; a pair is related when either side holds a link. INV-MATTER-14
  and import's cross-line check (stored once, on the lower id) change accordingly. No migration: an
  existing link on the lower id stays valid. Per ruling 7, `relate n m` and `unrelate n m` write
  only `n`: `unrelate` removes `n`'s link and its note and leaves `m`'s, so the pair stays related
  while `m` holds a link; `unrelate n m` when `n` holds none is `4` with the remedy
  `matter:<m> holds the link; remove it there: pg-desk matter unrelate <m> <n>` when `m` holds one.
  `m` must exist; its status does not matter, because it is not written (the plan's inference
  from ruling 7, not a ruling itself). This amends INV-MATTER-38 ("a `relate` or `unrelate` with a
  closed side MUST be refused with exit `11`": now only a closed `n` is refused, unless the call is
  note-only), INV-MATTER-46 (import's refusal of a related pair stored on the higher id or on both
  sides) and the exit table's `11` row in `matter.md`.

## Global Constraints

- Public repository: no employer-specific names, hosts, keys or real people in code, tests,
  comments or docs. Test data uses `acme/api`, `ABC-9`, `bd-a1b`, `example-actor`, `example.com`.
- No bead ids anywhere in the repository (code, docs, commit messages). Cite a ruling by who, when
  and its quoted text.
- Behavior docs land first (Task 1) as prose and the ADR. Each new invariant's
  `**INV-MATTER-<n>.**` definition line, each amendment of an existing invariant and each journey
  step lands in the commit of the task whose test cites it, because `TestMatterInvariantsAreTraced`
  fails on a defined invariant no test cites and the `run-unit-tests` hook runs it on every
  `packages/pg-desk` commit. New invariants are numbered from `INV-MATTER-60` in task order with no
  gap. Every invariant and journey carries a `<!-- uuid: ... -->` marker as the existing ones do.
- Every commit leaves `packages/pg-desk`'s unit tests green.
- Exit codes are the shared `x/exitcode` values only: 0, 1 (unexpected only), 2 `Usage`,
  3 `Unavailable`, 4 `NotFound`, 7 `Config`, 9 `Busy`, 11 `Conflict`. Precedence within one call:
  `2`, else `4`, else `11` (the existing `matterProblems.err()`).
- Contracts stay at their versions and change additively: `pg-desk.matter/v1`,
  `pg-desk.matter-export/v1`, `pg-desk.view/v1`. New JSON fields are `omitempty`. The schemas in
  `packages/pg-desk/pkg/deskapi/schemas/` gain each field.
- Facts: the note fields are `omitempty`; a matter with no note marshals byte-identical to today.
- Field names, everywhere a note appears (facts, read, view): `note`, `note_by`, `note_at`; the
  read adds `note_source` (`matter` for a written note, `item` for the fallback).
- Note text: trimmed, one line, 1 to 120 runes after trimming (`unicode/utf8`, as titles are
  counted), MUST NOT start with `~`. `note_by` and `note_at` are present exactly when `note` is.
  Fallback lines are cut to 120 runes with `…`.
- `note_by` resolves as `create` and `close` resolve their actor (`--actor`, else the configured
  actor, else exit `7`), and only when the call carries `--note`. `--actor` without `--note` is
  accepted and has no effect. `--clear-note` needs no actor. Every agent-facing example passes
  `--actor <session-id>`.
- One clock reading per write: `matterMutation` becomes
  `func(f *matter.Facts, t *store.MatterTxn, now string) ([]deskapi.Change, error)`;
  `applyMatterWriteMode` reads `matterNow()` once and passes it to the mutation and `Write`
  (`writeOtherMatter` loses its only caller under ruling 7 and is deleted).
- `internal/store` MUST NOT import `internal/matter`.
- Every test is a unit test: one process, real SQLite in `t.TempDir()`, no build tag. Tests that
  drive `rootCmd` run serially.
- Go test runs: `cd packages/pg-desk && nice -n 10 go test -p 4 <pkgs>`, with
  `GOCACHE=/Volumes/gitrepos/build_tmp/shared/go-build` when `go env GOCACHE` differs. A
  whole-module run goes through `bgrun NAME -- bash -c '...'` and `bgwait NAME --timeout 540`
  (Bash `timeout: 600000`). Before wrap-up, `pg-test-runner packages/pg-desk` (with `-race`).
- Commit through the hooks (`git add -A`, `pg-hooks fix`, `git commit`); never `--no-verify`.

## Review Focus

1. **One item, several spellings.** An agent sets a note with `add 17 pr:123 --note x` and later
   clears it with `add 17 https://github.com/acme/api/pull/123 --clear-note`, or notes
   `issue:abc-9` where the store holds `ABC-9`. Every spelling resolves to the one stored link.
   Pinned in Task 3 (`TestMatterNoteTargetSpellingsAgree`).
2. **Awkward note text.** Leading and trailing spaces, an embedded newline, 120 and 121 runes made
   of emoji, a text starting with `~`, an empty string after trimming. Trimmed text is kept;
   newline, over 120, `~` and empty are `2`. Pinned in Task 2 (`TestNormalizeNoteText`).
3. **`--actor` passed by habit.** `add 17 pr:123 --actor s1` with no `--note` is accepted, exits 0
   and records nothing about the actor. Pinned in Task 3 (`TestMatterActorWithoutNoteIsInert`).
4. **Two agents noting the same link.** Two `add 17 pr:123 --note <text>` calls with different
   texts race on separate store handles; the lock serializes them, both exit 0, one reports the note
   `added` and the other `updated`, the stored text is that of the call that reported `updated`.
   Pinned in Task 3 (`TestApplyMatterWriteConcurrentNotes`).
5. **A closed matter.** `add 17 pr:123 --note x` where `pr:123` is linked succeeds and the matter
   stays closed; the same call where it is not linked, `add 17 pr:123` with no note, and
   `update 17 --title t --add-ref <present url> --note x` are `11`. Pinned in Task 3
   (`TestMatterNoteClosedMatter`).

---

## File Structure

| Path (under `packages/pg-desk` unless rooted)                                                                             | Responsibility                                                         |
| ------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------- |
| `/docs/superpowers/specs/2026-12-17-pg-desk-matter-index-design.md`                                                       | Amended by the rulings (Task 1)                                        |
| `/docs/behavior/pg-desk/{matter,show}.md`                                                                                 | Notes on links and refs, per-side related, the view note               |
| `/docs/adr/<next>-*.md`, `/docs/adr/index.md`                                                                             | The decision record, amending ADR 0138                                 |
| `internal/matter/{notes.go (new),facts.go,id.go,links.go}`                                                                | `Note`, note fields on `Link` and `ExternalRef`, key-based link ops    |
| `cmd/pg-desk/matter_write.go`, `cmd/pg-desk/matter.go`, `cmd/pg-desk/matter_import.go`                                    | `--note`, `--clear-note`, `--actor`, closed note-only, per-side relate |
| `internal/matterview/{build.go,fallback.go (new)}`                                                                        | Notes and fallback on rows, `backend`                                  |
| `pkg/deskapi/{matter.go,view.go}`, `pkg/deskapi/schemas/{matter,matter-export,view}.schema.json`, goldens                 | `NoteFields`, `MatterAround`, `backend`, link note                     |
| `cmd/pg-desk/matter.go` (`renderMatterText`), `cmd/pg-desk/testdata/matter_show*.golden.*`                                | Note lines in the human form                                           |
| `internal/links/detail.go`, `cmd/pg-desk/show_typed.go`                                                                   | The note on the typed show's matter links                              |
| `share/tldr/pages.common/pg-desk-matter.md`                                                                               | tldr examples                                                          |
| `/packages/claude-extended-tool-approver/internal/{cmddesc/registry_workplace.go,embeddedspecs/data/*}`                   | Approver model of the new flags                                        |
| `/claude-marketplace/pg-desk/skills/matter/SKILL.md`                                                                      | Index protocol, notes, scope translation                               |
| `/home/programs/agent-rules/pgii-agent-rules.md`, `/scripts/drain-context-budget.table`, `/docs/agent-rules-rationale.md` | MT-1, its byte ceiling, its rationale                                  |

---

### Task 1: Design amendment, behavior-doc prose and ADR

**Files:**

- Modify: `docs/superpowers/specs/2026-12-17-pg-desk-matter-index-design.md`,
  `docs/behavior/pg-desk/matter.md`, `docs/behavior/pg-desk/show.md`, `docs/adr/index.md`
- Create: `docs/adr/<next free number>-a-matter-is-the-universal-work-identifier-read-as-an-index.md`
  (compute the number from `ls docs/adr` at commit time)

**Interfaces:**

- Produces: prose only, with no new invariant definition line, no amended invariant and no new
  journey (those land with the tests in Tasks 2 to 6).

- [ ] **Step 1: Amend the design.** Replace, do not annotate. Add the seven rulings verbatim to
      "Operator rulings" with who and when, and bump the status line to draft 4. Rewrite "Notes in
      the facts" (fields on the link and ref entries), drop "Which targets may carry a note: shown"
      and "When a target goes away" (replace with one paragraph: a note goes with its link), rewrite
      "Verbs" (no `note` verb; `--note`, `--clear-note`, `--actor`; the closed note-only rule),
      "The read" (which rows carry a written note, which the fallback; no `notes_hidden`), "Export and
      import" (notes ride inside the links and refs), "Approaches considered" (record that the note on
      the link entry was chosen after the rulings, and why the keyed list was dropped), "Testing" and
      "Left to the builder" (drop the `MatterTxn` item). Add a paragraph on per-side related links and
      on `add` writing the matter's side for a bead that points at the matter. Amend the design's
      sample so the child row shows no written note (its description as an `item:` line). Name the
      general link contract as a later design session.
- [ ] **Step 2: Behavior-doc prose.** In `matter.md`: "The record" (note fields on `links[]` and
      `external_refs[]` entries); "Relations" (related held per side, shown if either side holds a
      link, `relate` and `unrelate` change only the named matter's own link); a "Notes" section (where a note lives, which rows carry a written
      note and which the fallback, the flags, `note_by`/`note_at`, the closed-matter rule, a note goes
      with its link); "Reading a matter" (`note`, `note_source`, `note_by`, `note_at`, `backend`, the
      fallback table and the meaningful-line rule; the sample stays until Task 4); "Changing a matter"
      (`--note`, `--clear-note`, `--actor` and its no-effect rule); "The typed show of a linked item"
      (the note on matter links); "Export and import" (notes inside links and refs, the per-side
      related rule, the no-downgrade note). `show.md`: `note`/`note_source` on matter links.
- [ ] **Step 3: ADR.** Context, decision and consequences: a matter is the operator's universal
      work identifier, defined by an always-on rule and the matter skill rather than per-skill
      changes; a matter's read is an index whose rows carry the note on the matter's own link or the
      item's own text; a link is managed by the side that holds it, and related links are per side;
      no downgrade once a note exists. It amends ADR 0138 and names the general link contract as later
      work. Add it to `docs/adr/index.md`.
- [ ] **Step 4:** `git add` the changed files, then `pg-hooks run pre-commit <the changed files>`.
      Expected: exit 0.
- [ ] **Step 5:** Commit `docs(pg-desk): matter notes and the index read`.

### Task 2: The note model

**Files:**

- Create: `internal/matter/notes.go`, `internal/matter/notes_test.go`
- Modify: `internal/matter/id.go` (`Link`), `internal/matter/facts.go` (`ExternalRef`, `Validate`'s
  `seenLink` map, `AddLink`, `RemoveLink`, `AddRef`), `internal/matter/links.go` (`SetParent` and
  its unkeyed `Link{...}` literal), `internal/matter/links_test.go` (unkeyed literals near lines 13,
  17 and 69), `internal/matter/facts_test.go` (`openFacts()`), `cmd/pg-desk/matter_write.go`
  (`hasLink`, also used by `matter_import.go`), `docs/behavior/pg-desk/matter.md` (this task's
  invariants, the INV-MATTER-4 amendment, and the new `JOURNEY-MATTER-NOTE` heading with its uuid
  and the steps citing them). `Link` stays comparable after it embeds `Note`, so a missed `==`
  compiles and silently compares notes: the list above is every whole-`Link` comparison in
  `packages/pg-desk` (`internal/links` keys a different `links.Link` type).

**Interfaces:**

- Produces (package `matter`):
  - `const MaxNoteRunes = 120`
  - `type Note struct { Text string "json:\"note,omitempty\""; By string "json:\"note_by,omitempty\""; At string "json:\"note_at,omitempty\"" }`,
    embedded in `Link` (after `Target`) and in `ExternalRef` (after `Label`), so the facts read
    `{"relation":…,"target":…,"note":…,"note_by":…,"note_at":…}`
  - `type LinkKey struct { Relation Relation; Target Target }` and `func (l Link) Key() LinkKey`;
    every link comparison (`AddLink`, `RemoveLink`, `SetParent`, `Validate`'s duplicate check, and
    `hasLink` in `cmd/pg-desk`) compares keys, never whole `Link` values
  - `func NormalizeNoteText(s string) (string, error)` (a `*ValidationError` with field `links`
    or `external_refs`, per the caller's argument `field string`)
  - `func (f *Facts) SetLinkNote(k LinkKey, n Note) (result string, found bool)` and
    `func (f *Facts) SetRefNote(url string, n Note) (result string, found bool)`: result `"added"`,
    `"updated"` or `"already_present"`; equal text keeps the stored `By` and `At`
  - `func (f *Facts) ClearLinkNote(k LinkKey) (cleared, found bool)` and
    `func (f *Facts) ClearRefNote(url string) (cleared, found bool)`
  - `func (f Facts) WithoutNotes() Facts`: a deep copy (new `Links` and `ExternalRefs` slices)
    with every `Note` zeroed, used by the closed check; the caller marshals the "before" copy before
    the mutation runs, because `SetLinkNote` edits `f.Links[i]` in place
  - `func (f Facts) LinkNote(k LinkKey) (Note, bool)` and `func (f Facts) RefNote(url string) (Note, bool)`

- [ ] **Step 1: Failing tests** (each cites its invariant):
  - `TestNormalizeNoteText`: `"  read first  "` gives `"read first"`; `"a\nb"`, `"a\rb"`, `""`,
    `"   "`, `"~x"`, a 121-rune text of `"é"` and a 121-rune emoji text are errors; exactly 120
    emoji runes passes.
  - `TestSetLinkNoteResults`: first set `added`; other text `updated` with new `By`/`At`; same text
    `already_present` with the old `By`/`At` kept; a key with no link is `found` false and changes
    nothing; the same for refs.
  - `TestClearNotes`: a present note clears; an absent note is `cleared` false, `found` true; a
    missing link is `found` false.
  - `TestLinkOpsCompareKeys`: `AddLink` of a link whose stored copy carries a note reports no change
    and keeps the note; `RemoveLink` of the bare key removes it with its note; `SetParent` keeps the
    parent link's note when the parent is unchanged and drops it when the parent changes.
  - `TestFactsNotesOmitEmpty`: `openFacts()` marshals to a byte literal captured from today's code
    before the change (paste it first, run it green, then add the fields); with one link note the
    link object carries `note`, `note_by`, `note_at`; `DecodeFacts` of both round-trips.
  - `TestFactsValidateNotes`: a note with bad text, `note` without `note_by` or `note_at`,
    `note_by` or `note_at` without `note`, a non-RFC 3339 `note_at`, and two links with the same key
    but different notes are each a `ValidationError` naming `links` (or `external_refs`).
  - `TestWithoutNotes`: two facts that differ only in notes are equal after `WithoutNotes`, and the
    originals still carry their notes afterwards.
- [ ] **Step 2:** Run `nice -n 10 go test -p 4 ./internal/matter/`. Expected: FAIL, undefined names.
- [ ] **Step 3:** Implement; update every key comparison; define this task's invariants in
      `matter.md`.
- [ ] **Step 4:** Run the module through
      `bgrun pgdesk-t2 -- bash -c 'cd packages/pg-desk && nice -n 10 go test -p 4 ./...'` and
      `bgwait pgdesk-t2 --timeout 540`. Expected: `DONE exit=0` (the `cmd/pg-desk` callers of the
      changed link ops still pass).
- [ ] **Step 5:** Commit `feat(pg-desk): note fields on matter links and refs`.

### Task 3: `--note`, `--clear-note`, per-side related and the source-bead link

**Files:**

- Modify: `cmd/pg-desk/matter_write.go` (including the relate help text near line 714 that says
  "stored once, on the lower id"), `cmd/pg-desk/matter.go` (the exit-11 help line near line 192
  that names "a related pair stored on the higher id"), `cmd/pg-desk/matter_import.go`
  (`crossLineChecks`), `cmd/pg-desk/matter_write_test.go`, `internal/matter/links.go` and
  `internal/matter/links_test.go` (delete `CanonicalRelated` and `TestCanonicalRelated` if nothing
  else uses it; move its INV-MATTER-14 citation to `TestMatterRelatePerSide`),
  `cmd/pg-desk/matter_export_test.go` (the mutation closure near line 196 takes `now`; recheck
  `TestExportStampPrecedesRead`, which counts `matterNow()` calls; the import case "related on the
  higher id" near line 464 becomes an accepted case), `cmd/pg-desk/matter_help_test.go`,
  `docs/behavior/pg-desk/matter.md` (this task's invariants; amendments of INV-MATTER-14, -15, -16,
  -19, -37, -38, -46, -50 and -59 and of the exit table's `11` row; the journey steps that cite
  them)
- Create: `cmd/pg-desk/matter_note_test.go`

**Interfaces:**

- Consumes: Task 2's note API; `requireMatterActor`, `parseMatterTarget`, `parseExternalRef`
- Produces:
  - `type noteFlags struct { text string; clear bool; set bool; actor string }`, read by
    `func readNoteFlags(cmd *cobra.Command, probs *matterProblems) noteFlags` (`--note` and
    `--clear-note` together is `2`; the text through `NormalizeNoteText`, a failure `2`)
  - `type noteTarget struct { Link matter.LinkKey; RefURL string }` (a non-empty `RefURL` names a
    ref, else `Link` names a link) and
    `func noteStep(nf noteFlags, by string, tg noteTarget, id matter.ID) func(f *matter.Facts, now string) ([]deskapi.Change, error)`,
    run by each verb's mutation after its link change; it appends
    `change("note:"+ref, result)`; clearing an absent note is `4`
    (`no note on <ref> in matter:<n>`), and `--clear-note` on a call whose link or ref is not
    already present is `4` for the whole call (nothing is written, the link is not added)
  - `func applyMatterWriteMode(ctx context.Context, st *store.Store, cfg *config.Config, id matter.ID, kind string, noteOnly bool, mutate matterMutation) (*deskapi.MatterView, error)`:
    reads the clock once and always runs the mutation first, as `applyMatterWrite` does today, so a
    `2` or `4` the mutation raises still outranks `11` (INV-MATTER-40). Then, on a matter that was
    closed: `kind == matterKindReopened` passes as today; a `noteOnly` call (it carries `--note` or
    `--clear-note`) passes only when `json.Marshal(before.WithoutNotes())`, taken before the
    mutation, and `json.Marshal(after.WithoutNotes())` are byte-equal (never `reflect.DeepEqual`);
    every other call is `11`, also when it changed nothing (a closed matter still refuses an
    `already_present` write that is not note-only). `applyMatterWrite` calls it with `noteOnly`
    false. `matterVerbRun` gains a `noteOnly bool` parameter (false for `create`, `remove`,
    `unrelate`, `close`, `reopen`; `nf.set || nf.clear` for `add`, `relate`, `update`). The
    mutations of `add`, `relate` and `update` drop their own early closed refusals, so on a closed
    matter a mutation-raised `4` (`update <closed> --parent 99`) now comes before `11`, as
    INV-MATTER-40 already requires; pin it.
  - `--note`, `--clear-note`, `--actor` on `add`, `relate` and `update` only

- [ ] **Step 1: Failing tests** (each cites its invariant):
  - `TestMatterNoteSetReplaceClear`: `add 17 pr:123 --note "the fix"` on an unlinked PR reports
    `[{pr:acme/api#123, added}, {note:pr:acme/api#123, added}]`, one version, one
    `matter_updated`; the same call again reports both `already_present`, no version, `note_by` and
    `note_at` unchanged; new text reports the note `updated`; `--clear-note` reports `removed`;
    `--clear-note` again is `4`, nothing written.
  - `TestMatterNoteFlagShapes`: `relate 17 21 --note x`, `update 17 --add-ref https://example.com/d --note x`,
    `update 17 --parent 4 --note x` each report the link then the note; `add 17 pr:1 pr:2 --note x`,
    `relate 17 21 22 --note x`, `update 17 --note x`, `update 17 --no-parent --note x`,
    `update 17 --add-ref A --add-ref B --note x`, `update 17 --add-ref A --parent 4 --note x` and
    `update 17 --remove-ref A --note x` are `2` with `--note applies to the one target this call adds`;
    `--note x --clear-note` is `2`; the same shapes hold for `--clear-note`; `create … --note x` is
    `2` (cobra's unknown-flag refusal, through the existing usage mapping); `add 17 pr:999 --clear-note`
    with `pr:999` not linked is `4` and adds nothing.
  - `TestMatterNoteExistingClosedParent`: `update 17 --parent 4 --note x` where 4 is already 17's
    parent and 4 is closed succeeds (the parent check is skipped when the parent is unchanged);
    `update 17 --parent 5` with 5 closed is still `11`.
  - `TestMatterNoteActor`: `note_by` is `--actor`, else the configured actor; neither is `7` for
    `--note`; `--clear-note` needs no actor.
  - `TestMatterActorWithoutNoteIsInert` (Review Focus 3).
  - `TestMatterNoteTargetSpellingsAgree` (Review Focus 1), including a `ref` URL holding `=` given
    with a trailing `=`.
  - `TestMatterNoteClosedMatter` (Review Focus 5); on a closed matter `--clear-note` of a present note
    succeeds, the version bumps, one `matter_updated` record is written and the status stays closed.
  - `TestMatterNoteGoesWithLink`: `remove 17 pr:123` removes the link and its note; `update 17 --remove-ref <url>`
    removes the ref and its note; `update 17 --parent 5` drops the old parent link's note;
    `unrelate 17 21` removes 17's link and its note and leaves 21's link and note.
  - `TestMatterRelatePerSide`: `relate 17 21` writes 17's link; `relate 21 17` then writes 21's
    link too (`added`, not `already_present`); both reads list the other; `relate 21 17 --note x`
    stores the note on 21's link; `unrelate 21 17` removes 21's link only and both reads still list
    the pair through 17's link; `unrelate 21 17` again is `4` with the remedy naming
    `pg-desk matter unrelate 17 21`; `relate 17 30` with 30 closed succeeds and writes only 17; a store
    whose only link is on the higher id reads as related from both sides.
  - `TestMatterAddSourceBead`: a bead whose metadata names matter 17 is a member; `add 17 issue:bd-a1b --note x`
    reports `added` for the link and the note; after the bead's metadata stops naming 17 it is still
    a direct member through the link, with its note; `remove 17 issue:bd-a1b` then removes the link,
    and with the metadata back the bead is a member again with the fallback only; `remove` while
    both sides hold a link answers `removed` and the bead is still listed, with the fallback only.
  - `TestMatterImportRelatedPerSide`: an import with a related link on the higher id only, or on
    both sides, is accepted (the old cross-line conflict is gone); a matter related to itself is
    still `2`.
  - `TestApplyMatterWriteConcurrentNotes` (Review Focus 4), driving `applyMatterWriteMode` from
    two goroutines with separate store handles, as `TestApplyMatterWriteConcurrentSameLink` does.
  - Update the existing tests that pin the replaced rules: `TestMatterRelateEitherSide`;
    `TestMatterDuplicates` (the source-member `already_present` case becomes `added`);
    `TestMatterClosedRefusesEveryWrite` (the note-only exception); `TestMatterConflicts` (the
    closed-far-side cases `relate 1 4` and `unrelate 1 5` become successes that write only matter 1);
    `TestMatterActor` (`add 3 pr:1 --actor x` and `update 3 --title z --actor x` move from `2` to
    accepted with no effect); `TestMatterHelpExitLinesPerVerb` (`add`, `relate` and `update` now
    name `--actor`'s exit `7` line); and `TestImportChecks`' "related on the higher id" and "related
    on both sides" cases (near lines 464 and 467), which become accepted.
- [ ] **Step 2:** Run `nice -n 10 go test -p 4 -run 'TestMatterNote|TestMatterRelate|TestMatterAddSourceBead|TestMatterActorWithoutNote|TestMatterImportRelated|TestApplyMatterWriteConcurrentNotes|TestMatterClosed|TestMatterDuplicates' ./cmd/pg-desk/`.
      Expected: FAIL.
- [ ] **Step 3:** Implement. Change `matterMutation` to take `now` and update every mutation
      (create's `now := matterNow()` and close's `matterNow()` switch to `now`; import and the export
      stamp keep their own readings). Remove `addIncludes`'s source-member shortcut. In
      `runMatterRelate`, relating writes `n`'s own link when `n` holds none (drop `CanonicalRelated`
      from the write path; delete it if nothing else uses it); unrelating removes `n`'s own link only
      and is `4` when `n` holds none (with the remedy naming `m` when `m` holds one, plus "reopen it
      first: pg-desk matter reopen <m>" when `m` is closed); reword the unrelate help near
      `matter_write.go:735` ("from whichever side holds it. Both matters must be open"); neither verb
      writes `m`, so `writeOtherMatter` leaves the relate path; `m` must exist and may be closed
      (`TestMatterConflicts`' closed-far-side `relate` case becomes a success). The mutations of `add`, `relate` and
      `update` stop refusing a closed matter themselves; `applyMatterWriteMode` decides. `update`
      runs `checkParent` only when the given parent differs from the current one. Remove the
      stored-once checks from `crossLineChecks`. Update the help text, `matterExitHelp` lines, and the
      doc invariants this task owns.
- [ ] **Step 4:** Run the Step 2 command, then the module through
      `bgrun pgdesk-t3 -- bash -c 'cd packages/pg-desk && nice -n 10 go test -p 4 ./...'` and
      `bgwait pgdesk-t3 --timeout 540`. Expected: `DONE exit=0`, including
      `TestMatterInvariantsAreTraced`.
- [ ] **Step 5:** Commit `feat(pg-desk): matter notes on links, per-side related links`.

### Task 4: The index read

**Files:**

- Create: `internal/matterview/fallback.go`, `internal/matterview/fallback_test.go`,
  `cmd/pg-desk/testdata/matter_show_plain.golden.txt`
- Modify: `internal/matterview/build.go`, `internal/matterview/build_test.go` (and its `ids`
  helper), `pkg/deskapi/matter.go` (`EncodeMatter`'s parent normalization, `normalizeRefs`),
  `pkg/deskapi/matter_test.go`, `pkg/deskapi/schemas/matter.schema.json` (the separate `parent`,
  `children` and `related` objects, `members[]`, `related_items[]` and `external_refs[]`; the schema
  sets `additionalProperties: false`), a `pkg/deskapi/testdata/golden` matter document,
  `cmd/pg-desk/matter.go` (`renderMatterText`, `matterRefList`, `matterAroundText`),
  `cmd/pg-desk/matter_read_test.go`, `cmd/pg-desk/testdata/matter_show.golden.txt`,
  `cmd/pg-desk/testdata/matter_show.golden.json`, `docs/behavior/pg-desk/matter.md` (the sample, this
  task's invariants, the INV-MATTER-33 and -34 amendments, a journey step)

**Interfaces:**

- Consumes: Task 2's `LinkNote`, `RefNote`
- Produces:
  - `deskapi.NoteFields struct { Note string "json:\"note,omitempty\""; NoteSource string "json:\"note_source,omitempty\""; NoteBy string "json:\"note_by,omitempty\""; NoteAt string "json:\"note_at,omitempty\"" }`,
    embedded in `Member` and `ExternalRef`, and in a new `MatterAround struct { MatterRef; NoteFields }`
    that becomes the type of `MatterView.Parent` (`*MatterAround`), `Children` and `Related`
    (`[]MatterAround`), so `MatterListItem`, which embeds `MatterRef`, gains no note fields;
    consts `NoteSourceMatter = "matter"`, `NoteSourceItem = "item"`
  - `Member.Backend string "json:\"backend,omitempty\""`
  - `func FallbackLine(typ, facts string) string` (stored facts JSON in, `""` when none):
    `pr_show.body`, `issue_show.description`, a matter's `description`; none for a thread
  - `func firstMeaningfulLine(text string) string`, skipping empty lines, heading-marker-only
    lines, headings whose text is one of `Summary`, `Description`, `Context`, `Why`, `Background`,
    `Overview` (case-insensitive), HTML comment lines, horizontal rules (`---`, `***`, `___`) and
    checkbox template lines (`- [ ]` with no text); cut at 120 runes with `…`

- [ ] **Step 1: Failing tests.**
  - `TestFirstMeaningfulLine`: a table over each skipped form, a heading with real text kept
    (`## Retry budget` gives `Retry budget`), a 130-rune line cut to 119 runes plus `…`, CRLF input,
    and a text of only skipped lines giving `""`.
  - `TestFallbackLine`: a PR body, an issue description, an issue with no description, a thread, a
    matter description, unreadable facts giving `""`.
  - `TestBuildNotes`: a written note on an `includes` member, the parent, a related matter whose
    link this matter holds and a ref carries `note_source` `matter` with `note_by` and `note_at`; an
    `includes` member without a note gets the fallback with `item`; a bead joined only through
    `source`, a child, a related matter that holds the only link, a reached member and a related item
    get the fallback only; a thread, an unstored member and a ref without a note carry neither
    `note` nor `note_source`.
  - `TestBuildBackend`: a stored bead and a stored ticket carry their backend; an unstored member
    has none.
  - `TestMatterShowGolden`: first copy today's `matter_show.golden.txt` to
    `matter_show_plain.golden.txt` and point the existing `seedSketch()` case at it; it MUST stay
    byte-identical. Then add a fixture with the design sample's notes and fallbacks, with the rulings
    applied: no written note under a reached member or under a child (the child row shows its
    description as an `item:` line); its output becomes `matter_show.golden.txt` and `matter_show.golden.json`, which
    `TestMatterShowSketchMatchesGolden` compares with the new doc sample.
  - `deskapi`: `TestEncodeMatterOmitsEmptyNotes` (a view with no notes encodes exactly as before).
    `pkg/deskapi/testdata/golden/matter_show.json` is rewritten together with
    `cmd/pg-desk/testdata/matter_show.golden.json`, because `TestProducerGoldensAreTheContractGoldens`
    (`cmd/pg-desk/deskapi_golden_test.go`) requires them equal; `TestMatterContractGoldens` then
    checks the schema with every note field and `backend` present, and
    `TestMatterGoldensCoverTheShapes` gains shape flags for a written note, an `item` fallback and
    `backend`.
  - Seeding `backend`: `store.UpsertEntityForTest` (`internal/store/testing_seed.go`) ignores
    `Backend` and the store has no public setter for the column. Add
    `func (s *Store) SetEntityBackendForTest(ctx context.Context, repo, entityType, entityID, backend string) error`
    to `testing_seed.go` (one `UPDATE entity SET backend = ? WHERE repo = ? AND entity_type = ? AND entity_id = ?`)
    and use it in `TestBuildBackend` and the golden fixture; add `internal/store/testing_seed.go` to
    this task's Files.
- [ ] **Step 2:** Run `nice -n 10 go test -p 4 ./internal/matterview/ ./pkg/deskapi/ ./cmd/pg-desk/ -run 'Fallback|MeaningfulLine|BuildNotes|BuildBackend|MatterShow|EncodeMatter|Goldens'`.
      Expected: FAIL.
- [ ] **Step 3:** Implement. `member()` sets `Backend` from `e.Backend` and the fallback from
      `FallbackLine(n.typ, e.Facts)`; a direct member takes the written note of its `includes` link
      when one exists; `matterRef()` takes the fallback from the matter's description, and the parent
      and an own related link take their written note; `head()` copies each ref's note into
      `deskapi.ExternalRef`. Text form: a note line is `    note: <text>` or
      `    item: <text>` under its row; when any of parent, children or related has a note or fallback
      line, each prints on its own line (`parent: …`, `children: …`, `related: …`, later entries of the
      same label indented to align under the first), else today's single joined line. Read the new
      golden by eye against the design sample.
- [ ] **Step 4:** Run the Step 2 command, then the module through
      `bgrun pgdesk-t4 -- bash -c 'cd packages/pg-desk && nice -n 10 go test -p 4 ./...'` and
      `bgwait pgdesk-t4 --timeout 540`. Expected: `DONE exit=0`.
- [ ] **Step 5:** Commit `feat(pg-desk): matter show reads as an index`.

### Task 5: The note on the typed show

**Files:**

- Create: `internal/links/detail_test.go` (the package has no test of `detail.go` yet)
- Modify: `internal/links/detail.go`, `pkg/deskapi/view.go`,
  `pkg/deskapi/schemas/view.schema.json`, `cmd/pg-desk/show_typed.go` (copy the detail fields),
  `cmd/pg-desk/matter_read_test.go` (`TestTypedShowListsMatters`), `docs/behavior/pg-desk/matter.md`
  (this task's invariant, the INV-MATTER-26 amendment, a journey step)

**Interfaces:**

- Produces: `deskapi.Link.Note string "json:\"note,omitempty\""` and
  `Link.NoteSource string "json:\"note_source,omitempty\""` (only `matter`, never a fallback);
  `links.Detail` gains the same two fields; `fillFromSnapshot` gains the item's own `(entityType, id)`.

- [ ] **Step 1: Failing test:** add a `pkg/deskapi` view golden whose matter link carries `note`
      and `note_source`, so `view.schema.json`'s new fields are exercised. `TestTypedShowListsMatters` gains cases: `pr show 123` with matter
      17 whose `includes` link to it carries a note shows that matter link with `note` and
      `note_source` `matter`; a matter whose link carries no note, and a matter the item joins only
      through its own `source` metadata, show neither field; the PR's other links are unchanged.
- [ ] **Step 2:** Run it. Expected: FAIL.
- [ ] **Step 3:** Implement: in the existing raw-JSON branch for a matter, decode `links` and take
      the note of the `includes` link whose target is `(entityType, id)` (importing `internal/matter`
      is allowed; it imports only `store` and `ticketkey`).
- [ ] **Step 4:** Run `nice -n 10 go test -p 4 ./internal/links/ ./pkg/deskapi/ ./internal/matter/ ./cmd/pg-desk/ -run 'TypedShow|Detail|View|Traced'`.
      Expected: PASS.
- [ ] **Step 5:** Commit `feat(pg-desk): typed show carries a matter's note on the item`.

### Task 6: Export and import of notes

**Files:**

- Modify: `cmd/pg-desk/matter_export_test.go`, `pkg/deskapi/schemas/matter-export.schema.json`
  (its link and external-ref entries set `additionalProperties: false`, so each gains `note`,
  `note_by` and `note_at`), `pkg/deskapi/testdata/golden/matter-export_v1.jsonl` and
  `cmd/pg-desk/testdata/matter_export.golden.jsonl` (each gains one matter line with a link note
  and a ref note; `TestMatterExportGolden` validates against `$defs.line`, and
  `matter_export_test.go` near line 164 keeps the two files equal), `docs/behavior/pg-desk/matter.md`
  (this task's invariants and a journey step)

**Interfaces:**

- Consumes: `matter.Facts.Validate` (Task 2), which import already runs on every line

- [ ] **Step 1: Failing tests.**
  - `TestMatterExportImportNotes`: export a store whose matters carry link and ref notes, import
    into a fresh store, export again: byte-identical files; a matter with no notes exports without
    any note key (the existing golden is unchanged); a file written before notes existed imports.
  - `TestMatterImportRefusesBadNotes`: a note with an over-long text, a leading `~`, `note` without
    `note_by`, and `note_at` that is not RFC 3339 are each a problem with code `2` and field `links`
    or `external_refs`.
  - `TestMatterInvariantsAreTraced` passes with every new invariant cited.
- [ ] **Step 2:** Run them. Expected: PASS, because import runs `Validate` on every line (Task 2)
      and the facts carry the notes; this task's tests pin that behavior. A failure here is a gap in
      Task 2's `Validate`: fix it there.
- [ ] **Step 3:** Define this task's invariants in `matter.md`, cited by these tests.
- [ ] **Step 4:** Run the module through
      `bgrun pgdesk-t6 -- bash -c 'cd packages/pg-desk && nice -n 10 go test -p 4 ./...'` and
      `bgwait pgdesk-t6 --timeout 540`; then
      `bgrun pgdesk-check -- nix build --no-link .#checks.aarch64-darwin.pg-desk-go-tests` and
      `bgwait pgdesk-check --timeout 540`. Expected: `DONE exit=0` for both.
- [ ] **Step 5:** Commit `test(pg-desk): matter notes survive export and import`.

### Task 7: Registries: tldr and the tool approver

**Files:**

- Modify: `packages/pg-desk/share/tldr/pages.common/pg-desk-matter.md`,
  `packages/claude-extended-tool-approver/internal/cmddesc/registry_workplace.go`
  (`zrPgDeskMatterSchema`), `internal/embeddedspecs/data/pg-desk.json`,
  `internal/embeddedspecs/data/help-hashes.json`, and the approver test that covers the matter
  schema, `packages/claude-extended-tool-approver/internal/cmddesc/registry_pgdesk_matter_test.go`

**Interfaces:**

- Consumes: Task 3's flags
- Produces: the approver accepts `--note` (literal), `--clear-note` (inert) and `--actor` (literal)
  on `add`, `relate` and `update`; the verb set is unchanged

- [ ] **Step 1:** Add the flags; add test cases asserting
      `pg-desk matter add 17 pr:123 --note x --actor s1` and
      `pg-desk matter update 17 --add-ref https://example.com/d --clear-note` are modeled writes with
      no path effect.
- [ ] **Step 2:** Regenerate the embedded spec with `CETA_EMBEDDEDSPECS_WRITE=1`, then build
      `bgrun ceta-drift -- nix build --no-link .#checks.aarch64-darwin.claude-extended-tool-approver-spec-help-drift`
      and `bgwait ceta-drift --timeout 540`; record the `pg-desk` help hash it reports in
      `help-hashes.json`; rebuild until `DONE exit=0`.
- [ ] **Step 3:** Add tldr examples for `add … --note … --actor`, `relate … --note` and
      `update … --add-ref … --clear-note`; run the approver's tests (`nice -n 10 go test -p 4 ./...`
      in `packages/claude-extended-tool-approver`, through `bgrun`) and build
      `bgrun pgdesk-tldr -- nix build --no-link .#checks.aarch64-darwin.test-pg-desk-tldr-registration`,
      `bgwait pgdesk-tldr --timeout 540`. Expected: PASS and `DONE exit=0`.
- [ ] **Step 4:** Commit `feat(pg-desk): register the matter note flags with tldr and the tool approver`.

### Task 8: MT-1, its budget, its rationale and the matter skill

**Files:**

- Modify: `home/programs/agent-rules/pgii-agent-rules.md`, `scripts/drain-context-budget.table`,
  `docs/agent-rules-rationale.md`, `claude-marketplace/pg-desk/skills/matter/SKILL.md`

**Interfaces:**

- Consumes: `matter.md` as amended (flags, JSON, exits)

- [ ] **Step 1:** Replace MT-1 with the design's "Rule text" verbatim. Measure `wc -c` of the file
      and set its row in `drain-context-budget.table` to that value in the ceiling and target columns
      (the 10000 minimum column stays), prefixing the reason with
      `27574 to <new>: MT-1 makes matter:<n> a universal identifier and points context lookups at the matter skill;`.
- [ ] **Step 2:** Add an MT-1 entry to `docs/agent-rules-rationale.md` in that file's format, with
      the design's operator rulings and this plan's rulings, each quoted with who and when.
- [ ] **Step 3:** Revise `SKILL.md` as the design's "The matter skill" lists, with the rulings
      applied: the description (a matter named anywhere, including as a scope; context beyond an item
      after its own links); Rule 1's two purposes; Rule 2 the index protocol (a written `note` is
      stronger evidence than an `item` fallback; open an item only when its note, else its title and
      fallback, bears on the task; read a child or related matter only when the work touches it);
      Rule 4 notes (a note lives on the matter's own link or ref; set it with `--note` on the call that
      adds the link, or on a call whose link is already there; every note write passes
      `--actor <session-id>`; to note a bead that already points at the matter, `matter add` it, which
      writes the matter's side, and keep its metadata; the reword limits by `note_by`; a note-only call
      works on a closed matter); new Rule 6, a matter as a scope (members of the command's kind, a bead
      is a member whose `backend` is the configured agent tracker's, the per-id path for
      `/drain-beads` and `/unblock-human-beads`, no `matter:<n>` in a one-item worker brief, an
      unresolvable scope is reported and the command does not run unscoped). Also: drop "Do NOT also
      `matter add` it" from Rule 4; reword its "To take it out, change its metadata; `matter remove`
      of it exits `11`" to: a bead joins through its metadata, the matter's link, or both;
      `matter remove` drops the matter's link (and its note), the metadata drops the bead's side,
      and the bead leaves the matter only when neither is left; the exit table's row `11` gains the note-only exception and row `7`
      the actor of `--note`; Rule 4's "A closed matter refuses every write but `reopen`" bullet gains
      the note-only exception; Rule 4's relate line says each matter holds its own related link.
- [ ] **Step 4:** Build
      `bgrun plugin-parity -- nix build --no-link .#checks.aarch64-darwin.test-claude-plugin-binary-default-parity`
      and wait with `bgwait plugin-parity --timeout 540`. Expected: `DONE exit=0`. Then `git add` the
      four files and run `pg-hooks run pre-commit <the four files>`, which runs the
      `drain-context-budget` hook (`hooks.nix`) against the new table row. Expected: exit 0.
- [ ] **Step 5:** Commit `feat(agent-rules): MT-1 makes a matter a universal identifier`.

### Task 9: Implementation review and land check

- [ ] **Step 1:** Run independent reviews of the branch, each a fresh reviewer given the amended
      design, the ADR, `matter.md` and the diff, not the implementer's summary: correctness,
      completeness against the design and the rulings, and the user experience of the text output and
      the skill. Fix every blocker and should-fix; re-review until none remain.
- [ ] **Step 2:** `pg-test-runner packages/pg-desk` and
      `pg-test-runner packages/claude-extended-tool-approver` (race detector). Expected: pass, or a
      reported cap hit.
- [ ] **Step 3:** `pg-hooks run pre-land`. Expected: exit 0.

## Not in this plan

- The general link contract across pg-desk and pg-connector (a later design session with the
  operator); this plan names its fields to fit one.
- The undecodable-matter fix (one matter that fails to decode failing all of `matter list`), a
  separate minor item that the no-downgrade note interacts with.
- Generated summaries, a `--matter` selector on any tool, and changes to daily focus, attention,
  My Work or the pgd Focus pane (design non-goals).
