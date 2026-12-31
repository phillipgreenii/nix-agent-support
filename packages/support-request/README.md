# support-request

`support-request` is the helper that files, lists and answers **support-request beads**: the
beads an agent files when it needs a question answered, an action taken or a fault looked at
before a bead of its own can finish. A request is joined to each bead it blocks by a plain
`blocks` edge, and the first stdout line of every subcommand is `key=value` pairs starting
`outcome=<word>`, printed before any non-zero exit.

## Verbs in this module

| Verb          | What it does                                                                                                                 |
| ------------- | ---------------------------------------------------------------------------------------------------------------------------- |
| `file`        | One `bd create` joined to the blocked bead, a read-back, and a rollback of the stop on failure                               |
| `release`     | One guarded `bd update` that hands a bead back once it has an open blocker                                                   |
| `list`        | The support-request blockers of a bead, open and closed (`--status`, `--filed-by`)                                           |
| `pending`     | The closed, not-withdrawn responses of a bead that are not yet in its `folded_requests`                                      |
| `blocks`      | The beads a request blocks                                                                                                   |
| `open`        | Every open request, or those waiting on one rung (`--rung`)                                                                  |
| `rulings`     | Read-only review: closed `ruling` decision beads created since a date, and requests answered by agent or triager (`--since`) |
| `fold`        | Adds a request to the bead's `folded_requests` (that key only; read back, repeated once)                                     |
| `respond`     | Writes `resolution` and `responder` in one update, reads them back, then closes with the response                            |
| `decline`     | Operator only: the same writes as `respond`, with resolution `declined`                                                      |
| `ask-context` | Files a question that blocks the request (one create, rung `none` by default)                                                |
| `hand-up`     | `--from agent`: one update adding `escalated`; `--from triager`: findings, `hand-to-human`, label read-back                  |
| `send-back`   | Appends a note and removes `escalated`, `human` and `attention` in one update                                                |
| `not-now`     | Defers a request until a future RFC 3339 UTC time and reads `defer_until` back                                               |
| `amend`       | `--append` adds one dated section; `--replace` re-renders the body, keeping references and appended parts                    |
| `add-bead`    | Joins one more bead to an open request: edge, read-back, priority, Reference line, optional context                          |
| `rollback`    | The stop's best-effort undo as a verb: withdraws `--withdraw` ids, removes `--unlink` edges                                  |
| `withdraw`    | Retires a request nobody needs, context requests first; refuses one that still blocks an open bead                           |
| `cancel-work` | Closes a work bead with the requests only it needed; forces the close only when a shared request stays open                  |

Each responder verb refuses a closed request (`reason=already-closed`) and writes nothing. `respond`
and `decline` also refuse while a context request that blocks the request is open.

Every verb checks its arguments, then that the `support-request` type is registered in the tracker
(`outcome=unregistered`, exit 6, with the runbook path), before any other `bd` call.

## Global flags

- `--bd-dir DIR` hands the tracker root to `bd -C`; absent, the helper runs plain `bd`.
- `--actor ID` is required on every verb that writes.
- `--json` prints one JSON object after the first line and one blank line.

Free text never rides a command flag: a title, a body part or a reason is read from a file, or
from stdin with `-`.

## Layout

- `cmd/support-request/` holds the cobra command and the verbs.
- `internal/tracker/` is the `bd` client; it decodes both `--json` envelopes, adds `--limit 0`
  to every list query, and removes `BEADS_DIR` from the child's environment when `--bd-dir` is set.
- `internal/body/` owns the layout of a request's description.
- `internal/filing/` holds `File`, `Release` and the rollback routine.
- `internal/amend/` holds `Append`, `Replace` and `AddBead`; `internal/cancel/` holds the `Withdraw` and
  `CancelWork` cascades.
- `internal/respond/` holds the responder verbs' writes and their order.
- `internal/fold/` decides which responses wait to be folded and reads `folded_requests` in both
  stored forms; `testdata/fold-cases.json` is the case table its tests iterate (at least twelve cases).
- `internal/line/` builds the first line and the JSON object.

## Tests

Unit tests use a fake `bd` (`cmdruntest` and an in-memory tracker in
`cmd/support-request/fakebd_test.go`). Run them with `nice -n 10 go test -p 4 ./...`.
