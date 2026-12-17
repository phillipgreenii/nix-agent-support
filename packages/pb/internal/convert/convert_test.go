package convert

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/phillipgreenii/pb/internal/unstick"
)

func rows() []unstick.Row {
	return []unstick.Row{
		{ID: "a-1", Status: "open", IssueType: "task", Labels: []string{"human"}},
		{
			ID: "a-2", Status: "blocked", IssueType: "bug", Labels: []string{"escalated", "attention", "x"},
			Dependencies: []unstick.Dep{{IssueID: "a-2", DependsOnID: "r-1", Type: "blocks"}},
		},
		{ID: "a-3", Status: "closed", IssueType: "task", Labels: []string{"human"}},
		{ID: "a-4", Status: "open", IssueType: "task", Labels: []string{"other"}},
		{
			ID: "a-5", Status: "deferred", IssueType: "task", Labels: []string{"human", "escalated"},
			Dependencies: []unstick.Dep{{IssueID: "a-5", DependsOnID: "r-2", Type: "blocks"}},
		},
		{
			ID: "r-1", Status: "open", IssueType: "support-request", Labels: []string{"human"},
			Metadata: map[string]any{"filed_by": "conversion"},
		},
		{ID: "r-2", Status: "open", IssueType: "support-request", Metadata: map[string]any{"filed_by": "triager"}},
	}
}

func TestCandidates_filterAndMarker(t *testing.T) {
	got := Candidates(rows())
	var ids []string
	for _, c := range got {
		ids = append(ids, c.ID)
	}
	// closed a-3, unlabeled a-4 and the support-request r-1 are not candidates.
	if want := []string{"a-1", "a-2", "a-5"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("candidates = %v, want %v", ids, want)
	}
	byID := map[string]Candidate{}
	for _, c := range got {
		byID[c.ID] = c
	}
	if byID["a-1"].Converted {
		t.Error("a-1 has no blocker; Converted must be false")
	}
	if c := byID["a-2"]; !c.Converted || !reflect.DeepEqual(c.ConvertedRequests, []string{"r-1"}) {
		t.Errorf("a-2 = %+v, want converted by r-1", c)
	}
	if byID["a-5"].Converted {
		t.Error("a-5 is blocked by a request not filed by the conversion; Converted must be false")
	}
	if c := byID["a-2"]; c.Type != "bug" || c.Status != "blocked" || len(c.Labels) != 3 {
		t.Errorf("a-2 type/status/labels not carried: %+v", c)
	}
}

func TestBatches(t *testing.T) {
	cs := make([]Candidate, 5)
	for i := range cs {
		cs[i].ID = string(rune('a' + i))
	}
	b := Batches(cs, 2)
	if len(b) != 3 || len(b[0]) != 2 || len(b[2]) != 1 || b[2][0].ID != "e" {
		t.Fatalf("batches = %+v", b)
	}
	if got := Batches(nil, 10); len(got) != 0 {
		t.Errorf("no candidates must give no batches, got %d", len(got))
	}
	if got := Batches(cs, 0); len(got) != 5 {
		t.Errorf("size below 1 must act as 1, got %d batches", len(got))
	}
}

func TestChildEnv(t *testing.T) {
	env := []string{"A=1", "BEADS_DIR=/x", "B=2"}
	if got := ChildEnv(env, "/t"); !reflect.DeepEqual(got, []string{"A=1", "B=2"}) {
		t.Errorf("with tracker: %v", got)
	}
	if got := ChildEnv(env, ""); !reflect.DeepEqual(got, env) {
		t.Errorf("without tracker the env must stay: %v", got)
	}
}

func TestWriteBatchesAndReport_totals(t *testing.T) {
	w := t.TempDir()
	cands := []Candidate{{ID: "a-1"}, {ID: "a-2"}, {ID: "a-3"}, {ID: "a-4"}, {ID: "a-5"}, {ID: "a-6"}}
	prep, err := WriteBatches(w, Batches(cands, 4))
	if err != nil {
		t.Fatal(err)
	}
	if len(prep.Batches) != 2 || prep.Batches[0].Name != "B01" || prep.Batches[1].Name != "B02" {
		t.Fatalf("prep = %+v", prep)
	}
	for _, f := range []string{"batches/B01.json", "batches/B02.json", "prepare.json"} {
		if _, err := os.Stat(filepath.Join(w, f)); err != nil {
			t.Errorf("missing %s", f)
		}
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(w, "results", name+".json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("a-1", `{"bead":"a-1","outcome":"leave"}`)
	write("a-2", `{"bead":"a-2","outcome":"fold-in","reason":"answer on the bead"}`)
	write("a-3", `{"bead":"a-3","outcome":"convert","requests":[{"id":"r-9","kind":"question","rung":"human","state":"filed","title":"Which?"},{"kind":"action","rung":"escalated","state":"proposed","title":"Run it"}]}`)
	write("a-4", `{"bead":"a-4","outcome":"cannot-tell"}`)
	write("a-5", `not json`)
	back, err := ReadPrepared(w)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := BuildReport(w, back)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := rep.FirstLine(), "outcome=reported leave=1 fold-in=1 convert=1 cannot-tell=2"; got != want {
		t.Errorf("first line = %q, want %q", got, want)
	}
	if !reflect.DeepEqual(rep.NoResult, []string{"a-6"}) {
		t.Errorf("no result = %v", rep.NoResult)
	}
	out := rep.Render()
	for _, want := range []string{
		"a-1 leave\n", "a-2 fold-in: answer on the bead\n",
		"a-3 convert\n  request r-9 kind=question rung=human state=filed title=Which?\n",
		"  request - kind=action rung=escalated state=proposed title=Run it\n",
		"a-5 cannot-tell: unreadable result file", "no result (not worked yet): a-6\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("report lacks %q:\n%s", want, out)
		}
	}
}

func TestBuildReport_unknownOutcomeCountsAsCannotTell(t *testing.T) {
	w := t.TempDir()
	if _, err := WriteBatches(w, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ResultFile(w, "a-1"), []byte(`{"bead":"a-1","outcome":"wat"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	rep, err := BuildReport(w, Prepared{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.CannotTell != 1 || !strings.Contains(rep.Render(), `unknown outcome "wat"`) {
		t.Errorf("report = %+v", rep)
	}
}
