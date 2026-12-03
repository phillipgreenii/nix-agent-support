package drain

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/phillipgreenii/x/cmdrun"
	"github.com/phillipgreenii/x/cmdruntest"
)

// stampFake answers `bd show` per bead id from beads (a JSON object body).
func stampFake(t *testing.T, beads map[string]string) *cmdruntest.Fake {
	t.Helper()
	f := cmdruntest.New(t)
	f.On(func(c cmdrun.Call) bool { return c.Name == "bd" && len(c.Args) > 1 && c.Args[0] == "show" }).
		Respond(func(c cmdrun.Call) cmdrun.Result {
			if b, ok := beads[c.Args[1]]; ok {
				return cmdruntest.Out(`{"data":[` + b + `]}`)
			}
			return cmdruntest.Fail(1, "Issue "+c.Args[1]+" not found")
		})
	return f
}

func packet(meta, parent, assignee string) string {
	p := `"id":"example-1","issue_type":"task","status":"in_progress","assignee":"` + assignee + `"`
	if parent != "" {
		p += `,"parent":"` + parent + `"`
	}
	if meta != "" {
		p += `,"metadata":{` + meta + `}`
	}
	return `{` + p + `}`
}

func docket(rev string, comments string) string {
	m := ""
	if rev != "" {
		m = `,"metadata":{"pd_rev":` + rev + `}`
	}
	return `{"id":"docket-1","issue_type":"epic","status":"open"` + m + `,"comments":[` + comments + `]}`
}

func check(t *testing.T, beads map[string]string) (StampCheckResult, error) {
	t.Helper()
	return StampCheck(context.Background(), Deps{Run: stampFake(t, beads).Runner()}, StampCheckParams{Bead: "example-1"})
}

func TestStampCheck_everyBranch(t *testing.T) {
	cases := []struct {
		name    string
		meta    string
		parent  string
		docket  string
		curated string
		stamp   string
		reason  string
	}{
		{"not curated", "", "docket-1", docket("3", ""), "no", "", ""},
		{"null is not curated", `"pd_curated_rev":null`, "docket-1", docket("3", ""), "no", "", ""},
		{"current, number form", `"pd_curated_rev":3`, "docket-1", docket("3", ""), "yes", "current", ""},
		{"current, string form on both", `"pd_curated_rev":"3"`, "docket-1", docket(`"3"`, ""), "yes", "current", ""},
		{"mismatch", `"pd_curated_rev":3`, "docket-1", docket("4", ""), "yes", "refused", StampMismatch},
		{"numeric not lexical, 10 vs 9", `"pd_curated_rev":9`, "docket-1", docket("10", ""), "yes", "refused", StampMismatch},
		{"10 equals 10 although '10' < '9' lexically", `"pd_curated_rev":10`, "docket-1", docket("10", ""), "yes", "current", ""},
		{"stale flag", `"pd_curated_rev":3,"pd_stale":"3"`, "docket-1", docket("3", ""), "yes", "refused", StampStale},
		{"float is malformed", `"pd_curated_rev":3.5`, "docket-1", docket("3", ""), "yes", "refused", StampMalformed},
		{"object is malformed", `"pd_curated_rev":{"a":1}`, "docket-1", docket("3", ""), "yes", "refused", StampMalformed},
		{"non-numeric string is malformed", `"pd_curated_rev":"abc"`, "docket-1", docket("3", ""), "yes", "refused", StampMalformed},
		{"malformed docket rev", `"pd_curated_rev":3`, "docket-1", docket(`"x"`, ""), "yes", "refused", StampMalformed},
		{"no parent", `"pd_curated_rev":3`, "", "", "yes", "refused", StampNoDocket},
		{"docket without pd_rev", `"pd_curated_rev":3`, "docket-1", docket("", ""), "yes", "refused", StampNoDocket},
	}
	for _, tc := range cases {
		beads := map[string]string{"example-1": packet(tc.meta, tc.parent, "a-drain")}
		if tc.docket != "" {
			beads["docket-1"] = tc.docket
		}
		res, err := check(t, beads)
		if res.Curated != tc.curated || res.Stamp != tc.stamp || res.Reason != tc.reason {
			t.Errorf("%s: res = %+v err = %v", tc.name, res, err)
		}
		if (tc.stamp == "refused") != errors.Is(err, ErrStampRefused) || (tc.stamp != "refused" && err != nil) {
			t.Errorf("%s: err = %v", tc.name, err)
		}
	}
}

func TestStampCheck_notFound(t *testing.T) {
	if _, err := check(t, map[string]string{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v", err)
	}
}

func updateCalls(f *cmdruntest.Fake) [][]string {
	var out [][]string
	for _, c := range f.Calls() {
		if c.Name == "bd" && slices.Contains(c.Args, "update") {
			out = append(out, c.Args)
		}
	}
	return out
}

func refuseFake(t *testing.T, beads map[string]string, updateCode int) *cmdruntest.Fake {
	f := stampFake(t, beads)
	// Reclaim finds no worktree for the branch: git answers an empty worktree list.
	f.On(cmdruntest.MatchName("git")).Return(cmdruntest.Out(""))
	f.On(bdVerb("comment")).Return(cmdruntest.Out("{}"))
	return f
}

func refuse(t *testing.T, f *cmdruntest.Fake, skip string) (StampRefuseResult, error) {
	t.Helper()
	return StampRefuse(context.Background(), Deps{Run: f.Runner()}, StampRefuseParams{
		Bead: "example-1", Repo: t.TempDir(), Actor: "a-drain", DocketComment: skip,
	})
}

func TestStampRefuse_deferNeverOpenOneUpdateGuardedAndStaleSet(t *testing.T) {
	f := refuseFake(t, map[string]string{
		"example-1": packet(`"pd_curated_rev":3`, "docket-1", "a-drain"),
		"docket-1":  docket("4", ""),
	}, 0)
	f.On(func(c cmdrun.Call) bool { return c.Name == "bd" && slices.Contains(c.Args, "update") }).Return(cmdruntest.Out("{}"))
	res, err := refuse(t, f, "auto")
	if err != nil || res.Outcome != "deferred" || res.PdStale != "set" || res.DocketComment != "posted" || res.Released != "yes" {
		t.Fatalf("res = %+v err = %v", res, err)
	}
	ups := updateCalls(f)
	if len(ups) != 1 {
		t.Fatalf("want exactly one bd update, got %v", ups)
	}
	j := strings.Join(ups[0], " ")
	for _, want := range []string{"--status deferred", "--assignee ", "--if-assignee a-drain", "--set-metadata pd_stale=4", "--actor a-drain"} {
		if !strings.Contains(j, want) {
			t.Errorf("update lacks %q: %s", want, j)
		}
	}
	if strings.Contains(j, "--status open") || strings.Contains(j, "--add-label") {
		t.Errorf("update must never open or label: %s", j)
	}
	wantText := "stamp check refused example-1 (pd_curated_rev=3, pd_rev=4): reconcile owed (stamp catch-up if the last reconcile completed)"
	if res.CommentText != wantText {
		t.Errorf("comment = %q", res.CommentText)
	}
}

func TestStampRefuse_foreignAssigneeWritesNothing(t *testing.T) {
	f := refuseFake(t, map[string]string{"example-1": packet(`"pd_curated_rev":3`, "docket-1", "someone-drain"), "docket-1": docket("4", "")}, 0)
	res, err := refuse(t, f, "auto")
	if !errors.Is(err, ErrNotMine) || res.Outcome != "not-mine" {
		t.Fatalf("res = %+v err = %v", res, err)
	}
	for _, c := range f.Calls() {
		if c.Name != "bd" || c.Args[0] != "show" {
			t.Errorf("a not-mine bead must cause no write or git call: %v", c.Args)
		}
	}
}

func TestStampRefuse_unassignedUsesEmptyIfAssignee(t *testing.T) {
	f := refuseFake(t, map[string]string{"example-1": packet(`"pd_curated_rev":3`, "docket-1", ""), "docket-1": docket("4", "")}, 0)
	f.On(func(c cmdrun.Call) bool { return c.Name == "bd" && slices.Contains(c.Args, "update") }).Return(cmdruntest.Out("{}"))
	if _, err := refuse(t, f, "auto"); err != nil {
		t.Fatal(err)
	}
	args := updateCalls(f)[0]
	i := slices.Index(args, "--if-assignee")
	if i < 0 || args[i+1] != "" {
		t.Errorf("want --if-assignee with an empty value: %q", args)
	}
}

func TestStampRefuse_keptStaleAndDedupe(t *testing.T) {
	text := "stamp check refused example-1 (pd_curated_rev=3, pd_rev=4): reconcile owed (stamp catch-up if the last reconcile completed)"
	cm := `{"text":"` + text + `"}`
	f := refuseFake(t, map[string]string{
		"example-1": packet(`"pd_curated_rev":3,"pd_stale":"4"`, "docket-1", "a-drain"),
		"docket-1":  docket("4", cm),
	}, 0)
	f.On(func(c cmdrun.Call) bool { return c.Name == "bd" && slices.Contains(c.Args, "update") }).Return(cmdruntest.Out("{}"))
	res, err := refuse(t, f, "auto")
	if err != nil || res.PdStale != "kept" || res.DocketComment != "already" {
		t.Fatalf("res = %+v err = %v", res, err)
	}
	if strings.Contains(strings.Join(updateCalls(f)[0], " "), "pd_stale") {
		t.Error("a set pd_stale must not be rewritten")
	}
	// A new pd_rev (reconcile happened, refused again) posts a new comment.
	f2 := refuseFake(t, map[string]string{
		"example-1": packet(`"pd_curated_rev":3`, "docket-1", "a-drain"),
		"docket-1":  docket("5", cm),
	}, 0)
	f2.On(func(c cmdrun.Call) bool { return c.Name == "bd" && slices.Contains(c.Args, "update") }).Return(cmdruntest.Out("{}"))
	if res, _ := refuse(t, f2, "auto"); res.DocketComment != "posted" {
		t.Errorf("new numbers must post: %+v", res)
	}
}

func TestStampRefuse_skipNoDocketAndFailures(t *testing.T) {
	upd := func(c cmdrun.Call) bool { return c.Name == "bd" && slices.Contains(c.Args, "update") }
	f := refuseFake(t, map[string]string{"example-1": packet(`"pd_curated_rev":3`, "docket-1", "a-drain"), "docket-1": docket("4", "")}, 0)
	f.On(upd).Return(cmdruntest.Out("{}"))
	if res, err := refuse(t, f, "skip"); err != nil || res.DocketComment != "skipped" {
		t.Errorf("skip: res = %+v err = %v", res, err)
	}
	// No docket: still deferred and released, exit-30 error, no pd_stale, no comment.
	f = refuseFake(t, map[string]string{"example-1": packet(`"pd_curated_rev":3`, "", "a-drain")}, 0)
	f.On(upd).Return(cmdruntest.Out("{}"))
	res, err := refuse(t, f, "auto")
	if !errors.Is(err, ErrStampIncomplete) || res.DocketComment != "no-docket" || res.PdStale != "skipped" || res.Released != "yes" {
		t.Errorf("no docket: res = %+v err = %v", res, err)
	}
	// The comment write fails: deferred and released, incomplete.
	f = stampFake(t, map[string]string{"example-1": packet(`"pd_curated_rev":3`, "docket-1", "a-drain"), "docket-1": docket("4", "")})
	f.On(cmdruntest.MatchName("git")).Return(cmdruntest.Out(""))
	f.On(upd).Return(cmdruntest.Out("{}"))
	f.On(bdVerb("comment")).Return(cmdruntest.Fail(1, "x"))
	if res, err = refuse(t, f, "auto"); !errors.Is(err, ErrStampIncomplete) || res.DocketComment != "failed" || res.Released != "yes" {
		t.Errorf("comment failure: res = %+v err = %v", res, err)
	}
	// The defer itself fails: released=no.
	f = refuseFake(t, map[string]string{"example-1": packet(`"pd_curated_rev":3`, "docket-1", "a-drain"), "docket-1": docket("4", "")}, 0)
	f.On(upd).Return(cmdruntest.Fail(1, "x"))
	if res, err = refuse(t, f, "auto"); err == nil || errors.Is(err, ErrStampIncomplete) || res.Released != "no" {
		t.Errorf("defer failure: res = %+v err = %v", res, err)
	}
	// A precondition mismatch (exit 13) is not-mine.
	f = refuseFake(t, map[string]string{"example-1": packet(`"pd_curated_rev":3`, "docket-1", "a-drain"), "docket-1": docket("4", "")}, 0)
	f.On(upd).Return(cmdruntest.Fail(13, "x"))
	if res, err = refuse(t, f, "auto"); !errors.Is(err, ErrNotMine) || res.Outcome != "not-mine" {
		t.Errorf("guard mismatch: res = %+v err = %v", res, err)
	}
}

func bdVerb(v string) func(cmdrun.Call) bool {
	return func(c cmdrun.Call) bool { return c.Name == "bd" && len(c.Args) > 0 && c.Args[0] == v }
}
