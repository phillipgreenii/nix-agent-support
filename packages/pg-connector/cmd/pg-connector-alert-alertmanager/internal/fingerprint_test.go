package internal

import (
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"testing"
)

type vectorFile struct {
	ExcludedLabels []string `json:"excluded_labels"`
	Cases          []struct {
		Name    string            `json:"name"`
		RuleUID string            `json:"rule_uid"`
		Labels  map[string]string `json:"labels"`
		Stored  string            `json:"stored"`
		Want    string            `json:"want"`
	} `json:"cases"`
}

func loadVectors(t *testing.T) vectorFile {
	t.Helper()
	b, err := os.ReadFile("../../../testdata/alert-fingerprint-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectorFile
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Cases) == 0 {
		t.Fatal("no golden cases")
	}
	return v
}

func TestGoldenVectors_ExcludedListEqualsFile(t *testing.T) {
	v := loadVectors(t)
	want := append([]string{}, v.ExcludedLabels...)
	sort.Strings(want)
	if !reflect.DeepEqual(excludedLabels, want) {
		t.Fatalf("excludedLabels = %v, want the golden file's %v", excludedLabels, want)
	}
}

func TestGoldenVectors(t *testing.T) {
	for _, c := range loadVectors(t).Cases {
		t.Run(c.Name, func(t *testing.T) {
			if got := fingerprint(c.RuleUID, c.Labels); got != c.Want {
				t.Errorf("fingerprint = %q, want %q", got, c.Want)
			}
			if got := normalizeFingerprint(c.Stored); got != c.Want {
				t.Errorf("normalizeFingerprint(stored) = %q, want %q", got, c.Want)
			}
			if got := normalizeFingerprint(c.Want); got != c.Want {
				t.Errorf("not idempotent: normalizeFingerprint(want) = %q, want %q", got, c.Want)
			}
		})
	}
}

func TestNormalizeFingerprint_NoBarUnchanged(t *testing.T) {
	if got := normalizeFingerprint("binary-hash-mismatch"); got != "binary-hash-mismatch" {
		t.Fatalf("got %q", got)
	}
}
