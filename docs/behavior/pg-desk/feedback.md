# pg-desk — feedback list, feedback set

`pg-desk feedback list <pr>` prints the PR's comments and threads with their current
dispositions from the store. `pg-desk feedback set <pr> <comment-id> --disposition
open|will-fix|wont-fix|no-action [--actor A]` records a disposition override in the `annotation`
table, attributed to the caller (`--actor`, defaulting to the configured `actor`).

A disposition recorded through `feedback set` MUST be honored by interpret's disposition rule set
over its own verdict on every later run (see [`interpret.md`](interpret.md)) — it survives a
re-run and wins. This is the write path the rewritten process-feedback workflow uses in place of
the retired PR tool's `feedback disposition`.

Open feedback excludes pg-connector's own tool replies: a comment that `pg-connector pr show`
reports with `tool_reply: true` (top-level, in a published review, or in a pending review) is never
a feedback item and gets no disposition. A person's comment, a person's reply after a tool reply,
and the bot's review findings (pending or published) keep counting.

A configured bot's no-news items are the exception: an item matching an `informational_bot_rules`
entry (for example an automated approval, a pointer to inline comments, or a summary that reports
no findings) is computed as `no-action` with reason `informational-bot`, so it starts no feedback
cycle. The verdict is computed on every run, so a body that later stops matching (the bot edits
its summary to report findings) reads `open` again, and a disposition recorded through `feedback
set` still wins. Inline review comments never match. With no rules configured nothing is ignored.

## Typed form

`pg-desk pr feedback list <id>` and `pg-desk pr feedback set <id> <comment-id> --disposition ...
[--actor A]` are the typed homes of the verbs above (entity-change-flow design 6.9); feedback is
built for `pr` only. The top-level `pg-desk feedback list|set` are the same verbs and behave
exactly like the typed forms. On a store left on the retired schema 1 both refuse with the store's retired-schema error (see [`store-schema.md`](store-schema.md), "The schema version").

- There is no per-column annotation table: `set` records the override as the annotation `disposition.<comment-id>` (see
  [`annotate.md`](annotate.md)) with the disposition as given, attributed to the caller, and
  appends one `annotation_changed` record; `list` overlays those annotations on the stored
  verdicts and marks them `(overridden)`. The checks are the same: the PR and the comment must
  resolve, and the disposition must be one of the four values.

## Exit codes, telemetry, and logs

`0` on success; `1` when `<pr>` or `<comment-id>` does not resolve, `--disposition` is not one of
the four recognized values, or the store cannot be written. No other exit code is used by these
commands in Phase 9.

These commands emit nothing over OpenTelemetry or Prometheus (D24) and carry no structured-JSON
logging contract of their own — only ordinary CLI error text on failure.

## Out of scope (Phase 9)

`feedback list`/`feedback set` operate against the primary repository, or the one `--repo` names (see
[`config.md`](config.md), "Choosing a repository"). A
disposition arising from a Jira- or Slack-linked thread is out of scope until Phase 13's
cross-reference step exists.
