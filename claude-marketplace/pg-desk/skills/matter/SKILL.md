---
name: matter
description: Use when a matter (`matter:<n>`) is named anywhere, by the operator or in a brief, including as the scope or argument of a skill or command (for example `/drain-beads matter:17`), and when you need context beyond the PR, ticket, bead or thread you are working on that its own links and references do not supply. Finds the pg-desk matter that holds the work (open or closed), reads it as an index of notes on its links, translates a matter used as a scope into the command's own arguments, links new PRs, tickets, threads and beads to it as the work produces them, and offers to create, reopen or close one. Do NOT use to change the linked items themselves.
---

# Working inside a pg-desk matter

A matter is `pg-desk`'s record of one piece of work: a title, a description, tags, external refs
and typed links to the items of the work. `pg-desk matter show` returns an index of them: one line
on each link or ref the matter holds, so you open only the items the task needs. When you look a
matter up only for context and none fits, carry on without one; a matter named as a scope is never
skipped (Rule 6). The lookups by title, tag or item in Rule 1 are for a session that has already
loaded this skill; the rule that loads it fires on a named `matter:<n>`.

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

| Exit | Meaning                                                                                                                                                 | What to do                                                                                                                                                  |
| ---- | ------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `0`  | Done. `already_present` in `changes[]` is success, not an error. An empty `list` is `0`.                                                                | Carry on.                                                                                                                                                   |
| `2`  | Usage: a bad ref, tag, title or flag, or a PR outside the primary repository.                                                                           | Fix the call from the stderr line; never retry it unchanged.                                                                                                |
| `4`  | Not found: no such matter, a remove of a link, tag or ref that is not there, or a `--clear-note` with no note to clear.                                 | For a missing matter, find it with `pg-desk matter list --status all --json`. For a remove or a clear, there is nothing to do.                              |
| `11` | Conflict: the matter is closed (except a note-only call), a parent cycle or closed parent, or a remove of a bead that joined only through its metadata. | A closed matter: attended, offer to reopen it; unattended, report it. Otherwise follow the stderr line.                                                     |
| `9`  | Busy: another writer held the matter lock; nothing was written.                                                                                         | Retry the same call once. If it is `9` again, stop and report it.                                                                                           |
| `7`  | Config: no actor for `create`, `close` or a `--note`, or (any verb) the configuration cannot be loaded; the stderr line says which.                     | No actor: attended, ask the operator for the actor and pass `--actor`; unattended, report it. Config not loadable: report it and carry on without a matter. |
| `3`  | The store cannot be opened (for `show`, `list`, `history` and `export`, also a store that does not exist yet).                                          | Report it and carry on without a matter.                                                                                                                    |
| `1`  | Unexpected: not a branchable outcome.                                                                                                                   | Report the stderr line; do not retry.                                                                                                                       |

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
- **For context, going up from an item**: first follow the item's own links and references. When
  they do not supply what the task needs, read the `matter list --member <type>:<id> --json` rows
  (title, tags, member count) and read the index (Rule 2) of each matter whose title or tags bear on
  the task; every one of them counts as context.
- **Several fit**: this applies only when the operator meant one matter, as a scope (Rule 6) or a
  write. Attended, ask which one. Unattended, pick none and report the candidates. For a context
  lookup, read every matter that bears on the task instead.
- **A closed match**: offer "reopen `matter:<n>` "<title>"?" before you propose a new matter. On a
  yes, run `pg-desk matter reopen <n> --json`.
- **None fits**: Rule 3.

## Rule 2: Read it as an index

Run `pg-desk matter show <n> --json`. Read the matter's `description` and each row of `members[]`
(direct ones with `via` null, reached ones with the `via` link that reached them) and
`external_refs`. A row carries a `note` and a `note_source`: `matter` for a note written on the
matter's own link (`note_by` and `note_at` say who and when), `item` for the item's own first line
used as a fallback. `related_items[]` are context, not members.

- Open an item (its typed show, `bd show`, the ticket, the thread) only when its note, else its
  title and fallback line, bears on the task. A written `matter` note is stronger evidence than an
  `item` fallback.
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
- **A bead filed for the matter** joins through its own metadata. Write the bare id `<n>` (not
  `017`, not `#17`):

  ```bash
  bd create --title "<title>" --metadata '{"source_type":"matter","source_id":"<n>"}'
  ```

  For an existing bead:

  ```bash
  bd update <id> --set-metadata source_type=matter --set-metadata source_id=<n>
  ```

  The bead appears in the matter after `pg-desk` next gathers it, or at once after
  `pg-desk issue refresh <id>`. A bead joins through its metadata, the matter's link, or both.
  `matter remove` drops the matter's link (and its note); changing the metadata drops the bead's
  side; the bead leaves the matter only when neither is left (`matter remove` of a bead that holds
  only the metadata side exits `11`). To note a bead that already points at the matter, `matter add`
  it: that writes the matter's side, and you keep its metadata.

- **An external ref** (a design document, a branch): `--add-ref <url>[=<label>]` on `create` or
  `update`. The value is split at its last `=` when the text before it is a URL, so a URL that
  itself contains `=` and has no label ends with a trailing `=`:
  `--add-ref 'https://example.com/q?a=b='`. Remove one with `--remove-ref <url>`.
- **Another matter**: `pg-desk matter relate <n> <m> --json` for related work (each matter holds
  its own related link, so `relate` writes only `<n>`'s side, and `unrelate <n> <m>` removes only `<n>`'s link, exiting `4` with a remedy when only `<m>` holds one), or
  `pg-desk matter update <n> --parent <m> --json` (`--no-parent` to clear) for a sub-matter.
- **Notes**: a note lives on the matter's own link or ref, one line of 1 to 120 characters (it MUST NOT start with `~`) saying
  when to open the item. When you link an item you SHOULD add one: `--note <text>` on the call that
  adds the link (`add <n> <ref> --note <text> --actor <session-id> --json`, likewise `relate`, and
  `update` with exactly one `--add-ref` or one `--parent`), or on a later call whose link is already
  there (it answers `already_present` for the link). Every note write passes `--actor <session-id>`, where `<session-id>` is `$CLAUDE_SESSION_ID`, the same value for every note you write in the session.
  `--clear-note` removes a note. You MAY add a note where none exists and MAY reword one whose
  `note_by` is your own session id. You MAY replace any other note only to correct a fact you
  verified this session (a state, a date, a superseded decision); attended, you MAY reword a note
  the operator asks you to; unattended, you MUST NOT reword a note written by another actor
  otherwise. A note goes with its link: removing the link removes the note.
- **A closed matter** refuses every write but `reopen` with `11`, even when the link is already
  there, with one exception: a call with `--note` or `--clear-note` that changes nothing but the
  note (its link or ref is already present) works on a closed matter. Attended, offer to reopen it
  first for any other write; unattended, report it.
- **Which links to add without asking**: a link backed by an explicit reference (the operator named
  the item, or the item's own text names the matter or a member) MAY be added without asking. A link
  found by similarity alone MUST NOT be added silently: attended, ask first; unattended, list it in
  the report and do not add it.

## Rule 5: Closing

Offer `pg-desk matter close <n> --reason "<why>" --json` when the operator says the work is done.
Never close a matter because of its members' state alone (every PR merged, every ticket done).
Unattended, close it only when the brief says to. There is no delete: a matter made in error is
closed with a reason.

## Rule 6: A matter as a scope

When a matter is the scope or argument of a skill or command (`/drain-beads matter:17`), translate
it into that command's own arguments, so the command itself is unchanged.

- Take the matter's members (Rule 2) of the kind the command works on: beads for a bead command,
  PRs for a PR command, each kind for a command that takes several. Direct and reached members both
  count; child matters count only when the operator says so. A bead is a member whose `backend` is
  the configured agent tracker's.
- A command that takes one id per run on its id-targeted path (`/drain-beads`,
  `/unblock-human-beads`) runs that path once per translated id, in the command's own order. This is
  the path a named bead id takes today.
- A looping command translates once, at the start; a bead filed for the matter mid-run is picked up
  by the next run.
- An orchestrator MUST NOT put `matter:<n>` in the brief of a worker it dispatches for one item; it
  passes the item. Otherwise this skill fires in every worker.
- A command with no item or scope argument takes the matter as context only.
- A scope that cannot be resolved (exit `3`, `4` or `7`, no member of the needed kind, or several
  matters fit in an unattended run) MUST be reported, and the command MUST NOT run unscoped. "Carry
  on without a matter" applies only to context lookups, never to a scope.
- A closed matter still scopes reads; writes follow Rule 4's closed-matter line.
- A command that works every member of its kind opens each one it works; Rule 2's SHOULD governs
  only reading for context.
