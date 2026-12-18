package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var dispatchesNow = time.Date(2026, 12, 2, 14, 0, 0, 0, time.UTC)

func dispatchRow(ts, role, extra string) string {
	return `{"kind":"dispatch","time":"` + ts + `","role":"` + role + `","bead":"b-1"` + extra + `}`
}

func dispatchFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "events.jsonl")
	rot := strings.Join([]string{
		dispatchRow("2026-12-01T10:00:00Z", "drain", `,"actions":[{"verb":"close","refs":[]}]`),
		dispatchRow("2026-12-01T11:00:00Z", "drain", `,"error":"signal: killed","will_retry":true`),
	}, "\n") + "\n"
	live := strings.Join([]string{
		dispatchRow("2026-12-02T10:00:00Z", "drain", `,"error":"signal: killed"`),
		dispatchRow("2026-12-02T11:00:00Z", "review", `,"actions":[{"verb":"review-pr","refs":[]}]`),
	}, "\n") + "\n"
	for f, c := range map[string]string{p + ".1": rot, p: live} {
		if err := os.WriteFile(f, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func callDispatches(t *testing.T, path string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := dispatches(&out, &errb, path, dispatchesNow, args)
	return code, out.String(), errb.String()
}

func TestDispatchesJSONFiltersAndSpansRotations(t *testing.T) {
	p := dispatchFixture(t)
	code, out, errs := callDispatches(t, p, "--json")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, errs)
	}
	var all struct {
		Records []map[string]any `json:"records"`
	}
	if err := json.Unmarshal([]byte(out), &all); err != nil || len(all.Records) != 4 {
		t.Fatalf("records=%d err=%v out=%s", len(all.Records), err, out)
	}
	for _, c := range []struct {
		args []string
		want int
	}{
		{[]string{"--role", "review"}, 1},
		{[]string{"--role", "review", "--role", "drain"}, 4},
		{[]string{"--outcome", "failed"}, 1},
		{[]string{"--outcome", "retried"}, 1},
		{[]string{"--since", "4h"}, 2},
		{[]string{"--since", "2026-12-01T10:30:00Z", "--until", "2026-12-02T10:30:00Z"}, 2},
	} {
		_, out, _ := callDispatches(t, p, append([]string{"--json"}, c.args...)...)
		var got struct {
			Records []map[string]any `json:"records"`
		}
		if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Records) != c.want {
			t.Errorf("%v: got %d want %d (%v)", c.args, len(got.Records), c.want, err)
		}
	}
}

func TestDispatchesSummaryJSON(t *testing.T) {
	code, out, errs := callDispatches(t, dispatchFixture(t), "--summary", "--json")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, errs)
	}
	var got struct {
		Roles []struct {
			Role       string
			Dispatches int
			ErrorCount int
			Errors     map[string]int
			Retries    int
			Results    map[string]int
		} `json:"roles"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Roles) != 2 {
		t.Fatalf("%v %s", err, out)
	}
	d := got.Roles[0]
	if d.Role != "drain" || d.Dispatches != 3 || d.ErrorCount != 2 || d.Retries != 1 || d.Errors["killed"] != 2 || d.Results["close"] != 1 {
		t.Fatalf("drain = %+v", d)
	}
}

func TestDispatchesHumanOutput(t *testing.T) {
	_, out, _ := callDispatches(t, dispatchFixture(t))
	if strings.Count(out, "\n") != 4 || !strings.Contains(out, "role=review") || !strings.Contains(out, "outcome=retried") {
		t.Fatalf("out:\n%s", out)
	}
	_, out, _ = callDispatches(t, dispatchFixture(t), "--summary")
	if !strings.Contains(out, "drain") || !strings.Contains(out, "killed=2") || !strings.Contains(out, "close=1") {
		t.Fatalf("summary:\n%s", out)
	}
}

func TestDispatchesEmptyAndMissingLog(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "events.jsonl")
	code, out, _ := callDispatches(t, missing, "--json")
	if code != exitOK || strings.TrimSpace(out) != `{"records":[]}` {
		t.Fatalf("%d %q", code, out)
	}
	code, out, _ = callDispatches(t, missing, "--summary", "--json")
	if code != exitOK || strings.TrimSpace(out) != `{"roles":[]}` {
		t.Fatalf("%d %q", code, out)
	}
	if _, out, _ = callDispatches(t, missing); !strings.Contains(out, "no dispatches") {
		t.Fatalf("%q", out)
	}
}

func TestDispatchesUsageErrors(t *testing.T) {
	p := dispatchFixture(t)
	for _, args := range [][]string{{"--outcome", "nope"}, {"--since", "soon"}, {"extra"}, {"--bogus"}} {
		if code, _, _ := callDispatches(t, p, args...); code != exitUsage {
			t.Errorf("%v: exit %d, want usage", args, code)
		}
	}
}

func TestDispatchesUnreadableLog(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "events.jsonl")
	if err := os.WriteFile(p, []byte("x"), 0o000); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := callDispatches(t, p); code != exitUnavailable {
		t.Fatalf("exit %d, want unavailable", code)
	}
}

func TestDispatchesRoutesWithoutCore(t *testing.T) {
	if r := route([]string{"pg-router", "dispatches", "--json"}); r.kind != routeDispatches {
		t.Fatalf("route = %v", r.kind)
	}
}
