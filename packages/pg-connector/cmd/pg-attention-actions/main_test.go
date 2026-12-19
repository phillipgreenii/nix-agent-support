package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const registry = `{
  "schema_version": 1,
  "actions": [
    {"id": "a1", "label": "Dry run", "agent": "allowed", "timeout_seconds": 60,
     "argv": ["/nix/store/h-x/bin/tool", "reclaim", "two words", "it's", "a;b", "$HOME", ""]},
    {"id": "a2", "label": "Apply", "agent": "human_only", "destructive": true,
     "requires_interactive": true, "confirm": true,
     "argv": ["/nix/store/h-x/bin/tool", "--apply"]}
  ]
}`

func writeReg(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "actions.json")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func exec(t *testing.T, reg string, args ...string) (int, string, string) {
	t.Helper()
	var o, e bytes.Buffer
	code := execute(args, reg, nil, &o, &e)
	return code, o.String(), e.String()
}

func TestGrammar(t *testing.T) {
	bad := [][]string{
		{},
		{"bogus"},
		{"show"},
		{"show", "a1", "a2"},
		{"show", "--json"},
		{"show", "--jso", "a1"},
		{"show", "--json=true", "a1"},
		{"show", "-json", "a1"},
		{"show", "a1", "--json"},
		{"show", "--json", "--json", "a1"},
		{"list", "extra"},
		{"list", "--json", "extra"},
		{"list", "--jso"},
		{"list", "--json=1"},
		{"run"},
		{"run", "a1", "-human"},
		{"run", "a1", "--Human"},
		{"run", "a1", "--human=yes"},
		{"run", "a1", "--hum"},
		{"run", "a1", "--human", "--human"},
		{"run", "a1", "--notify", "--notify"},
		{"run", "a1", "--client", "x", "--client", "y"},
		{"run", "a1", "--client"},
		{"run", "a1", "--client", "--human"},
		{"run", "a1", "--client=x"},
		{"run", "a1", "extra"},
		{"run", "--human", "a1"},
		{"run", "a1", "--human", "extra"},
	}
	reg := writeReg(t, registry)
	for _, args := range bad {
		code, out, _ := exec(t, reg, args...)
		if code != 2 || out != "" {
			t.Errorf("%q: exit %d out %q, want exit 2 and no output", args, code, out)
		}
	}
	good := []struct {
		args []string
		want command
	}{
		{[]string{"show", "a1"}, command{verb: verbShow, ids: []string{"a1"}}},
		{[]string{"show", "--json", "a1", "a2"}, command{verb: verbShowJSON, ids: []string{"a1", "a2"}}},
		{[]string{"list"}, command{verb: verbList}},
		{[]string{"list", "--json"}, command{verb: verbListJSON}},
		{[]string{"run", "a1"}, command{verb: verbRun, ids: []string{"a1"}}},
		{
			[]string{"run", "a1", "--human", "--client", "menubar", "--notify"},
			command{verb: verbRun, ids: []string{"a1"}, human: true, client: "menubar", notify: true},
		},
		{
			[]string{"run", "a1", "--notify", "--client", "c", "--human"},
			command{verb: verbRun, ids: []string{"a1"}, human: true, client: "c", notify: true},
		},
	}
	for _, g := range good {
		got, err := parseArgs(g.args)
		if err != nil || got.verb != g.want.verb || strings.Join(got.ids, ",") != strings.Join(g.want.ids, ",") ||
			got.human != g.want.human || got.notify != g.want.notify || got.client != g.want.client {
			t.Errorf("%q: got %+v err %v, want %+v", g.args, got, err, g.want)
		}
	}
}

func TestShowQuoting(t *testing.T) {
	code, out, _ := exec(t, writeReg(t, registry), "show", "a1")
	want := "/nix/store/h-x/bin/tool reclaim 'two words' 'it'\\''s' 'a;b' '$HOME' ''\n"
	if code != 0 || out != want {
		t.Fatalf("exit %d out %q, want %q", code, out, want)
	}
}

func TestShowUnknown(t *testing.T) {
	code, out, errOut := exec(t, writeReg(t, registry), "show", "nope")
	if code != 2 || out != "" || !strings.Contains(errOut, "nope") {
		t.Fatalf("exit %d out %q err %q", code, out, errOut)
	}
}

func TestShowJSON(t *testing.T) {
	reg := writeReg(t, registry)
	code, out, _ := exec(t, reg, "show", "--json", "nope", "a2", "a1", "a2")
	if code != 0 {
		t.Fatal(code)
	}
	var arr []map[string]any
	if err := json.Unmarshal([]byte(out), &arr); err != nil {
		t.Fatalf("not one JSON array: %v: %q", err, out)
	}
	if len(arr) != 2 || arr[0]["id"] != "a2" || arr[1]["id"] != "a1" {
		t.Fatalf("got %v", arr)
	}
	if arr[1]["timeout_seconds"] != float64(60) || arr[0]["timeout_seconds"] != float64(300) {
		t.Errorf("timeouts: %v", arr)
	}
	for _, k := range []string{"id", "label", "agent", "confirm", "destructive", "requires_interactive", "timeout_seconds"} {
		if _, ok := arr[0][k]; !ok {
			t.Errorf("missing field %s", k)
		}
	}
	if strings.Contains(out, "argv") || strings.Contains(out, "/nix/store") {
		t.Errorf("argv leaked: %s", out)
	}
	code, out, _ = exec(t, reg, "show", "--json", "nope", "also-nope")
	if code != 0 || strings.TrimSpace(out) != "[]" {
		t.Errorf("none known: exit %d out %q", code, out)
	}
}

func TestListJSONAndPlain(t *testing.T) {
	reg := writeReg(t, registry)
	code, out, _ := exec(t, reg, "list", "--json")
	var arr []map[string]any
	if code != 0 || json.Unmarshal([]byte(out), &arr) != nil || len(arr) != 2 {
		t.Fatalf("exit %d out %q", code, out)
	}
	if _, ok := arr[0]["timeout_seconds"]; ok || strings.Contains(out, "argv") {
		t.Errorf("unexpected fields: %s", out)
	}
	if arr[1]["destructive"] != true || arr[1]["requires_interactive"] != true || arr[1]["confirm"] != true {
		t.Errorf("flags: %v", arr[1])
	}
	empty := writeReg(t, `{"schema_version":1}`)
	if code, out, _ := exec(t, empty, "list", "--json"); code != 0 || strings.TrimSpace(out) != "[]" {
		t.Errorf("empty: %d %q", code, out)
	}
	code, out, _ = exec(t, reg, "list")
	if code != 0 || out != "a1\tallowed\tDry run\na2\thuman_only\tApply\n" {
		t.Errorf("plain list: %d %q", code, out)
	}
}

func TestUnusableRegistryProducesNothing(t *testing.T) {
	cases := map[string]string{
		"malformed": `{not json`,
		"higher":    `{"schema_version":2,"actions":[{"id":"a1","label":"x","agent":"allowed","argv":["/nix/store/x"]}]}`,
	}
	verbs := [][]string{{"show", "a1"}, {"show", "--json", "a1"}, {"list"}, {"list", "--json"}, {"run", "a1"}}
	for name, content := range cases {
		reg := writeReg(t, content)
		for _, v := range verbs {
			if code, out, _ := exec(t, reg, v...); code == 0 || out != "" {
				t.Errorf("%s %q: exit %d out %q", name, v, code, out)
			}
		}
	}
	missing := filepath.Join(t.TempDir(), "absent.json")
	if code, out, _ := exec(t, missing, "list"); code == 0 || out != "" {
		t.Errorf("missing: %d %q", code, out)
	}
}

func TestRegistryErrorRefusesEveryVerb(t *testing.T) {
	for _, v := range [][]string{{"show", "a1"}, {"show", "--json", "a1"}, {"list"}, {"list", "--json"}, {"run", "a1"}} {
		var o, e bytes.Buffer
		if code := execute(v, "", errors.New("none"), &o, &e); code != 2 || o.Len() != 0 {
			t.Errorf("%q: exit %d out %q", v, code, o.String())
		}
	}
}

func TestRunParsedNotExecuted(t *testing.T) {
	code, out, _ := exec(t, writeReg(t, registry), "run", "a1", "--human", "--client", "menubar", "--notify")
	if code != 2 || out != "" {
		t.Errorf("exit %d out %q", code, out)
	}
}

// makeStore builds <store>/<hash>-pkg/{bin/tool,share/pg-attention-actions/actions.json}.
func makeStore(t *testing.T) (store, exe string) {
	t.Helper()
	store = t.TempDir()
	pkg := filepath.Join(store, "h-pkg")
	if err := os.MkdirAll(filepath.Join(pkg, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(pkg, "share", "pg-attention-actions"), 0o755); err != nil {
		t.Fatal(err)
	}
	exe = filepath.Join(pkg, "bin", "pg-attention-actions")
	if err := os.WriteFile(exe, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkg, "share", "pg-attention-actions", "actions.json"), []byte(registry), 0o644); err != nil {
		t.Fatal(err)
	}
	return store, exe
}

func TestLocateFrom(t *testing.T) {
	store, exe := makeStore(t)
	got, err := locateFrom(exe, store)
	if err != nil {
		t.Fatal(err)
	}
	wantSuffix := filepath.Join("h-pkg", "share", "pg-attention-actions", "actions.json")
	if !strings.HasSuffix(got, wantSuffix) {
		t.Errorf("got %s", got)
	}

	// A symlink to the binary resolves to the real path's registry.
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(exe, link); err != nil {
		t.Fatal(err)
	}
	if got2, err := locateFrom(link, store); err != nil || got2 != got {
		t.Errorf("symlink: %s %v", got2, err)
	}

	// Hostile XDG_CONFIG_HOME and HOME change nothing.
	hostile := t.TempDir()
	if err := os.MkdirAll(filepath.Join(hostile, "pg-attention-actions"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hostile, "pg-attention-actions", "actions.json"), []byte(`{"schema_version":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", hostile)
	t.Setenv("HOME", hostile)
	if got3, err := locateFrom(exe, store); err != nil || got3 != got {
		t.Errorf("env changed result: %s %v", got3, err)
	}
}

func TestLocateFromRefusals(t *testing.T) {
	store, exe := makeStore(t)

	// A copy of binary and registry outside the store is refused.
	outside := t.TempDir()
	for _, rel := range []string{"bin", "share/pg-attention-actions"} {
		if err := os.MkdirAll(filepath.Join(outside, rel), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cp := filepath.Join(outside, "bin", "pg-attention-actions")
	if err := os.WriteFile(cp, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "share", "pg-attention-actions", "actions.json"), []byte(registry), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := locateFrom(cp, store); err == nil {
		t.Error("copy outside the store was accepted")
	}

	// A registry symlinked out of the store is refused.
	other := filepath.Join(t.TempDir(), "actions.json")
	if err := os.WriteFile(other, []byte(registry), 0o644); err != nil {
		t.Fatal(err)
	}
	regPath := filepath.Join(filepath.Dir(exe), "..", "share", "pg-attention-actions", "actions.json")
	if err := os.Remove(regPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, regPath); err != nil {
		t.Fatal(err)
	}
	if _, err := locateFrom(exe, store); err == nil {
		t.Error("registry resolving outside the store was accepted")
	}

	// The base binary with no registry beside it is refused, and every verb exits 2.
	store2, exe2 := makeStore(t)
	if err := os.Remove(filepath.Join(filepath.Dir(exe2), "..", "share", "pg-attention-actions", "actions.json")); err != nil {
		t.Fatal(err)
	}
	_, lerr := locateFrom(exe2, store2)
	if lerr == nil {
		t.Fatal("missing registry was accepted")
	}
	for _, v := range [][]string{{"show", "a1"}, {"list"}, {"run", "a1"}} {
		var o, e bytes.Buffer
		if code := execute(v, "", lerr, &o, &e); code != 2 {
			t.Errorf("%q: exit %d", v, code)
		}
	}
}
