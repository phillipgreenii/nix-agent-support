package knownenv

import "testing"

func TestFilterDefaultAllowlist(t *testing.T) {
	snap := map[string]string{
		"HOME":               "/home/u",
		"XDG_DATA_HOME":      "/home/u/.local/share",
		"XDG_CACHE_HOME":     "/home/u/.cache",
		"SECRET_TOKEN":       "/home/u/x", // not allowlisted
		"TMPDIR":             "/tmp/t",
		"PWD":                "/home/u/proj", // deliberately not default
		"CLAUDE_CODE_TMPDIR": "/tmp/c",
	}
	got := Filter(snap, Names(nil))
	for _, k := range []string{"HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "TMPDIR", "CLAUDE_CODE_TMPDIR"} {
		if got[k] != snap[k] {
			t.Errorf("%s: want %q, got %q", k, snap[k], got[k])
		}
	}
	for _, k := range []string{"SECRET_TOKEN", "PWD"} {
		if _, ok := got[k]; ok {
			t.Errorf("%s must not be known by default", k)
		}
	}
}

func TestFilterGuardsUnsafeValues(t *testing.T) {
	for name, v := range map[string]string{
		"empty":     "",
		"relative":  "home/u",
		"dotdot":    "/home/../etc",
		"space":     "/home/a b",
		"glob":      "/home/*",
		"expansion": "/home/$X",
		"cmdsub":    "/home/`id`",
		"newline":   "/home/a\nb",
		"tilde":     "~/x",
	} {
		if got := Filter(map[string]string{"HOME": v}, Names(nil)); len(got) != 0 {
			t.Errorf("%s: value %q must be dropped, got %v", name, v, got)
		}
	}
}

func TestConfigReplacesDefault(t *testing.T) {
	snap := map[string]string{"HOME": "/home/u", "REPO": "/r"}
	got := Filter(snap, Names([]string{"REPO"}))
	if len(got) != 1 || got["REPO"] != "/r" {
		t.Fatalf("config must replace the default: %v", got)
	}
	if got := Filter(snap, Names([]string{})); len(got) != 0 {
		t.Fatalf("explicit empty list disables substitution: %v", got)
	}
	if got := Filter(nil, nil); got == nil || len(got) != 0 {
		t.Fatalf("nil snapshot yields empty non-nil map: %v", got)
	}
}
