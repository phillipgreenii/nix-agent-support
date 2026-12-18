package config

import (
	"strings"
	"testing"
)

func TestLoadFile_AutoCloseBotRulesLoad(t *testing.T) {
	p := writeYAML(t, t.TempDir(), `
self_login: example-user
repos:
  - remote: example/repo
auto_close_bot_rules:
  - login: Example-Cleanup
    repos: [example/repo, example/other]
`)
	cfg, err := LoadFile(p)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if len(cfg.AutoCloseBotRules) != 1 || cfg.AutoCloseBotRules[0].Login != "Example-Cleanup" || len(cfg.AutoCloseBotRules[0].Repos) != 2 {
		t.Fatalf("rules: %+v", cfg.AutoCloseBotRules)
	}
}

func TestLoadFile_AutoCloseBotRulesDefaultEmpty(t *testing.T) {
	p := writeYAML(t, t.TempDir(), "self_login: example-user\nrepos:\n  - remote: example/repo\n")
	cfg, err := LoadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.AutoCloseBotRules) != 0 {
		t.Fatalf("default must be off for every repo: %+v", cfg.AutoCloseBotRules)
	}
}

func TestLoadFile_InvalidAutoCloseBotRuleFailsLoad(t *testing.T) {
	for name, tc := range map[string]struct{ rule, want string }{
		"no login":   {"  - repos: [a/b]", "login is required"},
		"no repos":   {"  - login: bot", "repos must name at least one"},
		"empty repo": {"  - login: bot\n    repos: [\"\"]", "repository is empty"},
	} {
		t.Run(name, func(t *testing.T) {
			p := writeYAML(t, t.TempDir(), "self_login: example-user\nrepos:\n  - remote: example/repo\nauto_close_bot_rules:\n"+tc.rule+"\n")
			_, err := LoadFile(p)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want containing %q", err, tc.want)
			}
		})
	}
}
