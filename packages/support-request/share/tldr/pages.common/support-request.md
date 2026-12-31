# support-request

> File, list and answer support-request beads: the asks (a question, an action, a fault) a bead needs settled before it can finish.
> The first stdout line of every verb is `outcome=<word> key=value ...`; free text is read from a file or from `-` (stdin), never from a flag.
> More information: `support-request --help`, and `support-request <verb> --help`.

- File a question that blocks a bead (rung `escalated` by default; the title, ask and options are read from files):

`support-request file --blocks {{bead-id}} --kind question --title-file {{path/to/title.txt}} --ask-file {{path/to/ask.md}} --actor {{actor-id}}`

- Hand a bead back once it has an open blocker (kept with `reason=no-open-blocker` when it has none):

`support-request release --bead {{bead-id}} --actor {{actor-id}}`

- Answer a request (the response is read from a file or stdin; resolution is `answered` or `done`):

`support-request respond --request {{request-id}} --responder {{agent|triager|operator}} --resolution {{answered|done}} --response-file {{path/to/response.md}} --actor {{actor-id}}`

- List the responses of a bead that are closed but not yet folded in:

`support-request pending --bead {{bead-id}}`

- Record that a response is folded into its bead:

`support-request fold --bead {{bead-id}} --request {{request-id}} --actor {{actor-id}}`

- List every request that blocks a bead, as JSON, from a named tracker root:

`support-request list --bead {{bead-id}} --status {{open|closed|all}} --json --bd-dir {{path/to/tracker-root}}`

- Review the rulings and the agent or triager answers since a date, read-only, from a named tracker root:

`support-request rulings --since {{YYYY-MM-DD}} --bd-dir {{path/to/tracker-root}}`
