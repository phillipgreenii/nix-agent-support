package fold

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

type tableCase struct {
	Name     string   `json:"name"`
	Blockers []Closed `json:"blockers"`
	Folded   []string `json:"folded"`
	Want     []string `json:"want"`
}

// minCases is the floor of the shared case table.
const minCases = 12

func loadTable(t *testing.T) []tableCase {
	t.Helper()
	raw, err := os.ReadFile("../../testdata/fold-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []tableCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	return cases
}

func TestTableHoldsAtLeastTheTwelveCases(t *testing.T) {
	if n := len(loadTable(t)); n < minCases {
		t.Fatalf("fold-cases.json holds %d cases, want at least %d", n, minCases)
	}
}

func TestPendingFollowsTheSharedTable(t *testing.T) {
	for _, c := range loadTable(t) {
		t.Run(c.Name, func(t *testing.T) {
			got := Pending(c.Blockers, c.Folded)
			if !slices.Equal(got, c.Want) {
				t.Fatalf("Pending = %v, want %v", got, c.Want)
			}
		})
	}
}

func TestParseAcceptsBothStoredForms(t *testing.T) {
	for name, raw := range map[string]string{
		"array":                    `["a","b"]`,
		"string holding the array": `"[\"a\",\"b\"]"`,
	} {
		if got := Parse(json.RawMessage(raw)); !slices.Equal(got, []string{"a", "b"}) {
			t.Errorf("%s: Parse = %v", name, got)
		}
	}
	for _, raw := range []string{``, `""`, `"not json"`, `7`, `null`} {
		if got := Parse(json.RawMessage(raw)); len(got) != 0 {
			t.Errorf("Parse(%q) = %v, want empty", raw, got)
		}
	}
}

func TestTextIsAJSONArray(t *testing.T) {
	if got := Text(nil); got != "[]" {
		t.Errorf("Text(nil) = %q", got)
	}
	if got := Text([]string{"a", "b"}); got != `["a","b"]` {
		t.Errorf("Text = %q", got)
	}
}
