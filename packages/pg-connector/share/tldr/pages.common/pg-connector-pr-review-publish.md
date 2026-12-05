# pg-connector pr review publish

> Publish the acting identity's pending review on a PR (the review and every thread in it become published).
> `pg-connector pr review submit` only ever writes to the pending review; this is the separate second step.
> Reviews are "pending" or "published"; only PRs are "draft".
> More information: `pg-connector pr review publish --help`.

- Publish the pending review on a PR you authored (refuses with `not_own_pr`, exit 21, and writes nothing on any other PR):

`pg-connector pr review publish {{owner/repo#123}}`

- Publish only if the review is exactly what was last read (`--review-digest` is the `review_digest` that `pr review submit` or `pr review pending` reported; a changed review refuses with `digest_mismatch`, exit 22, and writes nothing):

`pg-connector pr review publish {{owner/repo#123}} --review-digest {{digest}}`

- Publish on a PR the acting identity did not author. An agent MUST NOT pass `--any-author` without the operator's explicit approval:

`pg-connector pr review publish {{owner/repo#123}} --any-author`

- Note: having no pending review is not a failure; the status is `no_pending` and the exit code is 0.
