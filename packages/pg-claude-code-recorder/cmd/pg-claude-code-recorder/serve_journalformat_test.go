package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/testkit"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/wire"
)

const (
	newerLine   = `; a newer pg-claude-code-recorder wrote this state directory: run that version or a newer one, or restore the pre-migration backup with its runbook; do not run rebuild and do not delete journal.format`
	damagedLine = `; journal.format is damaged or was edited by hand: find out which pg-claude-code-recorder version last wrote this state directory before changing it; do not run rebuild and do not delete journal.format`
)

// refusedStateDir is a closed state directory whose journal.format holds
// content, with a config file pointing at it and no daemon listening.
func refusedStateDir(t *testing.T, content string) (dir string, env map[string]string) {
	t.Helper()
	k := testkit.New(t)
	if err := k.Store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(k.Dir, store.JournalFormatName), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(shortDir(t), "c.toml")
	cfg := fmt.Sprintf("stateDir = %q\nclaudeDir = %q\nsocket = %q\n", k.Dir, testkit.ClaudeDir, filepath.Join(shortDir(t), "r.sock"))
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	return k.Dir, map[string]string{config.EnvConfig: cfgPath}
}

func TestServeRefusesANewerOrDamagedJournalFormat(t *testing.T) {
	for _, c := range []struct {
		name, content, line string
		found               float64
		raw                 any
	}{
		{name: "newer", content: "2\n", line: newerLine, found: 2},
		{name: "damaged", content: "abc", line: damagedLine, raw: "abc"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, env := refusedStateDir(t, c.content)
			a, _, errw := testApp(env)
			if code := a.run([]string{"serve"}); code != wire.ExitJournalNewer {
				t.Fatalf("exit %d, want %d: %s", code, wire.ExitJournalNewer, errw.String())
			}
			var evs []map[string]any
			for _, m := range jsonLogLines(t, errw.String()) {
				if m["event"] == "journal_format_newer" {
					evs = append(evs, m)
				}
				if m["event"] == "open_failed" {
					t.Fatalf("generic open_failed logged: %v", m)
				}
			}
			if len(evs) != 1 {
				t.Fatalf("%d events in %s", len(evs), errw.String())
			}
			ev := evs[0]
			// The daemon logger renames the "file" attribute to "file_id".
			file, _ := ev["file_id"].(string)
			if ev["found"] != c.found || ev["known"] != float64(store.JournalFormat) || ev["raw"] != c.raw || filepath.Base(file) != store.JournalFormatName {
				t.Fatalf("event %v", ev)
			}
			if !strings.Contains(errw.String(), "error: journal_format_newer\n") || !strings.Contains(errw.String(), c.line+"\n") {
				t.Fatalf("stderr %q", errw.String())
			}
		})
	}
}

// errorObject returns the single --json error object on stderr.
func errorObject(t *testing.T, raw string) map[string]any {
	t.Helper()
	var objs []map[string]any
	for _, l := range strings.Split(raw, "\n") {
		var m map[string]any
		if json.Unmarshal([]byte(l), &m) == nil && m["error"] != nil {
			objs = append(objs, m)
		}
	}
	if len(objs) != 1 {
		t.Fatalf("%d error objects in %q", len(objs), raw)
	}
	return objs[0]
}

func TestRebuildAndRepairDuplicatesRefuseANewerJournalFormat(t *testing.T) {
	for _, cmd := range []string{"rebuild", "repair-duplicates"} {
		t.Run(cmd, func(t *testing.T) {
			dir, env := refusedStateDir(t, "2\n")
			dbPath := filepath.Join(dir, store.DBName)
			before, err := os.ReadFile(dbPath)
			if err != nil {
				t.Fatal(err)
			}

			a, _, errw := testApp(env)
			if code := a.run([]string{cmd}); code != wire.ExitJournalNewer {
				t.Fatalf("exit %d, want %d: %s", code, wire.ExitJournalNewer, errw.String())
			}
			if !strings.Contains(errw.String(), "error: journal_format_newer\n") || !strings.Contains(errw.String(), newerLine+"\n") {
				t.Fatalf("stderr %q", errw.String())
			}

			a, _, errw = testApp(env)
			if code := a.run([]string{cmd, "--json"}); code != wire.ExitJournalNewer {
				t.Fatalf("--json exit %d: %s", code, errw.String())
			}
			obj := errorObject(t, errw.String())
			msg, _ := obj["message"].(string)
			if obj["error"] != "journal_format_newer" || obj["exit"] != float64(21) || !strings.HasSuffix(msg, newerLine) {
				t.Fatalf("object %v", obj)
			}

			// index.db is byte for byte what it was, so it carries no
			// unfinished-rebuild marker either.
			after, err := os.ReadFile(dbPath)
			if err != nil || string(after) != string(before) {
				t.Fatalf("%s changed index.db: %v", cmd, err)
			}
			if _, err := os.Stat(dbPath + ".pre-rebuild"); err == nil {
				t.Fatal("a rebuild began")
			}
		})
	}
}
