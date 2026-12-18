# A matter is the universal work identifier, read as an index

**Status**: Accepted (design approved by the operator 2026-12-17; the seven planning rulings of the same day are recorded in the design). Amends [0138](0138-a-matter-is-a-pg-desk-owned-entity-whose-links-live-in-its-own-facts.md).
**Date**: 2026-12-17
**Deciders**: Phillip Green II (operator rulings recorded in the design spec `docs/superpowers/specs/2026-12-17-pg-desk-matter-index-design.md`, 2026-12-17)

The key words MUST, MUST NOT, SHOULD, SHOULD NOT and MAY in this record are to be read as in RFC 2119.

## Context

ADR 0138 made a matter a record the operator can name, with typed links in its own facts, and
`pg-desk matter show` returns every link in one read. That answers "what is in this matter", but
not "which of these should I open for the task in hand": a large matter's read floods an agent's
context, and nothing tells it which row matters. Separately, a skill or command that takes an item
or a scope does not know what `matter:<n>` means, and the operator does not want to change every
skill to teach it.

The operator ruled (2026-12-17) that a matter is how they track things, that skills should accept
a matter as the primary input without being changed, and that the matter should describe what it
links to so agents can disclose progressively. They also ruled that a matter tracks only direct
links, that each side of a link manages its own fields, and that a related link is held per side.

## Decision

1. **A matter is the operator's universal work identifier.** The rule MT-1 (always on) sends an
   agent to the `pg-desk:matter` skill whenever a matter is named, including as the scope or
   argument of another skill or command, and the skill translates it into that command's own
   arguments. No other skill changes. Going from an item to its matters is a SHOULD, taken only
   when the item's own links and references do not supply the context the task needs; it is never
   a MUST.
2. **A matter's read is an index.** Each row carries one line saying when to open it: the note
   written on the matter's own link or ref (`note`, `note_by`, `note_at` on the entries of the
   matter's `links[]` and `external_refs[]`), or, when the matter holds no note for the row, the
   first meaningful line of the item's own text, marked as such (`note_source` `matter` or `item`).
   A matter holds links and notes for direct connections only; a bead that points at the matter, a
   child, a reached member and a related item show the fallback.
3. **A link is managed by the side that holds it.** The entity side, the matter side or both may
   hold a link, and each manages its own fields. `add` writes the matter's side for a bead whose
   metadata already names the matter, so a note can be set. A `related` link is held per side:
   `relate n m` and `unrelate n m` write only `n`, a pair is related while either side holds a
   link, and each side's note describes the other matter in its own words. This amends ADR 0138's
   rule that the link is stored once, on the lower id; a link already stored there stays valid and
   nothing migrates.
4. **Notes are written by flags, not a verb.** `--note`, `--clear-note` and `--actor` go on `add`,
   `relate` and `update`, so a note is set only on a call that creates the link or whose link is
   already present, and the matter group keeps its thirteen verbs. A call that changes nothing but
   a note is accepted on a closed matter; anything else there stays refused. A note goes with its
   link, so no note outlives it.
5. **There is no downgrade once a note exists.** The facts decoder refuses unknown fields, so an
   older `pg-desk` cannot read a matter that carries a note.
6. **A general link contract is later work.** A shared contract for links across `pg-desk` and
   `pg-connector` is a separate design session; the note fields are named so it can adopt them.

## Alternatives considered

- **A list of notes keyed by target, in the facts** (the design's draft 3). It could hold a note
  for a row the matter does not link to (a bead that joins through its own metadata, a child), but
  it needed a rule for which targets may carry a note, a refusal per target kind, hidden notes
  with a count and a doctor line, a transaction that could rebuild the read, and a standalone
  verb, all to keep a second list in step with the links. The operator's rulings that a matter
  holds direct links only removed the reason for it.
- **A generated summary per link**, or **an index table in the matter's description.** Rejected
  for the cost of a scheduled model role, and for duplicating the links and drifting from them.
- **A prompt hook that injects the matter's index**, or **a `--matter` selector on every tool that
  picks work.** Rejected for now: a hook adds context to every prompt that names a reference, and
  a selector changes each tool; the always-on rule changes none. A selector stays open for a tool
  that picks work by script where no agent translates the scope.

## Consequences

- An agent given a matter, or an item that needs wider context, reads one index and opens only the
  rows its task needs; the operator or an agent writes the note where the link is made.
- `matter.md` and `show.md` carry the contract; the matter skill and MT-1 carry the behavior of
  agents; the cost is a few more optional fields on link and ref entries and the per-side related
  rule, which changes the import check that a related pair is stored once.
- After the first note is written an older `pg-desk` cannot read that matter. No supported
  downgrade exists, so this is accepted.
- MT-1 grows, and its byte ceiling in the agent-rules context budget grows with it.
