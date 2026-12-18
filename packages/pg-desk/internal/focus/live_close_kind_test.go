package focus

import (
	"encoding/json"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
)

// A finished PR that a configured timeout-cleanup account closed carries the
// "auto-closed by <login>, restorable" text in its live outcome; every other
// close reads as before, and the PR stays finished (terminal) either way.
func TestBuildLiveCloseOutcome(t *testing.T) {
	rules := []config.AutoCloseBotRule{{Login: "Example-Cleanup", Repos: []string{testRepo}}}
	cases := []struct {
		name, state string
		merged      bool
		by          string
		want        string
	}{
		{"auto-timeout", "closed", false, "example-cleanup", "closed, auto-closed by example-cleanup, restorable"},
		{"operator", "closed", false, "someone", "closed"},
		{"unknown closer", "closed", false, "", "closed"},
		{"merged beats the bot", "merged", true, "example-cleanup", "merged"},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			f.cfg.AutoCloseBotRules = rules
			k := Key{"pr", testRepo + "#" + string(rune('1'+i))}
			show := map[string]any{
				"repo": testRepo, "number": i + 1, "title": "Old work", "state": c.state, "merged": c.merged,
				"closed_at": "2026-12-01T10:00:00Z",
			}
			if c.by != "" {
				show["closed_by"] = c.by
			}
			b, _ := json.Marshal(map[string]any{"pr_show": show})
			f.writeEntity(k, string(b), true)
			facts := BuildLive(f.inputs(), []Key{k}, Ranking{}, LiveOptions{}).Facts[k]
			if !facts.Finished || facts.Outcome != c.want {
				t.Errorf("finished=%v outcome=%q, want finished and %q", facts.Finished, facts.Outcome, c.want)
			}
		})
	}
}
