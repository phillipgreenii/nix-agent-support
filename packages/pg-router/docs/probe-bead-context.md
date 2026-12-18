# pg-router-probe bead body: Context section and log annotations

Every bead the probe files or updates carries a `Context:` section. It is never omitted: a part that
cannot be filled says why.

| Part                     | Source                                                                                             | When it cannot be filled                                           |
| ------------------------ | -------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------ |
| Dashboard                | the instance generator URL the Alertmanager stamps on the alert                                    | `Dashboard: none (...)` with the reason                            |
| Rule annotations         | the alert instance's annotations, minus internal `__` keys                                         | `(none: the alert instance carried no public annotations)`         |
| Current value            | the alert's `summary` annotation                                                                   | `unavailable (...)`                                                |
| Recent logs              | the rule's `logql` annotation, run against Loki (`--loki-url`), newest 20 lines over the last hour | a note: no annotation, Loki not configured, query failed, no lines |
| Related open beads       | open beads carrying the same rule uid                                                              | `none`                                                             |
| Predecessor close reason | the newest closed bead for the same fingerprint (`--closed-dedup-query`), its close reason         | `not recorded`                                                     |

A finding that is not a Grafana alert (hash mismatch and similar) gets a Context section that says no
Grafana rule stands behind it.

## Registered rules without a `logql` annotation

Rules with one today: `pg-router-queue-stalled`, `pg-router-pool-full-idle`, `pg-router-role-stalled`,
`pg-ccrec-daemon-down`, `pg-ccrec-doctor-mismatch`. Every other rule the probe registers
(`registeredRuleUIDs` in `cmd/pg-router-probe/run.go`) has none. Decisions:

| Rules                                                                                                                                                                                                         | Decision | Reason                                                                                                                |
| ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------- | --------------------------------------------------------------------------------------------------------------------- |
| `pg-router-liveness-down`, `pg-router-queue-depth-growing`, `pg-router-queue-slow-growth`, `pg-router-failure-rate`, `pg-router-budget-stops`, `pg-router-upstream-killed`, `pg-router-event-dispatch-failed` | add      | the `{service_name="pg-router"}` WARN and ERROR stream is the same one the three annotated pg-router rules use        |
| `pg-conn-jira-*` (the eleven daemon rules)                                                                                                                                                                    | add      | the daemon writes `daemon.log.jsonl` under Loki `service_name` `pg-connector-issue-jira-daemon`                       |
| `pg-conn-beads-budget-denied`, `pg-conn-beads-bd-timeouts`                                                                                                                                                    | leave    | the beads connector's own annotation (where it names a query) is kept; no further stream is known to carry the signal |
| `pg-desk-ingest-failed-old`, `pg-desk-watched-source-not-observed`, `pg-desk-issue-unflagged-members`, `pg-desk-issue-orphan-read-lag`                                                                        | leave    | state-based gauge rules; the log lines do not name the offending row                                                  |
| `pg-ccrec-*` other than the two annotated                                                                                                                                                                     | add      | the recorder logs under `{service_name="pg-claude-code-recorder"}`, as the two annotated rules do                     |
| `pg-gwm-*`, `pa-monitor-scan-stale`                                                                                                                                                                           | leave    | exporter and scan staleness gauges; no Loki stream for them is registered                                             |

"add" decisions are follow-up edits to each rule file's annotations, not part of this change; the
probe already runs any `logql` annotation it finds.
