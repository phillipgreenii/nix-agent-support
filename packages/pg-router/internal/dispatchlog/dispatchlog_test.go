package dispatchlog

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func row(ts, role, extra string) string {
	return `{"kind":"dispatch","msg":"dispatch result","time":"` + ts + `","role":"` + role + `","bead":"b-1"` + extra + `}`
}

func write(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fixture: one rotation (older) and the live file, plus rows that must be ignored.
func fixture(t *testing.T) string {
	dir := t.TempDir()
	p := filepath.Join(dir, "events.jsonl")
	write(t, p+".1",
		row("2026-12-01T10:00:00Z", "drain", `,"actions":[{"verb":"close","refs":[]}]`),
		row("2026-12-01T11:00:00Z", "drain", `,"error":"x: signal: killed","attempt":1,"will_retry":true`),
	)
	write(t, p,
		row("2026-12-02T10:00:00Z", "drain", `,"error":"x: signal: killed","attempt":2,"will_retry":false`),
		row("2026-12-02T11:00:00Z", "review", `,"actions":[{"verb":"review-pr","refs":[]},{"verb":"review-pr","refs":[]}]`),
		row("2026-12-02T12:00:00Z", "review", `,"error":"bad input"`),
		`{"kind":"reminder","time":"2026-12-02T12:30:00Z","role":"drain"}`,
		`not json`,
		`{"kind":"dispatch","time":"2026-12-02T13:00:00Z"`, // torn last line
	)
	return p
}

func TestReadSpansRotationsOldestFirstAndSkipsNoise(t *testing.T) {
	recs, err := Read(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 5 {
		t.Fatalf("got %d records, want 5: %+v", len(recs), recs)
	}
	if recs[0].Time.After(recs[4].Time) {
		t.Fatalf("not oldest first")
	}
}

func TestReadMissingLogIsEmpty(t *testing.T) {
	recs, err := Read(filepath.Join(t.TempDir(), "events.jsonl"))
	if err != nil || len(recs) != 0 {
		t.Fatalf("recs=%v err=%v", recs, err)
	}
}

func TestOutcomeAndFailureClass(t *testing.T) {
	recs, _ := Read(fixture(t))
	var got []string
	for _, r := range recs {
		got = append(got, r.Outcome+"/"+r.FailureClass)
	}
	want := []string{"ok/", "retried/killed", "failed/killed", "ok/", "failed/deterministic"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestFilter(t *testing.T) {
	recs, _ := Read(fixture(t))
	ts := func(s string) time.Time { v, _ := time.Parse(time.RFC3339, s); return v }
	cases := []struct {
		name string
		f    Filter
		want int
	}{
		{"none", Filter{}, 5},
		{"role", Filter{Roles: []string{"review"}}, 2},
		{"two roles", Filter{Roles: []string{"review", "drain"}}, 5},
		{"outcome failed", Filter{Outcome: "failed"}, 2},
		{"outcome retried", Filter{Outcome: "retried"}, 1},
		{"outcome ok", Filter{Outcome: "ok"}, 2},
		{"since inclusive", Filter{Since: ts("2026-12-02T10:00:00Z")}, 3},
		{"until exclusive", Filter{Until: ts("2026-12-02T10:00:00Z")}, 2},
		{"window and role", Filter{Roles: []string{"drain"}, Since: ts("2026-12-01T10:30:00Z"), Until: ts("2026-12-02T10:30:00Z")}, 2},
	}
	for _, c := range cases {
		if got := len(c.f.Apply(recs)); got != c.want {
			t.Errorf("%s: got %d want %d", c.name, got, c.want)
		}
	}
}

func TestSummarize(t *testing.T) {
	recs, _ := Read(fixture(t))
	got := Summarize(recs)
	if len(got) != 2 || got[0].Role != "drain" || got[1].Role != "review" {
		t.Fatalf("roles: %+v", got)
	}
	d := got[0]
	if d.Dispatches != 3 || d.ErrorCount != 2 || d.Retries != 1 ||
		!reflect.DeepEqual(d.Errors, map[string]int{"killed": 2}) ||
		!reflect.DeepEqual(d.Results, map[string]int{"close": 1}) {
		t.Fatalf("drain: %+v", d)
	}
	r := got[1]
	if r.Dispatches != 2 || r.ErrorCount != 1 || r.Retries != 0 ||
		!reflect.DeepEqual(r.Errors, map[string]int{"deterministic": 1}) ||
		!reflect.DeepEqual(r.Results, map[string]int{"review-pr": 2}) {
		t.Fatalf("review: %+v", r)
	}
}

func TestParseTime(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	for in, want := range map[string]time.Time{
		"2h":                   now.Add(-2 * time.Hour),
		"3d":                   now.Add(-72 * time.Hour),
		"2026-12-01T00:00:00Z": time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
	} {
		got, err := ParseTime(in, now)
		if err != nil || !got.Equal(want) {
			t.Errorf("%s: %v %v", in, got, err)
		}
	}
	if _, err := ParseTime("soon", now); err == nil {
		t.Fatal("want error")
	}
}
