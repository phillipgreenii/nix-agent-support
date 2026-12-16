package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/phillipgreenii/pb/internal/drain"
	"github.com/phillipgreenii/x/cmdrun"
	"github.com/phillipgreenii/x/cmdruntest"
)

func bdJoined(c cmdrun.Call) string { return c.Name + " " + strings.Join(c.Args, " ") }

// show --probe ends in fold=<n>; --dir reaches the bd dep list call; both bd
// envelopes are read; a bd failure prints fold=unknown with exit 0.
func TestDrainShow_probeLineEndsInFold(t *testing.T) {
	const head = "outcome=claimed id=example-1 type=task priority=2 status=in_progress assignee=a-drain curated=yes"
	depRows := `[{"id":"r-1","issue_type":"support-request","status":"closed"},{"id":"r-2","issue_type":"support-request","status":"closed"}]`
	cases := []struct {
		name, dep, show string
		fail            bool
		want            string
	}{
		{"enveloped", `{"data":` + depRows + `}`, `{"data":[{"id":"r-1","metadata":{}},{"id":"r-2","metadata":{"resolution":"done"}}]}`, false, head + " fold=2"},
		{"bare", depRows, `[{"id":"r-1","metadata":{}},{"id":"r-2","metadata":{"resolution":"withdrawn"}}]`, false, head + " fold=1"},
		{"none", `{"data":[]}`, "", false, head + " fold=0"},
		{"bd failure", "", "", true, head + " fold=unknown"},
	}
	for _, c := range cases {
		f := cmdruntest.New(t)
		f.On(func(k cmdrun.Call) bool { return strings.Contains(bdJoined(k), "--include-comments") }).
			Return(cmdruntest.Out(`{"data":[{"id":"example-1","issue_type":"task","status":"in_progress","assignee":"a-drain","priority":2,"title":"T","metadata":{"pd_curated_rev":1}}]}`))
		f.On(func(k cmdrun.Call) bool { return strings.Contains(bdJoined(k), "list --parent") }).
			Return(cmdruntest.Out(`{"data":[]}`))
		dep := cmdruntest.Out(c.dep)
		if c.fail {
			dep = cmdruntest.Fail(1, "down")
		}
		f.On(func(k cmdrun.Call) bool { return strings.Contains(bdJoined(k), "dep list") }).Return(dep)
		f.On(func(k cmdrun.Call) bool { return strings.Contains(bdJoined(k), "show r-1") }).Return(cmdruntest.Out(c.show))
		out, err := execCmd(newDrainShowCmdWith(drain.Deps{Run: f.Runner()}),
			"--bead", "example-1", "--actor", "a-drain", "--probe", "--dir", "/the/db")
		if err != nil || firstLine(out) != c.want {
			t.Errorf("%s: out = %q err = %v, want first line %q", c.name, out, err, c.want)
		}
		dirOK := false
		for _, k := range f.Calls() {
			if bdJoined(k) == "bd -C /the/db dep list example-1 --type blocks --json" {
				dirOK = true
			}
		}
		if !dirOK {
			t.Errorf("%s: --dir did not reach bd dep list: %v", c.name, f.Calls())
		}
	}
}

func TestPrintClaimLine_foldIsTheLastPair(t *testing.T) {
	var b bytes.Buffer
	printClaimLine(&b, drain.ClaimResult{Outcome: drain.ClaimClaimed, ID: "x-1", Type: "task", Priority: 2, Attempts: 1, Fold: "2"})
	if got, want := b.String(), "outcome=claimed id=x-1 type=task priority=2 attempts=1 fold=2\n"; got != want {
		t.Errorf("line = %q, want %q", got, want)
	}
	b.Reset()
	printClaimLine(&b, drain.ClaimResult{Outcome: drain.ClaimClaimed, ID: "x-1", Type: "task", Priority: 2, Fold: drain.FoldUnknown})
	if got, want := b.String(), "outcome=claimed id=x-1 type=task priority=2 fold=unknown\n"; got != want {
		t.Errorf("line = %q, want %q", got, want)
	}
	b.Reset()
	printClaimLine(&b, drain.ClaimResult{Outcome: drain.ClaimContainerHit, ID: "x-1", Type: "task", Priority: 2, Check: "note"})
	if strings.Contains(b.String(), "fold") {
		t.Errorf("container-hit carries no fold: %q", b.String())
	}
}
