package exporter

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/obs"
)

// TestScrapeOutputPinned pins the full scrape of a registry in its standard
// startup state plus a fixed set of observations: every metric name, label
// set, type, help text and value the alert rules and dashboards read. The
// golden holds the lines sorted, so the order families are written in is free
// to change while a renamed, dropped or retyped series fails. Set
// UPDATE_SCRAPE_GOLDEN=1 to rewrite it after a deliberate contract change.
func TestScrapeOutputPinned(t *testing.T) {
	o := obs.New(nil)
	o.Reg.Add(obs.MRequestsTotal, map[string]string{"client": "other", "op": "status", "outcome": "ok"}, 2)
	o.Reg.Add(obs.MDroppedBytes, map[string]string{"reason": obs.ReasonTrimmed}, 17)
	o.Reg.SetCounter(obs.MProcessCPUSeconds, nil, 1.5)
	o.Reg.SetCounter(obs.MProcessCPUSeconds, nil, 1.25) // below the current value: ignored
	o.Reg.Set(obs.MHeartbeat, nil, 1.7e9)
	o.Reg.Set(obs.MWALBytes, nil, 4096)
	o.Reg.Set(obs.MConversationsByStage, map[string]string{"stage": "live"}, 3)
	o.Reg.AddGauge(obs.MRequestsInFlight, map[string]string{"op": "status"}, 2)
	o.Reg.AddGauge(obs.MRequestsInFlight, map[string]string{"op": "status"}, -1)
	o.Reg.Observe(obs.MCopyLagHistogram, 0.3)
	o.Reg.ObserveL(obs.MQueryDuration, map[string]string{"op": "status"}, 0.003)
	o.Reg.ObserveL(obs.MQueryDuration, map[string]string{"op": "status"}, 3)
	o.Reg.ObserveL(obs.MLoopDuration, map[string]string{"loop": obs.LoopSettleTick}, 0.2)

	srv := httptest.NewServer(Handler(o.Reg, nil))
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/metrics") //nolint:noctx // local test server
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)

	lines := strings.Split(strings.TrimSpace(string(body)), "\n")
	sort.Strings(lines)
	got := strings.Join(lines, "\n") + "\n"

	const golden = "testdata/scrape.golden"
	if os.Getenv("UPDATE_SCRAPE_GOLDEN") == "1" {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		gl, wl := strings.Split(got, "\n"), strings.Split(string(want), "\n")
		gs, ws := map[string]bool{}, map[string]bool{}
		for _, l := range gl {
			gs[l] = true
		}
		for _, l := range wl {
			ws[l] = true
		}
		for _, l := range wl {
			if !gs[l] {
				t.Errorf("missing line: %s", l)
			}
		}
		for _, l := range gl {
			if !ws[l] {
				t.Errorf("unexpected line: %s", l)
			}
		}
		t.Fatalf("scrape differs from %s", golden)
	}
}
