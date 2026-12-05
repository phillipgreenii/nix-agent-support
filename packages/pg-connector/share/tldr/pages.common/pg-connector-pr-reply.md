# pg-connector pr reply

> Post a reply on a PR immediately, outside the pending review, stamped with a hidden `pg-reply` marker.
> `pg-connector pr review submit` only writes to the pending review; a reply posted here is published at once.
> Repeating the same reply posts nothing and reports `already_present`. There is no author check.
> More information: `pg-connector pr reply --help`.

- Reply in a review thread (the `review_thread_id` that `pr show` reports); the text is read from a file:

`pg-connector pr reply {{owner/repo#123}} --thread {{review_thread_id}} --from-file {{/absolute/path/reply.md}}`

- Reply to an issue comment or a review (the id `pr show` reports); the reply is posted as a new comment on the PR:

`pg-connector pr reply {{owner/repo#123}} --comment {{comment_id}} --from-file {{/absolute/path/reply.md}}`

- Note: both `posted` and `already_present` exit 0. GitHub refuses an immediate thread reply while the acting identity holds a pending review on the PR (HTTP 422): that is an error with a non-zero exit and nothing is posted; publish the pending review with `pg-connector pr review publish`, or reply through `pr review submit`, then retry.
