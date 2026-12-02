# Alert pre-step: one-shot safe remediation before filing a bead — design

**Status**: Proposed. Draft for operator review. Design only; nothing here is implemented and no script exists.
**Date**: 2026-12-02

Like the other files under `docs/superpowers/specs/`, this file is an extraction source, not a
durable citation target. The key words MUST, MUST NOT, SHOULD, SHOULD NOT and MAY are used as in
RFC 2119. This repository is public: deployment specifics (hosts, accounts, tracker paths) are
deliberately absent.

## 0. Summary

Operator question (Phillip, 2026-10-30, verbatim): "do we need to inject a pre step before
escalating, ie, can we try restarting a service with a script once before escalating?"

The 30-day review of the alert-to-bead loop (window 2026-10-30 to 2026-12-02) found 181 probe-filed
beads, of which 174 were closed and at least 165 (95%, a keyword match on the close reasons, so
approximate) closed with no triager action. The useful pre-step for most rules is therefore a
hold-down (re-check after a delay), which belongs to the grouping and burst-cap work and to the
grace-period section of `2026-11-07-probe-grace-period-and-remediation-design.md`. This document
covers the remaining part: where a repeated, safe, idempotent action resolved the alert, run it
**once per episode** from the probe, and file the bead only if the alert is still firing after a
settle delay.

Chosen design (Strategy keyed by rule uid inside the probe, Fail-Safe Default allow list):

- A registry maps a rule uid to one remediation: an argv-form, fixed-label `launchctl kickstart` of a
  job we own, plus preconditions, a settle delay and a risk class.
- The probe runs it at most once per episode (fingerprint plus `startsAt`), records the attempt
  BEFORE running it, and re-checks after the settle delay. It files a bead only if the alert still
  fires, and then the bead body and an episode comment carry the action and its outcome.
- Per-rule opt-in, a deny set that is checked first, and global brakes (per-job rate limit, recurring
  success files a bead anyway).

This document refines section 4 of the 2026-11-07 design (candidate scripts R1 to R3) with the
30-day evidence; where they differ, this document wins (sections 3 and 4 below say how).

## 1. Evidence

Resolution text on the closed beads (30-day window):

| Evidence                                                                                                                             | Episodes |
| ------------------------------------------------------------------------------------------------------------------------------------ | -------- |
| `pg-conn-jira-query-stale` closed "resolved by the daemon restart at 2026-12-01T17:42Z"                                              | 33       |
| `pg-desk-watched-source-not-observed` closed with the same restart                                                                   | 21       |
| launchd-job-down rules (`pg-ccrec-daemon-down`, `pg-conn-github-daemon-down`, `pg-conn-jira-daemon-down`)                            | repeated |
| `pg-gwm-reaper-stale`, `pg-router-pool-full-idle`: recovered by themselves (stuck session, or missing sample after an apply restart) | repeated |

## 2. Where it runs

The 2026-11-07 design compared three placements (in the probe before `actionCreate`, a pre-triager
role bound to the `escalated` feed, and longer rule `for:` durations) and chose the probe: the
bead does not exist yet, so a fix that works avoids a bead entirely. This design keeps that
placement. A pre-triager role is rejected for the same reason: it runs after the bead exists, so it
removes no bead.

The probe (`packages/pg-router/cmd/pg-router-probe`, `run.go`, `dedup.go`) already holds the three
things needed: per-fingerprint episode state (`alertState`, keyed by the
`pg_router_escalation_fingerprint` value `<rule-uid>|<sorted labels>` from `fingerprint.go`), the
create/join/seed/skip decision (`decideAction`), and an injected-collaborator style (`runDeps`). The
change adds one filter stage between "finding" and "`actionCreate`" and one collaborator,
`runDeps.remediate`, beside `fetchAlerts` and `createIssue`.

```mermaid
flowchart TD
  T["tick: firing alerts for registered uids"] --> M{"open bead matches fingerprint?"}
  M -->|yes| E["existing actions: seed, recurrence, still-firing, skip (unchanged)"]
  M -->|no| H{"hold-down / grace satisfied?"}
  H -->|no| D["defer, write nothing"]
  H -->|yes| A{"uid in allow registry, opted in, not in deny set, not tried this episode?"}
  A -->|no| C["actionCreate: file bead"]
  A -->|yes| P{"all preconditions and guards pass?"}
  P -->|no| S["record 'skipped: <guard>' in state"] --> C
  P -->|yes| X["persist attempt in state, run argv once with timeout, log"]
  X --> W["settle delay (next tick at or after it)"]
  W --> R{"still firing, same startsAt?"}
  R -->|no| Q["resolved: record outcome in state and log, no bead"]
  R -->|yes| C2["actionCreate: file bead with Remediation section"]
```

## 3. Candidate rules

Rule uids were checked against the alert rule definitions in this repository (`uid:` lines under
`packages/*/grafana/alerting/`) on 2026-12-02. All uids below exist unless stated.

Remediation vocabulary: **kickstart** is `launchctl kickstart gui/<uid>/<label>` (starts a job that
is not running, no effect on a running one); **kickstart -k** also kills a running instance first.
The label is looked up from a fixed table in the registry, never taken from alert labels.

### 3.1 Accepted (opt-in per rule)

| Rule uid                                                                                            | Remediation                                                                   | Precondition (all MUST hold)                                                                                                                                                                    | Settle delay                      | Risk                                                                                                 |
| --------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------- | ---------------------------------------------------------------------------------------------------- |
| `pg-conn-jira-daemon-down` (rule `for:` 2m; `pg-connector-issue-jira-daemon-alerts.yaml`)           | kickstart of the Jira connector daemon job                                    | job loaded in the probe's user domain and not running; the host is not in a recent-wake window; common guards (3.3)                                                                             | 10 min, observed at the next tick | low: starts a stopped job                                                                            |
| `pg-conn-jira-query-stale` (`for:` 5m, same file)                                                   | kickstart -k of the same Jira connector daemon job                            | job is running; `pg-conn-jira-daemon-down` is NOT firing; no `pg-conn-jira-auth-failing`, `-unavailable` or `-rate-limited` alert firing (upstream fault, restart does not help); common guards | 15 min, at the next tick          | medium: kills a running daemon; masks a root cause (saturated dolt server, bd timeouts)              |
| `pg-desk-watched-source-not-observed` (`for:` 10m; `packages/pg-desk/grafana/alerting/alerts.yaml`) | kickstart -k of the Jira connector daemon job (the cause seen in 21 episodes) | `pg-conn-jira-query-stale` or `pg-conn-jira-daemon-down` firing now (otherwise the cause is not the connector and no remediation runs); common guards                                           | 15 min                            | medium: same as above, plus a pg-desk-side fault is not touched                                      |
| `pg-ccrec-daemon-down` (`for:` 2m; `packages/pg-claude-code-recorder/grafana/alerting/alerts.yaml`) | kickstart of the recorder job                                                 | job loaded and not running; recorder's own disk-space and schema-rebuild alerts not firing; common guards                                                                                       | 10 min                            | medium: a recorder that is down because of a rebuild or a corrupt store restarts into the same state |
| `pg-conn-github-daemon-down` (`pg-connector-github-alerts.yaml`)                                    | kickstart of the GitHub connector daemon job                                  | job loaded and not running; no auth-failing alert for the GitHub connector firing; common guards                                                                                                | 10 min                            | low to medium: must never mask a credential failure (3.4)                                            |

The existing rule expression for `pg-ccrec-daemon-down` already gates on router level; the registry
precondition is additional, not a replacement.

### 3.2 Hold-down only (no remediation)

| Rule uid                                                                                   | Why no action                                                                      | Pre-step               |
| ------------------------------------------------------------------------------------------ | ---------------------------------------------------------------------------------- | ---------------------- |
| `pg-gwm-reaper-stale` (`for:` 0m; `packages/pg-gwm/grafana/alerting/alerts-reaper.yaml`)   | A stuck session or a missing sample recovers by itself; no named job is a safe fix | grace or cooldown only |
| `pg-router-pool-full-idle` (`for:` 15m; `packages/pg-router/grafana/alerting/alerts.yaml`) | A missing sample after an apply-time restart; self-recovers                        | grace or cooldown only |

### 3.3 Common guards (every accepted rule)

A remediation MUST NOT run unless all hold; a failed guard is recorded as `skipped: <guard>` and the
bead is filed as today.

1. The rule is opted in (3.5) and the uid is not in the deny set (3.4).
2. No attempt has been recorded for this episode (section 5).
3. The job has not been remediated in the last 6 hours and has had fewer than 2 attempts in 24 hours
   (a per-job brake across episodes, not only per episode).
4. No `pn workspace apply` is in progress and the job's own start time is older than 15 minutes
   (an apply or recent restart already restarted it). If no reliable apply-in-progress marker can be
   identified at implementation time, remediation MUST stay disabled (the start-age check alone does
   not close the apply-window race).
5. The host woke from sleep more than 10 minutes ago (a daemon that merely looks stale after sleep
   needs no restart). A deferral for this reason does not count against grace.
6. `launchctl print` for the job shows exit status 0 (or never run) and fewer than 3 starts in the
   last hour. Otherwise the job is crash-looping and a human MUST see it.
7. The label is loaded in the probe's own user domain. A "not found" result is a recorded no-op.

### 3.4 Explicit exclusions (deny set, checked BEFORE the allow list)

A uid is remediable only if it is in the allow registry AND not in the deny set (Fail-Safe Default).

- **Credentials and git auth**: any `*-auth-failing` rule, anything naming an ssh certificate, token
  or login. Remediation MUST NOT touch git authentication, agents, keys or certificates.
- **Disk and space**: `pg-repo-runner-tips-stale` (disk-pressure gate), `pg-ccrec-blocked-no-space`,
  `pg-ccrec-wal-large`, every `loki-*` rule, and any alert whose labels or annotations name a
  low-disk gate.
- **Credential or ssh-certificate cause**: `pg-router-role-paused-long` (cause was an expired remote
  ssh certificate or the disk gate; both are outside a script's remit).
- **Repo runner**: all `pg-repo-runner-*` (a red or stale tip needs a human or a fix).
- **Router**: all `pg-router-*` uids and the router's own job. The router job MUST NOT be killed,
  unloaded or restarted by an automated step (standing workspace ruling).
- **Integrity and crash**: `pg-ccrec-data-loss`, `pg-ccrec-doctor-mismatch`,
  `pg-ccrec-field-type-mismatch`, `pg-ccrec-schema-rebuild-required`, `pg-ccrec-format-drift`,
  `pg-ccrec-crash-share`.
- **Stalled but running recorder** (`pg-ccrec-heartbeat-stale`, `pg-ccrec-loop-stalled`): would need
  kickstart -k, and a recorder restart can mask a rebuild. Not accepted until the evidence shows a
  repeated safe restart resolving them (hold-down only).

### 3.5 Not accepted: the generic launchd-down rule

The review names an `lh-*` launchd-not-running rule (any launchd job we own is down: kickstart
once). **No rule uid starting with `lh-` could be found** in the alert definitions of this
repository, in `registeredRuleUIDs` (`run.go`), or in the tests; it may live in another repository or
a deployment list. It is NOT accepted here: a rule that cannot be located cannot be given a
precondition, a fixed label table or a settle delay. Once the rule is located and its uid is known,
it joins the registry as one more row using the same strategy as `pg-ccrec-daemon-down`, and its
label table MUST be a fixed allow list of jobs, not "any job".

## 4. Registry design

```text
remediationRegistry: map[ruleUID] -> remediationSpec
remediationSpec {
  argv        []string  // fixed, no shell; label from a fixed uid-to-label table
  kill        bool      // false = kickstart, true = kickstart -k
  requires    []predicate   // 3.1 preconditions, evaluated by the injected collaborators
  settle      time.Duration
  timeout     time.Duration // hard timeout, 30s
  risk        low|medium
}
```

- The registry is a Go table in the probe, as `registeredRuleUIDs`, `defaultGroupRuleUIDs` and the
  grace table are, plus a repeatable flag `--remediate <uid>` that opts a uid in. With no flag, no
  remediation runs. A deployment lists the uids it wants; a uid that is in the flag but not in the
  registry is a startup error, and one in the deny set is a startup error (loud, not silent).
- A test MUST fail when a registry uid is also in the deny set, or when a registry row has no
  settle delay, no precondition, or an argv that contains a value derived from alert labels.
- Execution is argv-form (no shell), via `runDeps.remediate`, which a test overrides without
  touching launchd. Real-tool behaviour of `launchctl` is macOS-only and is covered by a small
  hermetic test against a throwaway job label, never against a production job.
- Dispatch order: deny set, then opt-in, then registry, then per-episode record, then guards.

## 5. Once per episode

The identity of an episode is the fingerprint plus the alert's `startsAt` (a refire carries a fresh
`startsAt`, so it is a new episode).

- The probe MUST write the attempt (`attempted_at`, `action`, `job`) into the snapshot's per-fingerprint
  state BEFORE running the script. A crash or timeout mid-run therefore still counts as the one
  attempt; the probe never runs it twice for the same episode, including across probe restarts.
- The probe MUST NOT run any remediation twice for the same episode, even when the first attempt
  timed out. A timeout is recorded as outcome `timed_out` and the bead is filed on the next failing tick.
- Per-job brakes (3.3 guard 3) apply across episodes.
- **Recurring success files a bead**: if one uid has a successful remediation in 3 or more episodes
  within 7 days, the probe MUST file a bead anyway ("recurring, self-healed by remediation") so a root
  cause gets investigated. The 33 and 21 episodes of the Jira connector are exactly this pattern;
  without this rule the restart would hide them indefinitely.

## 6. Recording the action and outcome

Three places, all written by the probe, none requiring the triager to look elsewhere:

1. **Bead body**: when a bead is filed after an attempt, the body MUST include a `Remediation` section
   with the action (job and `kickstart` or `kickstart -k`), the time, the guards evaluated, the
   outcome (`still firing after <settle>`, `timed_out`, `skipped: <guard>`, or `not_found`) and the
   state of the job before and after (`launchctl print` summary). When no bead is filed the section
   is never written, because no bead exists.
2. **Episode comment**: an open bead that already matches the fingerprint gets the same facts as an
   episode comment (the existing episode mechanism), never an overwritten body.
3. **Metadata**: new keys on the bead, `pg_router_remediation_action`, `pg_router_remediation_outcome`
   and `pg_router_remediation_at`, so a later sweep can count remediations per rule without parsing text.

A remediation that worked leaves no bead. It MUST still be visible: the probe logs a structured line
for every decision (attempt, skip with reason, outcome) that reaches Loki through the same log path as
the probe's other output, carrying the rule uid, fingerprint, job, guard results and outcome. A
counter `remediation_total{rule,outcome}` SHOULD be exported if the probe already exports metrics.
The 30-day review's method (count per rule from the tracker) MUST be repeatable from the Loki lines
alone for the episodes that never became beads.

## 7. Hard rules

1. Remediation MUST be opt-in per rule, via the registry AND the `--remediate` flag.
2. It MUST NOT touch git authentication, credentials, certificates or keys, and MUST NOT run on any
   disk, space or credential rule (3.4).
3. It MUST NOT run twice in one episode (section 5).
4. It MUST run only a fixed argv from the registry, never a shell, never a value from alert labels.
5. It MUST carry a hard timeout (30 seconds) and MUST NOT block the tick.
6. Every attempt, skip and outcome MUST be logged to Loki and recorded in state.
7. It MUST NOT kill, unload or restart the router's own job, and MUST NOT remediate any `pg-router-*` uid.
8. It MUST NOT run when any common guard fails; it never retries a failed guard in the same episode.
9. It MUST NOT close, reopen or modify a bead beyond adding its own `Remediation` content.
10. An agent session MUST NOT run `pn workspace apply` or `update` as part of any of this
    (standing workspace ruling); the remediation operates only on named launchd jobs.

## 8. Risk analysis

| Risk                                | Mechanism                                                                                                                                                                                                                                                  | Mitigation                                                                                                                                                                                                                                                                |
| ----------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **Masked root cause**               | A restart clears a symptom whose cause persists: a recorder rebuild, bd timeouts from a saturated dolt server, an overloaded host. The next episode looks new.                                                                                             | Recurring-success rule files a bead after 3 successes in 7 days (section 5); kickstart -k limited to the two Jira rows with explicit correlated preconditions; every outcome logged to Loki; outcome metadata lets a periodic review count successes per rule.            |
| **Apply-window race**               | `pn workspace apply` reloads launchd jobs; a probe kickstart during the window can double-start a job or fight the activation script.                                                                                                                      | Guard 4: no apply in progress, start-age at least 15 minutes. Without a reliable in-progress marker remediation stays disabled.                                                                                                                                           |
| **Restart loop hides a crash loop** | A job that dies, is kickstarted, and dies again looks healthy to the probe because each episode ends "resolved". The router crash-looped from 13:12Z to 23:04Z on 2026-11-12; that job is excluded, but the same shape applies to a connector or recorder. | Guard 6 (exit status and start count from `launchctl print`), the per-job brake (one remediation per 6 hours, at most 2 per 24 hours), the recurring-success rule, and the exclusion of `pg-ccrec-crash-share`. A job that exceeds a brake files a bead as it does today. |
| **Host just woke from sleep**       | Daemon is healthy but looks stale.                                                                                                                                                                                                                         | Guard 5; deferral does not count against grace.                                                                                                                                                                                                                           |
| **Restart loses in-flight work**    | A daemon killed mid-write.                                                                                                                                                                                                                                 | Only daemons whose design tolerates SIGTERM and restart are allow-listed; each MUST be confirmed against its own docs before its row is enabled.                                                                                                                          |
| **Wrong machine**                   | The probe runs where the job is not loaded.                                                                                                                                                                                                                | Guard 7: a recorded no-op, no error loop.                                                                                                                                                                                                                                 |
| **Credential masking**              | A down GitHub or Jira daemon is a symptom of failed auth; a restart repeats the failure.                                                                                                                                                                   | Preconditions require no auth-failing alert firing; the deny set carries every auth rule.                                                                                                                                                                                 |
| **Script hang**                     | `launchctl` stalls.                                                                                                                                                                                                                                        | 30-second timeout counts as the attempt.                                                                                                                                                                                                                                  |

## 9. Implementation beads proposed

The accepted candidates, for the orchestrator to file (the probe is the only code touched; each row
carries its own tests, with the hermetic launchd test above):

1. **Framework**: registry, deny set, `--remediate` flag, `runDeps.remediate`, once-per-episode state,
   common guards, body `Remediation` section, episode comment, metadata keys, Loki logging, recurring
   success rule. No rule enabled by this bead.
2. **Jira connector rules**: rows for `pg-conn-jira-daemon-down`, `pg-conn-jira-query-stale`,
   `pg-desk-watched-source-not-observed` (kickstart and kickstart -k, with their preconditions).
3. **Recorder row**: `pg-ccrec-daemon-down`.
4. **GitHub connector row**: `pg-conn-github-daemon-down`.
5. **Deferred**: locate the `lh-*` rule (or confirm it does not exist), then add its row.

Hold-down for `pg-gwm-reaper-stale` and `pg-router-pool-full-idle` is covered by the grouping,
burst-cap and grace work, not by this design.

## 10. Open questions

1. Is kickstart -k acceptable for the Jira connector job (rows two and three of 3.1)? The evidence
   says a restart resolved the alert, which implies the job was running; plain kickstart would do
   nothing. The daemon's tolerance for SIGTERM MUST be confirmed before the row is enabled.
2. Which marker reliably says an apply is in progress? Without one, guard 4 keeps everything disabled.
3. Where is the `lh-*` launchd-not-running rule defined?
