package closekind

import (
	"encoding/json"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
)

func TestOf(t *testing.T) {
	rules := []config.AutoCloseBotRule{{Login: "Example-Cleanup", Repos: []string{"Example-Org/example-repo"}}}
	snap := func(state string, merged bool, by string) json.RawMessage {
		b, _ := json.Marshal(map[string]any{
			"repo": "example-org/example-repo", "state": state, "merged": merged,
			"closed_by": by, "closed_at": "2026-12-01T10:00:00Z", "closed_event_id": "CE_1",
		})
		return b
	}
	cases := []struct {
		name  string
		snap  json.RawMessage
		rules []config.AutoCloseBotRule
		want  string
	}{
		{"configured closer, case-insensitive login and repo", snap("closed", false, "example-cleanup"), rules, KindAutoTimeout},
		{"other closer is the operator", snap("closed", false, "someone-else"), rules, KindOperator},
		{"merged beats a configured closer", snap("merged", true, "example-cleanup"), rules, KindMerged},
		{"merged flag with a closed state", snap("closed", true, "example-cleanup"), rules, KindMerged},
		{"unconfigured repo is never auto-timeout", json.RawMessage(`{"repo":"example-org/other","state":"closed","closed_by":"example-cleanup"}`), rules, KindOperator},
		{"no rules at all", snap("closed", false, "example-cleanup"), nil, KindOperator},
		{"missing closer is unknown", snap("closed", false, ""), rules, KindUnknown},
		{"open has no kind", snap("open", false, "example-cleanup"), rules, ""},
		{"undecodable snapshot has no kind", json.RawMessage(`[1`), rules, ""},
		{"empty snapshot has no kind", nil, rules, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Of(c.snap, c.rules).Kind; got != c.want {
				t.Errorf("kind = %q, want %q", got, c.want)
			}
		})
	}
}

func TestOf_CarriesTheEvent(t *testing.T) {
	got := Of(json.RawMessage(`{"repo":"r/x","state":"closed","closed_by":"a","closed_at":"T","closed_event_id":"E"}`), nil)
	if got.By != "a" || got.At != "T" || got.EventID != "E" {
		t.Errorf("info = %+v", got)
	}
}
