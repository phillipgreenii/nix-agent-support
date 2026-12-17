---
name: matter
description: Use when the operator refers to a piece of work in any words, whether a matter (`matter:<n>`), a PR, a ticket, a bead, a thread, or an idea or problem the operator describes ("the retry thing"), and, in an unattended run, when the brief names a matter (`matter:<n>`). Finds the pg-desk matter that holds the work (open or closed), reads its members as the scope of the work, links new PRs, tickets, threads and beads to it as the work produces them, and offers to create, reopen or close one. Do NOT use in an unattended run whose brief names no matter, or to change the linked items themselves.
---

# Working inside a pg-desk matter

A matter is `pg-desk`'s record of one piece of work: a title, a description, tags, external refs
and typed links to the items of the work. `pg-desk matter show` returns the whole scope, so you do
not have to guess which kinds of item to check. If no matter fits, carry on without one.

**Attended** means a session with the operator. **Unattended** means no operator is there to answer
(a `claude -p` run, a background worker, a dispatched brief).

## Calling the verbs

- Pass `--json` to every verb and read its document.
- A matter is `17` or `matter:17`. Never write `#17` or `017` (both exit 2).
- An item is `<type>:<id>`, spelled as `matter show` prints a member's `type` and `id` (for example
  `pr:123`, `pr:acme/api#123`, `issue:ABC-9`, `thread:C1/1.5`). Use no other types than the ones
  `matter show` returns.
- A write (`create`, `update`, `add`, `remove`, `relate`, `unrelate`, `close`, `reopen`) answers
  with the matter after the write plus `changes[]`, one `{ref, result}` per thing you named,
  `result` being `added`, `already_present`, `removed` or `updated`. Read `changes[]` from that
  answer; do not re-run `show` to learn what happened.
- Branch on the exit code. The stderr line of every non-zero exit names the problem and the fix.

| Exit | Meaning                                                                                                                  | What to do                                                                                                                                                  |
| ---- | ------------------------------------------------------------------------------------------------------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `0`  | Done. `already_present` in `changes[]` is success, not an error. An empty `list` is `0`.                                 | Carry on.                                                                                                                                                   |
| `2`  | Usage: a bad ref, tag, title or flag, or a PR outside the primary repository.                                            | Fix the call from the stderr line; never retry it unchanged.                                                                                                |
| `4`  | Not found: no such matter, or a remove of a link, tag or ref that is not there.                                          | For a missing matter, find it with `pg-desk matter list --status all --json`. For a remove, there is nothing to do.                                         |
| `11` | Conflict: the matter is closed, a parent cycle or closed parent, or a remove of a bead that joined through its metadata. | A closed matter: attended, offer to reopen it; unattended, report it. Otherwise follow the stderr line.                                                     |
| `9`  | Busy: another writer held the matter lock; nothing was written.                                                          | Retry the same call once. If it is `9` again, stop and report it.                                                                                           |
| `7`  | Config: no actor for `create` or `close`, or (any verb) the configuration cannot be loaded; the stderr line says which.  | No actor: attended, ask the operator for the actor and pass `--actor`; unattended, report it. Config not loadable: report it and carry on without a matter. |
| `3`  | The store cannot be opened (for `show`, `list`, `history` and `export`, also a store that does not exist yet).           | Report it and carry on without a matter.                                                                                                                    |
| `1`  | Unexpected: not a branchable outcome.                                                                                    | Report the stderr line; do not retry.                                                                                                                       |

## Rule 1: Resolve what the operator named to a matter

- **By id**: read it (Rule 2).
- **By item** (a PR, a ticket, a bead, a thread): `pg-desk matter list --member <type>:<id> --json`.
  With `--member` the list covers every status, open and closed, and finds a matter that holds the
  item directly or reaches it. The item need not be stored, and a PR of any configured repository
  is accepted here.
- **By tag**: `pg-desk matter list --tag <tag> --json` (open only; add `--status all` to include
  closed ones).
- **By title or description** ("the retry thing"): `pg-desk matter list --status all --json` and
  match the titles.
- **Several fit**: attended, ask which one. Unattended, pick none and report the candidates.
- **A closed match**: offer "reopen `matter:<n>` "<title>"?" before you propose a new matter. On a
  yes, run `pg-desk matter reopen <n> --json`.
- **None fits**: Rule 3.

## Rule 2: Read it and treat it as the scope

Run `pg-desk matter show <n> --json`. Its `members[]` (direct ones with `via` null, reached ones
with the `via` link that reached them), `external_refs` and `description` are the scope of the
conversation. `related_items[]` are context, not members.

- `parent`, `children[]` and `related[]` are not expanded. Read a child or related matter with its
  own `matter show` only when the work touches it.
- A member with `known` false is not stored yet: mention it and offer the `remedy` from
  `not_stored[]` (a `pg-desk <type> refresh <id>`). The read still exits `0`.
- A member flagged `truncated` is a hub (an epic, a digest thread): it contributed no reached
  members by that relation.

## Rule 3: Nothing fits

- **Attended**: propose a title (one line, at most 200 characters), tags (lowercase letters, digits
  and `-`), a parent if one fits, and only the links backed by an explicit reference. Create it once
  the operator agrees:

  ```bash
  pg-desk matter create --title "<title>" --add-tag <tag> --add <type>:<id> --json
  ```

  `--parent <n>`, `--description <text>` and `--add-ref <url>[=<label>]` are also accepted, and
  the list flags repeat.

- **Unattended**: never create a matter. Report the gap: what the brief named and that no matter
  holds it.

## Rule 4: Link items as the work produces them

- **A PR, ticket or thread** of the matter: `pg-desk matter add <n> <type>:<id> ... --json`. Adding
  one that is already there answers `already_present` and exits `0`.
- **A PR outside the primary repository** cannot be a link (exit `2`). Record it as an external ref
  instead: `pg-desk matter update <n> --add-ref <url> --json`.
- **A bead filed for the matter** joins through its own metadata. Do NOT also `matter add` it. Write
  the bare id `<n>` (not `017`, not `#17`):

  ```bash
  bd create --title "<title>" --metadata '{"source_type":"matter","source_id":"<n>"}'
  ```

  For an existing bead:

  ```bash
  bd update <id> --set-metadata source_type=matter --set-metadata source_id=<n>
  ```

  The bead appears in the matter after `pg-desk` next gathers it, or at once after
  `pg-desk issue refresh <id>`. To take it out, change its metadata; `matter remove` of it exits
  `11`.

- **An external ref** (a design document, a branch): `--add-ref <url>[=<label>]` on `create` or
  `update`. The value is split at its last `=` when the text before it is a URL, so a URL that
  itself contains `=` and has no label ends with a trailing `=`:
  `--add-ref 'https://example.com/q?a=b='`. Remove one with `--remove-ref <url>`.
- **Another matter**: `pg-desk matter relate <n> <m> --json` for related work, or
  `pg-desk matter update <n> --parent <m> --json` (`--no-parent` to clear) for a sub-matter.
- **A closed matter** refuses every write but `reopen` with `11`, even when the link is already
  there. Attended, offer to reopen it first; unattended, report it.
- **Which links to add without asking**: a link backed by an explicit reference (the operator named
  the item, or the item's own text names the matter or a member) MAY be added without asking. A link
  found by similarity alone MUST NOT be added silently: attended, ask first; unattended, list it in
  the report and do not add it.

## Rule 5: Closing

Offer `pg-desk matter close <n> --reason "<why>" --json` when the operator says the work is done.
Never close a matter because of its members' state alone (every PR merged, every ticket done).
Unattended, close it only when the brief says to. There is no delete: a matter made in error is
closed with a reason.
