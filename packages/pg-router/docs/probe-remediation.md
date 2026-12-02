# pg-router-probe alert pre-step remediation

Before filing a bead for a firing alert, `pg-router-probe run` MAY run one safe, idempotent action
for the rule (a fixed-argv `launchctl kickstart` of a launchd job the deployment owns), wait a
settle delay, and file the bead only if the alert is still firing. The words MUST, MUST NOT and MAY
are used as in RFC 2119.

## Switching it on

Remediation is disabled by default. A rule is remediated only when its uid is BOTH a row of the
registry (`remediationRegistry` in `cmd/pg-router-probe/remediation.go`) AND named with the
repeatable flag:

```text
pg-router-probe run --remediate <rule-uid> [--remediate <rule-uid> ...]
```

A uid that is not in the registry, or that is in the deny set, is a startup error (exit 2). The
registry holds five rows (`remediation_rows.go`). Three are for the Jira connector job:
`pg-conn-jira-daemon-down` (kickstart, 10 minute settle), `pg-conn-jira-query-stale` and
`pg-desk-watched-source-not-observed` (kickstart -k, 15 minute settle). Two are plain kickstarts
with a 10 minute settle: `pg-ccrec-daemon-down` (recorder job; vetoed while its no-space or
schema-rebuild alert fires) and `pg-conn-github-daemon-down` (GitHub connector daemon job; vetoed
while a GitHub auth-failing alert fires; it never touches git or gh credentials). No module or
config passes `--remediate` for any of them yet: kickstart -k for the Jira job awaits an operator
ruling.

## Deny set (checked first)

Never remediated, and a startup error if passed: any uid naming auth, ssh, cert, token, login,
credential, disk or space; every `pg-router-*` and `pg-repo-runner-*` and `loki-*` uid; and the
recorder's integrity, crash and stalled-but-running rules (`pg-ccrec-data-loss`,
`-doctor-mismatch`, `-field-type-mismatch`, `-schema-rebuild-required`, `-format-drift`,
`-crash-share`, `-heartbeat-stale`, `-loop-stalled`, `-blocked-no-space`, `-wal-large`).

## Behaviour

- The argv is fixed in the registry row (`launchctl kickstart [-k] <domain>/<job>`), runs without a
  shell and never takes a value from alert labels. It carries a 30 second hard timeout.
- An episode is the fingerprint plus the alert's `startsAt`. The attempt is written to the probe
  snapshot BEFORE the argv runs, so a crash or timeout still counts, and no episode is attempted
  twice. If the snapshot cannot be persisted the pre-step is off for that run.
- Common guards, in order: episode identity, recurring success, per-job brake (none within 6 hours,
  at most 2 per 24 hours), no apply in progress, host not recently woken, job loaded, job older than
  15 minutes, job not crash-looping, then the row's own preconditions. A failed guard records
  `skipped: <guard>` and the bead is filed as before. A job that is not loaded records `not_found`.
  A recent wake only defers the tick and writes nothing.
- Guards read their facts through injected collaborators (`runDeps.remediation`). The real defaults
  for the apply-in-progress marker, the wake time and the job state are not wired yet, so each reads
  as unknown and a `--remediate` rule is skipped until a row change wires them (no reliable
  apply-in-progress marker has been identified).
- After the settle delay: alert gone means `resolved` (logged, no bead); still firing with the same
  `startsAt` means the bead is filed; a timed-out argv files the bead on the next tick.
- Recurring success: a rule whose remediation resolved its alert in 3 or more episodes within 7 days
  is no longer remediated; the bead is filed with the note "recurring, self-healed by remediation".

## Where it is recorded

- Bead body: a `Remediation (automatic attempt by pg-router-probe)` section (action, time, guards,
  outcome, job before and after).
- An open bead that already matches the fingerprint: the same text as an episode comment, once.
- Bead metadata: `pg_router_remediation_action`, `pg_router_remediation_outcome`,
  `pg_router_remediation_at`.
- stderr, one JSON line per decision (`"msg":"remediation"`, `event` of `attempt`, `ran`, `skip`,
  `deferred` or `outcome`, with rule uid, fingerprint, job, guards and outcome), on the probe's
  normal log path to Loki.
