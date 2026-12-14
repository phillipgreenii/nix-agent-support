package focus

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/classify"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/dependency"
)

// prunedWorld stores a mix of entities that exercises every key the focus
// decoders read: PRs (open, merged, with review requests), Jira-like issues
// with and without a status category, minted beads in several states with
// metadata, labels and created_at, and a plain bead.
func prunedWorld(t *testing.T) *healthWorld {
	t.Helper()
	w := newHealthWorld(t)
	w.cfg.Watch.Issue.Queries = []string{"mine"}
	today := fixtureNow.Format("2006-01-02")
	old := fixtureNow.Add(-5 * time.Hour).Format(time.RFC3339)
	p1 := w.pr("1", prSpec{ownership: "mine"})
	w.row(today, p1, 1, fixtureAt)
	w.pr("2", prSpec{ownership: "team"})
	w.issue("PROJ-1", issueSpec{state: "To Do", assignee: "Pat Example"})
	w.issue("PROJ-2", issueSpec{state: "Done", category: "done", assignee: "Pat Example"})
	w.issue("PROJ-3", issueSpec{state: "In Progress", category: "indeterminate", assignee: "Pat Example"})
	w.issue("bd-1", issueSpec{state: "open", labels: []string{PlanableLabel}})
	w.issue("bd-plain", issueSpec{state: "open", createdAt: old})
	w.bead("bd-a", p1, beadSpec{state: "open", createdAt: old})
	w.bead("bd-c", w.pr("3", prSpec{ownership: "mine"}), beadSpec{state: "in_progress", assignee: "worker", createdAt: old})
	w.bead("bd-d", w.pr("4", prSpec{ownership: "mine"}), beadSpec{state: "deferred", hold: "struck", createdAt: old})
	w.bead("bd-g", w.pr("5", prSpec{ownership: "mine"}), beadSpec{state: "closed", createdAt: old})
	w.bead("bd-h", w.pr("6", prSpec{ownership: "mine"}), beadSpec{state: "open", createdAt: old, labels: []string{"human"}})
	w.inputs() // flush the fixture's derived links
	return w
}

// focus.Health from the full facts and from the pruned facts is identical.
func TestHealthFromPrunedFactsEqualsHealthFromFullFacts(t *testing.T) {
	w := prunedWorld(t)
	full, err := computeHealth(context.Background(), w.st, w.cfg, fixtureNow, Load)
	if err != nil {
		t.Fatal(err)
	}
	pruned, err := computeHealth(context.Background(), w.st, w.cfg, fixtureNow, LoadForHealth)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(full, pruned) {
		t.Fatalf("health differs:\nfull   %+v\npruned %+v", full, pruned)
	}
	if full.Beads["open"] == 0 || full.Candidates["jira"] == 0 {
		t.Fatalf("fixture too thin to prove anything: %+v", full)
	}
}

// Every decoder the health path runs over an entity's facts answers the same
// on the pruned document as on the full facts.
func TestEveryFocusDecoderAgreesOnPrunedFacts(t *testing.T) {
	w := prunedWorld(t)
	full, err := Load(context.Background(), w.st, w.cfg, testRepo, fixtureNow)
	if err != nil {
		t.Fatal(err)
	}
	pruned, err := LoadForHealth(context.Background(), w.st, w.cfg, testRepo, fixtureNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(full.Entities) == 0 || len(full.Entities) != len(pruned.Entities) {
		t.Fatalf("%d full entities, %d pruned", len(full.Entities), len(pruned.Entities))
	}
	for k, fe := range full.Entities {
		pe := pruned.Entities[k]
		if !reflect.DeepEqual(decodeEntityFacts(fe), decodeEntityFacts(pe)) {
			t.Errorf("%v: decodeEntityFacts differ:\nfull   %+v\npruned %+v", k, decodeEntityFacts(fe), decodeEntityFacts(pe))
		}
		var fv, pv view
		fv.key, pv.key = k, k
		decodeFacts(fe.Facts, &fv)
		decodeFacts(pe.Facts, &pv)
		if !reflect.DeepEqual(fv, pv) {
			t.Errorf("%v: decodeFacts differ:\nfull   %+v\npruned %+v", k, fv, pv)
		}
		for _, now := range []time.Time{fixtureNow} {
			if a, b := classify.SourceTerminal(k.Type, json.RawMessage(fe.Facts), now, 0), classify.SourceTerminal(k.Type, json.RawMessage(pe.Facts), now, 0); a != b {
				t.Errorf("%v: SourceTerminal full %v pruned %v", k, a, b)
			}
		}
		fk, fc := classify.IssueStatusKind(json.RawMessage(fe.Facts))
		pk, pc := classify.IssueStatusKind(json.RawMessage(pe.Facts))
		if fk != pk || fc != pc {
			t.Errorf("%v: IssueStatusKind full (%v,%v) pruned (%v,%v)", k, fk, fc, pk, pc)
		}
		// Everything but the facts is the same.
		fe.Facts, pe.Facts = "", ""
		if !reflect.DeepEqual(fe, pe) {
			t.Errorf("%v: non-facts fields differ:\n%+v\n%+v", k, fe, pe)
		}
	}
}

// The dependency index answers the same over the pruned entities as over the
// full ones: stacked PRs and an issue carrying issue_deps.
func TestDependencyReadsAgreeOnPrunedFacts(t *testing.T) {
	w := newHealthWorld(t)
	w.pr(testRepo+"#1", prSpec{ownership: "mine", branch: "feat-a", base: "main"})
	w.pr(testRepo+"#2", prSpec{ownership: "mine", branch: "feat-b", base: "feat-a"})
	w.issue("bd-a", issueSpec{state: "open", hydrated: true})
	w.issue("bd-b", issueSpec{state: "open", hydrated: true, deps: []map[string]string{{"id": "bd-a", "type": "blocks"}}})
	ctx := context.Background()
	full, err := Load(ctx, w.st, w.cfg, testRepo, fixtureNow)
	if err != nil {
		t.Fatal(err)
	}
	pruned, err := LoadForHealth(ctx, w.st, w.cfg, testRepo, fixtureNow)
	if err != nil {
		t.Fatal(err)
	}
	answer := func(in Inputs) ([]string, []string, bool) {
		r := dependency.NewResolver(memReader{in: in}, testRepo)
		var stack []string
		es, err := r.DependentsOf(ctx, "pr", testRepo+"#1")
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range es {
			stack = append(stack, e.ID)
		}
		x, err := dependency.NewIssueDependents(ctx, memReader{in: in}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return stack, x.DependentsOf("bd-a"), x.Available("bd-a")
	}
	fs, fd, fa := answer(full)
	ps, pd, pa := answer(pruned)
	if len(fs) != 1 || len(fd) != 1 || !fa {
		t.Fatalf("fixture too thin: stack %v dependents %v available %v", fs, fd, fa)
	}
	if !reflect.DeepEqual(fs, ps) || !reflect.DeepEqual(fd, pd) || fa != pa {
		t.Errorf("pruned (%v %v %v) differs from full (%v %v %v)", ps, pd, pa, fs, fd, fa)
	}
}
