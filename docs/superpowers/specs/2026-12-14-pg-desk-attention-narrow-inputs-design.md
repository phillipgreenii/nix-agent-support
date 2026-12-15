# pg-desk: attention reads narrow stored inputs, not raw facts

Date: 2026-12-14. Status: approved by the operator (Phillip) in session, 2026-12-14.

## Intent

The pg-desk "My Work" Grafana board times out. Each of its 12 panels calls `GET /api/v1/dashboard`
once a minute, and every call runs the attention evaluator, which reads the whole `entity` table
three times and JSON-decodes every PR's full facts (about 176 MB over 1,488 PR rows, measured on the
live store 2026-12-14). Requests took 114 to 316 s against a 60 s write timeout.

Operator direction (Phillip, 2026-12-14, verbatim): "we don't need to store the attention. that can
remove more dynamic, and perhaps cached. however, what we should store is the processing and
enrichment of the PRs. Unless the upstream information changes, those should be safe to stay. I
would expect we could also store the caluclated/scored values as well. the attention query could
pull from that dynamically."

## Goals

- Attention evaluation reads only small stored per-entity values: the stored interpretation row and
  the trigger-maintained narrow projection `entity.focus_facts`. It never reads `entity.facts` in
  steady state.
- The panels keep reading the stored interpretation rows (they already do).
- An HTTP dashboard request that the client abandons stops its build.

## Non-goals

- No stored attention verdicts. Attention stays computed on every request (ADR 0081 decision 3).
- No dashboard payload cache in this change. Measure after deploy; a cache is a later decision.
- No change to which entities or rules attention evaluates, or to their verdicts in steady state.

## Anti-goals

- A hide or WIP annotation MUST still take effect on the very next request.
- The attention feed and the dashboard panels MUST NOT disagree about CI state: both read the stored
  interpretation. `pg-desk links` derives the rollup from the current facts and configuration, so it
  agrees with them once the interpretation is current (after a CI configuration change, or while an
  interpretation write is skipped because newer facts arrived, it can differ until re-derivation).

## Design

1. **Raw per-entity fields come from the narrow projection.** `entity.focus_facts` (a SQL
   trigger-maintained document of the same shape as the facts, served by the covering index
   `entity_focus` through `Store.ListEntitiesForFocus`) gains the keys attention needs and lacks
   today: `pr_show.draft`, `pr_show.branch`, `pr_show.base`, `issue_show.status_changed_at`,
   `issue_show.operator_updated_at` and the top-level `issue_deps`. Because the triggers are
   `CREATE TRIGGER IF NOT EXISTS`, a changed projection needs a shape version: the meta key
   `entity_focus_shape`. A binary with a newer shape drops and recreates the triggers and
   re-projects every row once, in one write transaction. A reader (including a read-only open,
   which never runs the upgrade) falls back to full facts while the stored shape is older than its
   own.
2. **Go-derived CI state is stored in the interpretation row.** Interpretation already computes the
   CI rollup (`computeCIRollup`) and discards its state. New columns `interpretation.ci_state` and
   `ci_state_as_of` store it with the as-of time it was computed for; a reader trusts it only when
   that equals the row's `as_of`, so a row rewritten by an older binary (which leaves the column
   untouched) is not misread. It is the same value `interpret.DerivePRAttentionFacts` computes from the same facts
   and config. Config invalidation needs nothing new: the interpretation stamp covers
   `check_interpreters` and `review_exempt_checks`, and the heartbeat catch-up re-derives rows that
   are behind.
3. **Attention, the dependency index and the issue-dependents scan read the projection.** The
   neighbour-dependent work (stack grouping, Jira-link grouping, dependency suppression) stays
   computed at read time, over the small values.
4. **Transition fallback.** A PR row written before `ci_state` existed reads NULL. Until the
   catch-up re-derives it, the CI rule derives the state for that one entity from its full facts
   (one `GetEntity`), and only when the rule needs it (own, open, non-draft PR). A closed PR never
   needs it.
5. **The dashboard handler builds with a context that ends with the request or the server**, so a
   build the client abandoned, or one running at shutdown, stops at its next store read.
6. **Side effect on focus health.** Focus health already reads the projection, which lacked the
   branches and issue dependencies, so its PR-dependents and issue-availability signals were
   always empty. Widening the projection makes them work; the focus behavior doc records it.

## Decisions taken with the operator

- A CI-settings config edit reaches the attention feed when the heartbeat re-derives the rows, the
  same moment it reaches the panels (agent recommendation, operator proceeded with it,
  2026-12-14). Today the feed sees such an edit at the next request while the panels wait for the
  catch-up, so the two can disagree for that window; storing CI state removes the disagreement.

## Approaches considered

- **Chosen: narrow projection for raw fields plus a stored CI state.** Reuses both existing
  mechanisms (the focus trigger column and the interpretation stamp) and needs no new invalidation.
- **A new trigger column only for attention.** Rejected: it duplicates `focus_facts` and a second
  covering index doubles the index cost for the same keys.
- **Cache the whole dashboard payload.** Rejected for now: it keeps the 176 MB read, only less
  often, and a cached hide/WIP split breaks "takes effect on the very next request".

## Left to the builder

The exact shape of the fallback seam inside `attention.View`, test fixtures, and doc wording.
