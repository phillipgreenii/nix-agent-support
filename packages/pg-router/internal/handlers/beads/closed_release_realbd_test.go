//go:build contract

package beads_test

import (
	"context"
	"strings"
	"testing"

	"github.com/phillipgreenii/pg-router/internal/handlers/beads"
	"github.com/phillipgreenii/pg-router/internal/handlers/complete"
	"github.com/phillipgreenii/pg-router/internal/handlers/dtest"
	"github.com/phillipgreenii/pg-router/internal/handlers/roles"
)

// Real-bd guard (V-3): a release path run against a bead that was closed after
// the dispatch MUST leave it closed with its close reason intact. The release
// writes --status=open, which bd applies to a closed bead without complaint, so
// the only protection is the release skipping the write.

const closeReason = "closed by another agent"

// closedBead returns a bead claimed by a worker and then closed with a reason.
func closedBead(t *testing.T) (context.Context, *beads.CLIRunner, string) {
	t.Helper()
	ctx, r := dtest.NewRealBD(t, "closed-release-worker")
	out, err := r.Run(ctx, "q", "closed release subject")
	if err != nil {
		t.Fatalf("bd q: %v\n%s", err, out)
	}
	id := strings.TrimSpace(out)
	if out, err := r.Run(ctx, "update", id, "--claim"); err != nil {
		t.Fatalf("claim: %v\n%s", err, out)
	}
	if out, err := r.Run(ctx, "close", id, "--reason", closeReason); err != nil {
		t.Fatalf("close: %v\n%s", err, out)
	}
	return ctx, r, id
}

func assertStillClosed(ctx context.Context, t *testing.T, r *beads.CLIRunner, id string) {
	t.Helper()
	iss, err := beads.ShowObj(ctx, r, id)
	if err != nil {
		t.Fatal(err)
	}
	if iss.Status != "closed" {
		t.Errorf("the release reopened a closed bead: status=%q", iss.Status)
	}
	out, err := r.Run(ctx, "show", id, "--json")
	if err != nil || !strings.Contains(out, closeReason) {
		t.Errorf("the close reason was lost: err=%v\n%s", err, out)
	}
}

func TestRelease_RealBD_ClosedBeadStaysClosed(t *testing.T) {
	cases := map[string]func(ctx context.Context, r *beads.CLIRunner, id string) error{
		"UnclaimHeld": func(ctx context.Context, r *beads.CLIRunner, id string) error {
			return beads.UnclaimHeld(ctx, r, id)
		},
		"UnclaimObserved": func(ctx context.Context, r *beads.CLIRunner, id string) error {
			iss, err := beads.ShowObj(ctx, r, id)
			if err != nil {
				return err
			}
			return beads.UnclaimObserved(ctx, r, iss)
		},
		"AddHumanAndUnclaimHeld": func(ctx context.Context, r *beads.CLIRunner, id string) error {
			return beads.AddHumanAndUnclaimHeld(ctx, r, id, "note")
		},
		"OnFailureUnclaim": func(ctx context.Context, r *beads.CLIRunner, id string) error {
			return complete.OnFailure(ctx, r, roles.Unclaim, id)
		},
		"EscalateAndUnclaimHeld": func(ctx context.Context, r *beads.CLIRunner, id string) error {
			return beads.EscalateAndUnclaimHeld(ctx, r, id, "note")
		},
	}
	for name, release := range cases {
		t.Run(name, func(t *testing.T) {
			ctx, r, id := closedBead(t)
			if err := release(ctx, r, id); err != nil {
				t.Fatalf("a release of a closed bead is a skip, not an error: %v", err)
			}
			assertStillClosed(ctx, t, r, id)
		})
	}
}
