# Alertmanager alert backend and normalized alert fingerprint

This page documents the `pg-connector-alert-alertmanager` backend, the matching
`pg-router-probe` flags, and the golden fingerprint vector file. Requirement
words (MUST, SHOULD, MAY) are used as in RFC 2119.

## Backend

`pg-connector-alert-alertmanager` is a Tier-2 backend of the alert and
attention capabilities. It is selected by registering it under
`connector.alert`; there is no new triage flag, and `pg-connector alert list
--backend pg-connector-alert-alertmanager` pins it. The Grafana backend stays
for the parallel run.

```mermaid
flowchart LR
  AM[standalone Alertmanager /api/v2/alerts] --> B[pg-connector-alert-alertmanager]
  P[Prometheus ALERTS 7d instant query] --> B
  B --> L[list / show / list_attention]
  B --> H[list_history]
```

### Configuration

The keys live under `backends.pg-connector-alert-alertmanager`:

| Key                     | Default                 | Meaning                                                                                         |
| ----------------------- | ----------------------- | ----------------------------------------------------------------------------------------------- |
| `base_url`              | `http://127.0.0.1:9093` | The Alertmanager base URL.                                                                      |
| `prometheus_url`        | `http://127.0.0.1:9090` | The Prometheus base URL, used by history only.                                                  |
| `merge_gap`             | `15m`                   | A Go duration; gaps strictly shorter than this between firing samples do not split an episode.  |
| `loki_history_fallback` | `false`                 | When true, history ALSO reads `{__name__=~"log_rule:.+"}[7d]`; samples above 0 count as firing. |
| `queries`               | none                    | Named matcher sets, applied client-side to the alert labels.                                    |
| `attention_query`       | unset                   | The name in `queries` that `list_attention` uses; unset means every active alert.               |

The Grafana backend gains a boolean `list_enabled` (default `true`). The cutover
registers the Alertmanager backend and sets
`backends.pg-connector-alert-grafana.list_enabled = false`; the Grafana backend
then answers an empty list, show and attention set, and keeps serving history.

### Alerts

- The alert `id` is `alertmanager:<Alertmanager fingerprint>`.
- List includes suppressed alerts. `attributes["detail.state"]` is `active` or
  `suppressed`.
- `extensions.alertmanager` is `{"state", "rule_uid", "inhibited_by",
"inhibited_by_unresolved", "generator_url"}`. `inhibited_by` lists the cause
  rule_uids (sorted, de-duplicated); `inhibited_by_unresolved` lists the
  `inhibitedBy` fingerprints that name no listed alert. An unresolved cause
  MUST NOT make the alert active.
- `rule_uid` is the `rule_uid` label, falling back to `__alert_rule_uid__`.
- `list_attention` MUST drop suppressed alerts.

### History

History is ONE Prometheus instant query returning the raw range vector
`ALERTS{alertstate="firing"}[7d]`, never a range query. Each series is one
episode identity; `rule_id` is the `rule_uid` label (falling back to
`alertname`) and the attributes are `label.<k>` for every label except
`alertname`, `alertstate` and `__name__`. Consecutive samples with a gap
strictly below `merge_gap` are one episode; `started_at` is the first sample of
the run and `ended_at` its last sample, absent when that sample is within
`merge_gap` of now. At most 1000 episodes are returned (the oldest are dropped
and `truncated` is set). History can be shorter than 7 days when the Prometheus
size cap bites.

## pg-router-probe

| Flag                 | Default                 | Meaning                                                                     |
| -------------------- | ----------------------- | --------------------------------------------------------------------------- |
| `--alert-source`     | `grafana`               | `grafana` reads `--grafana-url`; `alertmanager` reads `--alertmanager-url`. |
| `--alertmanager-url` | `http://127.0.0.1:9093` | The standalone Alertmanager base URL.                                       |

With `--alert-source alertmanager` the probe takes identity from `rule_uid`,
files escalations for active alerts only, and skips a suppressed alert
explicitly, logging its cause rule_uids on stderr. The rule's `summary`
annotation is rendered where the Grafana source rendered the `__values__`
current value, and the link is the instance's `generatorURL`.

## Normalized fingerprint

```text
<rule_uid>|<k=v pairs sorted by key, joined with commas, no escaping>
```

The pairs are the alert's labels minus: every `__name__`-style label,
`alertname`, `grafana_folder`, `rule_uid`, `inhibited_by`, `escalation`,
`datasource_uid`, `ref_id`, the Prometheus external label key `origin`, and the
emitter build labels (`process_runtime_version`, `process_runtime_name`,
`process_runtime_description`, `service_version`, `otel_scope_name`,
`otel_scope_version`, `telemetry_sdk_name`, `telemetry_sdk_version`,
`telemetry_sdk_language`).

Both consumers MUST compare `normalize(stored)` (the primary fingerprint and
every alias) with `normalize(live)` and MUST write the normalized form on new
beads. `normalize` drops the excluded labels, including the continuation
fragments of a dropped value that contained a comma, sorts the remaining pairs,
and MUST be idempotent on an already-normalized value. No migration of stored
fingerprints is performed.

## Golden vectors

`packages/pg-connector/testdata/alert-fingerprint-vectors.json` is the ONE golden
vector file. Every implementation (this module's backend, `pg-router-probe`, and
the deployment repo's triage) MUST run it:

```json
{
  "excluded_labels": ["alertname", "..."],
  "cases": [
    {
      "name": "...",
      "rule_uid": "...",
      "labels": {},
      "stored": "...",
      "want": "..."
    }
  ]
}
```

For each case, the fingerprint of `rule_uid` and `labels` MUST equal `want`,
`normalize(stored)` MUST equal `want`, and `normalize(want)` MUST equal `want`.
Each implementation hard-codes the excluded set (including `origin`) and a test
MUST assert that its own list equals `excluded_labels`.
