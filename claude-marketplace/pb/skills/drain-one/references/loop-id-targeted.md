# Template exclusion and the id-targeted claim

Read this when you claim a specific bead by id, or want the manual sequence behind `pb drain claim-next`. A claimed template is read-only for every `bd` write path, so it can never be released; that is why every claim lists first, filters templates client-side, and only then claims.

Therefore EVERY claim in this command (Main loop step 1, the Epic drill-down's descendant
claim, and the id-targeted safe path) is NEVER the bare atomic `bd ready --claim` form — it is
always a two-step preview-then-claim:

1. **List candidates** with the SAME filters the claim call would have used, but WITHOUT
   `--claim`, and WITH `--json` so `is_template` is visible.
2. **Filter client-side**: walk the result array (`.data[]` under the `{"data":[…]}` envelope, the bare top-level `[]` when `BD_JSON_ENVELOPE` is unset — J-1) in the returned (priority) order and skip any entry
   whose `is_template` field is `true`.
3. **Claim the first surviving candidate**: `bd update <id> --claim --actor "ID" --json`.

This introduces a small, ACCEPTED race window between steps 1 and 3 (a peer session could
claim the same candidate first) — strictly safer than the atomic form's failure mode, since a
lost race here just means retrying, never an unrecoverable stranded claim. Treat a step-3
failure (the candidate was claimed, closed, or deferred out from under you between steps 1 and 3) as a transient error: back off briefly and restart from step 1, never re-issue step 3 on the
same id unchanged. If EVERY candidate step 1 returns is a template, that reads as an EMPTY
result for whichever step invoked this sequence — never fall back to claiming a template as a
last resort.

## Claiming a specific bead id

Honor a specific bead id via the safe path: confirm the id
appears in `bd ready --exclude-label escalated,attention,human-focus,human-focus-required,human,refactor-campaign,no-drain [scope] --json`
(ready, in-scope, not deferred, not `human`) AND that its `is_template` field is NOT `true` (a
template MUST NOT be targeted even by an explicit id, for the same permanently-stranded-claim
reason as the ordinary claim path), then claim it with
`bd update <id> --claim --actor "ID"` (`bd ready --claim` cannot target a
chosen id — it claims the first filter match).
