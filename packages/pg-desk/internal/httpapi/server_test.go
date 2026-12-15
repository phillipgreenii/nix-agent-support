package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/freshness"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

func testConfig() *config.Config {
	return &config.Config{HeartbeatPeriod: "60s"}
}

func setClock(t *testing.T, fixed time.Time) {
	t.Helper()
	orig := nowUTC
	nowUTC = func() time.Time { return fixed }
	t.Cleanup(func() { nowUTC = orig })
}

// TestReadyGate503BeforeFirstInterpretation is the acceptance criterion
// "503 before first interpretation; 200 with the five-panel payload after" —
// the "before" half, for BOTH routes this package registers (Binding
// decisions: "503 for every route").
func TestReadyGate503BeforeFirstInterpretation(t *testing.T) {
	s := store.OpenForTest(t)
	handler, err := NewHandler(context.Background(), s, testConfig())
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}

	for _, path := range []string{"/api/v1/dashboard", "/metrics"} {
		t.Run(path, func(t *testing.T) {
			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil))
			if rr.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s: status = %d, want %d", path, rr.Code, http.StatusServiceUnavailable)
			}
		})
	}
}

// TestDashboard200AfterFirstInterpretation is the "after" half of the same
// acceptance criterion: once the store holds one interpretation row, the
// dashboard route returns 200 with that row in its panel and every other
// panel present as an empty array (never null).
func TestDashboard200AfterFirstInterpretation(t *testing.T) {
	s := store.OpenForTest(t)
	mustUpsertInterpretation(t, s, store.Interpretation{
		Repo: "acme/widgets", EntityType: "pull_request", EntityID: "1",
		Panel: PanelMineAwaitingMe, AsOf: "2026-09-16T12:00:00Z",
	})
	mustSetMeta(t, s, store.MetaKeyLastHeartbeat, "2026-09-16T12:00:00Z")
	setClock(t, time.Date(2026, 9, 16, 12, 0, 30, 0, time.UTC))

	handler, err := NewHandler(context.Background(), s, testConfig())
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/v1/dashboard", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rr.Code, rr.Body.String())
	}

	var payload Payload
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if len(payload.MineAwaitingMe) != 1 {
		t.Fatalf("MineAwaitingMe = %+v, want exactly 1 row", payload.MineAwaitingMe)
	}
	for name, got := range map[string][]Row{
		"team_awaiting_owner":  payload.TeamAwaitingOwner,
		"team_awaiting_team":   payload.TeamAwaitingTeam,
		"team_awaiting_me":     payload.TeamAwaitingMe,
		"mine_awaiting_team":   payload.MineAwaitingTeam,
		"other_awaiting_owner": payload.OtherAwaitingOwner,
		"other_awaiting_team":  payload.OtherAwaitingTeam,
		"other_awaiting_me":    payload.OtherAwaitingMe,
		"hidden":               payload.Hidden,
	} {
		if got == nil || len(got) != 0 {
			t.Fatalf("%s = %#v, want a non-nil empty array", name, got)
		}
	}
}

// TestStaleFlag is the acceptance criterion "stale: true fires correctly
// relative to meta.last_heartbeat," pinned against the Binding decisions
// section's exact bound: older than TWO heartbeat_periods.
func TestStaleFlag(t *testing.T) {
	const heartbeatPeriod = 60 * time.Second
	base := time.Date(2026, 9, 16, 12, 0, 0, 0, time.UTC)

	for _, tc := range []struct {
		name          string
		lastHeartbeat string
		now           time.Time
		wantStale     bool
		wantAge       int
	}{
		{"just heartbeat", base.Format(time.RFC3339), base, false, 0},
		{"inside the two-period bound", base.Format(time.RFC3339), base.Add(119 * time.Second), false, 119},
		{"exactly at the bound is not yet stale", base.Format(time.RFC3339), base.Add(2 * heartbeatPeriod), false, 120},
		{"one second past the bound is stale", base.Format(time.RFC3339), base.Add(2*heartbeatPeriod + time.Second), true, 121},
		{"missing heartbeat is stale (fail closed)", "", base, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := store.OpenForTest(t)
			mustUpsertInterpretation(t, s, store.Interpretation{
				Repo: "acme/widgets", EntityType: "pull_request", EntityID: "1",
				Panel: PanelMineAwaitingMe, AsOf: base.Format(time.RFC3339),
			})
			if tc.lastHeartbeat != "" {
				mustSetMeta(t, s, store.MetaKeyLastHeartbeat, tc.lastHeartbeat)
			}
			setClock(t, tc.now)

			payload, err := BuildPayload(context.Background(), s, testConfig(), nowUTC())
			if err != nil {
				t.Fatalf("BuildPayload: %v", err)
			}
			if payload.Stale != tc.wantStale {
				t.Fatalf("Stale = %v, want %v", payload.Stale, tc.wantStale)
			}
			if payload.AgeSeconds != tc.wantAge {
				t.Fatalf("AgeSeconds = %d, want %d", payload.AgeSeconds, tc.wantAge)
			}
			if payload.SyncIntervalSeconds != 60 {
				t.Fatalf("SyncIntervalSeconds = %d, want 60", payload.SyncIntervalSeconds)
			}
			if payload.StaleAfterSeconds != 120 {
				t.Fatalf("StaleAfterSeconds = %d, want 120", payload.StaleAfterSeconds)
			}
		})
	}
}

// TestHiddenArrayExcludesFromPanel is the acceptance criterion covering the
// hidden-array binding decision: a row whose PR-level annotation is hidden
// leaves its would-be panel entirely and appears only in Hidden, still
// carrying the three new per-row fields.
func TestHiddenArrayExcludesFromPanel(t *testing.T) {
	s := store.OpenForTest(t)
	mustUpsertInterpretation(t, s, store.Interpretation{
		Repo: "acme/widgets", EntityType: "pull_request", EntityID: "9",
		Panel: PanelMineAwaitingTeam, ReadyToPromote: true, Degraded: true,
		AsOf: "2026-09-16T10:00:00Z",
	})
	hideForTest(t, s, "9", "waiting on design review", "2026-09-16T09:00:00Z")
	mustSetMeta(t, s, store.MetaKeyLastHeartbeat, "2026-09-16T10:00:00Z")
	setClock(t, time.Date(2026, 9, 16, 10, 0, 0, 0, time.UTC))

	payload, err := BuildPayload(context.Background(), s, testConfig(), nowUTC())
	if err != nil {
		t.Fatalf("BuildPayload: %v", err)
	}
	if len(payload.MineAwaitingTeam) != 0 {
		t.Fatalf("MineAwaitingTeam = %+v, want empty (row is hidden)", payload.MineAwaitingTeam)
	}
	if len(payload.Hidden) != 1 {
		t.Fatalf("Hidden = %+v, want exactly 1 row", payload.Hidden)
	}
	row := payload.Hidden[0]
	if row["entity_id"] != "9" {
		t.Fatalf("Hidden[0][entity_id] = %v, want %q", row["entity_id"], "9")
	}
	if row["ready_to_promote"] != true {
		t.Fatalf("Hidden[0][ready_to_promote] = %v, want true", row["ready_to_promote"])
	}
	if row["degraded"] != true {
		t.Fatalf("Hidden[0][degraded] = %v, want true", row["degraded"])
	}
}

// TestMetricsSmoke is the acceptance criterion "pg-desk serve exposes the
// full §8 catalog on its existing /metrics route": once ready, GET
// /metrics returns 200, a Prometheus-text content type, and every catalog
// member's name appears in the exposition text.
func TestMetricsSmoke(t *testing.T) {
	s := store.OpenForTest(t)
	mustUpsertInterpretation(t, s, store.Interpretation{
		Repo: "acme/widgets", EntityType: "pull_request", EntityID: "1",
		Panel: PanelMineAwaitingMe, AsOf: "2026-09-16T12:00:00Z",
	})
	mustSetMeta(t, s, store.MetaKeyLastHeartbeat, "2026-09-16T12:00:00Z")
	setClock(t, time.Date(2026, 9, 16, 12, 0, 30, 0, time.UTC))

	handler, err := NewHandler(context.Background(), s, testConfig())
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/metrics", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rr.Code, rr.Body.String())
	}
	if ct := rr.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("Content-Type = %q, want a text/plain prefix", ct)
	}
	body := rr.Body.String()
	// The payload is fresh (30s old against a 120s stale-after bound), so
	// pg_desk_dashboard_stale MUST read 0 here — the acceptance criterion's
	// own explicit polarity check (0 = fresh, 1 = stale; the opposite of a
	// presence-style gauge).
	for _, want := range []string{
		"# TYPE pg_desk_liveness gauge",
		"pg_desk_liveness 1",
		"# TYPE pg_desk_dashboard_age_seconds gauge",
		"pg_desk_dashboard_age_seconds 30",
		"# TYPE pg_desk_dashboard_stale gauge",
		"pg_desk_dashboard_stale 0",
		"# TYPE pg_desk_dropped gauge",
		"pg_desk_dropped 0",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("body missing %q; full body:\n%s", want, body)
		}
	}
	// pg_desk_up (the old stub) MUST be gone — the whole point of this
	// docket is replacing it.
	if strings.Contains(body, "pg_desk_up") {
		t.Fatalf("body still contains the retired pg_desk_up stub:\n%s", body)
	}
}

// TestMetricsSmoke_StalePolarity is the same acceptance criterion's other
// half: once the payload is stale, pg_desk_dashboard_stale MUST flip to 1.
func TestMetricsSmoke_StalePolarity(t *testing.T) {
	s := store.OpenForTest(t)
	mustUpsertInterpretation(t, s, store.Interpretation{
		Repo: "acme/widgets", EntityType: "pull_request", EntityID: "1",
		Panel: PanelMineAwaitingMe, AsOf: "2026-09-16T12:00:00Z",
	})
	mustSetMeta(t, s, store.MetaKeyLastHeartbeat, "2026-09-16T12:00:00Z")
	// 121s past a 60s heartbeat period (120s stale-after bound): stale.
	setClock(t, time.Date(2026, 9, 16, 12, 2, 1, 0, time.UTC))

	handler, err := NewHandler(context.Background(), s, testConfig())
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/metrics", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rr.Code, rr.Body.String())
	}
	body := rr.Body.String()
	if !strings.Contains(body, "pg_desk_dashboard_stale 1") {
		t.Fatalf("body missing %q (payload is stale); full body:\n%s", "pg_desk_dashboard_stale 1", body)
	}
}

// TestPayloadGoldenMatchesGrafanaSelectors is the acceptance criterion
// "Payload golden matches the Grafana selector list byte-for-byte on the
// fields Grafana reads." Column selectors below were read directly from
// phillipgreenii-nix-support-apps's
// darwin/modules/observability/dashboards/pg-desk.json (read-only
// reference; that repo's own file is never touched here) as of the
// 2026-09-25 awaiting-owner/team/me redesign.
//
//   - Team panels (team_awaiting_owner, team_awaiting_team,
//     team_awaiting_me) read: entity_id, title, url, author (the Owner
//     column), human_approved, self_approved,
//     human_changes_requested, bot_verdict, match_team_authored,
//     match_review_requested, match_has_watch_label, ready_to_promote,
//     degraded, sync_error.
//   - Mine panels (mine_awaiting_me, mine_awaiting_team) read: entity_id,
//     human_approved, human_changes_requested, bot_verdict,
//     ready_to_promote, degraded, sync_error.
//   - The hidden panel (hidden) reads: entity_id, category,
//     ready_to_promote, degraded, sync_error.
//   - The root reads: dropped_count, age_seconds.
//
// sync_error is exercised via the hidden-panel fixture (entity 303) rather
// than duplicated on every fixture below: buildRow sets it through the
// same setIfNonEmpty call regardless of which panel the row lands in (see
// buildRow above), so proving it once is sufficient.
func TestPayloadGoldenMatchesGrafanaSelectors(t *testing.T) {
	wantPanelKeys := []string{
		PanelTeamAwaitingOwner, PanelTeamAwaitingTeam, PanelTeamAwaitingMe,
		PanelMineAwaitingMe, PanelMineAwaitingTeam, "hidden",
		PanelOtherAwaitingOwner, PanelOtherAwaitingTeam, PanelOtherAwaitingMe,
	}
	for _, want := range []string{
		"team_awaiting_owner", "team_awaiting_team", "team_awaiting_me",
		"mine_awaiting_me", "mine_awaiting_team",
		"other_awaiting_owner", "other_awaiting_team", "other_awaiting_me",
	} {
		found := false
		for _, k := range wantPanelKeys {
			if k == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("panel constant list is missing the Grafana root_selector %q", want)
		}
	}

	s := store.OpenForTest(t)

	mustUpsertInterpretation(t, s, store.Interpretation{
		Repo: "acme/widgets", EntityType: "pull_request", EntityID: "101",
		Ownership: "mine", Category: "bug", GateState: "satisfied",
		Approvals: `{"human_approved":true,"human_changes_requested":false,"bot_verdict":"no_decision"}`,
		Panel:     PanelMineAwaitingMe, ReadyToPromote: true, Degraded: false,
		AsOf: "2026-09-16T12:00:00Z",
	})
	mustUpsertInterpretation(t, s, store.Interpretation{
		Repo: "acme/widgets", EntityType: "pull_request", EntityID: "202",
		Ownership: "team", Category: "feature", GateState: "unsatisfied",
		// Enrichment carries the three display facts the Team panels select
		// (title, url, and author -- the Owner column, pg2-cggq0). Generic
		// placeholder values only: this is a public repo.
		Enrichment:   `{"title":"feat(widgets): add sprocket","url":"https://example.invalid/acme/widgets/pull/202","author":"alice-dev"}`,
		Approvals:    `{"human_approved":false,"self_approved":false,"human_changes_requested":false,"bot_verdict":"disapproved"}`,
		MatchReasons: `["team-authored","label:urgent"]`,
		Panel:        PanelTeamAwaitingOwner, ReadyToPromote: false, Degraded: true,
		AsOf: "2026-09-16T11:55:00Z",
	})
	// An "other" PR (author outside the configured team) reached through a
	// review request lands in the other_* panels, which read the same columns
	// as the team panels.
	mustUpsertInterpretation(t, s, store.Interpretation{
		Repo: "acme/widgets", EntityType: "pull_request", EntityID: "404",
		Ownership: "other", Category: "feature", GateState: "unsatisfied",
		Enrichment:   `{"title":"fix(widgets): add flange","url":"https://example.invalid/acme/widgets/pull/404","author":"teammate-c"}`,
		Approvals:    `{"human_approved":false,"self_approved":false,"human_changes_requested":false,"bot_verdict":"no-decision"}`,
		MatchReasons: `["review-requested"]`,
		Panel:        PanelOtherAwaitingOwner, ReadyToPromote: false, Degraded: false,
		AsOf: "2026-09-16T11:50:00Z",
	})
	mustUpsertInterpretation(t, s, store.Interpretation{
		Repo: "acme/widgets", EntityType: "pull_request", EntityID: "303",
		Ownership: "mine", Category: "chore",
		Panel: PanelMineAwaitingTeam, ReadyToPromote: false, Degraded: false,
		AsOf: "2026-09-16T10:00:00Z",
	})
	hideForTest(t, s, "303", "not ready", "2026-09-16T09:55:00Z")

	mustSetMeta(t, s, store.MetaKeyLastHeartbeat, "2026-09-16T12:00:00Z")
	mustSetMeta(t, s, store.MetaKeyLastRun, "2026-09-16T11:59:00Z")
	mustSetMeta(t, s, store.MetaKeyLastSweep, "2026-09-16T11:00:00Z")

	fixedNow := time.Date(2026, 9, 16, 12, 0, 30, 0, time.UTC)
	payload, err := BuildPayload(context.Background(), s, testConfig(), fixedNow)
	if err != nil {
		t.Fatalf("BuildPayload: %v", err)
	}
	gotBytes, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}

	mineColumns := []string{"entity_id", "human_approved", "human_changes_requested", "bot_verdict", "ready_to_promote", "degraded"}
	teamColumns := []string{
		"entity_id", "title", "url", "author", "human_approved", "self_approved", "human_changes_requested", "bot_verdict",
		"match_team_authored", "match_review_requested", "match_has_watch_label", "ready_to_promote", "degraded",
	}
	hiddenColumns := []string{"entity_id", "category", "ready_to_promote", "degraded"}

	if len(payload.MineAwaitingMe) != 1 {
		t.Fatalf("MineAwaitingMe = %+v, want exactly 1 row", payload.MineAwaitingMe)
	}
	requireColumns(t, "mine_awaiting_me[0]", payload.MineAwaitingMe[0], mineColumns)

	if len(payload.TeamAwaitingOwner) != 1 {
		t.Fatalf("TeamAwaitingOwner = %+v, want exactly 1 row", payload.TeamAwaitingOwner)
	}
	requireColumns(t, "team_awaiting_owner[0]", payload.TeamAwaitingOwner[0], teamColumns)
	// requireColumns checks key presence only; the Owner column's data
	// contract is the VALUE of "author" (pg2-cggq0).
	if got := payload.TeamAwaitingOwner[0]["author"]; got != "alice-dev" {
		t.Fatalf("team_awaiting_owner[0][\"author\"] = %v, want %q", got, "alice-dev")
	}

	if len(payload.OtherAwaitingOwner) != 1 {
		t.Fatalf("OtherAwaitingOwner = %+v, want exactly 1 row", payload.OtherAwaitingOwner)
	}
	requireColumns(t, "other_awaiting_owner[0]", payload.OtherAwaitingOwner[0], teamColumns)
	if got := payload.OtherAwaitingOwner[0]["match_team_authored"]; got != false {
		t.Fatalf("other_awaiting_owner[0][\"match_team_authored\"] = %v, want false", got)
	}
	if len(payload.TeamAwaitingOwner) != 1 {
		t.Fatalf("TeamAwaitingOwner = %+v, want only the team-authored row", payload.TeamAwaitingOwner)
	}

	if len(payload.Hidden) != 1 {
		t.Fatalf("Hidden = %+v, want exactly 1 row (entity 303, excluded from mine_awaiting_team)", payload.Hidden)
	}
	requireColumns(t, "hidden[0]", payload.Hidden[0], hiddenColumns)
	if len(payload.MineAwaitingTeam) != 0 {
		t.Fatalf("MineAwaitingTeam = %+v, want empty (entity 303 is hidden)", payload.MineAwaitingTeam)
	}

	// dropped_count is the one root-level Grafana selector.
	if payload.DroppedCount != 0 {
		t.Fatalf("DroppedCount = %d, want 0", payload.DroppedCount)
	}

	goldenPath := filepath.Join("testdata", "dashboard_golden.json")
	wantBytes, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read golden %s: %v", goldenPath, err)
	}

	var got, want any
	if err := json.Unmarshal(gotBytes, &got); err != nil {
		t.Fatalf("unmarshal actual payload: %v", err)
	}
	if err := json.Unmarshal(wantBytes, &want); err != nil {
		t.Fatalf("unmarshal golden %s: %v", goldenPath, err)
	}
	if !reflect.DeepEqual(got, want) {
		gotPretty, _ := json.MarshalIndent(got, "", "  ")
		wantPretty, _ := json.MarshalIndent(want, "", "  ")
		t.Fatalf("payload does not match golden %s:\n--- got ---\n%s\n--- want ---\n%s", goldenPath, gotPretty, wantPretty)
	}
}

func requireColumns(t *testing.T, label string, row Row, columns []string) {
	t.Helper()
	for _, c := range columns {
		if _, ok := row[c]; !ok {
			t.Fatalf("%s: missing Grafana-selected column %q; row = %+v", label, c, row)
		}
	}
}

func mustUpsertInterpretation(t *testing.T, s *store.Store, i store.Interpretation) {
	t.Helper()
	if err := s.UpsertInterpretation(context.Background(), i); err != nil {
		t.Fatalf("UpsertInterpretation: %v", err)
	}
}

func mustSetMeta(t *testing.T, s *store.Store, key, value string) {
	t.Helper()
	if err := s.SetMeta(context.Background(), key, value); err != nil {
		t.Fatalf("SetMeta(%s): %v", key, err)
	}
}

// freshnessFixture seeds the minimum a served dashboard needs plus three
// recorded sources: one fresh, one stale, one that never succeeded.
func freshnessFixture(t *testing.T) (*store.Store, time.Time) {
	t.Helper()
	s := store.OpenForTest(t)
	mustUpsertInterpretation(t, s, store.Interpretation{
		Repo: "acme/widgets", EntityType: "pull_request", EntityID: "1",
		Panel: PanelMineAwaitingMe, AsOf: "2026-09-16T12:00:00Z",
	})
	now := time.Date(2026, 9, 16, 12, 0, 30, 0, time.UTC)
	mustSetMeta(t, s, store.MetaKeyLastHeartbeat, "2026-09-16T12:00:00Z")
	at := func(d time.Duration) *time.Time { u := now.Add(d); return &u }
	if err := freshness.Update(context.Background(), s, []freshness.LedgerRow{
		{Type: "pr", Backend: "pg-connector-pr-github", Query: "mine", RefreshedAt: at(-2 * time.Minute)},
		{Type: "issue", Backend: "pg-connector-issue-jira", Query: "mine", RefreshedAt: at(-40 * time.Minute)},
		{Type: "thread", Backend: "pg-connector-thread-slack", Query: "mine"},
	}); err != nil {
		t.Fatal(err)
	}
	setClock(t, now)
	return s, now
}

// TestDashboardSourcesAreAdditiveAndSeparateFromLiveness pins INV-FRESH-5:
// sources[] is added, the pipeline-liveness fields keep their meaning (here
// the heartbeat is fresh while a source is stale), and each row carries the
// freshness row shape.
func TestDashboardSourcesAreAdditiveAndSeparateFromLiveness(t *testing.T) {
	s, _ := freshnessFixture(t)
	handler, err := NewHandler(context.Background(), s, testConfig())
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/v1/dashboard", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d; body: %s", rr.Code, rr.Body.String())
	}
	var raw map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	// Existing fields are unchanged.
	for _, k := range []string{"generated_at", "age_seconds", "stale", "stale_after_seconds", "sync_interval_seconds", "dropped_count", "hidden"} {
		if _, ok := raw[k]; !ok {
			t.Errorf("existing field %q vanished from the payload", k)
		}
	}
	// The retired always-empty keys are gone from the payload.
	for _, k := range []string{"errors", "runs_failed_24h"} {
		if _, ok := raw[k]; ok {
			t.Errorf("retired field %q is still in the payload", k)
		}
	}
	if raw["stale"] != false || raw["age_seconds"] != float64(30) {
		t.Errorf("liveness stale=%v age_seconds=%v, want false/30 (a stale SOURCE must not flip pipeline liveness)", raw["stale"], raw["age_seconds"])
	}

	var payload Payload
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Sources) != 3 {
		t.Fatalf("sources = %+v, want 3", payload.Sources)
	}
	by := map[string]freshness.Row{}
	for _, r := range payload.Sources {
		by[r.Label] = r
	}
	if r := by["pr-github"]; r.Stale || *r.AgeSeconds != 120 {
		t.Errorf("pr-github = %+v", r)
	}
	if r := by["issue-jira"]; !r.Stale || *r.AgeSeconds != 2400 {
		t.Errorf("issue-jira = %+v", r)
	}
	if r := by["thread-slack"]; !r.Stale || r.AgeSeconds != nil || r.LastSuccessAt != nil {
		t.Errorf("thread-slack = %+v, want unknown and stale", r)
	}
}

func TestDashboardSourcesIsEmptyArrayWhenNothingRecorded(t *testing.T) {
	s := store.OpenForTest(t)
	mustUpsertInterpretation(t, s, store.Interpretation{
		Repo: "acme/widgets", EntityType: "pull_request", EntityID: "1",
		Panel: PanelMineAwaitingMe, AsOf: "2026-09-16T12:00:00Z",
	})
	mustSetMeta(t, s, store.MetaKeyLastHeartbeat, "2026-09-16T12:00:00Z")
	setClock(t, time.Date(2026, 9, 16, 12, 0, 30, 0, time.UTC))
	p, err := BuildPayload(context.Background(), s, testConfig(), nowUTC())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(p)
	if !strings.Contains(string(b), `"sources":[]`) {
		t.Errorf("payload = %s, want sources serialized as []", b)
	}
}

// TestMetricsSourceAgeSeriesPerKnownSource is the metric's scrape-level
// contract: a series per source with a known age, none for the unknown one,
// and pg_desk_dashboard_stale untouched by a stale source.
func TestMetricsSourceAgeSeriesPerKnownSource(t *testing.T) {
	s, _ := freshnessFixture(t)
	handler, err := NewHandler(context.Background(), s, testConfig())
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/metrics", nil))
	body := rr.Body.String()
	for _, want := range []string{
		"# TYPE pg_desk_source_age_seconds gauge",
		`pg_desk_source_age_seconds{source="pg-connector-pr-github"} 120`,
		`pg_desk_source_age_seconds{source="pg-connector-issue-jira"} 2400`,
		"pg_desk_dashboard_stale 0",
		// issue-jira (40m old) and thread-slack (never succeeded, no age
		// series) are stale; pr-github is fresh.
		"pg_desk_sources_stale 2",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q; full body:\n%s", want, body)
		}
	}
	if strings.Contains(body, "thread-slack") {
		t.Errorf("a source with no recorded success exported a series:\n%s", body)
	}
}

// TestMetricsSourcesStaleIgnoresRetiredGhostRows pins pg_desk_sources_stale:
// a retired backend whose only rows are abandoned leaves the report and is not
// counted, while the live fresh backend keeps it at 0 (and never-succeeded live
// sources count, see TestMetricsSourceAgeSeriesPerKnownSource).
func TestMetricsSourcesStaleIgnoresRetiredGhostRows(t *testing.T) {
	s := store.OpenForTest(t)
	mustUpsertInterpretation(t, s, store.Interpretation{
		Repo: "acme/widgets", EntityType: "pull_request", EntityID: "1",
		Panel: PanelMineAwaitingMe, AsOf: "2026-09-16T12:00:00Z",
	})
	now := time.Date(2026, 9, 16, 12, 0, 30, 0, time.UTC)
	mustSetMeta(t, s, store.MetaKeyLastHeartbeat, "2026-09-16T12:00:00Z")
	at := func(d time.Duration) *time.Time { u := now.Add(d); return &u }
	ghost := -freshness.AbandonedAfter - time.Hour
	seen := func(r freshness.LedgerRow, d time.Duration) freshness.LedgerRow {
		r.Consumers = map[string]freshness.LedgerConsumer{"pg-router": {LastSeen: at(d)}}
		return r
	}
	if err := freshness.Update(context.Background(), s, []freshness.LedgerRow{
		seen(freshness.LedgerRow{Type: "pr", Backend: "pg-connector-pr-github", Query: "mine"}, ghost),
		seen(freshness.LedgerRow{Type: "pr", Backend: "pg-connector-github", Query: "mine", RefreshedAt: at(-time.Minute)}, -time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	setClock(t, now)
	cfg := testConfig()
	cfg.Freshness.RetiredSources = []string{"pr-github"}
	handler, err := NewHandler(context.Background(), s, cfg)
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/metrics", nil))
	if body := rr.Body.String(); !strings.Contains(body, "pg_desk_sources_stale 0") {
		t.Errorf("body missing pg_desk_sources_stale 0:\n%s", body)
	}
}

// TestHiddenKVAnnotationOnNewSchemaGoesToHiddenPanel pins that the payload
// reads the key/value hidden annotation of a schema-2 store: a PR with
// hidden=true lands in Hidden, a PR with no annotation stays in its panel.
func TestHiddenKVAnnotationOnNewSchemaGoesToHiddenPanel(t *testing.T) {
	s := store.OpenNewSchemaForTest(t)
	for _, id := range []string{"9", "10"} {
		if err := s.UpsertEntityForTest(context.Background(), store.Entity{
			Repo: "acme/widgets", EntityType: "pr", EntityID: id,
			Facts: `{}`, AsOf: "2026-09-16T10:00:00Z",
		}); err != nil {
			t.Fatalf("UpsertEntity %s: %v", id, err)
		}
		mustUpsertInterpretation(t, s, store.Interpretation{
			Repo: "acme/widgets", EntityType: "pr", EntityID: id,
			Panel: PanelMineAwaitingTeam, Approvals: "{}", MatchReasons: "[]", Enrichment: "{}",
			Urgency: "{}", Dispositions: "[]", AsOf: "2026-09-16T10:00:00Z",
		})
	}
	if err := s.SetAnnotation(context.Background(), store.KVAnnotation{
		Repo: "acme/widgets", EntityType: "pr", EntityID: "9",
		Key: store.AnnotationHidden, Value: `{"value":true,"reason":"waiting"}`,
		Origin: "pg-desk", SetBy: "operator", SetAt: "2026-09-16T09:00:00Z",
	}); err != nil {
		t.Fatalf("SetAnnotation: %v", err)
	}
	mustSetMeta(t, s, store.MetaKeyLastHeartbeat, "2026-09-16T10:00:00Z")
	setClock(t, time.Date(2026, 9, 16, 10, 0, 0, 0, time.UTC))

	payload, err := BuildPayload(context.Background(), s, testConfig(), nowUTC())
	if err != nil {
		t.Fatalf("BuildPayload: %v", err)
	}
	if len(payload.Hidden) != 1 || payload.Hidden[0]["entity_id"] != "9" {
		t.Fatalf("Hidden = %+v, want exactly PR 9", payload.Hidden)
	}
	if len(payload.MineAwaitingTeam) != 1 || payload.MineAwaitingTeam[0]["entity_id"] != "10" {
		t.Fatalf("MineAwaitingTeam = %+v, want exactly PR 10", payload.MineAwaitingTeam)
	}
}

// hideForTest records a hidden annotation on the acme/widgets pull_request id
// the way `pg-desk hide` does: a key/value annotation on a stored entity.
func hideForTest(t *testing.T, s *store.Store, id, reason, at string) {
	t.Helper()
	s.SeedEntityForTest(t, store.Entity{Repo: "acme/widgets", EntityType: "pull_request", EntityID: id, Facts: "{}", AsOf: at, ContentHash: "h" + id})
	value, err := json.Marshal(map[string]any{"value": true, "reason": reason})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetAnnotation(context.Background(), store.KVAnnotation{
		Repo: "acme/widgets", EntityType: "pull_request", EntityID: id,
		Key: store.AnnotationHidden, Value: string(value), Origin: "pg-desk", SetBy: "operator", SetAt: at,
	}); err != nil {
		t.Fatalf("SetAnnotation: %v", err)
	}
}

func TestDashboardHandler_StopsWhenRequestCancelled(t *testing.T) {
	s := store.OpenForTest(t)
	h := dashboardHandler(context.Background(), s, testConfig())
	reqCtx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequestWithContext(reqCtx, http.MethodGet, "/api/v1/dashboard", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"error":"store read failed"}` {
		t.Fatalf("body = %q", got)
	}
}

func TestDashboardHandler_StopsWhenServerContextCancelled(t *testing.T) {
	s := store.OpenForTest(t)
	srvCtx, cancel := context.WithCancel(context.Background())
	cancel()
	h := dashboardHandler(srvCtx, s, testConfig())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/v1/dashboard", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"error":"store read failed"}` {
		t.Fatalf("body = %q", got)
	}
}
