# A matter is a pg-desk-owned entity whose links live in its own facts

**Status**: Accepted (design approved by the operator 2026-12-16); the stored-once related rule is amended by 0140
**Date**: 2026-12-16
**Deciders**: Phillip Green II

## Context

The operator works on things (an idea, a problem, an improvement, a task) that spread over pull
requests, tracker issues, agent-tracker issues (beads) and chat threads. To have an agent look at
one of them, the operator lists the kinds to check, and sometimes forgets one. The operator ruled
that a **matter** is the record of one such thing and the primary object they will refer to
(2026-11-18: "matters are going to be the primary thing i work with ... the other types should be
linked as appropriate"), that it stays small (2026-12-15: "a matter only needs to be a simple
object with a title and some metadata. the deeper details and content will come from linked
references"), and that agents should follow its links and add links without being told
("i should be able to refer to a matter and the agents will know implicitly to follow likes and
to create links when appropriate").

`pg-desk` stores `pr`, `issue` and `thread` entities in one `entity` table, with links as `xref`
rows. A row's origin is `derived:<extractor>` (owned by the gather pipeline and replaced as a set
per entity) or `external:<actor>` (written by `pg-desk <type> link add`). Every entity in the store
today comes from an outside system through `pg-connector`, so the store can be moved aside and
rebuilt from those systems: a documented recovery step. A matter is the first data whose only
home is the store.

Three questions needed an answer: where a matter lives, how its links are stored, and how it
survives a store move-aside.

## Decision

1. **A matter is a fourth entity type in the `pg-desk` store**, owned by `pg-desk`: only the
   `pg-desk matter` verbs and `pg-desk matter import` create or change one, and nothing an outside
   system or a linked item does can create, close or rename it. Nothing gathers or hydrates a
   matter, so every path that walks all entity types skips it by default.
2. **A matter's links are stored in its own facts** as typed entries: `includes` (a PR in the
   primary repository, an issue or a thread), `parent` (one matter, for a hierarchy) and
   `related` (another matter, stored once). Each matter write projects them, in the same
   transaction, into `xref` rows of origin `derived:matter`. The facts are the record; the rows
   exist for reverse lookups (children, the matters an item belongs to). The generic link verbs
   refuse a `matter:` end, so each link has one record. An agent-tracker issue whose metadata
   names the matter (`source_type` `matter`) joins it through the existing `source` extractor.
3. **Matters survive a store move-aside by export and import**, not a journal: `pg-desk matter
export` writes every matter as byte-stable JSON lines, and `pg-desk matter import` restores
   them with their ids, all or nothing. Export is manual (operator ruling 2026-12-15: "they should
   be exportable/importable").
4. **An always-on agent rule and a matter skill** make an agent resolve a referenced piece of work
   to its matter, read it, and add links backed by explicit references.

The full behavior, including the read's one-step reach and hub cap, the exit codes and the
tests, is in the design `docs/superpowers/specs/2026-11-18-pg-desk-matter-design.md` and, once
written, in `docs/behavior/pg-desk/matter.md`, which wins on disagreement.

## Alternatives considered

- **Hand-written `external:<actor>` link rows** (the design's draft 2). The links would live
  outside the matter row, so an export would have to join them in, the generic link verbs would
  need reserved relations to keep a second record from appearing, and link changes would need
  their own change-record kinds. Offered "links stored in the matter's own facts" (A) against
  these hand-written rows (B), the operator answered on 2026-12-15: "A looks good. description
  can be kept."
- **A `pg-connector` backend holding matters.** A matter would survive a move-aside by
  construction, and ADR 0090 allows a stateful connector. But a matter and its links would sit in
  two stores, a local record would travel through a change feed built for remote systems, and the
  operator prefers core (2026-11-18: "i still feel that it remains core, it should be very
  simple"). The matter verbs would not change if this were done later.
- **Separate `matter` and `matter_link` tables.** The cleanest record, but the verbs, the view and
  the change records would be built a second time for one type, and reads would join two link
  tables.
- **A journal file written on every matter write.** Automatic, but a second write path to keep
  consistent; the operator chose export and import.

## Consequences

- The store's matters are no longer rebuildable from outside systems. The move-aside runbook gains
  "export matters first, import them into the new store before agents resume" (a matter created
  first would take id 1 and make the import conflict), and a store too damaged to read loses
  matters written since the last export. Export records its time, so `status` and `doctor` can
  say how many matters changed since.
- About thirty code paths that walk every entity need the `matter` exclusion; it sits in the
  store's listing helpers so a later walk inherits it, and two link-record paths filter by link
  end.
- The store gains a matter write primitive (id allocation, explicit version for import, derived
  rows and the change record in one transaction) and a single lock for all matter writes.
- A matter's history is coarse (version, kind, time) because `change_log` stores no actor and no
  facts.
- A PR in a non-primary configured repository can be a member only once link rows can cross
  repositories; until then it is an external ref, though the read still reaches such PRs through
  linked issues.
- Planning periods (day, week, sprint) and the daily focus will select matters in a later phase
  (operator, 2026-12-16: "the dailying planning and focus flow and tracking will use matters, but
  that is out of scope of this session"). That phase carries the decision superseding the
  affected parts of ADR 0087 and the planning-horizons touch-point rewrite; this ADR changes
  nothing in the focus flow.
- Search over gathered entities and matters, and a find-or-create verb, are wanted and come next
  (operator, 2026-12-15: "search is still wanted, but is out of scope of this work").

## Related

- ADR 0077 (entity change flow), whose pipeline a matter stays out of.
- ADR 0081 (entity attention evaluated at read time), whose evaluator skips matters.
- ADR 0087 (the daily-focus rank), to be partly superseded when plans select matters.
- ADR 0090 (a connector may be stateful), the alternative not taken.
