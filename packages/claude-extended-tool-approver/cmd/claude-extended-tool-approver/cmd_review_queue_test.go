package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/asklog"
)

type rqCase struct {
	tool, input    string
	old, new       string // old "" is NULL
	stateDependent bool
	proposed       string // "" is no proposal
	reason         string
}

type rqFixture struct {
	db, replay, props, out, outMD, gitRoot string
	cases                                  []rqCase
}

// newRQFixture seeds a throwaway ask log with one row per case, then writes
// a replay file (decisions chosen by the case, shape keys from the real
// normalizer), a proposals file and a temp git repo whose one commit is
// older than the replay file.
func newRQFixture(t *testing.T, cases []rqCase) rqFixture {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	dir := t.TempDir()
	db := filepath.Join(dir, "asks.db")
	store, err := asklog.NewStore(db)
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range cases {
		var dec any
		if c.old != "" {
			dec = c.old
		}
		if _, err := store.DB().ExecContext(context.Background(), `INSERT INTO tool_decisions
			(id, session_id, cwd, tool_name, tool_input_hash, tool_input_json, tool_summary,
			 hook_decision, outcome, created_at, permission_mode)
			VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
			i+1, "s", dir, c.tool, fmt.Sprintf("h%d", i), c.input, "x", dec, "approved", "2026-10-05T00:00:00Z", "default"); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	rows, err := loadShapeRows(shapesOpts{since: "2026-10-02", db: db, src: sourceFlags{source: sourceCeta}}, "2026-10-02")
	if err != nil {
		t.Fatal(err)
	}
	table := buildShapeTable(rows)
	byID := map[int]rqCase{}
	for i, c := range cases {
		byID[i+1] = c
	}
	var reps []replayEntry
	var props bytes.Buffer
	for _, s := range table {
		c := byID[s.ExampleRowIDs[0]]
		old := c.old
		if old == "" {
			old = "unrecorded"
		}
		switch old {
		case "allow":
			old = "approve"
		case "deny":
			old = "reject"
		}
		reps = append(reps, replayEntry{shapeEntry: s, OldDecision: old, NewDecision: c.new, StateDependent: c.stateDependent})
		if c.proposed != "" {
			b, _ := json.Marshal(proposalEntry{ShapeKey: s.ShapeKey, Proposed: c.proposed, Reason: c.reason})
			props.Write(append(b, '\n'))
		}
	}
	f := rqFixture{
		db: db, cases: cases,
		replay: filepath.Join(dir, "replay.jsonl"), props: filepath.Join(dir, "proposals.jsonl"),
		out: filepath.Join(dir, "rq.jsonl"), outMD: filepath.Join(dir, "rq.md"),
		gitRoot: filepath.Join(dir, "repo"),
	}
	var rb bytes.Buffer
	if err := writeReplayJSONL(&rb, reps); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.replay, rb.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.props, props.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	initGateRepo(t, f.gitRoot)
	// The replay file is written before the repo's commit, and git commit
	// times have one-second granularity, so pin the replay mtime clearly
	// after the commit instead of relying on write order.
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(f.replay, later, later); err != nil {
		t.Fatal(err)
	}
	return f
}

func initGateRepo(t *testing.T, root string) {
	t.Helper()
	x := filepath.Join(root, "packages/claude-extended-tool-approver/internal/claudecodeadapter")
	if err := os.MkdirAll(x, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(x, "x.go"), []byte("package x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", "-A"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "x"},
	} {
		cmd := exec.CommandContext(context.Background(), "git", append([]string{"-C", root}, args...)...)
		// The fixture's commit MUST be older than the replay file, which is
		// written first; a commit stamped "now" lands in the replay file's
		// own second (or the next) under load and trips the freshness gate.
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
			"GIT_AUTHOR_DATE=2001-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2001-01-01T00:00:00Z")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
}

func (f rqFixture) run(t *testing.T, seed int64) error {
	t.Helper()
	return runReviewQueue(&bytes.Buffer{}, &bytes.Buffer{}, reviewQueueOpts{
		since: "2026-10-02", db: f.db, replay: f.replay, props: f.props, seed: seed,
		out: f.out, outMD: f.outMD, gitRoot: f.gitRoot, src: sourceFlags{source: sourceCeta},
	})
}

func readRQ(t *testing.T, path string) []reviewEntry {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []reviewEntry
	for _, l := range bytes.Split(b, []byte("\n")) {
		if len(l) == 0 {
			continue
		}
		var e reviewEntry
		if err := json.Unmarshal(l, &e); err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	return out
}

func bashCase(cmd, old, nw, proposed string) rqCase {
	in, _ := json.Marshal(map[string]string{"command": cmd})
	return rqCase{tool: "Bash", input: string(in), old: old, new: nw, proposed: proposed, reason: "why $x \"q\" `b` \\"}
}

func queueOf(es []reviewEntry, q string) []reviewEntry {
	var out []reviewEntry
	for _, e := range es {
		if e.Queue == q {
			out = append(out, e)
		}
	}
	return out
}

func TestReviewQueueQueuesAandB(t *testing.T) {
	f := newRQFixture(t, []rqCase{
		bashCase("head /tmp/dis", "allow", "reject", "abstain"), // three-way disagreement -> (a)
		bashCase("cat /tmp/agree", "allow", "approve", "approve"),
		bashCase("touch /tmp/newwrite", "ask", "approve", ""),   // new approve of write, old abstained -> (b)
		bashCase("mkdir /tmp/both", "ask", "approve", "reject"), // both (a) and (b)
		bashCase("mystery-tool --go", "", "approve", ""),        // unlisted program, unrecorded old, unproposed -> (b)
		bashCase("ls /tmp/readonly-new", "ask", "approve", ""),  // read-only class is never (b)
		{tool: "Write", input: `{"file_path":"/tmp/w","content":"x"}`, old: "ask", new: "approve", proposed: "exclude", reason: "n/a"},
		{tool: "Skill", input: `{"skill":"s"}`, old: "ask", new: "approve"},
		{tool: "NotebookEdit", input: `{"notebook_path":"/tmp/sd.ipynb","new_source":"x"}`, old: "ask", new: "approve", stateDependent: true},
	})
	if err := f.run(t, 1); err != nil {
		t.Fatal(err)
	}
	es := readRQ(t, f.out)
	a, b := queueOf(es, "a"), queueOf(es, "b")
	if len(a) != 2 || !strings.Contains(a[0].ShapeKey, "head") || a[0].Proposed != "abstain" || a[0].NewDecision != "reject" {
		t.Fatalf("queue a = %+v", a)
	}
	if len(b) != 4 {
		t.Fatalf("queue b = %+v", b)
	}
	var sawUnlisted, sawExclude bool
	for _, e := range b {
		switch {
		case strings.Contains(e.ShapeKey, "mystery-tool"):
			sawUnlisted = true
			if e.Proposed != "none" || !strings.Contains(e.ConfirmCommand, "--decision <allow|deny|abstain>") ||
				!strings.Contains(e.ConfirmCommand, `"operator-reviewed: <operator reason>"`) {
				t.Fatalf("unproposed b entry: %+v", e)
			}
		case e.Proposed == "exclude":
			sawExclude = true
			if e.ConfirmCommand != "" || len(e.RowIDs) == 0 {
				t.Fatalf("exclude entry: %+v", e)
			}
		}
	}
	if !sawUnlisted || !sawExclude {
		t.Fatalf("missing expected (b) entries: %+v", b)
	}
	if len(queueOf(es, "c")) != 1 {
		t.Fatalf("queue c = %+v", queueOf(es, "c"))
	}
	for _, e := range es {
		if e.ExampleCommand == "" || len(e.RowIDs) == 0 {
			t.Fatalf("entry lacks example/row ids: %+v", e)
		}
		if e.ConfirmCommand != "" {
			if !strings.HasPrefix(e.ConfirmCommand, "set-correct-decision ") || !strings.Contains(e.ConfirmCommand, `--explanation "operator-reviewed:`) {
				t.Fatalf("confirm command: %q", e.ConfirmCommand)
			}
		}
	}
	// Escaping of backslash, quote, dollar and backtick in the reason.
	if want := "why \\$x \\\"q\\\" \\`b\\` \\\\"; !strings.Contains(a[0].ConfirmCommand, want) {
		t.Fatalf("reason not escaped: %q", a[0].ConfirmCommand)
	}
	if !strings.Contains(a[0].ConfirmCommand, "--decision abstain") {
		t.Fatalf("decision mapping: %q", a[0].ConfirmCommand)
	}

	md, _ := os.ReadFile(f.outMD)
	s := string(md)
	if !strings.HasPrefix(s, "replay-mtime=") || !strings.Contains(strings.SplitN(s, "\n", 2)[0], " git-head=") {
		t.Fatalf("first line: %q", strings.SplitN(s, "\n", 2)[0])
	}
	for _, h := range []string{"## Queue (a)", "## Queue (b)", "## Queue (c)", "## State-dependent (not gated)", "## Unproposed"} {
		if !strings.Contains(s, h) {
			t.Fatalf("missing heading %q", h)
		}
	}
	sd := s[strings.Index(s, "## State-dependent"):strings.Index(s, "## Unproposed")]
	if !strings.Contains(sd, "NotebookEdit") {
		t.Fatalf("state-dependent section: %q", sd)
	}
	for _, e := range es {
		if strings.Contains(e.ExampleCommand, "/tmp/sd") {
			t.Fatal("state-dependent shape in the gated queues")
		}
	}
}

func TestReviewQueueAuditSample(t *testing.T) {
	var cases []rqCase
	for i := 0; i < 25; i++ {
		cases = append(cases, bashCase(fmt.Sprintf("ls --flag-%02d /tmp/x", i), "allow", "approve", "approve"))
	}
	for i := 0; i < 7; i++ {
		cases = append(cases, bashCase(fmt.Sprintf("cat --flag-%02d /tmp/x", i), "allow", "approve", "approve"))
	}
	f := newRQFixture(t, cases)
	if err := f.run(t, 7); err != nil {
		t.Fatal(err)
	}
	c := queueOf(readRQ(t, f.out), "c")
	byFam := map[string]int{}
	var keys1 []string
	for _, e := range c {
		byFam[e.Family]++
		keys1 = append(keys1, e.ShapeKey)
	}
	if byFam["ls"] != 20 || byFam["cat"] != 7 {
		t.Fatalf("per-family counts: %v", byFam)
	}
	// Same seed, same sample.
	if err := f.run(t, 7); err != nil {
		t.Fatal(err)
	}
	var keys2 []string
	for _, e := range queueOf(readRQ(t, f.out), "c") {
		keys2 = append(keys2, e.ShapeKey)
	}
	if strings.Join(keys1, "\n") != strings.Join(keys2, "\n") {
		t.Fatal("the same seed produced a different sample")
	}
	// A different seed picks a different subset of the 25.
	if err := f.run(t, 8); err != nil {
		t.Fatal(err)
	}
	var keys3 []string
	for _, e := range queueOf(readRQ(t, f.out), "c") {
		keys3 = append(keys3, e.ShapeKey)
	}
	if strings.Join(keys1, "\n") == strings.Join(keys3, "\n") {
		t.Fatal("a different seed produced the same sample")
	}
}

func TestReviewQueueStaleReplayWritesNothing(t *testing.T) {
	f := newRQFixture(t, []rqCase{bashCase("ls /tmp/a", "allow", "approve", "approve")})
	epoch := time.Unix(0, 0)
	if err := os.Chtimes(f.replay, epoch, epoch); err != nil {
		t.Fatal(err)
	}
	err := f.run(t, 1)
	if err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("want stale error, got %v", err)
	}
	for _, p := range []string{f.out, f.outMD} {
		if _, serr := os.Stat(p); !os.IsNotExist(serr) {
			t.Fatalf("%s was written", p)
		}
	}
}

func TestReviewQueueMissingReplayIsError(t *testing.T) {
	f := newRQFixture(t, []rqCase{bashCase("ls /tmp/a", "allow", "approve", "approve")})
	if err := os.Remove(f.replay); err != nil {
		t.Fatal(err)
	}
	if err := f.run(t, 1); err == nil {
		t.Fatal("want an error for a missing replay file")
	}
}

func TestReviewQueueClassTable(t *testing.T) {
	cases := map[string]string{
		"ls x":                 classOther,
		"sudo ls x":            classOther,
		"cd /tmp && curl x":    classRemote,
		"ls x | tee y":         classWrite,
		"ls x && mystery-prog": classExec,
		"nice -n 1 touch f":    classWrite,
		"curl x | sh":          classExec,
	}
	for cmd, want := range cases {
		c := bashCase(cmd, "ask", "approve", "")
		f := newRQFixture(t, []rqCase{c})
		reps, err := readReplayEntries(f.replay)
		if err != nil || len(reps) != 1 {
			t.Fatalf("%q: %v %d", cmd, err, len(reps))
		}
		if got := shapeClass(reps[0]); got != want {
			t.Errorf("%q: class %s, want %s (programs %v)", cmd, got, want, reps[0].Programs)
		}
	}
	for tool, want := range map[string]string{
		"Write": classWrite, "NotebookEdit": classWrite, "WebFetch": classRemote,
		"mcp__x__y": classRemote, "Skill": classOther, "Agent": classOther,
	} {
		if got := nonBashClass(tool); got != want {
			t.Errorf("%s: %s want %s", tool, got, want)
		}
	}
}
