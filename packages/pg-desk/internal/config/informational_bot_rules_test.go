package config

import (
	"strings"
	"testing"
)

const botRulesHeader = `
self_login: example-user
repos:
  - remote: example/repo
informational_bot_rules:
`

func TestLoadFile_InformationalBotRulesRender(t *testing.T) {
	p := writeYAML(t, t.TempDir(), botRulesHeader+`
  - login: review-bot
    kind: review
    state: APPROVED
    match:
      - body_prefix: "Automated approval from"
  - login: review-bot
    kind: issue-comment
    match:
      - body_prefix: "<!-- marker -->"
      - line_equals: "Decision: none"
      - section_equals: {heading: "### Findings", text: "None."}
`)
	cfg, err := LoadFile(p)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if len(cfg.InformationalBotRules) != 2 {
		t.Fatalf("rules: %+v", cfg.InformationalBotRules)
	}
	r := cfg.InformationalBotRules[1]
	if r.Kind != BotRuleKindIssueComment || len(r.Match) != 3 || r.Match[2].SectionEquals.Text != "None." {
		t.Fatalf("rule 1: %+v", r)
	}
}

func TestLoadFile_InformationalBotRulesDefaultEmpty(t *testing.T) {
	p := writeYAML(t, t.TempDir(), "self_login: example-user\nrepos:\n  - remote: example/repo\n")
	cfg, err := LoadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.InformationalBotRules) != 0 {
		t.Fatalf("default must ignore nothing: %+v", cfg.InformationalBotRules)
	}
}

func TestLoadFile_InvalidInformationalBotRuleFailsLoad(t *testing.T) {
	for name, tc := range map[string]struct{ rule, want string }{
		"no login":         {"  - kind: issue-comment\n    match: [{body_prefix: x}]", "login is required"},
		"bad kind":         {"  - login: b\n    kind: thread\n    match: [{body_prefix: x}]", "kind"},
		"review no state":  {"  - login: b\n    kind: review\n    match: [{body_prefix: x}]", "state is required"},
		"comment w/ state": {"  - login: b\n    kind: issue-comment\n    state: APPROVED\n    match: [{body_prefix: x}]", "state is not allowed"},
		"empty match":      {"  - login: b\n    kind: issue-comment\n    match: []", "match must not be empty"},
		"two fields":       {"  - login: b\n    kind: issue-comment\n    match: [{body_prefix: x, body_equals: y}]", "exactly one"},
		"no field":         {"  - login: b\n    kind: issue-comment\n    match: [{}]", "exactly one"},
		"empty section":    {"  - login: b\n    kind: issue-comment\n    match: [{section_equals: {heading: h}}]", "heading and text"},
	} {
		t.Run(name, func(t *testing.T) {
			p := writeYAML(t, t.TempDir(), botRulesHeader+tc.rule+"\n")
			_, err := LoadFile(p)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v; want containing %q", err, tc.want)
			}
		})
	}
}
