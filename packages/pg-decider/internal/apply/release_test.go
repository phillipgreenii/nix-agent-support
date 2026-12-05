package apply

// Tests of the guarded release in all.closed: a terminal PR's review item
// claimed by another actor is released with a guard on the observed holder,
// then closed. The tracker is a stateful fake that enforces bd's cross-actor
// close refusal and the --if-assignee/--if-status guard, so a release that is
// missing, unguarded or forced fails here the way it fails against bd.

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/phillipgreenii/pg-decider/internal/action"
	"github.com/phillipgreenii/pg-decider/internal/config"
)

type claimBD struct {
	state    string // open, in_progress, closed
	assignee string
	// beforeRelease runs when the release arrives, before its guard is
	// checked: the point where a holder can change or finish between the
	// caller's read and its write.
	beforeRelease func(b *claimBD)
	calls         []string
}

func (b *claimBD) runner() Runner {
	return func(_ context.Context, c Call) CallResult {
		args := c.Args
		out := func(s string) CallResult { return CallResult{Stdout: []byte(s)} }
		fail := func(msg string) CallResult {
			return CallResult{Code: 1, Stdout: []byte(`{"error":{"code":"invalid_argument","message":"` + msg + `"}}`)}
		}
		if c.Name != "pg-connector" || len(args) < 3 || args[0] != "issue" {
			return out(`{"result":{}}`)
		}
		b.calls = append(b.calls, strings.Join(args[1:], " "))
		flag := func(name string) (string, bool) {
			for i, a := range args {
				if a == name && i+1 < len(args) {
					return args[i+1], true
				}
			}
			return "", false
		}
		switch args[1] {
		case "children":
			return out(`{"result":{"children":[]}}`)
		case "show":
			return out(fmt.Sprintf(`{"result":{"id":%q,"state":%q,"assignee":%q,"served_from":"origin"}}`, args[2], b.state, b.assignee))
		case "update":
			holder, guarded := flag("--release-claim-from")
			if !guarded {
				return fail("cannot change the assignee of " + args[2] + ": held by " + b.assignee)
			}
			if b.beforeRelease != nil {
				b.beforeRelease(b)
			}
			if b.assignee != holder || b.state != "in_progress" {
				return fail("precondition failed: assignee is " + b.assignee + " status " + b.state)
			}
			b.state, b.assignee = "open", ""
			return out(`{"result":{}}`)
		case "close":
			for _, a := range args {
				if a == "--force" {
					return fail("--force must never be passed")
				}
			}
			if b.state == "closed" {
				return fail(args[2] + " is already closed")
			}
			if b.assignee != "" {
				return fail(`cannot close ` + args[2] + `: assignee is \"` + b.assignee + `\", actor is \"decider\"; reclaim or use --force to override`)
			}
			b.state = "closed"
			return out(`{"result":{}}`)
		}
		return out(`{"result":{}}`)
	}
}

func (b *claimBD) closeRun(errBuf *bytes.Buffer) Result {
	env := Env{Runner: b.runner(), Config: &config.Config{}}
	if errBuf != nil {
		env.Stderr = errBuf
	}
	acts := []action.Action{{
		Op: action.OpClose, Kind: "review-pr", Target: str("r-1"), Rule: "all.closed",
		Fields: action.Fields{Description: "PR merged"},
	}}
	return Run(context.Background(), Input{Type: "pr", ID: prID, View: prView(), Actions: acts, Env: env})
}

func TestAllClosedReleasesAClaimHeldByADeadActorThenCloses(t *testing.T) {
	b := &claimBD{state: "in_progress", assignee: "dead-session"}
	var errBuf bytes.Buffer
	r := b.closeRun(&errBuf)
	if r.ExitCode != 0 || !reflect.DeepEqual(outcomes(r), []Outcome{OutcomeApplied}) {
		t.Fatalf("exit %d outcomes %v: %+v", r.ExitCode, outcomes(r), r.Events)
	}
	if b.state != "closed" {
		t.Errorf("item state %q, want closed", b.state)
	}
	var kinds []string
	for _, c := range b.calls {
		kinds = append(kinds, strings.Fields(c)[0])
	}
	if !reflect.DeepEqual(kinds, []string{"show", "update", "close"}) {
		t.Errorf("calls %q, want show, update, close", b.calls)
	}
	for _, c := range b.calls {
		if strings.HasPrefix(c, "update") && !strings.Contains(c, "--release-claim-from dead-session") {
			t.Errorf("release is not guarded on the observed holder: %q", c)
		}
	}
	if !strings.Contains(errBuf.String(), "released the claim of r-1 held by dead-session") {
		t.Errorf("the release is not reported: %q", errBuf.String())
	}
}

func TestAllClosedGuardRefusalWhenTheHolderFinishedClosesNothingMore(t *testing.T) {
	b := &claimBD{state: "in_progress", assignee: "live-session"}
	b.beforeRelease = func(b *claimBD) { b.state, b.assignee = "closed", "live-session" } // the holder finishes first
	r := b.closeRun(nil)
	if r.ExitCode != 0 || !reflect.DeepEqual(outcomes(r), []Outcome{OutcomeApplied}) {
		t.Fatalf("exit %d outcomes %v: %+v", r.ExitCode, outcomes(r), r.Events)
	}
	for _, c := range b.calls {
		if strings.HasPrefix(c, "close") {
			t.Errorf("close issued after the holder finished the item: %q", b.calls)
		}
	}
}

func TestAllClosedGuardRefusalWhenTheHolderReleasedProceedsToClose(t *testing.T) {
	b := &claimBD{state: "in_progress", assignee: "live-session"}
	b.beforeRelease = func(b *claimBD) { b.state, b.assignee = "open", "" } // the holder gave it up first
	r := b.closeRun(nil)
	if r.ExitCode != 0 || b.state != "closed" {
		t.Fatalf("exit %d state %q: %+v", r.ExitCode, b.state, r.Events)
	}
}

func TestAllClosedGuardRefusalWhenAnotherActorTookTheItemFailsWithoutForce(t *testing.T) {
	b := &claimBD{state: "in_progress", assignee: "first"}
	b.beforeRelease = func(b *claimBD) { b.assignee = "second" } // a different holder claimed it in between
	r := b.closeRun(nil)
	if r.ExitCode == 0 || !reflect.DeepEqual(outcomes(r), []Outcome{OutcomeFailed}) {
		t.Fatalf("exit %d outcomes %v: want a failed, unclobbered item", r.ExitCode, outcomes(r))
	}
	if b.state != "in_progress" || b.assignee != "second" {
		t.Errorf("the item was clobbered: state %q assignee %q", b.state, b.assignee)
	}
	for _, c := range b.calls {
		if strings.HasPrefix(c, "close") {
			t.Errorf("close issued over another holder's claim: %q", b.calls)
		}
	}
}

func TestAllClosedClosesAnUnheldReviewItemWithoutAnyRelease(t *testing.T) {
	for name, b := range map[string]*claimBD{
		"open":                {state: "open"},
		"in_progress, nobody": {state: "in_progress"},
	} {
		t.Run(name, func(t *testing.T) {
			r := b.closeRun(nil)
			if r.ExitCode != 0 || b.state != "closed" {
				t.Fatalf("exit %d state %q: %+v", r.ExitCode, b.state, r.Events)
			}
			for _, c := range b.calls {
				if strings.HasPrefix(c, "update") {
					t.Errorf("release issued for an unheld item: %q", b.calls)
				}
			}
		})
	}
}
