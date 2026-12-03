//go:build contract

package main

// Real-tool contract tests of the P2 drain verbs: start, show, container-hit,
// claim-next --descendant-of and reclaim --reason / --comment-only, each driven
// over a throwaway embedded bd database (isolate() pins HOME/XDG, every child
// runs with the hermetic environment), and for reclaim over a real git
// repository, the real pb isolation worktree and the real wtdone. Run by the
// pb-contract-tests gate, never by the unit gate. The real pg-gwm renew is a
// unit test (internal/drain TestRenew_realPgGwm): it is a single fast process.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/phillipgreenii/pb/internal/bd"
	"github.com/phillipgreenii/pb/internal/drain"
	"github.com/phillipgreenii/x/cmdrun"
	"github.com/phillipgreenii/x/gitfixture"
	"github.com/phillipgreenii/x/gittest"
)

// hermeticDeps runs every external call of a verb with the hermetic
// environment. session-mode is not under test and would write to the real
// machine's session state, so it reads as "not installed" (mode=skipped).
func hermeticDeps() drain.Deps {
	return drain.Deps{Run: func(ctx context.Context, c cmdrun.Call) cmdrun.Result {
		if c.Name == "session-mode" {
			return cmdrun.Result{Code: -1, StartErr: errors.New("session-mode is outside this contract")}
		}
		c.Env, c.EnvMode = hermeticEnviron(), cmdrun.EnvExact
		return cmdrun.Exec(ctx, c)
	}}
}

// scratchFor makes a session scratchpad whose path carries sid, and returns it
// with the actor the drain verbs derive from sid.
func scratchFor(t *testing.T, sid string) (scratch, actor string) {
	t.Helper()
	scratch = filepath.Join(t.TempDir(), "claude-1", "proj", sid, "drain")
	if err := os.MkdirAll(scratch, 0o755); err != nil {
		t.Fatal(err)
	}
	return scratch, sid + "-drain"
}

func claimAs(t *testing.T, ws, id, actor string) {
	t.Helper()
	shellOut(t, ws, "bd", "update", id, "--claim", "--actor", actor)
}

func newBead(t *testing.T, ws, title string, args ...string) string {
	t.Helper()
	return dataID(t, shellOut(t, ws, "bd", append([]string{"create", title}, append(args, "--json")...)...))
}

func fullBead(t *testing.T, ws, id string) bd.FullBead {
	t.Helper()
	b, err := bd.Client{R: hermeticBDRunner{}}.ShowFull(context.Background(), ws, id)
	if err != nil {
		t.Fatalf("show %s: %v", id, err)
	}
	return b
}

const (
	sidA = "aaaaaaaa-1111-4111-8111-000000000001"
	sidB = "bbbbbbbb-2222-4222-8222-000000000002"
)

func TestContract_Start(t *testing.T) {
	ws := claimWS(t)
	scrA, actA := scratchFor(t, sidA)
	scrB, actB := scratchFor(t, sidB)

	work := newBead(t, ws, "work", "-p", "2")
	claimAs(t, ws, work, actA)
	theirs := newBead(t, ws, "theirs", "-p", "2")
	claimAs(t, ws, theirs, actB)
	epic := newBead(t, ws, "container epic", "-t", "epic", "-p", "1")
	claimAs(t, ws, epic, actA)
	child := newBead(t, ws, "epic child", "-p", "3", "--parent", epic)
	claimAs(t, ws, child, actA)

	env := func(sid string) func(string) string {
		return func(k string) string {
			if k == "CLAUDE_SESSION_ID" {
				return sid
			}
			return ""
		}
	}
	d := hermeticDeps()
	ctx := context.Background()

	resA, err := drain.Start(ctx, d, drain.StartParams{Scratchpad: scrA, Dir: ws, Getenv: env(sidA)})
	if err != nil {
		t.Fatal(err)
	}
	if resA.Actor != actA || resA.Source != "env" || resA.Mode != drain.ModeSkipped {
		t.Errorf("actor/source/mode = %q/%q/%q, want %q/env/skipped", resA.Actor, resA.Source, resA.Mode, actA)
	}
	if resA.ReleasedEpic != epic {
		t.Errorf("released_epic = %q, want the epic %s (it has a claimed descendant)", resA.ReleasedEpic, epic)
	}
	var ids []string
	for _, b := range resA.Beads {
		ids = append(ids, b.ID)
	}
	slices.Sort(ids)
	want := []string{work, child}
	slices.Sort(want)
	if !slices.Equal(ids, want) {
		t.Errorf("resume beads = %v, want %v: the actor's own, never the epic and never the other actor's", ids, want)
	}
	if resA.Resume == "none" || resA.Resume != resA.Beads[0].ID {
		t.Errorf("resume = %q, want the first listed bead", resA.Resume)
	}
	if e := fullBead(t, ws, epic); e.Status != "open" || e.Assignee != "" {
		t.Errorf("epic after start: status=%q assignee=%q, want open and unassigned", e.Status, e.Assignee)
	}
	if _, err := os.Stat(filepath.Join(scrA, "drain-actor."+actA)); err != nil {
		t.Errorf("actor record file: %v", err)
	}

	// The second session sees only its own bead, whatever the first one holds.
	resB, err := drain.Start(ctx, d, drain.StartParams{Scratchpad: scrB, Dir: ws, Getenv: env(sidB)})
	if err != nil {
		t.Fatal(err)
	}
	if resB.Actor != actB || resB.Resume != theirs || len(resB.Beads) != 1 || resB.ReleasedEpic != "" {
		t.Errorf("second session: %+v, want only %s", resB, theirs)
	}
	if _, err := os.Stat(filepath.Join(scrB, "drain-actor."+actA)); err == nil {
		t.Error("the first session's actor file appeared in the second session's directory")
	}

	// Nothing held: resume=none.
	scrC, _ := scratchFor(t, "cccccccc-3333-4333-8333-000000000003")
	resC, err := drain.Start(ctx, d, drain.StartParams{
		Scratchpad: scrC, Dir: ws,
		Getenv: func(string) string { return "" },
	})
	if err != nil || resC.Source != "scratchpad" || resC.Resume != "none" || len(resC.Beads) != 0 {
		t.Errorf("scratchpad-derived start: %+v err=%v", resC, err)
	}
}

func TestContract_Show(t *testing.T) {
	ws := claimWS(t)
	_, act := scratchFor(t, sidA)
	d := hermeticDeps()
	ctx := context.Background()
	show := func(id string, probe bool) (drain.ShowResult, error) {
		return drain.Show(ctx, d, drain.ShowParams{Dir: ws, Bead: id, Actor: act, Probe: probe, Design: true})
	}

	task := newBead(t, ws, "plain task", "-p", "2", "--description", "do it", "--design", "the design")
	claimAs(t, ws, task, act)
	shellOut(t, ws, "bd", "comment", task, "a note from before", "--actor", act)
	res, err := show(task, true)
	if err != nil || res.Outcome != drain.ShowClaimed || res.Next != "" || res.Check != "" || res.Curated != "no" {
		t.Fatalf("claimed: %+v err=%v", res, err)
	}
	if res.Bead == nil || !strings.Contains(drain.Projection(*res.Bead), "a note from before") ||
		res.Bead.Design != "the design" {
		t.Errorf("projection lacks the comment or design: %+v", res.Bead)
	}
	shellOut(t, ws, "bd", "update", task, "--set-metadata", "pd_curated_rev=3")
	if res, _ = show(task, false); res.Curated != "yes" {
		t.Errorf("curated = %q after pd_curated_rev was set, want yes", res.Curated)
	}

	// Another actor's bead, an unclaimed one and a missing one.
	other := newBead(t, ws, "theirs", "-p", "2")
	claimAs(t, ws, other, "peer-drain")
	if res, err = show(other, false); !errors.Is(err, drain.ErrNotMine) || res.Outcome != drain.ShowNotMine {
		t.Errorf("other actor's bead: %+v err=%v, want not-mine", res, err)
	}
	free := newBead(t, ws, "free", "-p", "2")
	if _, err = show(free, false); !errors.Is(err, drain.ErrNotMine) {
		t.Errorf("unclaimed bead: err=%v, want not-mine", err)
	}
	if _, err = show("cn-nosuchbead", false); !errors.Is(err, drain.ErrNotFound) {
		t.Errorf("missing bead: err=%v, want not-found", err)
	}

	// A marked container, and an unmarked parent with a child, under --probe.
	marked := newBead(t, ws, "marked", "-p", "2", "--notes", "Do NOT claim this container bead for direct work")
	claimAs(t, ws, marked, act)
	if res, _ = show(marked, true); res.Outcome != drain.ShowHit || res.Check != "note" {
		t.Errorf("marked container: %+v", res)
	}
	if res, _ = show(marked, false); res.Outcome != drain.ShowClaimed {
		t.Errorf("without --probe a marked bead reads claimed: %+v", res)
	}
	parent := newBead(t, ws, "parent", "-p", "2")
	kid := newBead(t, ws, "kid", "-p", "3", "--parent", parent)
	claimAs(t, ws, parent, act)
	if res, _ = show(parent, true); res.Outcome != drain.ShowHit || res.Check != "children" ||
		len(res.Children) != 1 || res.Children[0].ID != kid {
		t.Errorf("parent with a child: %+v", res)
	}

	// An epic with a child drills down; one without any is never-decomposed.
	epic := newBead(t, ws, "epic", "-t", "epic", "-p", "2")
	claimAs(t, ws, epic, act)
	epicKid := newBead(t, ws, "epic kid", "-p", "3", "--parent", epic)
	if res, _ = show(epic, false); res.Outcome != drain.ShowClaimed || res.Next != "drill-down" ||
		len(res.Children) != 1 || res.Children[0].ID != epicKid {
		t.Errorf("epic with a child: %+v", res)
	}
	bare := newBead(t, ws, "bare epic", "-t", "epic", "-p", "2")
	claimAs(t, ws, bare, act)
	if res, _ = show(bare, false); res.Outcome != drain.ShowClaimed || res.Check != "never-decomposed" || res.Next != "" {
		t.Errorf("epic without children: %+v", res)
	}

	// The loop case: claim-next --descendant-of returns the never-decomposed
	// epic, and show must not then send the session back down.
	cres, err := drain.ClaimNext(ctx, hermeticBDRunner{}, drain.ClaimParams{Dir: ws, Actor: act, Descendant: bare, Retries: 1})
	if err != nil || cres.Outcome != drain.ClaimNeverDecomposed || cres.ID != bare {
		t.Fatalf("claim-next --descendant-of a bare epic: %+v err=%v", cres, err)
	}
	if got := fullBead(t, ws, bare); got.Assignee != act {
		t.Errorf("never-decomposed must keep the epic claimed; assignee = %q", got.Assignee)
	}
	if res, _ = show(bare, false); res.Next != "" || res.Check != "never-decomposed" {
		t.Errorf("show after never-decomposed: %+v, want no next=", res)
	}

	// The CLI line carries the hint keys.
	var out strings.Builder
	cmd := newDrainShowCmdWith(d)
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--bead", epic, "--actor", act, "--dir", ws})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	first := strings.SplitN(out.String(), "\n", 2)[0]
	if !strings.HasPrefix(first, "outcome=claimed id="+epic+" type=epic ") || !strings.Contains(first, " next=drill-down ") {
		t.Errorf("show line = %q", first)
	}
	cmd = newDrainShowCmdWith(d)
	out.Reset()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--bead", bare, "--actor", act, "--dir", ws})
	if err := cmd.Execute(); err != nil || strings.Contains(out.String(), "next=") ||
		!strings.Contains(out.String(), "check=never-decomposed") {
		t.Errorf("bare epic line = %q err=%v", out.String(), err)
	}
}

func TestContract_ContainerHit(t *testing.T) {
	ws := claimWS(t)
	scratch, act := scratchFor(t, sidA)
	t.Setenv("CLAUDE_SESSION_ID", sidA)
	d := hermeticDeps()
	ctx := context.Background()
	hit := func(id string) (drain.ContainerHitResult, error) {
		return drain.ContainerHit(ctx, d, drain.ContainerHitParams{Dir: ws, Bead: id, Actor: act, Scratchpad: scratch})
	}

	parent := newBead(t, ws, "container", "-p", "1")
	child := newBead(t, ws, "its child", "-p", "3", "--parent", parent)
	for i := 1; i <= 3; i++ {
		claimAs(t, ws, parent, act)
		res, err := hit(parent)
		if err != nil || res.Outcome != drain.HitReclaim || res.Reason != "budget" || res.Hits != i || res.Claim != "released" {
			t.Fatalf("hit %d: %+v err=%v", i, res, err)
		}
		if b := fullBead(t, ws, parent); b.Status != "open" || b.Assignee != "" || b.Priority != 1 {
			t.Fatalf("hit %d: status=%q assignee=%q priority=%d, want open, unassigned, P1", i, b.Status, b.Assignee, b.Priority)
		}
	}
	claimAs(t, ws, parent, act)
	res, err := hit(parent)
	if err != nil || res.Outcome != drain.HitReclaim || res.Reason != "demoted" || res.ChildPriority != "3" || res.CommentFailed {
		t.Fatalf("hit 4: %+v err=%v", res, err)
	}
	b := fullBead(t, ws, parent)
	if b.Priority != 3 || b.Status != "open" || b.Assignee != "" {
		t.Errorf("after demotion: P%d status=%q assignee=%q, want P3 open unassigned (released in the same update)", b.Priority, b.Status, b.Assignee)
	}
	if len(b.Comments) != 1 || !strings.Contains(b.Comments[0].Text, "container-guard: demoted P1 to P3") {
		t.Errorf("demotion comments = %+v, want exactly one container-guard comment", b.Comments)
	}
	_ = child

	// Hit again after the demotion: stuck, the claim stays held.
	claimAs(t, ws, parent, act)
	res, err = hit(parent)
	if !errors.Is(err, drain.ErrHitStuck) || res.Outcome != drain.HitStuck || res.Reason != "post-demotion" || res.Claim != "held" {
		t.Fatalf("hit after demotion: %+v err=%v", res, err)
	}
	if b = fullBead(t, ws, parent); b.Assignee != act || b.Status != "in_progress" {
		t.Errorf("stuck must hold the claim: status=%q assignee=%q", b.Status, b.Assignee)
	}

	// A marked container without a live child cannot be demoted. The hit
	// count is the actor's, not the bead's; claim-next clears it on any other
	// outcome, which is what happens between the two containers.
	if err := drain.ClearHits(scratch, act); err != nil {
		t.Fatal(err)
	}
	lone := newBead(t, ws, "lone", "-p", "2", "--notes", "Do NOT claim this container bead for direct work")
	for i := 0; i < 3; i++ {
		claimAs(t, ws, lone, act)
		if _, err := hit(lone); err != nil {
			t.Fatal(err)
		}
	}
	claimAs(t, ws, lone, act)
	if res, err = hit(lone); !errors.Is(err, drain.ErrHitStuck) || res.Reason != "no-demotion-possible" {
		t.Errorf("lone container: %+v err=%v", res, err)
	}

	// Someone else's bead is not-mine; an already-released one reads reclaim.
	if err := drain.ClearHits(scratch, act); err != nil {
		t.Fatal(err)
	}
	peer := newBead(t, ws, "peer's", "-p", "2")
	claimAs(t, ws, peer, "peer-drain")
	if res, err = hit(peer); !errors.Is(err, drain.ErrHitNotMine) || res.Outcome != drain.HitNotMine {
		t.Errorf("peer's bead: %+v err=%v", res, err)
	}
	if got := fullBead(t, ws, peer); got.Assignee != "peer-drain" {
		t.Errorf("a not-mine hit changed the assignee to %q", got.Assignee)
	}
	free := newBead(t, ws, "already released", "-p", "2")
	if res, err = hit(free); err != nil || res.Outcome != drain.HitReclaim || res.Reason != "already-released" {
		t.Errorf("already released: %+v err=%v", res, err)
	}
}

func TestContract_ClaimNext_DescendantOf(t *testing.T) {
	ws := claimWS(t)
	_, act := scratchFor(t, sidA)
	ctx := context.Background()
	next := func(p drain.ClaimParams) (drain.ClaimResult, error) {
		p.Dir, p.Actor, p.Retries = ws, act, 1
		return drain.ClaimNext(ctx, hermeticBDRunner{}, p)
	}

	epic := newBead(t, ws, "epic", "-t", "epic", "-p", "1")
	nested := newBead(t, ws, "nested epic", "-t", "epic", "-p", "0", "--parent", epic)
	_ = nested
	importTemplate(t, ws, "cn-tpl")
	wanted := newBead(t, ws, "wanted", "-p", "2", "--parent", epic, "--labels", "area-x")
	held := newBead(t, ws, "held back", "-p", "1", "--parent", epic, "--labels", "area-x,human")
	outside := newBead(t, ws, "outside the epic", "-p", "0")
	_ = outside

	// A narrowing label never lifts the built-in exclusions: the P1 bead
	// labelled human is passed over, and the P0 nested epic, the P0 template
	// and the P0 bead outside the epic are never candidates. (bd refuses to
	// modify a template, so it cannot be made a child of the epic; it is the
	// top-level template the plain claim-next contract also uses.)
	claimAs(t, ws, epic, act)
	res, err := next(drain.ClaimParams{Descendant: epic, Labels: []string{"area-x"}})
	if err != nil || res.Outcome != drain.ClaimClaimed || res.ID != wanted || res.Epic != epic || res.EpicReleased != "yes" {
		t.Fatalf("descendant claim: %+v err=%v, want %s claimed and the epic released", res, err, wanted)
	}
	if e := fullBead(t, ws, epic); e.Status != "open" || e.Assignee != "" {
		t.Errorf("epic after the descendant claim: %q/%q, want open/unassigned", e.Status, e.Assignee)
	}
	if got := assigneeOf(t, ws, held); got != "" {
		t.Errorf("the human-labelled bead was claimed by %q", got)
	}

	// The epic is no longer held: not-mine, and nothing is claimed.
	res, err = next(drain.ClaimParams{Descendant: epic})
	if !errors.Is(err, drain.ErrNotMine) || res.Outcome != drain.ClaimNotMine {
		t.Errorf("epic not held: %+v err=%v", res, err)
	}

	// Only the nested epic, the template and the human bead are left: none,
	// and the epic is still released.
	claimAs(t, ws, epic, act)
	res, err = next(drain.ClaimParams{Descendant: epic})
	if err != nil || res.Outcome != drain.ClaimNone || res.EpicReleased != "yes" {
		t.Errorf("exhausted epic: %+v err=%v, want none with the epic released", res, err)
	}
	if got := assigneeOf(t, ws, "cn-tpl"); got != "" {
		t.Errorf("the template was claimed by %q", got)
	}
}

var reclaimRepos int

// reclaimCase builds one isolation worktree of a bead on a fresh real
// repository (the real pb isolation path and the real git) and returns the
// repository and the bead.
func reclaimCase(t *testing.T, ws, shape string) (repo, bead string) {
	t.Helper()
	reclaimRepos++
	repo = gittest.New(t, gitfixture.RepoOptions{
		Suite: "pb-contract-reclaim", Name: fmt.Sprintf("%s-%d", shape, reclaimRepos), InitialCommit: true,
	}).Dir
	bead = newBead(t, ws, shape, "-p", "2")
	if shape == "none" {
		return repo, bead
	}
	out, err := drain.Isolate(context.Background(), hermeticBDRunner{},
		drain.Params{RepoPath: repo, BeadID: bead, Isolation: drain.IsolationLegacy})
	if err != nil {
		t.Fatalf("isolate: %v", err)
	}
	switch shape {
	case "kept-dirty":
		if err := os.WriteFile(filepath.Join(out.Worktree, "scratch.txt"), []byte("wip\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	case "kept-commits":
		if err := os.WriteFile(filepath.Join(out.Worktree, "a.txt"), []byte("1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		shellOut(t, out.Worktree, "git", "add", "-A")
		shellOut(t, out.Worktree, "git", "commit", "-m", "one")
	}
	return repo, bead
}

func TestContract_Reclaim_CommentCountsPerOutcome(t *testing.T) {
	skipNoBin(t, "bd", "git", "wtdone")
	ws := claimWS(t)
	ctx := context.Background()
	reclaim := func(repo, bead, reason string, commentOnly bool) drain.ReclaimResult {
		t.Helper()
		res, err := drain.Reclaim(ctx, hermeticBDRunner{}, drain.ReclaimParams{
			RepoPath: repo, Dir: ws, BeadID: bead, Actor: "sess-drain", Reason: reason, CommentOnly: commentOnly,
		})
		if err != nil {
			t.Fatalf("reclaim %s reason=%q: %v", bead, reason, err)
		}
		return res
	}
	comments := func(bead string) []bd.BeadComment { return fullBead(t, ws, bead).Comments }

	// The kept outcomes and none write NO comment without --reason, and exactly
	// one with it, on the same bead and the same untouched worktree.
	for _, tc := range []struct{ shape, outcome, tree, within string }{
		{"kept-dirty", drain.OutcomeKeptDirty, drain.TreeDirty, "tree dirty"},
		{"kept-commits", drain.OutcomeKeptCommits, drain.TreeClean, "holds 1 commits ahead"},
		{"none", drain.OutcomeNone, drain.TreeNone, "worktree none"},
	} {
		t.Run(tc.shape, func(t *testing.T) {
			repo, bead := reclaimCase(t, ws, tc.shape)
			before := len(comments(bead))
			if res := reclaim(repo, bead, "", false); res.Outcome != tc.outcome || res.Tree != tc.tree {
				t.Fatalf("without --reason: %+v", res)
			}
			if got := len(comments(bead)); got != before {
				t.Errorf("without --reason the comments went %d -> %d, want no new comment", before, got)
			}
			if res := reclaim(repo, bead, "halt", false); res.Outcome != tc.outcome {
				t.Fatalf("with --reason: %+v", res)
			}
			cs := comments(bead)
			if len(cs) != before+1 || !strings.Contains(cs[len(cs)-1].Text, "released by sess-drain: ") ||
				!strings.Contains(cs[len(cs)-1].Text, tc.within) {
				t.Errorf("with --reason: comments = %+v, want exactly one new comment containing %q", cs, tc.within)
			}
		})
	}

	// removed: one note without --reason, still exactly ONE with it (the reason
	// is prepended to the clean-up note, never a second comment).
	t.Run("removed", func(t *testing.T) {
		repoA, beadA := reclaimCase(t, ws, "removed")
		if res := reclaim(repoA, beadA, "", false); res.Outcome != drain.OutcomeRemoved {
			t.Fatalf("without --reason: %+v", res)
		}
		if got := len(comments(beadA)); got != 1 {
			t.Errorf("removed without --reason: %d comments, want 1 (the clean-up note)", got)
		}
		repoB, beadB := reclaimCase(t, ws, "removed")
		if res := reclaim(repoB, beadB, "pinned", false); res.Outcome != drain.OutcomeRemoved {
			t.Fatalf("with --reason: %+v", res)
		}
		cs := comments(beadB)
		if len(cs) != 1 || !strings.Contains(cs[0].Text, "released by sess-drain: ") || !strings.Contains(cs[0].Text, "clean-up pass") {
			t.Errorf("removed with --reason: comments = %+v, want ONE comment carrying the reason and the clean-up note", cs)
		}
	})

	// --comment-only keeps even a worktree that plain reclaim would remove.
	t.Run("comment-only", func(t *testing.T) {
		repo, bead := reclaimCase(t, ws, "removed")
		res := reclaim(repo, bead, "pinned", true)
		if res.Outcome != drain.OutcomeCommented {
			t.Fatalf("comment-only: %+v", res)
		}
		if _, err := os.Stat(res.Worktree); err != nil {
			t.Errorf("comment-only removed the worktree: %v", err)
		}
		if got := len(comments(bead)); got != 1 {
			t.Errorf("comment-only wrote %d comments, want 1", got)
		}
	})
}
