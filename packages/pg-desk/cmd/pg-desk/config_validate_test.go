package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeValidateConfig(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestConfigValidateAcceptsValidConfig(t *testing.T) {
	p := writeValidateConfig(t, `self_login: example-user
repos:
  - remote: example/repo
    beads_dir: /nonexistent/beads
auto_close_bot_rules:
  - login: example-bot
    repos: [example/repo]
`)
	var out bytes.Buffer
	if err := runConfigValidate(&out, p); err != nil {
		t.Fatalf("valid config rejected (a missing beads_dir must not matter): %v", err)
	}
	if strings.TrimSpace(out.String()) != "ok" {
		t.Errorf("output = %q, want ok", out.String())
	}
}

func TestConfigValidateRejectsRepoInsteadOfRepos(t *testing.T) {
	p := writeValidateConfig(t, `self_login: example-user
repos:
  - remote: example/repo
auto_close_bot_rules:
  - login: example-bot
    repo: example/repo
`)
	err := runConfigValidate(&bytes.Buffer{}, p)
	if err == nil {
		t.Fatal("config with singular repo accepted")
	}
	if !strings.Contains(err.Error(), "repos must name at least one repository") {
		t.Errorf("error %q lacks the loader message", err)
	}
	if exitCodeFor(err) != 1 {
		t.Errorf("exit code = %d, want 1", exitCodeFor(err))
	}
}

func TestConfigValidateRegisteredOnRoot(t *testing.T) {
	c, _, err := rootCmd.Find([]string{"config", "validate"})
	if err != nil || c.Name() != "validate" {
		t.Fatalf("config validate not registered: %v", err)
	}
}
