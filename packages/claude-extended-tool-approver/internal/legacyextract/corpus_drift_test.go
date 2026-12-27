package legacyextract

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/goldencorpus"
)

// TestCheckedInLegacyCorpusMatchesExtractor fails when the checked-in
// corpus_legacy.json differs from what the extractor produces, so a hand edit
// of the file (instead of a supersede table) or an unrecorded change to a legacy
// test cannot silently drift from the generator. The comparison is on parsed
// rows, so the formatter's whitespace is irrelevant. It needs no engine replay
// and no network. Regenerate with `go run ./cmd/legacyextract -write`.
func TestCheckedInLegacyCorpusMatchesExtractor(t *testing.T) {
	res, err := Run("../..")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	data, err := os.ReadFile("../goldencorpus/testdata/corpus_legacy.json")
	if err != nil {
		t.Fatal(err)
	}
	var checked []goldencorpus.Row
	if err := json.Unmarshal(data, &checked); err != nil {
		t.Fatal(err)
	}
	want := map[string]goldencorpus.Row{}
	for _, r := range res.Rows {
		want[r.Case] = r
	}
	got := map[string]goldencorpus.Row{}
	for _, r := range checked {
		got[r.Case] = r
	}
	for c := range got {
		if _, ok := want[c]; !ok {
			t.Errorf("row %q is checked in but the extractor does not produce it", c)
		}
	}
	for c, w := range want {
		g, ok := got[c]
		switch {
		case !ok:
			t.Errorf("row %q is produced by the extractor but not checked in", c)
		case !reflect.DeepEqual(g, w):
			t.Errorf("row %q differs: checked-in verdict %q cwd %+v, generated verdict %q cwd %+v (move hand edits into a settled_*.go table, then regenerate)",
				c, g.ExpectedVerdict, g.CWDPathState, w.ExpectedVerdict, w.CWDPathState)
		}
	}
}
