package attentionactions

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const fixture = `{
  "schema_version": 1,
  "actions": [
    {"id": "disk-reclaim-dry-run", "label": "Reclaim disk (dry run)",
     "argv": ["/nix/store/h-pg-disk-reclaimer/bin/pg-disk-reclaimer", "reclaim", "--aggressiveness", "4", "example-cache"],
     "agent": "allowed",
     "env": {"XDG_CONFIG_HOME": "/nix/store/h-cfg"},
     "timeout_seconds": 120},
    {"id": "disk-reclaim-apply", "label": "Reclaim disk",
     "argv": ["/nix/store/h-pg-disk-reclaimer/bin/pg-disk-reclaimer", "reclaim", "--apply", "example-cache"],
     "agent": "human_only", "destructive": true, "requires_interactive": true}
  ],
  "notifier": "pg-osx-notify",
  "rules": [
    {"source": "pg-connector-alert-alertmanager", "type": "alert",
     "match_keys": ["host-disk-low", "host-disk-early-warning"],
     "action_ids": ["disk-reclaim-dry-run", "disk-reclaim-apply"]},
    {"match_keys": ["k2"], "min_severity": "high", "action_ids": ["disk-reclaim-apply"]}
  ]
}`

func write(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "actions.json")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadRoundTripAndDefaults(t *testing.T) {
	res := Load(write(t, fixture), nil)
	if res.Outcome != OutcomeOK || res.Missing() {
		t.Fatalf("outcome = %v err=%v", res.Outcome, res.Err)
	}
	reg := res.Registry
	if reg.Notifier != "pg-osx-notify" || len(reg.Actions) != 2 || len(reg.Rules) != 2 {
		t.Fatalf("unexpected registry: %+v", reg)
	}
	a, ok := reg.Action("disk-reclaim-dry-run")
	if !ok || a.Agent != AgentAllowed || a.TimeoutSeconds != 120 ||
		a.Env["XDG_CONFIG_HOME"] != "/nix/store/h-cfg" || len(a.Argv) != 5 {
		t.Fatalf("dry-run action: %+v", a)
	}
	if a.Confirm || a.Destructive || a.RequiresInteractive || a.Description != "" {
		t.Errorf("bool/string defaults wrong: %+v", a)
	}
	if a.PassEnv == nil || len(a.PassEnv) != 0 {
		t.Errorf("passEnv default = %#v", a.PassEnv)
	}
	b, _ := reg.Action("disk-reclaim-apply")
	if b.Agent != AgentHumanOnly || !b.Destructive || !b.RequiresInteractive ||
		b.TimeoutSeconds != DefaultTimeoutSeconds || b.Env == nil || len(b.Env) != 0 {
		t.Errorf("apply action defaults: %+v", b)
	}
	if _, ok := reg.Action("nope"); ok {
		t.Error("unknown id found")
	}
	if !reflect.DeepEqual(reg.Rules[0].ActionIDs, []string{"disk-reclaim-dry-run", "disk-reclaim-apply"}) ||
		reg.Rules[0].Source != "pg-connector-alert-alertmanager" || reg.Rules[0].Type != "alert" ||
		reg.Rules[1].MinSeverity != "high" || reg.Rules[1].MatchKeys[0] != "k2" {
		t.Errorf("rules: %+v", reg.Rules)
	}
}

func TestOmittedNotifier(t *testing.T) {
	res := Load(write(t, `{"schema_version":1}`), nil)
	if res.Outcome != OutcomeOK || res.Registry.Notifier != "" {
		t.Fatalf("%+v", res)
	}
}

func TestDegradation(t *testing.T) {
	tests := []struct {
		name string
		path func(t *testing.T) string
		want Outcome
	}{
		{"newer schema", func(t *testing.T) string { return write(t, `{"schema_version":2,"actions":[{"id":"x"}]}`) }, OutcomeNewerSchema},
		{"known schema", func(t *testing.T) string { return write(t, `{"schema_version":1}`) }, OutcomeOK},
		{"missing file", func(t *testing.T) string { return filepath.Join(t.TempDir(), "absent.json") }, OutcomeMissing},
		{"unreadable file", func(t *testing.T) string { return t.TempDir() }, OutcomeMissing},
		{"malformed json", func(t *testing.T) string { return write(t, `{not json`) }, OutcomeMalformed},
		{"no schema_version", func(t *testing.T) string { return write(t, `{"actions":[]}`) }, OutcomeMalformed},
		{"non-integer schema_version", func(t *testing.T) string { return write(t, `{"schema_version":1.5}`) }, OutcomeMalformed},
		{"string schema_version", func(t *testing.T) string { return write(t, `{"schema_version":"1"}`) }, OutcomeMalformed},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			res := Load(tc.path(t), slog.New(slog.NewTextHandler(&buf, nil)))
			if res.Outcome != tc.want {
				t.Fatalf("outcome = %v, want %v (err %v)", res.Outcome, tc.want, res.Err)
			}
			if tc.want == OutcomeOK {
				if res.Registry == nil || buf.Len() != 0 {
					t.Errorf("ok load: registry=%v log=%q", res.Registry, buf.String())
				}
				return
			}
			if !res.Missing() || res.Registry != nil || res.Err == nil {
				t.Errorf("degraded result: %+v", res)
			}
			if n := strings.Count(buf.String(), "\n"); n != 1 {
				t.Errorf("want exactly one log line, got %d: %q", n, buf.String())
			}
		})
	}
}

func TestLoadReadsNoEnvironment(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	if res := Load(write(t, fixture), nil); res.Outcome != OutcomeOK {
		t.Fatalf("%+v", res)
	}
}
