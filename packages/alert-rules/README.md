# alert-rules

One shared reader for alert rule files, so a test or a check that looks at another package's
rules keeps working when those rules change format. It reads both formats the workspace carries:

- the Grafana provisioning format of today's files (`apiVersion: 1`, `groups[].rules[]`, each rule
  with a `uid` and a `data` pipeline), and
- native Prometheus and Loki rule files (a rule with `alert`; its UID is `labels.rule_uid`).

The reader only reads. Two readings of a rule are equal by UID only.

## API

```go
type Rule struct {
    UID, Title, Engine string // Engine: "grafana", "prometheus", "loki"
    Group, Folder      string
    Interval, For      string            // as written
    KeepFiringFor      string            // keep_firing_for (native) or keepFiringFor (Grafana), as written
    KeepFiringFor      string            // keep_firing_for (native) or keepFiringFor (Grafana), as written
    Expr               string            // Grafana: model.expr of refId A; native: expr
    OtherExprs         map[string]string // Grafana: model.expr of the other refIds, by refId
    Threshold          *float64          // Grafana: evaluator.params[0] of refId C when present
    Labels, Annotations map[string]string
    NoDataState        string // Grafana only
    SourceFile         string
}

func ReadFile(path string, opts ...Option) ([]Rule, error)
func ReadDeleteFile(path string) ([]string, error)
func WithEngine(engine string) Option
func Find(rules []Rule, uid string) (Rule, bool)
func Equal(a, b Rule) bool
```

- `ReadFile` detects the format per rule and returns rules in file order. A native file is
  `prometheus` unless the caller passes `WithEngine("loki")`. A file that is not valid YAML, a rule
  with no uid, or a delete file (`deleteRules` and no `groups`) is an error naming the file. A rule
  file that also carries `deleteRules` entries on top (as the pg-router rule file does) is a rule
  file: read its rules with `ReadFile` and its retirement uids with `ReadDeleteFile`.
- Native mapping: `UID` is `labels.rule_uid`, `Title` is `annotations.title`, `Group` and `Interval`
  come from the group, `Threshold` is nil, `NoDataState` and `Folder` are empty.
- `Rule` may gain fields later; fields are never removed or renamed.

`cmd/alert-rule-uids` prints the uids of a rule file (`--delete` for a delete file) so shell flake
checks read the files through the same reader; it is packaged as `pkgs.alert-rule-uids`.

## Readers

The readers this module serves, and the only ones the alert port cleanup keeps:

- pg-router `internal/alertrules/*_test.go` (they read the native `packages/pg-router/alerting/rules.yaml`)
- the router handlers' `alert_contract_test.go` (`packages/pg-router/cmd/pg-router-handler-ccpool`
  and `packages/pg-router/cmd/pg-router-handler-command`)
- pg-desk `internal/alertrules/*_test.go`
- pa-monitor `internal/alertrules/usage_limits_test.go` (the pa-monitor native rule file)
- pg-desk `internal/httpapi/alert_catalog_test.go`
- the `registeredRuleUIDs` test of `packages/pg-router/cmd/pg-router-probe` (the recorder native rule files)
- the `registeredRuleUIDs` and signals-registration flake checks
  (`test-pg-claude-code-recorder-signals-registration`, `test-pg-gwm-alert-rules`)
- the metrics test of `packages/pg-gwm` (`internal/metrics/grafana_test.go`)
- pg-connector `internal/cli/thread_slack_alert_rule_test.go` (it reads the native
  `packages/pg-connector/alerting/thread-slack/loki-rules.yaml`; every consumer of the
  pg-connector module carries `packages/alert-rules` too, because the pg-connector go.mod replaces it)

A consumer module adds `replace github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/alert-rules => ../alert-rules`
and carries `packages/alert-rules` in its test fileset.

## Tests

`nix build .#checks.<system>.alert-rules-go-tests` runs the module's own tests: a fixture of each
format yields the same rule.
