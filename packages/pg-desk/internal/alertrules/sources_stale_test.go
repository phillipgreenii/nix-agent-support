package alertrules

import (
	"context"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/freshness"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

// wantSourcesExpr MUST equal the expr of rule pg-desk-sources-stale. It reuses
// the `unless on()` router pause suppression of pg-desk-sync-stale, so
// evalStaleRule models it too.
var wantSourcesExpr = gated30(`(pg_desk_sources_stale - on() group_left() ((count(pg_desk_source_age_seconds{source="pg-connector-issue-jira"} > 900) and on() (max(pg_connector_issue_jira_auth_degraded) > 0)) or vector(0))) unless on() (sum(increase(pg_router_requirement_blocked_seconds_total{role="issue-decider"}[30m])) > 0) unless on() (pg_router_resource_level{resource="router"} == 1)` + loadBackoff)

func TestSourcesStaleRuleExprMatchesModel(t *testing.T) {
	rest := ruleBlockOf(t, "pg-desk-sources-stale")
	r := readRule(t, "pg-desk-sources-stale")
	if want := nativeExpr(wantSourcesExpr, ">= 1"); r.Expr != want {
		t.Errorf("rule expr drifted from the modelled one:\n got %q\nwant %q", r.Expr, want)
	}
	if nd := noDataStateOf(t, "pg-desk-sources-stale"); r.For != "10m" || nd != "OK" || r.Labels["severity"] != "warning" {
		t.Errorf("rule for/noDataState/severity = %q/%q/%q, want 10m/OK/warning", r.For, nd, r.Labels["severity"])
	}
	requireText(t, rest, "for: 10m", "keep_firing_for: 15m", "severity: warning", "router pause")
}

// staleSourcesSeries is pg_desk_sources_stale as pg-desk exports it: the count
// of stale rows in the REAL freshness report built from the given ledger rows.
func staleSourcesSeries(t *testing.T, cfg *config.Config, now time.Time, rows ...freshness.LedgerRow) []series {
	t.Helper()
	st := store.OpenForTest(t)
	if err := freshness.Update(context.Background(), st, rows); err != nil {
		t.Fatal(err)
	}
	rep, err := freshness.Build(context.Background(), st, cfg, now)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, r := range rep.Sources {
		if r.Stale {
			n++
		}
	}
	return []series{{"pg-desk", float64(n)}}
}

func ledger(backend string, success, seen *time.Time) freshness.LedgerRow {
	r := freshness.LedgerRow{Type: "pr", Backend: backend, Query: "mine", RefreshedAt: success}
	if seen != nil {
		r.Consumers = map[string]freshness.LedgerConsumer{"pg-router": {LastSeen: seen}}
	}
	return r
}

func TestOneLiveSourceForcedStaleFires(t *testing.T) {
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) *time.Time { u := now.Add(d); return &u }
	cfg := &config.Config{}
	stale := staleSourcesSeries(
		t, cfg, now,
		ledger("pg-connector-issue-jira", at(-time.Minute), at(-time.Minute)),
		ledger("pg-connector-pr-github", at(-2*time.Hour), at(-time.Minute)), // polled, last success 2h ago
	)
	if !firing(evalStaleRule(stale, nil)) {
		t.Fatalf("one stale live source did not fire (series %v)", stale)
	}
	// A live source that never succeeded is stale too, though it has no age series.
	never := staleSourcesSeries(t, cfg, now, ledger("pg-connector-thread-slack", nil, at(-time.Minute)))
	if !firing(evalStaleRule(never, nil)) {
		t.Fatalf("a live never-succeeded source did not fire (series %v)", never)
	}
	if firing(evalStaleRule(stale, []series{{"pg-router", 1}})) {
		t.Fatal("fired during a router pause")
	}
}

func TestOnlyRetiredGhostRowsDoNotFire(t *testing.T) {
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) *time.Time { u := now.Add(d); return &u }
	ghostSeen := at(-freshness.AbandonedAfter - time.Hour)
	cfg := &config.Config{Freshness: config.FreshnessConfig{RetiredSources: []string{"pr-github"}}}
	got := staleSourcesSeries(
		t, cfg, now,
		ledger("pg-connector-pr-github", nil, ghostSeen),
		ledger("pg-connector-github", at(-time.Minute), at(-time.Minute)),
	)
	if firing(evalStaleRule(got, nil)) {
		t.Fatalf("retired ghost rows fired (series %v)", got)
	}
}
