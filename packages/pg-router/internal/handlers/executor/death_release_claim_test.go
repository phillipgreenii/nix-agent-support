package executor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/pg-router/api/participant"
	"github.com/phillipgreenii/pg-router/internal/handlers/ccpool"
	"github.com/phillipgreenii/pg-router/internal/handlers/dtest"
	"github.com/phillipgreenii/pg-router/internal/handlers/item"
	"github.com/phillipgreenii/pg-router/internal/handlers/roles"
)

// verbsOf lists every verb of a dispatch result's actions, in order.
func verbsOf(res participant.Report) []participant.Verb {
	var vs []participant.Verb
	for _, a := range res.Actions {
		vs = append(vs, a.Verb)
	}
	return vs
}

// TestDispatch_deathReleasesClaim (pg2-0fsuu): a review session that dies
// holding its claim (the 2026-10-08 incident: an HTTP 429 spend limit errored
// the session and the handler closed its row) must leave the bead released
// (status open, assignee cleared) in the SAME single update that applies the
// role's add-human on_failure, and the dispatch result must carry the unclaim
// verb. Before the fix only `--add-label human` was written, so the bead stayed
// in_progress under the dead session until the exporter alert fired.
func TestDispatch_deathReleasesClaim(t *testing.T) {
	cases := []struct {
		name      string
		onFailure roles.FailureAction
		wantBD    string
		wantVerbs []participant.Verb
	}{
		{
			"add-human", roles.AddHuman, "update bead-1 --add-label human --remove-label escalated --status=open --assignee=",
			[]participant.Verb{participant.Escalated, participant.Unclaimed},
		},
		{
			"escalate", roles.Escalate, "update bead-1 --add-label escalated --status=open --assignee=",
			[]participant.Verb{participant.Escalated, participant.Unclaimed},
		},
		{
			"unclaim", roles.Unclaim, "update bead-1 --status=open --assignee=",
			[]participant.Verb{participant.Unclaimed},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := fastCfg()
			role := noBudget(reviewRole(cfg))
			role.CCPool.OnFailure = tc.onFailure
			display := role.DisplayName(cfg.SessionPrefix, "bead-1")
			dead := ccpool.Session{
				ExternalID: "att-1", Name: display, Live: false, State: ccpool.StateErrored, CloseReason: "handler",
				Meta: map[string]string{ccpool.MetaKeyEventID: "review.ready:bead-1", ccpool.MetaKeyHeadSHA: "h1"},
			}
			// The bead stays claimed by the dead session until the handler acts.
			bd := &dtest.ScriptBD{StatusSeq: map[string][]string{"bead-1": {"in_progress"}}}
			// The dispatch absorbs the same event's turn in progress (INV-CCH-30),
			// which then dies under it.
			turn := dead
			turn.Live, turn.State, turn.CloseReason = true, ccpool.StateWorking, ""
			fake := &dtest.FakeCC{ListSeq: [][]ccpool.Session{{turn}, {dead}}}
			d := DispatchContext{
				Role: role, EventID: "review.ready:bead-1",
				Item: item.Item{ID: "bead-1", Metadata: map[string]any{"repo": "example/repo", "pr_number": "7", "head_sha": "h1"}},
			}
			deps := newExec(fake, bd, cfg).deps
			deps.ExternalID = "att-2"
			deps.Git = &dtest.NoopGit{}
			deps.GitOpener = (&dtest.NoopGitOpener{}).Open

			res, err := (ccpoolExecutor{}).Dispatch(context.Background(), d, deps)
			if err == nil || !strings.HasPrefix(err.Error(), "bead-1: session exited before completing (signature=") {
				t.Fatalf("the failure text must keep its prefix and name the exit cause; err=%v", err)
			}
			if !dtest.HasUpdate(bd, tc.wantBD) {
				t.Errorf("the dead session's claim must be released in one update %q; updates=%v", tc.wantBD, bd.Updates)
			}
			for _, u := range bd.Updates {
				if u == "update bead-1 --add-label human" {
					t.Errorf("the human label must ride the same update as the release, not a separate one; updates=%v", bd.Updates)
				}
			}
			got := verbsOf(res)
			if len(got) != len(tc.wantVerbs) {
				t.Fatalf("result actions = %v, want %v", got, tc.wantVerbs)
			}
			for i := range got {
				if got[i] != tc.wantVerbs[i] {
					t.Fatalf("result actions = %v, want %v", got, tc.wantVerbs)
				}
			}
			for _, a := range res.Actions {
				if len(a.Refs) != 1 || a.Refs[0].ID != "bead-1" {
					t.Errorf("each action must reference the bead; got %+v", a)
				}
			}
		})
	}
}

// refuseUpdateBD wraps a ScriptBD and fails every `update`, as bd's claim guard
// does for an unguarded cross-actor release.
type refuseUpdateBD struct{ *dtest.ScriptBD }

func (b refuseUpdateBD) Run(ctx context.Context, args ...string) (string, error) {
	if args[0] == "update" {
		_, _ = b.ScriptBD.Run(ctx, args...)
		return "", errors.New("bd update: exit status 1: cannot reassign bead-1: held by dead-actor (in_progress)")
	}
	return b.ScriptBD.Run(ctx, args...)
}

// TestDispatch_deathReleaseFailureIsSurfaced (pg2-qyc3h): when bd refuses the
// dead session's claim release the failure is not discarded. It is logged and
// counted as one death_release_failed eventlog record, the bead is reported
// with NO unclaimed/escalated verb (nothing was written), and the dispatch
// still fails with the unchanged session-died text. The live miss: the
// release was refused, ignored, and the dispatch result claimed nothing while
// the bead sat in_progress under the dead session for 23 h.
func TestDispatch_deathReleaseFailureIsSurfaced(t *testing.T) {
	cfg := fastCfg()
	role := noBudget(reviewRole(cfg))
	display := role.DisplayName(cfg.SessionPrefix, "bead-1")
	dead := ccpool.Session{
		ExternalID: "att-1", Name: display, Live: false, State: ccpool.StateErrored, CloseReason: "handler",
		Meta: map[string]string{ccpool.MetaKeyEventID: "review.ready:bead-1", ccpool.MetaKeyHeadSHA: "h1"},
	}
	script := &dtest.ScriptBD{
		StatusSeq:   map[string][]string{"bead-1": {"in_progress"}},
		AssigneeSeq: map[string][]string{"bead-1": {"dead-actor"}},
	}
	turn := dead
	turn.Live, turn.State, turn.CloseReason = true, ccpool.StateWorking, ""
	fake := &dtest.FakeCC{ListSeq: [][]ccpool.Session{{turn}, {dead}}}
	logPath := filepath.Join(t.TempDir(), "events.jsonl")
	run := newExecWithLog(fake, script, cfg, logPath)
	run.deps.BD = refuseUpdateBD{script}
	run.deps.ExternalID = "att-2"
	run.deps.Git = &dtest.NoopGit{}
	run.deps.GitOpener = (&dtest.NoopGitOpener{}).Open
	d := DispatchContext{
		Role: role, EventID: "review.ready:bead-1",
		Item: item.Item{ID: "bead-1", Metadata: map[string]any{"repo": "example/repo", "pr_number": "7", "head_sha": "h1"}},
	}

	res, err := (ccpoolExecutor{}).Dispatch(context.Background(), d, run.deps)
	if err == nil || !strings.HasPrefix(err.Error(), "bead-1: session exited before completing (signature=") {
		t.Fatalf("the failure text must keep its prefix and name the exit cause; err=%v", err)
	}
	if len(res.Actions) != 0 {
		t.Errorf("a release bd refused wrote nothing, so no verb may be reported; got %v", verbsOf(res))
	}
	if !dtest.HasUpdate(script, "update bead-1 --add-label human --remove-label escalated --status=open --assignee= --if-assignee dead-actor --if-status in_progress") {
		t.Errorf("the release must be guarded by the observed holder; updates=%v", script.Updates)
	}
	raw, rerr := os.ReadFile(logPath)
	if rerr != nil {
		t.Fatal(rerr)
	}
	n := strings.Count(string(raw), `"kind":"`+deathReleaseKind+`"`)
	if n != 1 {
		t.Errorf("want exactly one %s record, got %d in:\n%s", deathReleaseKind, n, raw)
	}
	if !strings.Contains(string(raw), `"bead":"bead-1"`) || !strings.Contains(string(raw), "cannot reassign") {
		t.Errorf("the record must name the bead and carry bd's refusal; log:\n%s", raw)
	}
}
