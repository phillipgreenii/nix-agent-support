# pgd Focus pane feed: design

**Status**: Draft, awaiting operator review. Nothing here is decided, implemented or decomposed.

The key words MUST, MUST NOT, SHOULD, SHOULD NOT and MAY are used as in RFC 2119. Every
"recommendation" below is a proposal for the operator; none is a ruling.

## Why

The pgd Focus pane is always empty in a real session. The pane reads only the contribution store
(`claude-marketplace/pgd/hooks/focus-pane.ts:47-48`), and nothing outside pgd's own tests calls the
pgd noun's `put` with `surface: "focus"`. The operator asked on 2026-11-11: "the focus panel i
thought was supposed to talk to pg-desk to get the focused items."

The earlier display design deferred this on purpose: "pg-desk integration beyond a Focus pane that
lists items (a later phase)" (`docs/superpowers/specs/2026-11-05-display-layer-design.md:46`), and
"The Focus pane ships in phase 4 with an empty state; the beads bundle's own push is a follow-on"
(same file, lines 495-497). Its phase table adds "Focus items from pg-desk wait for pg-desk"
(same file, line 580). This document designs that follow-on.

## Current state

### The pane and the noun (pgd)

- The pane is a band button (order 60) plus a modal pane. Rows are `listContributions('focus')`,
  ordered by priority (larger first), then by time added (`focus-pane.ts:6-16`, `focus-pane.ts:47-57`;
  ordering at `contributions.ts:85-91`). It reads cached store values only; no fetch, process or file
  read happens in a draw.
- A row is `kind  id  title  [ open ]`. `kind` and `id` come from a contribution id of the form
  `kind:rest`, else kind `item` (`focus-pane.ts:33-39`). The title is the first non-empty line of
  `text` (`focus-pane.ts:41-44`). The open button exists only when `url` is set, and opens only http
  and https (`focus-pane.ts:51-54`, `focus-pane.ts:74-90`).
- `pgd.put` takes `{ id, surface, priority, text, color?, ttlMs?, url? }`; `url` is allowed only on
  `focus`; `ttlMs` MUST be a positive finite number (`pgd-noun.ts:111-130`). `pgd.remove` takes
  `{ id }` (`pgd-noun.ts:149-153`). Both resolve `undefined` and store nothing until the options are
  set, with `enable` false, and (for a focus put) with `components.focus` off
  (`pgd-noun.ts:136-148`).
- The store is a per-session in-memory map keyed by id. `putContribution` replaces an item with the
  same id, arms one expiry timer and requests a redraw (`contributions.ts:70-75`); expiry is applied on
  read (`contributions.ts:39-49`, `contributions.ts:85-86`). It is not shared across sessions.
- The noun is only a value on `$` built in `engine.create` (`pgd-noun.ts:157-165`). Another plugin
  reaches it as `$.pgd.put(...)`; that is the only designed entry point.

### The display rules a feed must respect

- A draw reads cached values only (`source.ts:1-2`). A source owns its interval, one in-flight fetch,
  a failure backoff (doubling, capped at ten minutes) and a cached value (`source.ts:4-18`).
- A source runs a timer only while a surface in its `feeds` is visible; a source feeding `alert`
  always runs (`source.ts:19-21`). After five minutes without an event every polled interval is
  multiplied by four (`source.ts:22-23`).
- `shared: true` or `shared: { key() }` keeps one entry per source (`shared:<id>[:<key>]`) in the
  plugin's `$.store`. A session that finds an entry younger than `intervalMs` uses it and does not
  fetch; a successful fetch writes it (`source.ts:29-33`; `sharedStore.ts:1-7`, `sharedStore.ts:36-62`).
  Last writer wins; a store call that throws makes that one call unshared. The store is capped at
  4 MiB and every `set` rewrites it, so values stay small (`sharedStore.ts:5-7`).
- The beads dolt check is the worked example: a source that runs `bd -C <cwd> dolt test` through
  `host.process.run`, with `shared: { key: () => workspaceDir }` (`dolt.ts:95`, `dolt.ts:118`), so many
  sessions in one workspace cost one process per interval, not one each.
- The bundle design assigns the beads push to `pb`: "When the beads push into pgd's Focus pane is
  built, it becomes `pb`'s mod, not a new plugin"
  (`docs/superpowers/specs/2026-11-07-mod-bundle-grouping-design.md:202-205`; table row at line 110).
  pgd already owns the `components.beads` switch for "the dolt alert and beads Focus rows".

### What pg-desk exposes for focus today

- **CLI.** `pg-desk focus` is a command group (`packages/pg-desk/cmd/pg-desk/focus.go`) with
  verbs `show`, `select`, `replan`, `pull`, `close`, `explain` (see
  `packages/pg-desk/share/tldr/pages.common/pg-desk-focus.md` and the `focus_*.go` files in the same
  directory). It "reads and writes only the store; nothing here calls the tracker". Every verb takes
  `--json`, which prints a document with contract `pg-desk.focus/v1`
  (`focus.go:39`) and `--date YYYY-MM-DD` to address a day (the default is today).
- **The shape of a focus row.** `focus show --json` with a locked plan has `mode: "plan"`, `period`,
  `period_closed`, `has_plan`, `cap`, `cap_line`, `coverage`, `notices`, and `plan_rows` (the locked
  plan) beside `rows` (plan plus the next candidates). A row carries `mark` (`*` in plan, `+`
  proposed), `rank`, `key` (`pr:o/r#1`), `type`, `id`, `title`, `tier`, `priority` (`P2`, a
  backend-native string), `state`, `bead`, `bead_state`, `in_plan`, `finished`, `stale`, `marks[]`
  and `selected_at` (struct at `cmd/pg-desk/focus_render.go:40-64`; example at
  `cmd/pg-desk/testdata/focus/show_plan.golden.json`). A row has no `url` field.
- **Side effects of `show`.** `focus show` stores a newly computed draft unless `--no-store` is passed
  (`cmd/pg-desk/focus_show.go:68-70`), so a polling feed MUST pass `--no-store`.
- **HTTP.** `pg-desk serve` is a daemon whose handler serves only `GET /api/v1/dashboard` and
  `GET /metrics` (`internal/httpapi/server.go:525-526`). There is no focus endpoint. The dashboard
  payload's annotations include `focus_selected` (a period key or `none`;
  `pkg/deskapi/view.go:103-106`), which says whether an entity was selected, not its rank or title
  order. The listen address is the `serve.addr` config key (`internal/config/config.go:1132`).

The day's plan is the interesting data: the locked, ranked list the operator chose in the morning.
That plan is what the pane's "focused items" most plausibly means; Question 1 asks the operator to
confirm.

## Proposal

```mermaid
flowchart LR
  PGD[("pg-desk store")]
  CLI["pg-desk focus show --json --no-store"]
  SRC["shared source (polled, throttled)"]
  MAP["pure mapping: focus row to put args"]
  NOUN["$.pgd.put / $.pgd.remove"]
  STORE["per-session contribution store"]
  PANE["Focus pane (reads cache only)"]
  PGD --> CLI --> SRC --> MAP --> NOUN --> STORE --> PANE
```

The shape is a Cache-Aside source on pg-desk's output, a pure mapping function, and the existing pgd
noun as the only write path to the pane. The pane itself does not change.

### P1. Which process reads pg-desk

| Option                                                                                  | Pros                                                                                                          | Cons                                                                                                                            |
| --------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------- |
| A. Run `pg-desk focus show --json --no-store` through `host.process.run`                | Exists today; no new endpoint; same pattern as the dolt source; the plan JSON is already a versioned contract | One short process per fetch; needs `pg-desk` on PATH; the CLI opens the store for each call                                     |
| B. New focus endpoint on the `pg-desk serve` HTTP API (for example `GET /api/v1/focus`) | No process spawn; one in-memory read                                                                          | The daemon may be down; needs a new handler, schema and port discovery from `serve.addr`; pg-desk work outside this repo's pane |
| C. Read the dashboard endpoint                                                          | Endpoint exists                                                                                               | Carries only `focus_selected`, not the ranked plan or titles; would have to rebuild ranking                                     |

**Recommendation: A.** It needs no change in pg-desk, and the throttling in P3 bounds the process
cost. B is the better long-term transport if the process cost shows up in measurements; the mapping
function SHOULD take the parsed `pg-desk.focus/v1` document, so changing transport later changes one
function.

### P2. Which plugin hosts the contributor

| Option                                                              | Pros                                                                                                                                                                          | Cons                                                                                                                                                                                                                 |
| ------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| A. pgd (a new source beside the dolt and PR sources)                | The source layer, shared store and noun are all here; a call in the same plugin is not a cross-plugin `$.pgd.put`; one component switch (`components.focus`) already gates it | pgd gains a runtime dependency on the `pg-desk` binary; pgd is the display layer, and its design says "Display ... does not fetch beads, Jira or threads itself" (`2026-11-05-display-layer-design.md`, scope calls) |
| B. A new pg-desk bundle plugin whose mod pushes through `$.pgd.put` | Keeps pgd free of any producer; matches how a bundle owns its own push; pg-desk can be switched off as a bundle                                                               | A new plugin and `requires` wiring for one small mod; must also run its own source and shared store (the plugin `$.store` is per plugin, so it cannot reuse pgd's shared entries)                                    |
| C. `pb`                                                             | `pb` is already the planned home of the beads push                                                                                                                            | pg-desk focus is not beads-specific (the plan holds PRs, threads and issues, `type: pr`); wrong owner                                                                                                                |

**Recommendation: B**, the bundle pattern from the bundle-grouping design: pgd stays a display
layer with a data-only noun, and each producer is a mod in its own bundle. If the operator prefers
fewer moving parts, A is acceptable provided the source lives in its own file and the mapping stays
pure.

### P3. Refresh and throttling

Requirements, from the display rules above: no process per render, no poll from every session, a
timer only while the pane could show the data, a failure backoff.

| Option                                                                                                         | Pros                                                                                                                                                                                         | Cons                                                                                                                                                    |
| -------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------- |
| A. One polled source with `shared: { key: () => <pg-desk store identity> }`, `feeds: ['modal']`, interval 60 s | Sessions share one fetch per interval through the plugin `$.store`; the timer runs only while the Focus pane is visible, so a session that never opens it costs nothing; backoff is built in | The first open after a long closed period shows the cached value until the fetch lands; a closed pane shows stale data on reopen for up to one interval |
| B. As A, plus `refresh(id)` when the pane opens                                                                | A reopened pane is fresh at once; `refresh` is already throttled to one in flight and not younger than the delay (`source.ts:27-28`)                                                         | A second code path to test                                                                                                                              |
| C. Event-driven (`intervalMs: 0`), updated by a pg-desk hook or a file watcher                                 | No polling                                                                                                                                                                                   | pg-desk emits no such event; a watcher is a new moving part                                                                                             |

**Recommendation: B** with a 60 s interval. The shared key MUST identify the pg-desk store (for
example the resolved config or store path), not the session, so every session of one operator shares
one fetch. The display rules already cap failure backoff at ten minutes (`source.ts:15-18`).

The 4 MiB store cap means the shared value SHOULD be the already-mapped list of put arguments (the
plan is capped, `cap` defaults to a handful of rows), not the whole `pg-desk.focus/v1` document.

### P4. Item mapping

Input: each element of `plan_rows` (the locked plan) of a `mode: "plan"` document. A document in
`mode: "draft"` has no locked plan, and the feed SHOULD then push nothing (Question 5).

| put field  | From                                                       | Notes                                                                                                                                                                                                                                                                                                                                              |
| ---------- | ---------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `surface`  | constant `focus`                                           |                                                                                                                                                                                                                                                                                                                                                    |
| `id`       | `<type>:<id>` of the row, for example `pr:o/r#1`           | The pane splits at the first colon, so kind is the entity type (`pr`, `issue`, `thread`) and the displayed id is the remainder (`focus-pane.ts:33-39`). The `key` field is already this string. A source prefix is unnecessary while pg-desk is the only owner of `pr:`, `issue:` and `thread:` ids; see P6 for the collision with other producers |
| `text`     | `title`                                                    | The pane uses the first non-empty line; a row with an empty title falls back to the id (`focus-pane.ts:41-44`)                                                                                                                                                                                                                                     |
| `priority` | derived from `rank`: `1000 - rank` (rank 1 is the largest) | The pane sorts larger first; pg-desk rank 1 is first. The pg-desk `priority` string (`P2`) is a backend-native label, not an order, and MUST NOT be used as the number                                                                                                                                                                             |
| `ttlMs`    | a multiple of the refresh interval (3 x interval = 180 s)  | Defence in depth, see P5                                                                                                                                                                                                                                                                                                                           |
| `url`      | absent                                                     | The focus JSON has no url. Question 3 asks whether pg-desk should add one, or the mapping should derive it from `type` and `id` for a PR                                                                                                                                                                                                           |
| `color`    | absent                                                     |                                                                                                                                                                                                                                                                                                                                                    |

Rows with `finished: true` are shown as finished in pg-desk. The mapping SHOULD still push them
(the operator's day plan still lists them) but MAY drop them; Question 4.

### P5. Removal when pg-desk drops an item

Two mechanisms, used together.

| Option                                                                                                                                    | Pros                                                                             | Cons                                                                                                                                                    |
| ----------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------- |
| A. Reconcile: after each successful fetch, `remove` every id this feed previously pushed that is not in the new list, then `put` the rest | The pane tracks pg-desk within one interval; no stale rows                       | The feed MUST keep the set of ids it owns, and a session restart loses it (the pane store is per session, so a restart also loses the rows; consistent) |
| B. `ttlMs` only (every put expires in 3 x interval and is re-put each fetch)                                                              | No bookkeeping; a dead feed empties the pane by itself                           | A removed item lingers up to the ttl; every refresh redraws the pane even when nothing changed                                                          |
| C. Both                                                                                                                                   | The ttl bounds the damage if reconcile is skipped (for example the feed stopped) | Slightly more code                                                                                                                                      |

**Recommendation: C.** A put with an unchanged item replaces the same id (`contributions.ts:70-75`),
so re-putting is idempotent; the mapping layer SHOULD skip a put when the mapped args are
JSON-equal to the last put, to avoid a redraw per refresh.

### P6. Failure behavior

| Failure                                                                                                 | Proposed behavior                                                                                                                                                                          |
| ------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `pg-desk` not on PATH, non-zero exit, or timeout                                                        | The fetch rejects; the source backs off (`source.ts:15-18`). The last good rows stay until their ttl expires, then the pane shows its empty text. Nothing is shown as an error in the band |
| Slow                                                                                                    | A `timeoutMs` on `host.process.run` (the dolt source uses a named constant; this feed SHOULD use 10 s). A timeout is a failure                                                             |
| Malformed JSON, or a `contract` other than `pg-desk.focus/v1`                                           | Treated as a failure: no puts, no removes, a `log` line naming the contract seen. A pane MUST NOT be emptied by a document it cannot read                                                  |
| A row missing `key` or `title`                                                                          | That row is skipped; the others are pushed; one `log` line                                                                                                                                 |
| pg-desk has no plan today (`has_plan: false`)                                                           | A valid document, not a failure: push nothing and remove what this feed owned                                                                                                              |
| pg-desk store on a retired schema (the CLI exits non-zero with a remedy line on stderr; `focus.go:278`) | Treated as a fetch failure, as in the first row                                                                                                                                            |

Id collision: any other producer that puts a `pr:` or `issue:` id would replace this feed's row (a
put with an existing id replaces it). The beads and ccpool feeds in P7 MUST use their own kind
prefix (`bead:`, `pool:`), so that kind never collides.

### P7. Do the beads (pb) and ccpool pushes reuse the same mechanism

| Option                                                                                                                                                        | Pros                                                                                                  | Cons                                                                                                                                                    |
| ------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------- |
| A. One shared helper (a "focus feed" source factory: id, interval, shared key, fetch, pure mapper, owned-id reconcile, ttl) used by every producer            | Throttling, failure and reconcile are written and tested once; each producer is a mapper plus a fetch | The helper has to live somewhere every bundle can import; pgd is the natural home, which pulls producers toward pgd                                     |
| B. Each producer implements its own                                                                                                                           | No shared code across plugins                                                                         | Three copies of the throttling and reconcile logic, and three chances to violate the display rules                                                      |
| C. Only pg-desk feeds the pane; beads and ccpool items appear because pg-desk's plan already contains them (`type: issue` rows carry `bead` and `bead_state`) | One feed; no second mechanism                                                                         | The pane then shows only operator-planned items. Items such as "this session's claimed bead" or "a pool session waiting on you" are not in a daily plan |

**Recommendation: A for the mechanism, pg-desk first.** Build the pg-desk feed with the helper's
shape (a pure mapper and an owned-id reconcile) so the beads and ccpool pushes become small follow-on
changes. The beads push belongs to `pb`'s mod and the ccpool push to the ccpool plugin; the bundle
design already says so for beads. Whether C alone is enough is Question 7.

## Test plan

Tests live beside the feed in the repo's existing TypeScript test layout (the files in
`claude-marketplace/pgd/hooks/*.test.ts` and the fixture directory there), and run in the unit gate.

1. **Real-fixture mapping test (required).** The mapper is fed real `pg-desk focus show --json`
   output, not a hand-written imitation. A small Go-side or script step MUST generate fixtures by
   running the real `pg-desk` binary against a hermetic store with a locked plan (the same way
   `cmd/pg-desk/testdata/focus/show_plan.golden.json` is produced from the Go test harness), and the
   TypeScript test MUST read those files: a plan with a PR row, an issue row and a thread row; a
   finished row; a row with an empty title; a `mode: "draft"` document; a `has_plan: false`
   document. Expectations: exact `put` argument objects (`id`, `text`, `priority`, `ttlMs`), kind
   split as the pane derives it (`deriveKindAndId`), and the pane's `focusRows()` result after
   applying the puts. The fixtures MUST be regenerated by a documented command, so a change to
   `pg-desk.focus/v1` fails the mapping test instead of silently shipping.
2. **Contract guard.** A test that fails on a `contract` value other than `pg-desk.focus/v1`
   (P6), using a real document with the field altered.
3. **Reconcile.** With a fake clock and the real contribution store: two fetches, the second
   dropping one row, asserts one `remove` and no redraw for unchanged rows; a fetch that fails keeps
   the last rows until the ttl; the ttl expiry empties the pane.
4. **Throttling.** With the source test clock (`initSources` with injected `now` and `setTimer`):
   ten sessions sharing one store key perform one fetch per interval; no timer runs while the pane is
   not visible; a failure doubles the delay up to the cap; `refresh` on open is skipped while one
   fetch is in flight.
5. **Process arguments.** The fetch MUST call exactly `pg-desk focus show --json --no-store` with a
   timeout (a test on the injected `host.process.run`), so a draft is never stored by a poll.
6. **Real-tool smoke (V-3 style).** One test runs the real `pg-desk` binary against a hermetic store
   and feeds its stdout through the real mapper into the real contribution store and pane builder.
   It is a single-process test and stays in the unit gate; it MUST NOT touch the operator's real
   store.

## Open questions for the operator

1. **What is "the focused items"?** Is the pane meant to list the locked daily plan from
   `pg-desk focus` (recommended reading), or something else, such as every pg-desk entity that
   needs attention? The answer fixes the input to P4. Until answered, nothing else is blocked, but
   the mapper's input changes.
2. **Transport (P1).** CLI with `--no-store` (A, recommended), a new HTTP endpoint on `pg-desk
serve` (B), or the dashboard endpoint (C, not recommended)? Choosing B means a pg-desk change
   first.
3. **Where does a row's open url come from (P4)?** The focus JSON has no `url`. Options: pg-desk
   adds a `url` to the plan row (cleanest; pg-desk change); the mapper derives it for a PR from
   `type` and `id`; or rows have no open button for now. Recommended: derive for PRs in the mapper
   now, move to pg-desk later.
4. **Finished rows (P4).** Show them, marked, in the pane, or drop them? Recommended: show them
   until the period closes, because the plan still lists them.
5. **Draft mode (P4).** When the day has only an unlocked draft, show nothing (recommended) or the
   draft's proposed rows?
6. **Host plugin (P2).** pgd (A), a new pg-desk bundle plugin (B, recommended), or `pb` (C)? B
   adds a plugin and its `requires` wiring.
7. **Scope of the other producers (P7).** Build the shared helper now and the beads and ccpool
   pushes as follow-ons (A, recommended), or rely on pg-desk's plan alone (C)? If A, which of
   "claimed bead for this session" and "pool session waiting on the operator" are wanted at all?
8. **Intervals (P3).** Is 60 s with a refresh on pane open acceptable, and is a ttl of three
   intervals right, or should the pane be allowed to be up to five minutes stale?
9. **Priority mapping (P4).** Is `1000 - rank` acceptable, or does the operator want the pane
   ordered some other way (for example by tier first)?
10. **Fixture generation (Test plan 1).** Is a documented command that regenerates fixtures from
    the real `pg-desk` acceptable, or does the operator prefer fixtures checked in from the
    existing Go golden files and kept in sync by a check?

## Out of scope

This document does not change any code, does not decompose the work into tasks, and does not
decide any question above.
