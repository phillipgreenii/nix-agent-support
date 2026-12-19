package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

var testZone = time.FixedZone("EST", -5*3600)

type notifyCall struct{ notifier, id, title, body string }

// recHarness is a harness with a temporary state dir, a fixed clock and zone,
// a fake notifier and a runner that writes the given output.
type recHarness struct {
	*harness
	dir     string
	notes   []notifyCall
	output  string
	isTTY   bool
	started time.Time
}

const recRegistry = `{
  "schema_version": 1,
  "notifier": "/nix/store/h-n/bin/pg-osx-notify",
  "actions": [
    {"id": "ok", "label": "Dry run", "agent": "allowed",
     "argv": ["/nix/store/h-x/bin/tool"]},
    {"id": "ho", "label": "Human only", "agent": "human_only",
     "argv": ["/nix/store/h-x/bin/tool"]}
  ]
}`

func newRec(t *testing.T) *recHarness {
	r := &recHarness{harness: newHarness(""), dir: t.TempDir(), started: time.Date(2026, 12, 19, 10, 0, 0, 0, testZone)}
	calls := 0
	r.deps.now = func() time.Time { calls++; return r.started.Add(time.Duration(calls) * time.Second) }
	r.deps.stateDir = func() string { return r.dir }
	r.deps.notify = func(n, id, title, body string) error {
		r.notes = append(r.notes, notifyCall{n, id, title, body})
		return nil
	}
	r.deps.isTerminal = func(io.Writer) bool { return r.isTTY }
	r.deps.runner = func(s runSpec) (runResult, error) {
		r.specs = append(r.specs, s)
		fmt.Fprint(s.Stdout, r.output)
		return r.result, nil
	}
	return r
}

func (r *recHarness) do(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var o, e bytes.Buffer
	code := executeWith(append([]string{"run"}, args...), writeReg(t, recRegistry), nil, &o, &e, r.deps)
	return code, o.String(), e.String()
}

func readAudit(t *testing.T, dir string) []map[string]any {
	t.Helper()
	f, err := os.Open(filepath.Join(dir, "runs.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var out []map[string]any
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("bad line %q: %v", sc.Text(), err)
		}
		out = append(out, m)
	}
	return out
}

func TestAuditLineGolden(t *testing.T) {
	r := newRec(t)
	r.result = runResult{ExitCode: 7, Start: r.started, End: r.started.Add(1500 * time.Millisecond)}
	if code, _, _ := r.do(t, "ok"); code != 7 {
		t.Fatalf("exit %d", code)
	}
	r.result = runResult{ExitCode: 0, Start: r.started, End: r.started.Add(250 * time.Millisecond)}
	if code, _, _ := r.do(t, "ho", "--human", "--client", "menubar"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if code, _, _ := r.do(t, "ho"); code != 5 { // agent refused
		t.Fatalf("exit %d", code)
	}
	r.result = runResult{TimedOut: true, ExitCode: 137, Start: r.started, End: r.started.Add(time.Second)}
	if code, _, _ := r.do(t, "ok"); code != 124 {
		t.Fatalf("exit %d", code)
	}
	b, err := os.ReadFile(filepath.Join(r.dir, "runs.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	want := []string{
		`{"ts":"2026-12-19T10:00:01-05:00","action_id":"ok","client":"cli","human":false,"outcome":"ran","exit":7,"duration_ms":1500}`,
		`{"ts":"2026-12-19T10:00:03-05:00","action_id":"ho","client":"menubar","human":true,"outcome":"ran","exit":0,"duration_ms":250}`,
		`{"ts":"2026-12-19T10:00:05-05:00","action_id":"ho","client":"cli","human":false,"outcome":"refused","reason":"human_only action run without --human","exit":5,"duration_ms":1000}`,
		`{"ts":"2026-12-19T10:00:07-05:00","action_id":"ok","client":"cli","human":false,"outcome":"timeout","exit":124,"duration_ms":1000}`,
	}
	if len(lines) != len(want) {
		t.Fatalf("got %d lines: %s", len(lines), b)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Errorf("line %d:\n got %s\nwant %s", i, lines[i], want[i])
		}
	}
}

func TestAuditTimestampKeepsLocalOffset(t *testing.T) {
	r := newRec(t)
	r.deps.now = func() time.Time { return r.started }
	r.result = runResult{}
	r.do(t, "ok")
	got := readAudit(t, r.dir)[0]["ts"]
	if got != "2026-12-19T10:00:00-05:00" {
		t.Errorf("ts %v", got)
	}
}

func TestNoAuditForUnknownIDOrGrammar(t *testing.T) {
	r := newRec(t)
	r.do(t, "nope")
	r.do(t, "ok", "-human")
	if _, err := os.Stat(filepath.Join(r.dir, "runs.jsonl")); err == nil {
		t.Error("audit line written for an invocation that never reached an action")
	}
}

func TestRotation(t *testing.T) {
	dir := t.TempDir()
	logp := filepath.Join(dir, "runs.jsonl")
	line := auditLine{ActionID: "ok", Client: "cli", Outcome: "ran"}
	if err := os.WriteFile(logp, bytes.Repeat([]byte("x"), rotateBytes), 0o644); err != nil {
		t.Fatal(err)
	}
	// exactly 1 MiB does not exceed it
	if err := recordRun(dir, line, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(logp + ".1"); err == nil {
		t.Fatal("rotated at exactly the limit")
	}
	// now it exceeds it
	if err := recordRun(dir, line, nil); err != nil {
		t.Fatal(err)
	}
	old, err := os.ReadFile(logp + ".1")
	if err != nil || len(old) <= rotateBytes {
		t.Fatalf("rotated file: %v len %d", err, len(old))
	}
	cur, _ := os.ReadFile(logp)
	if strings.Count(string(cur), "\n") != 1 {
		t.Errorf("current file %q", cur)
	}
	// a second rotation replaces the older generation
	if err := os.WriteFile(logp, bytes.Repeat([]byte("y"), rotateBytes+1), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := recordRun(dir, line, nil); err != nil {
		t.Fatal(err)
	}
	old, _ = os.ReadFile(logp + ".1")
	if old[0] != 'y' {
		t.Error("older generation not replaced")
	}
	ents, _ := os.ReadDir(dir)
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	if strings.Join(names, ",") != "runs.jsonl,runs.jsonl.1,runs.jsonl.lock" {
		t.Errorf("files %v", names)
	}
}

func TestConcurrentAppendAndRotation(t *testing.T) {
	dir := t.TempDir()
	logp := filepath.Join(dir, "runs.jsonl")
	pad := strings.Repeat("p", 1000)
	seed := auditLine{ActionID: "seed", Client: "cli", Outcome: "ran", Reason: pad}
	sb, _ := json.Marshal(seed)
	var seedData []byte
	seeded := 0
	for len(seedData)+len(sb)+1 < rotateBytes-3000 {
		seedData = append(append(seedData, sb...), '\n')
		seeded++
	}
	if err := os.WriteFile(logp, seedData, 0o644); err != nil {
		t.Fatal(err)
	}
	const n = 100
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			l := auditLine{ActionID: fmt.Sprintf("w%d", i), Client: "cli", Outcome: "ran", Reason: pad}
			out := bytes.Repeat([]byte{byte('a' + i%26)}, 4096)
			if err := recordRun(dir, l, out); err != nil {
				t.Errorf("record %d: %v", i, err)
			}
		}(i)
	}
	wg.Wait()
	seen := map[string]int{}
	total := 0
	for _, f := range []string{logp + ".1", logp} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		for _, ln := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
			var m auditLine
			if err := json.Unmarshal([]byte(ln), &m); err != nil {
				t.Fatalf("interleaved or torn line %.80q: %v", ln, err)
			}
			seen[m.ActionID]++
			total++
		}
	}
	if total != seeded+n {
		t.Fatalf("lost lines: %d of %d", total, seeded+n)
	}
	for i := 0; i < n; i++ {
		if seen[fmt.Sprintf("w%d", i)] != 1 {
			t.Errorf("w%d seen %d times", i, seen[fmt.Sprintf("w%d", i)])
		}
		b, err := os.ReadFile(filepath.Join(dir, "last-output", fmt.Sprintf("w%d.txt", i)))
		if err != nil || len(b) != 4096 || b[0] != byte('a'+i%26) {
			t.Errorf("last-output w%d: %v len %d", i, err, len(b))
		}
	}
	if _, err := os.Stat(logp + ".1"); err != nil {
		t.Error("expected a rotation during the run")
	}
	ents, _ := os.ReadDir(filepath.Join(dir, "last-output"))
	if len(ents) != n {
		t.Errorf("stray files in last-output: %d", len(ents))
	}
}

func TestLastOutputSavedWhenNotTerminal(t *testing.T) {
	r := newRec(t)
	r.output = "hello\nworld\n"
	code, o, _ := r.do(t, "ok")
	if code != 0 || o != r.output {
		t.Fatalf("exit %d stdout %q", code, o)
	}
	b, err := os.ReadFile(filepath.Join(r.dir, "last-output", "ok.txt"))
	if err != nil || string(b) != r.output {
		t.Fatalf("saved %q %v", b, err)
	}
	// replaces the previous one for that id
	r.output = "second\n"
	r.do(t, "ok")
	b, _ = os.ReadFile(filepath.Join(r.dir, "last-output", "ok.txt"))
	if string(b) != "second\n" {
		t.Errorf("not replaced: %q", b)
	}
	// truncated to the last 256 KiB
	r.output = "HEAD" + strings.Repeat("z", lastOutputBytes)
	r.do(t, "ok")
	b, _ = os.ReadFile(filepath.Join(r.dir, "last-output", "ok.txt"))
	if len(b) != lastOutputBytes || bytes.HasPrefix(b, []byte("HEAD")) || b[len(b)-1] != 'z' {
		t.Errorf("len %d", len(b))
	}
}

func TestLastOutputNotSavedForTerminalOrRefusal(t *testing.T) {
	r := newRec(t)
	r.isTTY = true
	r.output = "interactive\n"
	r.do(t, "ok")
	if _, err := os.Stat(filepath.Join(r.dir, "last-output")); err == nil {
		t.Error("interactive output saved")
	}
	r.isTTY = false
	r.do(t, "ho") // refused
	if _, err := os.Stat(filepath.Join(r.dir, "last-output", "ho.txt")); err == nil {
		t.Error("refused run touched last-output")
	}
}

func TestNotify(t *testing.T) {
	r := newRec(t)
	r.output = "l1\nl2\nl3\nl4\nl5\nl6\nl7\n"
	r.do(t, "ok")
	if len(r.notes) != 0 {
		t.Fatal("posted without --notify")
	}
	code, _, _ := r.do(t, "ok", "--notify")
	if code != 0 || len(r.notes) != 1 {
		t.Fatalf("exit %d notes %v", code, r.notes)
	}
	n := r.notes[0]
	if n.notifier != "/nix/store/h-n/bin/pg-osx-notify" || n.title != "Dry run" || n.id != "ok" {
		t.Errorf("call %+v", n)
	}
	if !strings.HasPrefix(n.body, "ran") || strings.Count(n.body, "\n")+1 > 5 ||
		strings.Contains(n.body, "l2") || !strings.HasSuffix(n.body, "l7") {
		t.Errorf("body %q", n.body)
	}
	// a long output is cut to 240 characters
	r.output = strings.Repeat("é", 1000)
	r.do(t, "ok", "--notify")
	if b := r.notes[1].body; utf8.RuneCountInString(b) > 240 || !strings.HasPrefix(b, "ran") {
		t.Errorf("body %d runes", utf8.RuneCountInString(b))
	}
	// no output: just the outcome word; a timeout names it
	r.output = ""
	r.result = runResult{TimedOut: true}
	r.do(t, "ok", "--notify")
	if r.notes[2].body != "timeout" {
		t.Errorf("body %q", r.notes[2].body)
	}
}

func TestNotifyFailureIsIgnored(t *testing.T) {
	r := newRec(t)
	r.deps.notify = func(string, string, string, string) error { return fmt.Errorf("boom") }
	code, _, e := r.do(t, "ok", "--notify")
	if code != 0 || !strings.Contains(e, "notification failed") {
		t.Errorf("exit %d stderr %q", code, e)
	}
}
