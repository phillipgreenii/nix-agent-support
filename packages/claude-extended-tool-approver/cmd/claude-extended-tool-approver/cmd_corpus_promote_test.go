package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/asklog"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/goldencorpus"
)

type promoteFixture struct {
	opts   corpusPromoteOpts
	corpus string
	keys   map[string]string // program -> shape key
}

const promoteSeedCorpus = "[\n  {\n    \"case\": \"seed_one\",\n    \"tags\": [\"confirmed-hole\"],\n" +
	"    \"tool_input\": { \"tool_name\": \"Bash\", \"tool_input\": { \"command\": \"true\" } },\n" +
	"    \"cwd_path_state\": { \"cwd\": \"/repo\" },\n    \"mode\": \"default\",\n" +
	"    \"settings\": {},\n    \"rules_config\": {},\n    \"expected_verdict\": \"not-approve\"\n  }\n]\n"

// newPromoteFixture writes a fixture ask log, replay file, review queue and
// corpus. Programs: ls (allow, operator), rm (deny, operator), pwd (abstain,
// operator), date (state dependent), whoami (LLM only, queued), id (LLM only),
// uname (ask label), hostname (conflicting operator labels).
func newPromoteFixture(t *testing.T) promoteFixture {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	dir := t.TempDir()
	db := filepath.Join(dir, "asks.db")
	store, err := asklog.NewStore(db)
	if err != nil {
		t.Fatal(err)
	}
	type fx struct {
		id   int
		prog string
		dec  string
		expl string
	}
	fixtures := []fx{
		{1, "ls", "allow", "operator-reviewed: ok"},
		{2, "ls", "allow", "operator-reviewed: ok"},
		{3, "rm", "deny", "operator-reviewed: no"},
		{4, "pwd", "abstain", "operator-reviewed: unsure"},
		{5, "date", "allow", "operator-reviewed: ok"},
		{6, "whoami", "allow", "LLM-proposed: ok"},
		{7, "id", "allow", "LLM-proposed: ok"},
		{8, "uname", "ask", "operator-reviewed: ask"},
		{9, "hostname", "allow", "operator-reviewed: a"},
		{10, "hostname", "deny", "operator-reviewed: b"},
	}
	var drows []asklog.DecisionRow
	for _, f := range fixtures {
		input := fmt.Sprintf(`{"command":"%s"}`, f.prog)
		if _, err := store.DB().ExecContext(context.Background(), `INSERT INTO tool_decisions
			(id, session_id, cwd, tool_name, tool_input_hash, tool_input_json, tool_summary,
			 hook_decision, outcome, created_at, permission_mode)
			VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
			f.id, "s", "/work", "Bash", fmt.Sprintf("h%d", f.id), input, "x", "allow", "approved",
			"2026-10-05T00:00:00Z", "acceptEdits"); err != nil {
			t.Fatal(err)
		}
		if err := store.SetCorrectDecision([]int{f.id}, f.dec, f.expl); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := store.QueryRows("2026-10-01")
	if err != nil {
		t.Fatal(err)
	}
	drows = rows
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	keys := map[string]string{}
	var lines []string
	for _, e := range buildShapeTable(drows) {
		keys[e.Program] = e.ShapeKey
		re := replayEntry{shapeEntry: e, OldDecision: "approve", NewDecision: "abstain", StateDependent: e.Program == "date"}
		b, _ := json.Marshal(re)
		lines = append(lines, string(b))
	}
	replay := filepath.Join(dir, "replay.jsonl")
	queue := filepath.Join(dir, "review-queue.jsonl")
	qb, _ := json.Marshal(reviewEntry{ShapeKey: keys["whoami"]})
	for p, c := range map[string]string{replay: strings.Join(lines, "\n") + "\n", queue: string(qb) + "\n"} {
		if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	corpus := filepath.Join(dir, "corpus.json")
	if err := os.WriteFile(corpus, []byte(promoteSeedCorpus), 0o644); err != nil {
		t.Fatal(err)
	}
	return promoteFixture{corpus: corpus, keys: keys, opts: corpusPromoteOpts{
		since: "2026-10-01", db: db, replay: replay, corpus: corpus, reviewQueue: queue,
		minCoverage: 100, src: sourceFlags{source: sourceCeta},
	}}
}

func runPromote(t *testing.T, o corpusPromoteOpts) string {
	t.Helper()
	var so, se bytes.Buffer
	if err := runCorpusPromote(&so, &se, o); err != nil {
		t.Fatalf("%v\n%s", err, se.String())
	}
	return so.String()
}

func promotedRowsOf(t *testing.T, path string) map[string]goldencorpus.Row {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var rows []goldencorpus.Row
	if err := json.Unmarshal(b, &rows); err != nil {
		t.Fatal(err)
	}
	out := map[string]goldencorpus.Row{}
	for _, r := range rows {
		for _, tg := range r.Tags {
			if k, ok := strings.CutPrefix(tg, "shape:"); ok {
				out[k] = r
			}
		}
	}
	return out
}

func TestCorpusPromoteMapsLabelsAndSkips(t *testing.T) {
	f := newPromoteFixture(t)
	report := runPromote(t, f.opts)
	got := promotedRowsOf(t, f.corpus)

	want := map[string]goldencorpus.Verdict{
		"ls": goldencorpus.Approve, "rm": goldencorpus.Reject, "pwd": goldencorpus.NotApprove, "id": goldencorpus.Approve,
	}
	// id is LLM-proposed allow, so approve.
	want["id"] = goldencorpus.Approve
	for prog, v := range want {
		r, ok := got[f.keys[prog]]
		if !ok {
			t.Fatalf("%s not promoted\n%s", prog, report)
		}
		if r.ExpectedVerdict != v {
			t.Errorf("%s verdict %q want %q", prog, r.ExpectedVerdict, v)
		}
		if r.Case != "decisiondb-"+shapeHash12(f.keys[prog]) {
			t.Errorf("%s case %q", prog, r.Case)
		}
		if r.Mode != goldencorpus.ModeAcceptEdits {
			t.Errorf("%s mode %q", prog, r.Mode)
		}
	}
	if n := got[f.keys["ls"]].Notes; n != "shape "+f.keys["ls"]+"; label=operator-reviewed" {
		t.Errorf("notes %q", n)
	}
	if n := got[f.keys["id"]].Notes; n != "shape "+f.keys["id"]+"; label=llm-proposed" {
		t.Errorf("notes %q", n)
	}
	for prog, reason := range map[string]string{
		"date": "state-dependent", "whoami": "queue-unreviewed", "uname": "ask-label", "hostname": "conflicting-labels",
	} {
		if _, ok := got[f.keys[prog]]; ok {
			t.Errorf("%s must not be promoted", prog)
		}
		if !strings.Contains(report, "skipped "+f.keys[prog]+" reason="+reason+"\n") {
			t.Errorf("missing skip line %s/%s\n%s", prog, reason, report)
		}
	}
	if !strings.HasPrefix(report, "promoted shapes=4 rows=5\ncoverage=5/") {
		t.Errorf("report header:\n%s", report)
	}
}

func TestCorpusPromoteRerunDoesNotDuplicate(t *testing.T) {
	f := newPromoteFixture(t)
	runPromote(t, f.opts)
	before, _ := os.ReadFile(f.corpus)
	report := runPromote(t, f.opts)
	after, _ := os.ReadFile(f.corpus)
	if !bytes.Equal(before, after) {
		t.Fatal("re-run changed the corpus")
	}
	if !strings.HasPrefix(report, "promoted shapes=0 rows=0\n") ||
		!strings.Contains(report, "skipped "+f.keys["ls"]+" reason=already-tagged") {
		t.Fatalf("re-run report:\n%s", report)
	}
}

func TestCorpusPromoteDryRunWritesNothingAndMatches(t *testing.T) {
	f := newPromoteFixture(t)
	o := f.opts
	o.dryRun = true
	dry := runPromote(t, o)
	if b, _ := os.ReadFile(f.corpus); string(b) != promoteSeedCorpus {
		t.Fatal("dry run wrote the corpus")
	}
	if real := runPromote(t, f.opts); real != dry {
		t.Fatalf("reports differ:\n%s\n---\n%s", dry, real)
	}
	// Existing bytes are untouched except the comma after the last row.
	b, _ := os.ReadFile(f.corpus)
	prefix := strings.TrimSuffix(strings.TrimRight(promoteSeedCorpus, "\n"), "]")
	prefix = strings.TrimRight(prefix, "\n")
	if !strings.HasPrefix(string(b), prefix+",\n") || !strings.HasSuffix(string(b), "\n]\n") {
		t.Fatalf("splice changed existing bytes:\n%s", b)
	}
}

func TestCorpusPromoteOperatorReviewedOnly(t *testing.T) {
	f := newPromoteFixture(t)
	o := f.opts
	o.operatorOnly = true
	o.reviewQueue = ""
	runPromote(t, o)
	got := promotedRowsOf(t, f.corpus)
	if _, ok := got[f.keys["id"]]; ok {
		t.Fatal("LLM-proposed shape promoted under --operator-reviewed-only")
	}
	if _, ok := got[f.keys["ls"]]; !ok {
		t.Fatal("operator-reviewed shape missing")
	}
}

func TestCorpusPromoteCoverageStop(t *testing.T) {
	f := newPromoteFixture(t)
	o := f.opts
	o.minCoverage = 0.0001 // any promotion makes coverage reach it
	runPromote(t, o)
	got := promotedRowsOf(t, f.corpus)
	if len(got) != 1 {
		t.Fatalf("want exactly one promotion before the stop, got %d", len(got))
	}
	if _, ok := got[f.keys["ls"]]; !ok {
		t.Fatal("the highest-row shape should go first")
	}
}

func TestCorpusPromoteResolveLabelExcluded(t *testing.T) {
	_, _, reason := resolveLabel(shapeLabels{rows: []promoteLabelRow{
		{decision: "allow", explanation: "operator-reviewed: x", excluded: true},
	}}, false, false)
	if reason != "excluded" {
		t.Fatalf("reason %q", reason)
	}
}

func TestCorpusPromoteRedactsTrackerIDs(t *testing.T) {
	f := newPromoteFixture(t)
	ids := filepath.Join(t.TempDir(), "ids.txt")
	if err := os.WriteFile(ids, []byte("tc-ab1\ntc-ab1.3\ntc-ab1.3.1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := loadIDRedactor(ids)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"bd show tc-ab1.3.1 && tc-ab1.3x tc-ab1":                          "bd show tc-REDACTED && tc-ab1.3x tc-REDACTED",
		"tc-ab1.md tc-ab1.7 tc-support tc-secrets":                        "tc-REDACTED.md tc-REDACTED.7 tc-support tc-secrets",
		"xtc-ab1 %2Ftc-ab1 pd-tc-ab1/x tc-ab1-foo /w/.worktrees/tc-ab1.3": "xtc-REDACTED %2Ftc-REDACTED pd-tc-REDACTED/x tc-REDACTED-foo /w/.worktrees/tc-REDACTED",
	}
	for in, want := range cases {
		if got := r.text(in); got != want {
			t.Errorf("text(%q) = %q, want %q", in, got, want)
		}
	}
	row := r.row(goldencorpus.Row{
		ToolInput:    goldencorpus.ToolInputFixture{ToolName: "Bash", ToolInput: map[string]any{"command": "bd show tc-ab1"}},
		CWDPathState: goldencorpus.PathStateFixture{CWD: "/w/tc-ab1"}, Notes: "shape tc-ab1", Tags: []string{"shape:tc-ab1"},
	})
	if row.ToolInput.ToolInput["command"] != "bd show tc-REDACTED" || row.CWDPathState.CWD != "/w/tc-REDACTED" || row.Notes != "shape tc-REDACTED" || row.Tags[0] != "shape:tc-REDACTED" {
		t.Errorf("row not redacted: %+v", row)
	}
	var nilR *idRedactor
	if nilR.text("tc-ab1") != "tc-ab1" {
		t.Error("nil redactor must not change text")
	}
	_ = f
}
