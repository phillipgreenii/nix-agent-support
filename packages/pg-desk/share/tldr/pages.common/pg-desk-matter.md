# pg-desk matter

> Keep a matter: a small record that groups PRs, issues, other entities and sub-matters, kept in the pg-desk store.
> Reads and writes only the store; nothing here calls the tracker. A ref is `<n>`, `matter:<n>`, or an item `<type>:<id>`.
> More information: `pg-desk matter --help`, and `pg-desk matter <verb> --help` for a verb's flags, exit codes and reply.

- Create a matter with a title, a tag, and its first items (prints the new id):

`pg-desk matter create --title "{{Login rework}}" --add-tag {{auth}} --add {{pr:123}} --add {{issue:ABC-9}}`

- Create a matter with an external ref; a URL that contains `=` and has no label ends with a trailing `=`:

`pg-desk matter create --title "{{Trace}}" --add-ref "{{https://example.com/trace?id=7}}="`

- Add items to an existing matter (already present items are reported and exit 0):

`pg-desk matter add {{17}} {{pr:123}} {{issue:ABC-9}}`

- Add an item with a one-line note on the link the matter holds to it (an agent passes its session id as the actor):

`pg-desk matter add {{17}} {{pr:123}} --note "{{the fix}}" --actor {{session-id}}`

- Relate two matters, with a note on this matter's own link to the other:

`pg-desk matter relate {{17}} {{21}} --note "{{shares the schema change}}" --actor {{session-id}}`

- Add a ref to a matter and clear its note (use `--clear-note` alone on a link that is already present to drop the note):

`pg-desk matter update {{17}} --add-ref {{https://example.com/d}} --clear-note`

- Show a matter with its members, reached entities and related matters (`--depth 0` lists direct members only):

`pg-desk matter show {{17}} --json`

- List the matters, open or closed, that hold an item, directly or reached:

`pg-desk matter list --member {{pr:acme/api#123}}`

- Close a matter with a reason, and reopen it later:

`pg-desk matter close {{17}} --reason "{{shipped}}"`

- Show the change history of a matter, at most N records:

`pg-desk matter history {{17}} --limit {{20}}`

- Export every matter to a file, and check an import file before writing it:

`pg-desk matter export --output {{matters.json}}`

`pg-desk matter import {{matters.json}} --dry-run`
