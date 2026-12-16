package line

import (
	"encoding/json"
	"testing"
)

func TestKVJoinsPairsInOrder(t *testing.T) {
	got := KV(Pair{"outcome", "filed"}, Pair{"id", "x-1"}, Pair{"kept", ""})
	if want := "outcome=filed id=x-1 kept="; got != want {
		t.Fatalf("KV = %q, want %q", got, want)
	}
}

func TestKVQuotesValuesThatWouldBreakTheLine(t *testing.T) {
	got := KV(Pair{"outcome", "ok"}, Pair{"title", "two words\nand a break"})
	if want := `outcome=ok title="two words\nand a break"`; got != want {
		t.Fatalf("KV = %q, want %q", got, want)
	}
}

func TestObjectTypesIntegersAndCsvLists(t *testing.T) {
	raw, err := Object([]Pair{
		{"outcome", "partial"}, {"count", "3"}, {"withdrawn", "a,b"}, {"kept", ""}, {"id", "7"},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("not JSON: %v: %s", err, raw)
	}
	if got["count"] != float64(3) {
		t.Errorf("count = %#v, want the number 3", got["count"])
	}
	if w, ok := got["withdrawn"].([]any); !ok || len(w) != 2 || w[1] != "b" {
		t.Errorf("withdrawn = %#v, want [a b]", got["withdrawn"])
	}
	if k, ok := got["kept"].([]any); !ok || len(k) != 0 {
		t.Errorf("kept = %#v, want an empty array", got["kept"])
	}
	if got["id"] != "7" {
		t.Errorf("id = %#v, want the string 7", got["id"])
	}
}

func TestObjectKeepsKeyOrderAndCarriesItems(t *testing.T) {
	raw, err := Object([]Pair{{"outcome", "ok"}, {"count", "1"}},
		[][]Pair{{{"id", "r-1"}, {"title", "t"}}})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"outcome":"ok","count":1,"items":[{"id":"r-1","title":"t"}]}`; string(raw) != want {
		t.Fatalf("Object = %s, want %s", raw, want)
	}
}
