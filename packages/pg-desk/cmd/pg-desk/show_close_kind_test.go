package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

// closedPRFacts is a PR snapshot in the given state with the connector's close
// event members.
func closedPRFacts(state string, merged bool, by string) string {
	snap := map[string]any{
		"id": "o/r#7", "repo": "o/r", "number": 7, "title": "Old work", "state": state, "merged": merged,
		"url": "https://code.example/o/r/pull/7", "head_sha": "abc1234",
		"closed_at": "2026-12-01T10:00:00Z", "closed_event_id": "CE_7",
	}
	if by != "" {
		snap["closed_by"] = by
	}
	b, _ := json.Marshal(map[string]any{"pr_show": snap})
	return string(b)
}

func closeKindView(t *testing.T, rules []config.AutoCloseBotRule, facts string) (decorations map[string]any, human string) {
	t.Helper()
	open, seed := seedLinkStore(t)
	cfg := openTestConfig("o/r")
	cfg.AutoCloseBotRules = rules
	withOpenSeams(t, cfg, open)
	if _, err := seed.WriteEntityWithLog(context.Background(), store.Entity{Repo: "o/r", EntityType: "pr", EntityID: "o/r#7", Facts: facts, AsOf: "2026-12-01T11:00:00Z"},
		0, []string{"reconcile"}, "pg-connector", "2026-12-01T11:00:00Z"); err != nil {
		t.Fatal(err)
	}
	out, _, err := runTypedShowCmd(t, "pr", "7", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Decorations map[string]any `json:"decorations"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatal(err)
	}
	human, _, err = runTypedShowCmd(t, "pr", "7")
	if err != nil {
		t.Fatal(err)
	}
	return v.Decorations, human
}

func TestTypedShowCloseKind(t *testing.T) {
	rules := []config.AutoCloseBotRule{{Login: "Example-Cleanup", Repos: []string{"o/r"}}}
	cases := []struct {
		name  string
		rules []config.AutoCloseBotRule
		facts string
		kind  string
		human string
	}{
		{"auto-timeout", rules, closedPRFacts("closed", false, "example-cleanup"), "auto-timeout", "auto-closed by example-cleanup, restorable"},
		{"operator", rules, closedPRFacts("closed", false, "someone"), "operator", "closed: operator"},
		{"merged beats the bot", rules, closedPRFacts("merged", true, "example-cleanup"), "merged", ""},
		{"no rules configured", nil, closedPRFacts("closed", false, "example-cleanup"), "operator", "closed: operator"},
		{"unknown closer", rules, closedPRFacts("closed", false, ""), "unknown", "closed: unknown"},
		{"open", rules, closedPRFacts("open", false, "example-cleanup"), "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dec, human := closeKindView(t, c.rules, c.facts)
			got, _ := dec["close_kind"].(string)
			if got != c.kind {
				t.Errorf("close_kind = %q, want %q (decorations %v)", got, c.kind, dec)
			}
			if c.kind == "" {
				for _, k := range []string{"close_kind", "closed_by", "closed_at", "closed_event_id"} {
					if _, has := dec[k]; has {
						t.Errorf("an open PR carries decorations.%s", k)
					}
				}
			}
			if c.kind != "" && c.kind != "unknown" && dec["closed_event_id"] != "CE_7" {
				t.Errorf("closed_event_id = %v, want CE_7", dec["closed_event_id"])
			}
			if c.human != "" && !strings.Contains(human, c.human) {
				t.Errorf("human output lacks %q:\n%s", c.human, human)
			}
		})
	}
}
