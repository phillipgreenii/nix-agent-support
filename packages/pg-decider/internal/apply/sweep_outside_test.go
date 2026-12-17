package apply

// Tests of the terminal sweep when an anchor child is blocked by a bead that is
// not a child of the anchor: one escalation per anchor, nothing forced, dropped
// or closed on the outside bead, and no failure the failure hook would count.

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/phillipgreenii/pg-decider/internal/config"
	"github.com/phillipgreenii/pg-decider/internal/view"
)

type outsideBD struct {
	sweepBD
	creates   [][]string // argv of each issue create
	annotates [][]string // argv of each pg-desk annotate
	others    []string   // every call that is not a read, a close of a child or a create
}

func (b *outsideBD) runner() Runner {
	inner := b.sweepBD.runner()
	return func(ctx context.Context, c Call) CallResult {
		args := c.Args
		switch {
		case c.Name == "pg-connector" && len(args) >= 3 && args[0] == "issue" && args[1] == "show":
			id := args[2]
			var deps []string
			for _, bl := range b.blockedBy[id] {
				deps = append(deps, fmt.Sprintf(`{"id":%q,"type":"blocks"}`, bl))
			}
			state := "closed"
			if b.open[id] {
				state = "open"
			}
			return CallResult{Stdout: []byte(fmt.Sprintf(`{"result":{"id":%q,"state":%q,"served_from":"origin","deps":[%s]}}`, id, state, strings.Join(deps, ",")))}
		case c.Name == "pg-connector" && len(args) >= 2 && args[0] == "issue" && args[1] == "create":
			b.creates = append(b.creates, append([]string(nil), args...))
			return CallResult{Stdout: []byte(`{"result":{"id":"esc-1"}}`)}
		case c.Name == "pg-desk" && len(args) >= 2 && args[1] == "annotate":
			b.annotates = append(b.annotates, append([]string(nil), args...))
			return CallResult{Stdout: []byte(`{}`)}
		case c.Name == "pg-connector" && len(args) >= 2 && args[0] == "issue" && (args[1] == "update" || args[1] == "dep" || args[1] == "children" || args[1] == "close" || args[1] == "refresh"):
		default:
			b.others = append(b.others, c.Name+" "+strings.Join(args, " "))
		}
		return inner(ctx, c)
	}
}

func outsideFixture() *outsideBD {
	return &outsideBD{sweepBD: sweepBD{
		open:      map[string]bool{"a": true, "a.1": true, "x": true},
		parent:    map[string]string{"a.1": "a"},
		blockedBy: map[string][]string{"a.1": {"x"}},
	}}
}

func outsideRun(b *outsideBD, v *view.DeskView) Result {
	env := Env{Runner: b.runner(), Config: &config.Config{}}
	return Run(context.Background(), Input{Type: "pr", ID: prID, View: v, Actions: sweepPlanned(), Env: env})
}

func annotatedView() *view.DeskView {
	v := prView()
	v.Annotations.Decider = map[string]map[string]string{"pr-decider": {anchorBlockedKey: "a"}}
	return v
}

func TestSweepEscalatesOnceWhenAChildIsBlockedOutsideTheAnchor(t *testing.T) {
	b := outsideFixture()
	r := outsideRun(b, prView())
	if len(b.creates) != 1 {
		t.Fatalf("want exactly one escalation, got %v", b.creates)
	}
	argv := strings.Join(b.creates[0], " ")
	if !strings.Contains(argv, "--labels") || !strings.Contains(argv, escalatedLabel) || strings.Contains(argv, "--parent") {
		t.Errorf("the escalation must carry the escalated label and no parent: %s", argv)
	}
	for _, want := range []string{prID, "a.1", "x", "force-close", "reparent", "drop the blocks edge"} {
		if !strings.Contains(argv, want) {
			t.Errorf("the escalation does not name %q: %s", want, argv)
		}
	}
	if len(b.annotates) != 1 || !strings.Contains(strings.Join(b.annotates[0], " "), anchorBlockedKey) {
		t.Errorf("the escalation must be recorded as an annotation: %v", b.annotates)
	}
	// Nothing was closed: not the outside bead, not the child, not the anchor.
	if len(b.closes) != 0 || !b.open["x"] || !b.open["a.1"] || !b.open["a"] {
		t.Errorf("nothing may be closed or forced: closes %v open %v", b.closes, b.open)
	}
	for _, o := range b.others {
		t.Errorf("unexpected call %s", o)
	}
	// No failure for the failure hook to count, and no partial exit.
	for _, ev := range r.Events {
		if ev.Outcome == OutcomeFailed {
			t.Errorf("a refused close must not be a failure: %+v", ev)
		}
	}
	if r.ExitCode != 0 {
		t.Errorf("exit %d, want 0", r.ExitCode)
	}
}

func TestSweepFilesNoSecondEscalationOnTheNextTick(t *testing.T) {
	b := outsideFixture()
	r := outsideRun(b, annotatedView())
	if len(b.creates) != 0 || len(b.annotates) != 0 {
		t.Errorf("the recorded escalation must suppress a second: creates %v annotates %v", b.creates, b.annotates)
	}
	if r.ExitCode != 0 || len(b.closes) != 0 {
		t.Errorf("exit %d closes %v", r.ExitCode, b.closes)
	}
	for _, ev := range r.Events {
		if ev.Outcome == OutcomeFailed {
			t.Errorf("a refused close must not be a failure: %+v", ev)
		}
	}
}

func TestSweepBlockedBySiblingChildKeepsTodaysBehavior(t *testing.T) {
	b := &outsideBD{sweepBD: *sweepFixture()}
	r := outsideRun(b, prView())
	if len(b.creates) != 0 || len(b.annotates) != 0 {
		t.Errorf("a sibling blocker must not escalate: %v %v", b.creates, b.annotates)
	}
	var open []string
	for id, o := range b.open {
		if o {
			open = append(open, id)
		}
	}
	sort.Strings(open)
	if len(open) != 0 || r.ExitCode != 0 {
		t.Errorf("all closed in one delivery: open %v exit %d", open, r.ExitCode)
	}
}
