# pg-router-probe: clearing a deferral when an alert fires again

An escalation triager may defer a resolved probe-alert bead for a quiet window (about 7 days)
before closing it. If the alert fires again during that window, the deferral would hide the new
firing, so the probe clears it.

## Behavior

When `pg-router-probe run` sees a NEW firing episode (a changed `startsAt`, or a new label set
joining a grouped bead) that matches an existing escalated bead, it calls
`pg-connector issue update <id> --clear-defer`, adding `--status open` when the bead's status is
`deferred`. The bead then re-enters the escalation feed.

The probe clears a deferral only when all of these hold:

- the bead's `defer_until` is in the future (an open bead with a future `defer_until`, which a
  triager's defer can leave behind, counts; the status alone would miss it);
- the bead carries none of the human-family labels `attention`, `human-focus`,
  `human-focus-required` or `human`, because the deferral may be the operator's;
- the tick is a new episode, not a repeat of the one already noted: a still-firing note on the
  same episode, a skipped tick and a seeding tick never clear a deferral.

A failed clear is reported as a partial run and does not block the episode's comment and
metadata writes. `ccpool-probe` does not do this.

## Tests

Unit tests (`run_undefer_test.go`, `connector_test.go`) drive the decision and the argv through
the fake command seam. The real `bd` behavior of `--clear-defer` combined with `--status open` is
not covered by a unit test; check it only as an opt-in integration check against a throwaway bd
database.
