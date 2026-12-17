package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/pb/internal/run"
)

const convertExport = `{"id":"a-1","status":"open","issue_type":"task","labels":["human"],"title":"one"}
{"id":"a-2","status":"open","issue_type":"task","labels":["escalated"],"title":"two","dependencies":[{"issue_id":"a-2","depends_on_id":"r-1","type":"blocks"}]}
{"id":"a-3","status":"open","issue_type":"task","labels":["human"],"title":"three"}
{"id":"a-4","status":"closed","issue_type":"task","labels":["human"],"title":"four"}
{"id":"r-1","status":"open","issue_type":"support-request","labels":["human"],"metadata":{"filed_by":"conversion"}}
`

func execConvert(env unstickEnv, args ...string) (string, error) {
	cmd := newConvertStopsCmdWith(env)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestConvertPrepare_dirReachesBdAndBeadsDirIsRemoved(t *testing.T) {
	t.Setenv("BEADS_DIR", "/inherited/tracker")
	w := t.TempDir()
	f := run.NewFakeRunner()
	f.AddResponse("bd", []string{"-C", "/trk", "export", "-o", filepath.Join(w, "export.jsonl")}, run.Result{}, nil)
	env := testEnv(&exportRunner{FakeRunner: f, content: convertExport})
	out, err := execConvert(env, "prepare", "--workdir", w, "--dir", "/trk", "--batch-size", "2")
	if err != nil {
		t.Fatal(err)
	}
	if first, _, _ := strings.Cut(out, "\n"); first != "outcome=prepared batches=2 beads=3" {
		t.Errorf("first line = %q", first)
	}
	calls := f.Calls()
	if len(calls) != 1 {
		t.Fatalf("want 1 bd call, got %d", len(calls))
	}
	for _, kv := range calls[0].Opts.Env {
		if strings.HasPrefix(kv, "BEADS_DIR=") {
			t.Errorf("BEADS_DIR must be removed when --dir is given, env has %q", kv)
		}
	}
	if len(calls[0].Opts.Env) == 0 {
		t.Error("the child env must be explicit (inherited minus BEADS_DIR), not nil")
	}
	b1 := readFile(t, filepath.Join(w, "batches", "B01.json"))
	if !strings.Contains(b1, `"a-1"`) || !strings.Contains(b1, `"a-2"`) || strings.Contains(b1, `"a-4"`) {
		t.Errorf("B01 = %s", b1)
	}
	if !strings.Contains(b1, `"converted": true`) || !strings.Contains(b1, `"r-1"`) {
		t.Errorf("B01 must mark a-2 as already converted: %s", b1)
	}
}

func TestConvertPrepare_noDirRunsPlainBdAndKeepsEnv(t *testing.T) {
	t.Setenv("BEADS_DIR", "/inherited/tracker")
	w := t.TempDir()
	f := run.NewFakeRunner()
	f.AddResponse("bd", []string{"export", "-o", filepath.Join(w, "export.jsonl")}, run.Result{}, nil)
	env := testEnv(&exportRunner{FakeRunner: f, content: convertExport})
	if _, err := execConvert(env, "prepare", "--workdir", w); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, kv := range f.Calls()[0].Opts.Env {
		found = found || kv == "BEADS_DIR=/inherited/tracker"
	}
	if !found {
		t.Error("without --dir the inherited environment is passed through")
	}
}

func TestConvertPrepare_usageAndBdFailure(t *testing.T) {
	env := testEnv(run.NewFakeRunner())
	w := t.TempDir()
	for _, args := range [][]string{
		{"prepare"},
		{"prepare", "--workdir", "relative"},
		{"prepare", "--workdir", w, "--batch-size", "0"},
	} {
		_, err := execConvert(env, args...)
		if exitCodeFor(err) != exitUsage {
			t.Errorf("%v: exit = %d (%v), want usage", args, exitCodeFor(err), err)
		}
	}
	f := run.NewFakeRunner()
	f.AddResponse("bd", []string{"-C", "/trk", "export", "-o", filepath.Join(w, "export.jsonl")}, run.Result{Stderr: "boom"}, errors.New("exit 1"))
	_, err := execConvert(testEnv(f), "prepare", "--workdir", w, "--dir", "/trk")
	if exitCodeFor(err) != exitBD {
		t.Errorf("bd failure exit = %d (%v), want %d", exitCodeFor(err), err, exitBD)
	}
}

func TestConvertReport_firstLineBlankLineThenEntries(t *testing.T) {
	w := t.TempDir()
	f := run.NewFakeRunner()
	f.AddResponse("bd", []string{"-C", "/trk", "export", "-o", filepath.Join(w, "export.jsonl")}, run.Result{}, nil)
	env := testEnv(&exportRunner{FakeRunner: f, content: convertExport})
	if _, err := execConvert(env, "prepare", "--workdir", w, "--dir", "/trk"); err != nil {
		t.Fatal(err)
	}
	res := map[string]string{
		"a-1": `{"bead":"a-1","outcome":"leave"}`,
		"a-2": `{"bead":"a-2","outcome":"convert","requests":[{"id":"r-5","kind":"fault","rung":"escalated","state":"proposed","title":"T"}]}`,
	}
	for id, body := range res {
		if err := os.WriteFile(filepath.Join(w, "results", id+".json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out, err := execConvert(env, "report", "--workdir", w)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(out, "\n")
	if lines[0] != "outcome=reported leave=1 fold-in=0 convert=1 cannot-tell=0" || lines[1] != "" {
		t.Errorf("head = %q", lines[:2])
	}
	for _, want := range []string{"a-1 leave", "a-2 convert", "request r-5 kind=fault rung=escalated state=proposed title=T", "a-3"} {
		if !strings.Contains(out, want) {
			t.Errorf("report lacks %q:\n%s", want, out)
		}
	}
	if _, err := execConvert(env, "report", "--workdir", t.TempDir()); err == nil {
		t.Error("report without prepare.json must fail")
	}
}
