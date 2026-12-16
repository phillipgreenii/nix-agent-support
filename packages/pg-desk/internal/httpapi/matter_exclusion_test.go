package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/matter"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

// meServe returns the dashboard payload and the /metrics body of a store with
// one interpretation row and, when withMatter, open matter 1 including it.
func meServe(t *testing.T, withMatter bool) (dashboard, metrics string) {
	t.Helper()
	const repo = "acme/widgets"
	s := store.OpenForTest(t)
	mustUpsertInterpretation(t, s, store.Interpretation{
		Repo: repo, EntityType: "pr", EntityID: repo + "#1",
		Panel: PanelMineAwaitingMe, AsOf: "2026-09-16T12:00:00Z",
	})
	mustSetMeta(t, s, store.MetaKeyLastHeartbeat, "2026-09-16T12:00:00Z")
	if withMatter {
		f := matter.Facts{
			Title: "ship ABC-9", Status: "open", CreatedAt: "2026-09-01T00:00:00Z", CreatedBy: "example-actor",
			Links: []matter.Link{{Relation: matter.RelIncludes, Target: matter.Target{Type: "pr", ID: repo + "#1"}}},
		}
		b, err := json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		s.SeedMatterForTest(t, repo, 1, b, true, "2026-09-01T00:00:00Z", matter.LinkRows(f)...)
	}
	setClock(t, time.Date(2026, 9, 16, 12, 0, 30, 0, time.UTC))
	cfg := testConfig()
	cfg.Repos = []config.RepoConfig{{Remote: repo}}
	handler, err := NewHandler(context.Background(), s, cfg)
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	get := func(path string) string {
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil))
		if rr.Code != http.StatusOK {
			t.Fatalf("%s: status %d: %s", path, rr.Code, rr.Body.String())
		}
		return rr.Body.String()
	}
	return get("/api/v1/dashboard"), get("/metrics")
}

// INV-MATTER-22 and INV-MATTER-23: the dashboard and HTTP API payload
// (attention included) is the same with a matter in the store as without one,
// and no /metrics series carries the type matter.
func TestServeSkipsMatter(t *testing.T) {
	dashWithout, _ := meServe(t, false)
	dashWith, metricsWith := meServe(t, true)
	if dashWith != dashWithout {
		t.Errorf("dashboard payload changed with a matter in the store:\nwith    %s\nwithout %s", dashWith, dashWithout)
	}
	for _, line := range strings.Split(metricsWith, "\n") {
		if strings.Contains(line, `="matter"`) {
			t.Errorf("metric series labelled matter: %s", line)
		}
	}
}
