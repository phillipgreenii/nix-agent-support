// backend.go: Backend implements pkg/provider/alert.Provider (Show/List) and
// pkg/provider/attention.Provider against the standalone Alertmanager's v2
// alerts API.
//
// Binding decisions:
//
//   - List includes SUPPRESSED alerts (silenced or inhibited) next to the
//     active ones: a suppressed alert means a source is firing. The state is
//     attributes["detail.state"] ("active" or "suppressed") and the typed
//     extensions.alertmanager carries state, rule_uid, inhibited_by (the cause
//     rule_uids, sorted and de-duplicated), inhibited_by_unresolved (the
//     Alertmanager fingerprints that name no listed alert) and generator_url.
//     An unresolvable inhibitedBy fingerprint never makes the alert active.
//   - The whole alert set is fetched ONCE per call, unfiltered; queries are
//     applied client-side so an inhibitedBy fingerprint still resolves when
//     the cause alert is outside the query.
//   - Attention drops suppressed alerts: a suppressed symptom must not notify.
//   - Alert ids are "alertmanager:<Alertmanager fingerprint>" (INV-ALERT-3).
//   - Failure semantics: unreachable / HTTP error / malformed response answer
//     unavailable; reachable-and-empty is a successful empty result. Stale is
//     always false.
//   - No AuthChecker: neither source needs a credential.
package internal

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider/alert"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider/attention"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// providerName is Alert.Provider and the id namespace prefix.
const providerName = "alertmanager"

// idPrefix namespaces every alert id (INV-ALERT-3).
const idPrefix = providerName + ":"

// alertType is the AttentionItem.Type this backend emits.
const alertType = "alert"

// Alertmanager instance states this backend maps.
const (
	stateActive     = "active"
	stateSuppressed = "suppressed"
)

// Label names carrying the alerting rule's uid, in preference order.
const (
	ruleUIDLabel    = "rule_uid"
	ruleUIDFallback = "__alert_rule_uid__"
)

// Config defaults.
const (
	defaultBaseURL       = "http://127.0.0.1:9093"
	defaultPrometheusURL = "http://127.0.0.1:9090"
	defaultMergeGap      = 15 * time.Minute
)

// Backend is pg-connector-alert-alertmanager's concrete provider.
type Backend struct {
	transport Transport
	now       func() time.Time
}

// New returns a Backend over t. Production wiring passes NewHTTPClient();
// tests inject a stub.
func New(t Transport) *Backend { return &Backend{transport: t, now: time.Now} }

var (
	_ alert.Provider     = (*Backend)(nil)
	_ attention.Provider = (*Backend)(nil)
)

// backendConfig is the per-backend config block decoded from
// scriptout.ConfigFromContext on every call.
type backendConfig struct {
	BaseURL             string                     `json:"base_url"`
	PrometheusURL       string                     `json:"prometheus_url"`
	MergeGap            string                     `json:"merge_gap"`
	LokiHistoryFallback bool                       `json:"loki_history_fallback"`
	AttentionQuery      string                     `json:"attention_query"`
	Queries             map[string]schema.QueryDef `json:"queries"`

	mergeGap time.Duration
}

func cleanURL(raw, def, key string) (string, error) {
	u := strings.TrimRight(strings.TrimSpace(raw), "/")
	if u == "" {
		return def, nil
	}
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return "", scriptout.WrapError(scriptout.ErrInvalidArgument, "alert-alertmanager: config."+key+" must be an http(s) URL")
	}
	return u, nil
}

func decodeConfig(ctx context.Context) (backendConfig, error) {
	var cfg backendConfig
	raw := scriptout.ConfigFromContext(ctx)
	if len(raw) > 0 {
		if err := scriptout.Decode(raw, &cfg); err != nil {
			return backendConfig{}, scriptout.WrapError(scriptout.ErrInvalidArgument, "alert-alertmanager: decode config: "+err.Error())
		}
	}
	var err error
	if cfg.BaseURL, err = cleanURL(cfg.BaseURL, defaultBaseURL, "base_url"); err != nil {
		return backendConfig{}, err
	}
	if cfg.PrometheusURL, err = cleanURL(cfg.PrometheusURL, defaultPrometheusURL, "prometheus_url"); err != nil {
		return backendConfig{}, err
	}
	cfg.mergeGap = defaultMergeGap
	if s := strings.TrimSpace(cfg.MergeGap); s != "" {
		d, err := time.ParseDuration(s)
		if err != nil || d <= 0 {
			return backendConfig{}, scriptout.WrapError(scriptout.ErrInvalidArgument, fmt.Sprintf("alert-alertmanager: config.merge_gap %q must be a positive duration", cfg.MergeGap))
		}
		cfg.mergeGap = d
	}
	return cfg, nil
}

// ruleUIDOf returns the rule uid of a label set: the rule_uid label, falling
// back to __alert_rule_uid__.
func ruleUIDOf(labels map[string]string) string {
	if v := labels[ruleUIDLabel]; v != "" {
		return v
	}
	return labels[ruleUIDFallback]
}

// alertmanagerExtension is the typed per-provider data under
// extensions.alertmanager.
type alertmanagerExtension struct {
	State                 string   `json:"state"`
	RuleUID               string   `json:"rule_uid"`
	InhibitedBy           []string `json:"inhibited_by"`
	InhibitedByUnresolved []string `json:"inhibited_by_unresolved"`
	GeneratorURL          string   `json:"generator_url"`
}

// listed is one mapped alert with the state attention needs.
type listed struct {
	alert      schema.Alert
	labels     map[string]string
	suppressed bool
}

// fetchAll fetches the whole alert set once and maps every active or
// suppressed instance, resolving inhibitedBy against that same set.
func (b *Backend) fetchAll(ctx context.Context, cfg backendConfig) ([]listed, error) {
	raw, err := b.transport.Alerts(ctx, cfg.BaseURL)
	if err != nil {
		return nil, scriptout.WrapError(scriptout.ErrUnavailable, "alert-alertmanager: "+err.Error())
	}
	byFingerprint := make(map[string]string, len(raw))
	for _, a := range raw {
		if a.Fingerprint != "" {
			byFingerprint[a.Fingerprint] = ruleUIDOf(a.Labels)
		}
	}
	asOf := b.now().UTC().Format(time.RFC3339)
	out := make([]listed, 0, len(raw))
	for _, a := range raw {
		if a.Status.State != stateActive && a.Status.State != stateSuppressed {
			continue // unprocessed: not firing yet
		}
		mapped, err := toSchemaAlert(a, byFingerprint, asOf)
		if err != nil {
			return nil, scriptout.WrapError(scriptout.ErrUnavailable, "alert-alertmanager: malformed alert: "+err.Error())
		}
		out = append(out, listed{alert: mapped, labels: a.Labels, suppressed: a.Status.State == stateSuppressed})
	}
	return out, nil
}

// selectSet applies query (a nil/empty query is everything) to the fetched
// set: matcher sets are ORed, matchers within a set ANDed, deduplicated by id
// in first-seen order. An unparseable element is invalid_argument.
func selectSet(all []listed, query schema.QueryExpr) ([]listed, error) {
	sets := make([][]labelMatcher, 0, len(query))
	for _, el := range query {
		set, err := parseMatcherSet(el)
		if err != nil {
			return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "alert-alertmanager: "+err.Error())
		}
		sets = append(sets, set)
	}
	seen := make(map[string]bool, len(all))
	out := make([]listed, 0, len(all))
	for _, l := range all {
		if seen[l.alert.ID] || !labelsMatchAny(sets, l.labels) {
			continue
		}
		seen[l.alert.ID] = true
		out = append(out, l)
	}
	return out, nil
}

// labelsMatchAny reports whether labels satisfy the query: no sets means
// everything; otherwise the sets are ORed.
func labelsMatchAny(sets [][]labelMatcher, labels map[string]string) bool {
	if len(sets) == 0 {
		return true
	}
	for _, set := range sets {
		if matchesAll(set, labels) {
			return true
		}
	}
	return false
}

func (b *Backend) selected(ctx context.Context, cfg backendConfig, query schema.QueryExpr) ([]listed, error) {
	all, err := b.fetchAll(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return selectSet(all, query)
}

// List implements alert.Provider.List.
func (b *Backend) List(ctx context.Context, query schema.QueryExpr, idsOnly bool) (*schema.AlertListResult, error) {
	cfg, err := decodeConfig(ctx)
	if err != nil {
		return nil, err
	}
	sel, err := b.selected(ctx, cfg, query)
	if err != nil {
		return nil, err
	}
	alerts := make([]schema.Alert, 0, len(sel))
	ids := make([]string, 0, len(sel))
	for _, l := range sel {
		alerts = append(alerts, l.alert)
		ids = append(ids, l.alert.ID)
	}
	res := &schema.AlertListResult{Entities: alerts, PresentIDs: ids, Cursor: nil, Truncated: false}
	if idsOnly {
		res.Entities = nil
	}
	return res, nil
}

// Show implements alert.Provider.Show: the listed alert (active or
// suppressed) with id, or not_found.
func (b *Backend) Show(ctx context.Context, id string) (*schema.Alert, error) {
	cfg, err := decodeConfig(ctx)
	if err != nil {
		return nil, err
	}
	notFound := scriptout.WrapError(scriptout.ErrNotFound, fmt.Sprintf("alert-alertmanager: alert %q is not currently listed", id))
	if !strings.HasPrefix(id, idPrefix) || len(id) == len(idPrefix) {
		return nil, notFound
	}
	all, err := b.fetchAll(ctx, cfg)
	if err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].alert.ID == id {
			return &all[i].alert, nil
		}
	}
	return nil, notFound
}

// ListAttention implements attention.Provider: every ACTIVE alert in the
// attention_query set (unfiltered when unset), one AttentionItem each.
// Suppressed alerts are dropped.
func (b *Backend) ListAttention(ctx context.Context) ([]schema.AttentionItem, error) {
	cfg, err := decodeConfig(ctx)
	if err != nil {
		return nil, err
	}
	var query schema.QueryExpr
	if cfg.AttentionQuery != "" {
		expr, ok := cfg.Queries[cfg.AttentionQuery]
		if !ok {
			return nil, scriptout.WrapError(scriptout.ErrInvalidArgument,
				fmt.Sprintf("alert-alertmanager: attention_query %q is not defined in config.queries", cfg.AttentionQuery))
		}
		query = expr.Expr
	}
	sel, err := b.selected(ctx, cfg, query)
	if err != nil {
		return nil, err
	}
	items := make([]schema.AttentionItem, 0, len(sel))
	for _, l := range sel {
		if l.suppressed {
			continue
		}
		item := toAttentionItem(l.alert)
		item.MatchKey = ruleUIDOf(l.labels)
		items = append(items, item)
	}
	return items, nil
}

// toAttentionItem maps an alert onto the attention wire shape, applying the
// acknowledged lowering (INV-ALERT-8; inert here, Alertmanager sets none).
func toAttentionItem(a schema.Alert) schema.AttentionItem {
	summary := a.Title
	severity := a.Severity
	if a.Acknowledged != nil && *a.Acknowledged {
		summary += " (acknowledged)"
		severity = lowerOneLevel(severity)
	}
	return schema.AttentionItem{Type: alertType, ID: a.ID, Summary: summary, Severity: severity, URL: a.URL}
}

// lowerOneLevel drops s one rank, floored at low; an absent severity stays
// absent (INV-ALERT-4).
func lowerOneLevel(s schema.Severity) schema.Severity {
	switch s {
	case schema.SeverityCritical:
		return schema.SeverityHigh
	case schema.SeverityHigh:
		return schema.SeverityMedium
	case schema.SeverityMedium, schema.SeverityLow:
		return schema.SeverityLow
	default:
		return s
	}
}

// severityFromLabel is a closed table, never defaulted: critical, error,
// warning and info map onto the attention scale; anything else yields "".
func severityFromLabel(v string) schema.Severity {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "critical":
		return schema.SeverityCritical
	case "error":
		return schema.SeverityHigh
	case "warning":
		return schema.SeverityMedium
	case "info":
		return schema.SeverityLow
	default:
		return ""
	}
}

// toSchemaAlert maps one instance onto the shared Alert shape. A missing
// fingerprint or an unparseable startsAt is a malformed response.
// causes maps Alertmanager fingerprint to rule_uid for inhibitedBy.
func toSchemaAlert(a apiAlert, causes map[string]string, asOf string) (schema.Alert, error) {
	if a.Fingerprint == "" {
		return schema.Alert{}, fmt.Errorf("instance has no fingerprint")
	}
	started, err := time.Parse(time.RFC3339Nano, a.StartsAt)
	if err != nil {
		return schema.Alert{}, fmt.Errorf("instance %s: startsAt %q: %w", a.Fingerprint, a.StartsAt, err)
	}
	title := a.Labels["alertname"]
	if title == "" {
		title = a.Fingerprint
	}
	description := a.Annotations["description"]
	if description == "" {
		description = a.Annotations["summary"]
	}

	state := a.Status.State
	attrs := make(map[string]string, len(a.Labels)+len(a.Annotations)+1)
	for k, v := range a.Labels {
		attrs["label."+k] = v
	}
	for k, v := range a.Annotations {
		attrs["annotation."+k] = v
	}
	attrs["detail.state"] = state

	causeSet := map[string]bool{}
	unresolved := map[string]bool{}
	for _, fp := range a.Status.InhibitedBy {
		if uid := causes[fp]; uid != "" {
			causeSet[uid] = true
		} else {
			unresolved[fp] = true
		}
	}
	ext := alertmanagerExtension{
		State:                 state,
		RuleUID:               ruleUIDOf(a.Labels),
		InhibitedBy:           sortedKeys(causeSet),
		InhibitedByUnresolved: sortedKeys(unresolved),
		GeneratorURL:          a.GeneratorURL,
	}
	extJSON, err := json.Marshal(ext)
	if err != nil {
		return schema.Alert{}, fmt.Errorf("marshal extension: %w", err)
	}
	return schema.Alert{
		ID:          idPrefix + a.Fingerprint,
		Provider:    providerName,
		Title:       title,
		Description: description,
		Severity:    severityFromLabel(a.Labels["severity"]),
		Since:       started.UTC().Format(time.RFC3339),
		URL:         a.GeneratorURL,
		Attributes:  attrs,
		Extensions:  map[string]json.RawMessage{providerName: extJSON},
		AsOf:        asOf,
		Stale:       false,
	}, nil
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
