//go:build contract

package main

// Real-tool contract tests of the P3 drain verbs: stamp-check and stamp-refuse
// against a real bd database (number-form and string-form metadata, the docket
// comment count after two runs), and land-status against a REAL pg-git-lander
// and real git that produce a genuine stopped land. Run by the
// pb-contract-tests gate, never by the unit gate.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/pb/internal/drain"
)

func TestContract_StampCheck(t *testing.T) {
	ws := claimWS(t)
	d := hermeticDeps()
	ctx := context.Background()
	dk := newBead(t, ws, "docket", "-t", "epic", "-p", "1")
	shellOut(t, ws, "bd", "update", dk, "--set-metadata", "pd_rev=10")
	pk := newBead(t, ws, "packet", "-p", "2", "--parent", dk)
	chk := func() (drain.StampCheckResult, error) {
		return drain.StampCheck(ctx, d, drain.StampCheckParams{Dir: ws, Bead: pk})
	}

	if res, err := chk(); err != nil || res.Curated != "no" {
		t.Errorf("uncurated: %+v err=%v", res, err)
	}
	// Numeric, not lexical: 9 is older than 10.
	shellOut(t, ws, "bd", "update", pk, "--set-metadata", "pd_curated_rev=9")
	if res, err := chk(); !errors.Is(err, drain.ErrStampRefused) || res.Reason != drain.StampMismatch || res.PdRev != "10" {
		t.Errorf("9 vs 10: %+v err=%v", res, err)
	}
	shellOut(t, ws, "bd", "update", pk, "--set-metadata", "pd_curated_rev=10")
	if res, err := chk(); err != nil || res.Stamp != "current" || res.Docket != dk {
		t.Errorf("10 vs 10: %+v err=%v", res, err)
	}
	shellOut(t, ws, "bd", "update", pk, "--set-metadata", "pd_curated_rev=abc")
	if res, err := chk(); !errors.Is(err, drain.ErrStampRefused) || res.Reason != drain.StampMalformed {
		t.Errorf("abc: %+v err=%v", res, err)
	}
	shellOut(t, ws, "bd", "update", pk, "--set-metadata", "pd_curated_rev=10", "--set-metadata", "pd_stale=10")
	if res, err := chk(); !errors.Is(err, drain.ErrStampRefused) || res.Reason != drain.StampStale || res.PdStale != "set" {
		t.Errorf("stale: %+v err=%v", res, err)
	}
	if _, err := drain.StampCheck(ctx, d, drain.StampCheckParams{Dir: ws, Bead: "cn-nosuchbead"}); !errors.Is(err, drain.ErrNotFound) {
		t.Errorf("missing bead: err=%v", err)
	}
}

func docketCommentCount(b []string, want string) int {
	n := 0
	for _, c := range b {
		if strings.TrimSpace(c) == want {
			n++
		}
	}
	return n
}

func TestContract_StampRefuse(t *testing.T) {
	ws := claimWS(t)
	_, act := scratchFor(t, sidA)
	d := hermeticDeps()
	ctx := context.Background()
	repo := t.TempDir() // reclaim finds no worktree for the branch: reclaim=none
	shellOut(t, repo, "git", "init", "-q", "-b", "main")

	dk := newBead(t, ws, "docket", "-t", "epic", "-p", "1")
	shellOut(t, ws, "bd", "update", dk, "--set-metadata", "pd_rev=4")
	pk := newBead(t, ws, "packet", "-p", "2", "--parent", dk)
	shellOut(t, ws, "bd", "update", pk, "--set-metadata", "pd_curated_rev=3")
	claimAs(t, ws, pk, act)
	refuse := func() (drain.StampRefuseResult, error) {
		return drain.StampRefuse(ctx, d, drain.StampRefuseParams{
			Dir: ws, Bead: pk, Repo: repo, Actor: act, DocketComment: "auto",
		})
	}
	texts := func() []string {
		var out []string
		for _, c := range fullBead(t, ws, dk).Comments {
			out = append(out, c.Text)
		}
		return out
	}
	want := "stamp check refused " + pk + " (pd_curated_rev=3, pd_rev=4): reconcile owed (stamp catch-up if the last reconcile completed)"

	res, err := refuse()
	if err != nil || res.Outcome != "deferred" || res.PdStale != "set" || res.DocketComment != "posted" || res.Released != "yes" {
		t.Fatalf("first run: %+v err=%v", res, err)
	}
	b := fullBead(t, ws, pk)
	if b.Status != "deferred" || b.Assignee != "" || strings.TrimSpace(string(b.Metadata["pd_stale"])) != `"4"` && strings.TrimSpace(string(b.Metadata["pd_stale"])) != "4" {
		t.Errorf("packet after refuse: status=%q assignee=%q pd_stale=%s", b.Status, b.Assignee, b.Metadata["pd_stale"])
	}
	if n := docketCommentCount(texts(), want); n != 1 {
		t.Errorf("docket comment count after one run = %d, want 1", n)
	}

	// Re-running (the bead is now unassigned and deferred) re-issues the defer,
	// keeps pd_stale and does not duplicate the comment.
	res, err = refuse()
	if err != nil || res.PdStale != "kept" || res.DocketComment != "already" {
		t.Errorf("second run: %+v err=%v", res, err)
	}
	if n := docketCommentCount(texts(), want); n != 1 {
		t.Errorf("docket comment count after two runs = %d, want 1", n)
	}

	// A new pd_rev (a reconcile happened) posts a new comment.
	shellOut(t, ws, "bd", "update", dk, "--set-metadata", "pd_rev=5")
	if res, err = refuse(); err != nil || res.DocketComment != "posted" {
		t.Errorf("after new pd_rev: %+v err=%v", res, err)
	}
	want5 := strings.Replace(want, "pd_rev=4", "pd_rev=5", 1)
	if n := docketCommentCount(texts(), want5); n != 1 {
		t.Errorf("comment for the new pd_rev count = %d, want 1", n)
	}

	// Another actor's claim: nothing is written.
	other := newBead(t, ws, "theirs", "-p", "2", "--parent", dk)
	shellOut(t, ws, "bd", "update", other, "--set-metadata", "pd_curated_rev=3")
	claimAs(t, ws, other, "peer-drain")
	_, err = drain.StampRefuse(ctx, d, drain.StampRefuseParams{Dir: ws, Bead: other, Repo: repo, Actor: act, DocketComment: "auto"})
	if !errors.Is(err, drain.ErrNotMine) {
		t.Errorf("foreign claim: err=%v, want not-mine", err)
	}
	if o := fullBead(t, ws, other); o.Status != "in_progress" || o.Assignee != "peer-drain" {
		t.Errorf("foreign bead was changed: status=%q assignee=%q", o.Status, o.Assignee)
	}
}

// TestContract_LandStatus produces a genuine stopped land with the real
// pg-git-lander: the work branch and the primary branch change the same line,
// so the rebase stops on a conflict. land-status must report it with the
// tool's own resume commands, and report none once the operation is aborted.
func TestContract_LandStatus(t *testing.T) {
	skipNoBin(t, "git", "pg-git-lander")
	isolate(t)
	repo := t.TempDir()
	g := func(args ...string) string { t.Helper(); return shellOut(t, repo, "git", args...) }
	g("init", "-q", "-b", "main")
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, "f.txt"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("base\n")
	g("add", "f.txt")
	g("commit", "-q", "-m", "base")
	g("checkout", "-q", "-b", "drain/example-1")
	write("branch\n")
	g("commit", "-q", "-am", "branch change")
	g("checkout", "-q", "main")
	write("main\n")
	g("commit", "-q", "-am", "main change")

	d := hermeticDeps()
	ctx := context.Background()
	branch := "drain/example-1"

	if res, err := drain.LandStatus(ctx, d, drain.LandStatusParams{Repo: repo, Branch: branch}); err != nil || res.Stopped != "none" {
		t.Fatalf("before landing: %+v err=%v", res, err)
	}
	// The land stops on the conflict (a non-zero exit is the expected outcome).
	out, lerr := shellTry(repo, "pg-git-lander", "land", branch, "--repo", repo, "--json")
	if lerr == nil {
		t.Fatalf("the conflicting land unexpectedly succeeded: %s", out)
	}
	res, err := drain.LandStatus(ctx, d, drain.LandStatusParams{Repo: repo, Branch: branch})
	if !errors.Is(err, drain.ErrLandStopped) || res.Stopped != "yes" || len(res.Entries) == 0 {
		t.Fatalf("after the stopped land: %+v err=%v (land output %s / %v)", res, err, out, lerr)
	}
	e := res.Entries[0]
	if e.Branch != branch || e.Operation != "land" || e.OpID == "" || len(e.Next) == 0 {
		t.Errorf("stopped entry = %+v", e)
	}
	joined := strings.Join(e.Next, "\n")
	if !strings.Contains(joined, "--abort") {
		t.Errorf("next[] must carry the tool's own abort command: %v", e.Next)
	}

	// The CLI verb exits 31 and prints the next: lines verbatim.
	cmdOut, cerr := execCmd(newDrainLandStatusCmdWith(hermeticDeps()), "--bead", "example-1", "--repo", repo)
	if exitCodeFor(cerr) != exitLandStopped || !strings.HasPrefix(cmdOut, "stopped=yes op=") {
		t.Errorf("cli: exit=%d out=%q", exitCodeFor(cerr), cmdOut)
	}
	for _, n := range e.Next {
		if !strings.Contains(cmdOut, "next: "+n+"\n") {
			t.Errorf("cli output lacks %q:\n%s", "next: "+n, cmdOut)
		}
	}

	shellOut(t, repo, "pg-git-lander", "land", branch, "--abort", "--repo", repo)
	if res, err = drain.LandStatus(ctx, d, drain.LandStatusParams{Repo: repo, Branch: branch}); err != nil || res.Stopped != "none" {
		t.Errorf("after --abort: %+v err=%v", res, err)
	}
}
