# pg-connector typed issue dependencies: design

**Status**: Approved. The operator approved the design on 2026-12-14 (Phillip, verbatim: "D6: yes
to all."), choosing the recommended option for each decision in section 13. This file does not
start implementation; a decomposition of the design exists separately. The design was written by
an agent from the code and documents named in section 1.
**Date**: 2026-12-09

Like the other files under `docs/superpowers/specs/`, this file is an extraction source, not a
durable citation target. The key words MUST, MUST NOT, SHOULD, SHOULD NOT and MAY are used as in
RFC 2119. This repository is public: deployment specifics are deliberately absent.

## 0. Summary

Operator ruling (2026-12-08), choosing general dependency commands over a single-purpose flag:
"The correct solution with dependencies would accept different types of dependencies, not just
parent/child." A partial first step is acceptable ("we may need to create a partial solution now ...
and defer the remaining work until later"). Operator ruling (2026-12-09), after the support-request
work turned out not to need it: "i still want it to happen, but it is not apart of this work."

Proposed shape, in eight lines (each is expanded in the section named).

1. **Model (section 3).** A dependency is a typed, directed edge between two issues of ONE backend.
   Each backend declares the writable types in `capabilities.vocabulary.dependency_types`, as it
   declares states and priorities. One portable name, `blocks`, is reserved.
2. **Operations (section 4).** Two new optional write ops, `dep_add` and `dep_remove`; typed
   dependencies on `create`; the existing read `deps` gains `type`, `direction` and `depth`
   filters and an additive `edges` field.
3. **Unsupported backends (section 5).** A backend without dependencies does not register the write
   ops. The call is refused (`unknown_op`), never answered with an empty success.
4. **Jira (section 6).** Maps onto Jira issue links, but is deferred: it needs a link operation
   that the Jira origin tool wrapper does not expose today.
5. **Parent (section 7).** The `parent` field stays outside the write model. Its edge stays visible
   on read.
6. **Change feed (section 8).** No new change kind. The existing `deps_changed` kind already
   carries typed direct edges.
7. **Deferral (section 9).** A separate bead, not part of this capability.
8. **Users (section 10).** Triager and drain tooling MAY move from `bd dep add` to the connector
   after the beads half lands.

Delivery is phased (section 11): beads write and read first, Jira later.

## 1. Sources read

Every fact below was checked against these files in this worktree on 2026-12-09.

| Source                                                                                                                             | Used for                                                           |
| ---------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------ |
| `packages/pg-connector/pkg/provider/issue/iface.go`, `dispatch.go`                                                                 | The issue `Provider` interface, optional interfaces, the op table  |
| `packages/pg-connector/pkg/schema/issue.go`                                                                                        | `Issue.Parent`, `Issue.Deps`, `IssueDependency`, `IssueDepsResult` |
| `packages/pg-connector/cmd/pg-connector-issue-beads/main.go`, `internal/backend.go`, `internal/bd.go`                              | The beads backend: capabilities, `Deps`, `Children`, `Update`      |
| `packages/pg-connector/cmd/pg-connector-issue-jira/internal/{backend.go,client/instances.go,classify/detail.go,detail/fetcher.go}` | The Jira backend: `Deps`, `Children`, writes, change detail        |
| `packages/pg-connector/internal/cli/issue.go`                                                                                      | The `issue` CLI subcommands                                        |
| `packages/pg-connector/docs/behavior/interfaces.md`, `docs/behavior/jira/{interfaces,invariants}.md`                               | The behavior docs the design must change first                     |
| `packages/pg-desk/internal/dependency/dependency.go`                                                                               | The pull-request dependency concept                                |
| `docs/superpowers/specs/2026-10-05-pg-desk-attention-evaluator-and-connector-refresh-cache-design.md`                              | The `DependencySource` registry and `pg-desk pr link add`          |
| `docs/superpowers/specs/2026-11-21-beads-connector-owns-change-detection-design.md`                                                | The (draft) move of beads change detection into the connector      |
| `claude-marketplace/pb/skills/drain-stuck/references/convert-to-dependency.md`, `beads-lifecycle/.../blocker-modeling.md`          | Where `bd dep add` is called directly today                        |

### 1.1 Facts re-verified, and corrections

| Claim in the originating description                                                                                      | Verdict                                                                                                                                                                                                                                  |
| ------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Beads backends and one Jira implementation                                                                                | Holds: `cmd/pg-connector-issue-beads` and `cmd/pg-connector-issue-jira`.                                                                                                                                                                 |
| `issue deps <id> [--full]` returns the recursive blocked-by set; beads walks `bd dep list --direction down --type blocks` | Holds (`beads/internal/backend.go`, `Deps`: breadth-first, cycle-safe, root excluded).                                                                                                                                                   |
| Jira has no dependency concept, checks the issue exists, answers empty                                                    | Holds in behavior, with a change in shape: Jira is now a daemon plus a thin client. `deps` is a metered pass-through read in `ForwardedOps` (`jira/interfaces.md`, `INV-JIRA-FRESH-2`) and answers an existence check then an empty set. |
| `issue show` carries a one-level dependency list with types and a separate parent field                                   | Holds (`Issue.Deps []IssueDependency{ID,Type}`, `Issue.Parent`). Beads fills `Deps` from bd's `dependencies` array, so parent-child edges appear in it too.                                                                              |
| `issue create` takes `--parent` and `--metadata`, no dependency                                                           | Holds (`IssueInput` has `Metadata` and `Parent`, no deps).                                                                                                                                                                               |
| `issue children` is optional, "only some backends advertise" it                                                           | **Changed.** Both backends now implement `issue.ChildrenLister` (Jira via a `parent = KEY` JQL search). The op is still optional in the interface and the wire contract; no shipped backend lacks it today.                              |
| Nothing writes a dependency; `issue update` can clear a deferral and cannot set one                                       | Holds. `IssueUpdateFields.ClearDefer` maps to `bd update --defer=`; there is no field that sets a deferral.                                                                                                                              |
| The deployment's escalation-triager prompt uses `bd dep add` because of the gap                                           | Not checkable here: the prompt is deployment-side, outside this public repository. In-repo, the drain-stuck and blocker-modeling skill references call `bd dep add` directly, which confirms the pattern.                                |
| pg-desk's `DependencySource` registry, written with `pg-desk pr link add --relation depends_on`                           | Holds (`packages/pg-desk/internal/dependency/dependency.go`: sources `stack` and `external`; PR-to-PR; lives in pg-desk's store).                                                                                                        |

Additional facts found, not in the description:

- The Jira daemon performs five writes directly against the origin tool (`WriteOps`: create,
  comment, transition, update, close) and forwards the rest. A new Jira write is therefore a sixth
  direct write with its own cache-invalidation notice, not only a new handler.
- The Jira change classifier already emits `deps_changed` (field `deps`, the sorted direct edge
  set), but the Jira detail fetcher emits no edges because the origin tool exposes no dependency
  concept (`detail/fetcher.go`). The kind is wired and idle.
- `IssueSchemaVersion` is 12. Adding an optional op bumped it before (`children`, 8 to 9).
- Nothing in the Jira backend refers to issue links; the origin tool wrapper is a separate program
  outside this repository, so what it can do with links is NOT verified here.

## 2. Where this sits

```mermaid
flowchart LR
  subgraph Callers
    T[Triager / drain tooling]
    D[pg-desk]
  end
  T -- "issue dep add/remove, create --dep, deps" --> U[pg-connector umbrella]
  D -- "show, list, changes, deps" --> U
  U --> B[issue-beads]
  U --> J[issue-jira]
  B --> BD[(bd)]
  J --> JT[(Jira origin tool)]
  D -. "PR to PR links, own store" .- P[(pg-desk store)]
```

The connector capability is issue-to-issue inside one backend. pg-desk's PR dependency concept
stays in pg-desk (section 12).

## 3. The model (point 1)

**Edge.** A dependency is `{from, to, type}`: issue `from` depends on issue `to`, with a type.
"Blocked-by" is the reading direction of `from` toward `to`; the inverse reading ("blocking") is the
same edge seen from `to`. Both ends MUST belong to the same backend and tracker; a cross-backend edge
is refused with `invalid_argument` (no shared identity space, and the write would be unreadable from
one side).

**Types are backend-native, with one reserved portable name.** Compared options:

| Option                                         | Pros                                                             | Cons                                                                 |
| ---------------------------------------------- | ---------------------------------------------------------------- | -------------------------------------------------------------------- |
| A. Closed cross-backend enum                   | Portable callers; one doc table                                  | Forces a lowest common denominator; Jira link types are per-instance |
| B. Fully backend-native names                  | Matches the state and priority precedent exactly                 | A caller cannot say "block this" without knowing the backend         |
| C. Backend-native names plus reserved `blocks` | Portable for the one meaning the existing read already hardcodes | Slightly more contract text                                          |

Recommendation: **C**. The existing `deps` read already hardcodes "blocks" as the one portable
meaning, and the triager need is exactly "this request blocks that bead". Each backend MUST map
`blocks` to its blocking type if it supports blocking at all, and declares every other type it
accepts verbatim.

**Capability declaration.** `capabilities.vocabulary.dependency_types` is a list of the type names
the backend accepts on write and filters on read. Its absence means "no dependency write". Beads
declares bd's own writable vocabulary: `blocks`, `related`, `discovered-from`, `supersedes`,
`tracks`, `until`, `caused-by`, `validates` (the list in the existing `Deps` comment; the
implementation MUST read the live list from bd rather than copy this one). `parent-child` is
excluded from the list (section 7).

**Invariants** (to be written into the behavior docs, with ids chosen there):

- A write MUST name a type that the backend declares, else `invalid_argument` naming the accepted
  types.
- `dep_add` is idempotent: adding an edge that exists with the same type succeeds and reports
  `changed: false`. `dep_remove` of an absent edge succeeds with `changed: false` (not `not_found`),
  so a retried call is safe. An unknown endpoint is `not_found`.
- A self-edge is `invalid_argument`. A cycle is refused only if the tracker refuses it; the
  connector does not run its own cycle check (bd already does for blocking edges; the read side stays
  cycle-safe regardless).

## 4. The operations (point 2)

### 4.1 Writes

| Op           | Args             | Result                    | Notes                                                                                   |
| ------------ | ---------------- | ------------------------- | --------------------------------------------------------------------------------------- |
| `dep_add`    | `{id, to, type}` | `{id, to, type, changed}` | `id` depends on `to`. Targeted (id-keyed) like `update`.                                |
| `dep_remove` | `{id, to, type}` | `{id, to, type, changed}` | `type` is REQUIRED so a removal never drops a different relation between the same pair. |

CLI: `pg-connector issue dep add <id> --blocked-by <to> [--type T]` and
`pg-connector issue dep remove <id> --blocked-by <to> [--type T]`, with `--type` defaulting to
`blocks`. A non-blocking type is spelled `--type related --to <id>`; the final flag set is the
implementation's call, the contract is the wire args above.

Two options for the write's home:

| Option                                    | Pros                                                             | Cons                                                                                                                                     |
| ----------------------------------------- | ---------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------- |
| A. New ops `dep_add` / `dep_remove`       | Separate capability gating (absent = refused); clean idempotence | Two more ops, a schema version bump                                                                                                      |
| B. `add_deps` / `remove_deps` on `update` | Atomic with other field writes; no new op                        | `update` is unconditionally supported today, so refusal needs a per-field special case, which is the silent-drop shape section 5 forbids |

Recommendation: **A**.

### 4.2 Typed dependencies on create

`IssueInput` gains `Deps []IssueDependency` (each `{id, type}`: the new issue depends on `id`).
CLI: `issue create --dep TYPE:ID`, repeatable (the same spelling bd uses for its own create).
Refusal rule: a backend that does not declare `dependency_types` MUST refuse a create that carries
any dep, before creating anything. Atomicity is the backend's property and MUST be stated per
backend: beads creates with its own atomic create; a backend that links after creating (Jira) MAY
fail between the two steps, and then MUST return the created id in the error detail with the failed
edges named, never report plain success.

### 4.3 Reads

The existing `deps {id, full}` keeps its defaults, so every current caller is unaffected. It gains:

- `type` (repeatable; default `blocks`): which edge types to follow. A type not in
  `dependency_types` (read vocabulary) is `invalid_argument`.
- `direction` (`blocked-by`, the default and today's behavior, or `blocking`): `blocking` answers
  the issues that depend on the given one. For beads this is `bd dep list --direction up`.
- `depth` (`all`, the default and today's behavior, or `1`).
- An additive result field `edges: [{from, to, type}]`, always populated for the edges walked, so a
  caller can see the type of each hop. `ids` and `entities` keep their meaning.

`show` keeps its one-level `deps` (all types, including parent-child). No new read op.

## 5. Backends without dependencies (point 3)

A backend that does not declare `dependency_types` does not register `dep_add` or `dep_remove`, the
same mechanism as `children` (an optional provider interface asserted in `NewDispatchTable`). The
op is absent from `capabilities.ops` and a call answers the existing `unknown_op` code. No new error
code is added. A create carrying deps is refused as in section 4.2.

The read convention (an empty set for a backend with no dependencies) does not carry over to
writes, because a dropped edge looks like success to the caller. The read stays as it is for
compatibility, with one documented hazard: an empty read from a backend that does not declare
`dependency_types` means "unsupported", not "none". A caller that must tell them apart MUST check the
capability first.

**Open point in the id-keyed resolution.** The umbrella tries backends in order and skips one that
answers `unknown_op`; the aggregate answer is `not_found` if any backend said so, else `unknown_op`.
For a Jira key written to a deployment with Jira first, Jira answers `unknown_op` (op absent, id
never checked) and beads answers `not_found`, so the aggregate would read `not_found`, which
misdescribes the refusal. Options:

| Option                                                                                                 | Pros                                      | Cons                                                            |
| ------------------------------------------------------------------------------------------------------ | ----------------------------------------- | --------------------------------------------------------------- |
| A. For dep writes, `unknown_op` from any backend wins                                                  | Explicit refusal, one rule, no id probing | A truly unknown id on a mixed deployment reads as unsupported   |
| B. Unsupported backends still register the op, check the id, answer `unknown_op` only for ids they own | Exact error                               | Contradicts "does not advertise"; capabilities lie about the op |
| C. Keep the current aggregate                                                                          | No umbrella change                        | Misleading error                                                |

Recommendation: **A**, with the refusal message naming which backends lack the op.

## 6. Jira (point 4)

Jira issue links are typed, directed relations between two issues, so they map onto the model.
Jira link types are named per instance (the defaults include Blocks, Relates, Duplicate, Cloners),
each with an outward and an inward name.

- `dependency_types` for Jira MUST be discovered from the instance's link types, not hardcoded.
  Reserved `blocks` maps to the instance's blocking link type, outward direction ("A blocks B"
  means B depends on A, so `dep_add {id: B, to: A, type: blocks}` creates the link with A outward).
- Other link types are exposed under their link-type name verbatim.
- The write is a sixth direct write in the Jira client (section 1.1). It MUST send the same
  `write_begin` and `invalidate` notices as the other writes, for BOTH endpoints, because each
  issue's cached detail changes.
- Reads need the issue's link list; the detail group would carry edges, which activates the existing
  `deps_changed` classification (section 8).

**Blocker, not verified here:** the Jira backend calls an external origin tool wrapper that is not
in this repository, and nothing in the backend refers to links. Whether the wrapper can read and
write links is unknown. Jira support is therefore deferred to a later phase that starts by
establishing that (section 11). Until it lands, Jira refuses dependency writes per section 5.

## 7. The parent field (point 5)

Options:

| Option                                                      | Pros                                      | Cons                                                                                                                                               |
| ----------------------------------------------------------- | ----------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------- |
| A. Fold `parent` into the model as the type `parent-child`  | One model                                 | Parent is single-valued and hierarchical; `dep_add` would need to enforce cardinality and reparent semantics; Jira's parent is a field, not a link |
| B. Keep `parent` separate, still visible as an edge on read | No behavior change; matches both backends | Two ways to see one relation on read                                                                                                               |

Recommendation: **B**. `parent-child` is NOT in `dependency_types`; `dep_add` with that type is
`invalid_argument` pointing to `create --parent`. `show.deps` keeps listing the parent-child edge
for beads. Moving an existing issue to a new parent has no op today; it is a separate, small bead
(`update` field `parent`), not part of this design.

## 8. The change feed (point 6)

Dependency edges already sit in an issue's change detail: the Jira classifier emits `deps_changed`
with field `deps` holding the sorted set of direct edges (`{id, type}`), and today it is idle
because the detail carries no edges. Recommendation:

- **No new change kind.** `deps_changed` is the report for a typed edge added or removed on the
  issue, for every backend. Its payload is already typed, because it reuses `IssueDependency`.
- The direct-edge set is symmetric across a write: `dep_add {id, to}` changes `id`'s edge set (it
  depends on `to`); `to`'s own `deps` is unchanged, since `to` does not depend on `id`. A
  reverse-direction view (`blocking`) is a read, not a feed field, so `to`'s feed does not report a
  new dependent. A consumer that must react to "something now depends on me" polls `deps
--direction blocking`. This is stated in the behavior docs so nobody expects a second event.
- Beads today is diffed by pg-desk from list fingerprints, so a change in `show.deps` surfaces only
  if the list entity carries `deps`. The draft design that moves beads change detection into the
  connector (2026-11-21) would compute `deps_changed` the same way. Implementation MUST check that
  the beads list entity carries the edges, and if not, the connector-owned feed is where it is added,
  not a second mechanism here.
- Writes through the connector MUST invalidate any cache of the affected issue, as the other Jira
  writes do (section 6).

## 9. Setting a deferral time (point 7)

Not a dependency matter, and it needs none of the model. Recommendation: **its own bead**, not part
of this capability. It adds one optional field to `IssueUpdateFields` (a defer-until time, beside
`ClearDefer`), mapped for beads to `bd update --defer=<time>` and refused by a backend with no
deferral notion (the same refusal rule as section 5, applied to a field). Bundling it would delay a
small, independent, already-needed write behind a design the operator has not yet approved.

## 10. Who would use it (point 8)

- **Triager and drain tooling.** Today the in-repo skills call `bd dep add` directly
  (`convert-to-dependency.md`, `blocker-modeling.md`), and the deployment's triager prompt does too.
  After the beads half lands, they MAY call `pg-connector issue dep add` instead. The gain is one
  interface that also reaches Jira and records the change through the connector's cache and
  change-feed paths; the cost is that `bd dep add` already works, so migration is optional and low
  priority. No caller is required to migrate, and the support-request design keeps using bd.
- **The connector option of hand-to-human.** This design assumes that means labelling an issue for a
  person, which `update --add-label` already does, so it needs no dependency op. If it means
  something else (for example a typed edge to a question issue), the existing pattern is a `blocks`
  edge from the work to a human-labelled question, which this capability covers. The operator MUST
  confirm the meaning (Open decision 5).

## 11. Delivery and scope

```mermaid
flowchart TD
  A[Approve design] --> B[Behavior docs change first]
  B --> C[Phase 1: beads dep_add / dep_remove / create --dep / deps filters]
  C --> D{Origin tool can read and write Jira links?}
  D -- yes --> E[Phase 2: Jira links + deps_changed edges]
  D -- no --> F[Jira stays refused]
  C --> G[Optional: callers migrate off bd dep add]
```

- **Phase 0, docs.** Per this repository's rule, `packages/pg-connector/docs/behavior/interfaces.md`
  (the issue op table, the telemetry note), `docs/behavior/jira/interfaces.md` and `invariants.md`,
  and the glossary change before code. `IssueSchemaVersion` bumps 12 to 13 (new optional ops and
  the additive `edges` and create `deps` fields), with the per-op telemetry the other issue ops carry.
- **Phase 1, beads.** The partial solution the operator accepted: the write ops, create deps, and
  the read filters for beads, with every other backend refusing.
- **Phase 2, Jira.** Gated on the question in section 6.
- **Tests.** Per this repository's rules, the beads write and read behavior is deterministic CLI
  behavior and MUST be tested against the real `bd` in a hermetic fixture (an integration-tier test,
  not a unit-gate test, where it needs a real `bd`); the unsupported-backend refusal and the
  `unknown_op` aggregate rule are unit-testable with fakes.

Out of scope: any implementation; changing the support-request design; the deferral write (own
bead); reparenting (own bead); cross-backend edges.

## 12. Relation to pg-desk's pull-request dependencies

pg-desk's `DependencySource` registry answers "which pull requests does this one wait for?" from
two sources: `stack` (derived from base and head branches) and `external` (recorded with
`pg-desk pr link add <id> pr:<id> --relation depends_on`). It lives in pg-desk's own store and
relates pull requests, possibly across repositories. This design is a different concept: issues in
one tracker, stored in the tracker, written through the connector. They MUST stay separate: a PR is
not an issue, and the PR relation has no tracker to own it. The attention-evaluator design already
leaves open whether bead dependencies should be a third `DependencySource`; that, if wanted, is a
read adapter over `deps` and is a later pg-desk decision, not part of this capability.

## 13. Decisions

The operator approved the design and chose the recommended option for each decision (Phillip,
2026-12-14, verbatim: "D6: yes to all.").

1. **Model and ops** (sections 3 to 5): decided. Reserved portable `blocks` plus backend-native
   types, separate `dep_add` / `dep_remove` ops, refusal by absence with `unknown_op` winning the
   aggregate.
2. **Phasing:** decided. Beads first; Jira is deferred until the origin tool's link support is
   established (gated on that support).
3. **Parent:** decided. It stays outside the dependency write model.
4. **Deferral write:** decided. It is its own bead, not part of this capability.
5. **Hand-to-human:** decided. It stays label-based (section 10).
