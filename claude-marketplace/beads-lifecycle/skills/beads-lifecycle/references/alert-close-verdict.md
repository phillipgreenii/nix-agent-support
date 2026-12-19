# Alert-Derived Bead Close Verdict (AV-1 to AV-6)

Read in full before you close, supersede, duplicate or delete an alert-derived bead, and before
you release or defer one. The bd wrapper refuses an agent close of such a bead that carries no
checkable `alert_close_verdict`; this file tells you how to satisfy it. The rules AV-1 to AV-6
bind drain, unblock, unstick and triage sessions alike.

## AV-1 Scope: which beads are alert-derived

A bead is ALERT-DERIVED when its metadata has a non-empty scope key:

- `grafana_alert_fingerprint` (filed by local-alert-triage),
- `pg_router_escalation_fingerprint` (filed by the pg-router probe; a bead with this key is a
  PROBE BEAD), or
- `alert_owner_rule_uids` (a `;`-separated list on a fix bead that owns a rule's uid).

The `local-alert` label alone does NOT qualify: `pb gate attach-verified-child` copies it onto
verification children and extracted fix beads carry it too. Emptying or replacing a scope key on
an open bead counts as unsetting it. The rule uid is the text before the first `|` of a
fingerprint or alias (for a fingerprint with no `|` that starts with `group:`, the text after
`group:`), or `pg_router_escalation_rule_uid`.

A self-check probe bead (from `pg-router-probe` or `ccpool-probe`: `zombie-count`,
`needs-input`, `never-prompted`, `binary-hash-mismatch`, `lander-stale`) has a fingerprint with
no `|` and no `group:` prefix, so the fingerprint yields no uid. The probe stamps
`pg_router_escalation_rule_uid` on it instead, set to the check kind without its band, pool or
session (`zombie-count` for `zombie-count:+100%`; every band of one check shares one uid). A fix
bead lists that kind in `alert_owner_rule_uids`, and the `superseded` verdict then works. The
probe writes the key when it files or updates a bead, so a self-check bead filed before this
change may lack it until the probe next updates it; the guard allows the write (the key is not a
scope key). A bead that still lacks it cannot be superseded and waits out the quiet window.

Read the keys with `bd show <id> --json | jq '(if type=="object" and has("data") then .data else . end)[0].metadata'`.

## AV-2 "The alert is inactive now" is not a verdict

An alert's current state ("inactive", "not firing", "resolved", "ruler state=inactive", a
Grafana ruler read) is not a freshness probe. It reads as LIVE (F-4), never as moot: the same
rule fires again at the next sleep or load spike. It MUST NOT make the premise moot, and at
UNDERSTAND it is no reason to route the bead to STUCK. The bead body's own "close it once the
alert clears" is not a verdict either.

## AV-3 Record the verdict in its own update before the close

Before `bd close`, `bd update -s closed`, `bd duplicate`, `bd supersede` or
`pg-connector issue close`, run ONE `bd update` that sets the verdict and its field, then close:

```bash
bd update <id> --set-metadata alert_close_verdict=<verdict> --set-metadata <field>=<value> --actor "ID"
bd close <id> --reason "<why>" --actor "ID"
```

Every timestamp is strictly UTC `YYYY-MM-DDTHH:MM:SSZ` (no fractional seconds, no offset).

| `alert_close_verdict`   | Required field                            | What the guard checks                                                                                                                                                                                                                                                                   |
| ----------------------- | ----------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `fixed` / `alert-tuned` | `alert_close_ref`                         | a 40-hex `git patch-id --stable` of the landed change (CR-1), or a CLOSED bead (not this one) that owns this rule uid and itself carries a `fixed` or `alert-tuned` verdict. The guard checks shape only, so the patch-id MUST be of the change that fixes the cause or tunes the alert |
| `superseded`            | `alert_close_ref` (owner bead id)         | the owner is open, is not this bead, and owns this rule uid (its scope key or aliases share the uid, or its `alert_owner_rule_uids` lists it)                                                                                                                                           |
| `quiet-window`          | `alert_quiet_since`                       | `alert_quiet_since` is at least 7 days old AND at or after the bead's anchor (below). A recurrence moves the anchor past it and invalidates the verdict                                                                                                                                 |
| `remediated`            | `alert_close_ref` = `<action>@<UTC time>` | `<action>` is non-empty text without whitespace or `@`; `<UTC time>` (after the LAST `@`) is when the remediation took effect; the anchor MUST be strictly earlier than it, so no firing was observed after the remediation                                                             |
| `by-design-ruled`       | `alert_close_ref` (ruling bead id)        | the ruling bead is not this bead and has a comment containing `OPERATOR RULING` written by the operator                                                                                                                                                                                 |

The ANCHOR is the last observed firing time, never an episode start: the later of
`alert_last_firing_at` and `pg_router_escalation_last_firing_at`, or `created_at` when neither
exists (such a bead cannot close as quiet until 7 days after filing). For `quiet-window`, set
`alert_quiet_since` to the anchor itself; for a probe bead, set it to its
`pg_router_escalation_resolved_at` (the probe writes that marker with its "resolved" comment,
and it MUST be later than `pg_router_escalation_last_firing_at`). The burst summary bead the
probe files (fingerprint `group:burst`) is a probe bead like any other: the probe resolves it
when none of the alerts absorbed into it is firing (a suppressed one still counts as firing) and
moves its last-firing marker with every absorbed firing, still never closing it. The close is
accepted once that instant is 7 days old. The guard checks recorded facts: it is tamper-evident, not
tamper-proof, so never edit an anchor or a scope key to make a verdict pass.

## AV-4 With no verdict, the bead is ordinary agent work

Find the cause, or tune the alert (its threshold, `for` duration or window, or add a suppression
clause): the fix is the alert (operator, 2026-12-01). If you cannot move it, ESCALATE (`NEEDS:`
in the stuck comment, LV-1). If a diagnostic needs the next episode, take DEFER-ON-EVENT. Never
label the bead `human` directly.

## AV-5 Probe beads

- NEVER remove the last label of the union set (`escalated` plus the human labels) from an OPEN
  probe bead without closing it: `escalated-all` would lose it and the probe would refile it.
- A probe bead MAY wait out the quiet window, and MUST NOT wait comment-only (operator, Phillip,
  2026-12-16, verbatim: "we need to change things so they can't get stuck. if the triager wants to
  wait, then it should do something which ensure the bead comes back. ie, it could defer it or add
  a blocking bead."). Waiting is a defer to an ABSOLUTE UTC time equal to
  `pg_router_escalation_resolved_at` plus 7 days (the measured wait, D-10, at most 30 days), or a
  blocking edge on an existing bead. Keep the bead's labels and priority. This supersedes the
  earlier no-defer rule (operator, 2026-10-27, and the 2026-12-04 ruling). Close it as
  `quiet-window` once the probe's resolved comment and marker are at least 7 days old and no
  recurrence followed.
- The probe never closes a bead (operator, 2026-12-04: "leave probe doing what it does today,
  except it should be the comment if it is not longer firing. it would add a comment if it
  starts alerting again. it will not close it.").
- The escalation triager MAY file a fix bead in the repo where the fix lands and close the probe
  bead as `superseded` by it (operator, 2026-12-04: "yes").

## AV-6 Research holds, comments and who writes the anchors

- A live `research_hold_until` (a UTC instant in the bead's metadata) is cleared only by the
  filer's release or by expiry. Do not claim or work a held bead; one you already hold is
  released unchanged.
- A comment starting `TRIAGE-RESEARCH (<as_of_date>):` MUST be read and its findings addressed;
  a plan that contradicts it states why.
- Only lat-wire and pg-router-probe write the anchor and resolved keys (`alert_last_firing_at`,
  `pg_router_escalation_last_firing_at`, `pg_router_escalation_resolved_at`).
- `alert_owner_rule_uids` is written only on a bead whose own scope is that rule's fix, and it is
  a scope key (AV-1).
