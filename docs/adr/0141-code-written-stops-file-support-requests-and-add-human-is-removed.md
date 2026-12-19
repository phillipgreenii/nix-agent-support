# Code-written stops file support-requests and the add-human failure action is removed

**Status**: Accepted (operator ruled 2026-12-08 that the stops router code writes move to the support-request model). Extends [0105](0105-bead-label-vocabulary-for-escalation-and-operator-attention.md) and [0107](0107-pb-drain-stuck-escalates-instead-of-parking-for-a-person.md), and completes the work ADR [0139](0139-a-stop-on-a-work-bead-becomes-a-support-request-bead.md) left for router code.
**Date**: 2026-12-19
**Deciders**: Phillip Green II (operator ruling 2026-12-08, on the rung: "escalted is fine")

The key words MUST, MUST NOT, SHOULD, SHOULD NOT and MAY in this record are to be read as in RFC 2119.

## Context

ADR 0139 moved every stop an agent writes off the work bead and onto a `support-request` that
blocks it, and left the stops the router's handler writes with no agent involved on the old
labels. The handler's failure action `add-human` was the last producer of those: it added `human`
to the work bead without `attention`, so the operator's attention list had to keep reading
`human` as well (the open item "Other writers of `human`" in the label vocabulary guide).

## Decision

1. **A stop the handler's code decides files ONE support-request and blocks the work bead on it**,
   for a role whose failure action is `support-request`. The handler files the request, verifies
   the blocking edge, and only then releases the claim. The work bead carries none of `escalated`,
   `human` or `attention`.
2. **The rung is one table in code**, keyed by the cause and by whether the role is a triage role.
   A stop of a non-triage role starts on `escalated`; a triage role's stop starts on the operator
   rung (`human` plus `attention` in the create call), so a stop never routes back to the triager
   that stopped. A later ruling on a rung is a one-line change.
3. **The failure action enum is `unclaim|escalate|support-request`.** `add-human` is a hard
   rename: the role loader rejects it with a message naming `support-request`, and there is no
   alias. The nix option `onFailure` and every fixture follow, so a deployment that still names
   it fails its build, because `validate` runs there. `escalate`, `on_dispatch_fail`, the budget
   threshold and the strike rules are unchanged. A new optional role setting `request_labels`
   (nix option `requestLabels`) names the labels a tracker requires of a new bead.
4. **Degraded mode keeps the old write.** A tracker without the type, or a filing that fails
   after its rollback, still writes the label policy the handler wrote before, as a fallback and
   not as a configured action.

## What the follow-up that removes the old paths may remove

A later change MAY remove only the paths that router code alone reaches. It MUST NOT remove the
handling of an `escalated` work bead (the degraded exit and an agent whose helper is unavailable
still produce one), and it MUST NOT remove degraded mode or the exception for a work bead that
already carries a label, both of which still write `human` and `attention` on a work bead.

## Consequences

- The operator's attention list no longer has to read `human` for router-written stops of a
  support-request role; the open item about other writers of `human` is closed.
- The event log gains `support_request_filed`, `support_request_degraded` and
  `support_request_skipped`, and the budget-escalation and dispatch records gain
  `support_request` and `rung`.
- The deployed escalation-triager and split-triager prompts learn the `filed_by` and
  `stop_cause` keys in the private deployment's change, which lands in the same coordinated set.
