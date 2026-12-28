//go:build integration

package beads

// Real-bd guard for the stored shape of a dated deferral (INV-CCH-45). On the
// server-mode tracker bd never wakes a bead stored as status=deferred when its
// date passes, so SettleTriageWait MUST write `--status open --defer <date>`: the
// bead is then hidden from bd ready while the date is ahead and listed again
// after it with no wake step. The check runs against a real `bd` in a throwaway
// embedded store (a mock of bd would not prove the stored status), is a
// single-process test, and skips when bd is not on PATH. It costs about 45 s (each bd call
// takes 1-2 s), so it is an integration test (V-4): it sits behind the integration tag
// and runs in integration-checks.pg-router-handlers-integration-tests, not the unit tier.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func realBdStore(t *testing.T) (context.Context, *CLIRunner) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping real bd test in -short mode")
	}
	if _, err := exec.LookPath("bd"); err != nil {
		t.Skip("bd not on PATH; skipping real bd test")
	}
	t.Setenv("BD_NON_INTERACTIVE", "1")
	t.Setenv("BEADS_DOLT_AUTO_START", "0")
	dir := t.TempDir()
	r := NewCLIRunnerForRepo(dir, "")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	if out, err := r.Run(ctx, "init", "--prefix", "tw"); err != nil {
		t.Skipf("bd init failed (embedded dolt unavailable here): %v\n%s", err, out)
	}
	meta, err := os.ReadFile(filepath.Join(dir, ".beads", "metadata.json"))
	if err != nil || !strings.Contains(string(meta), `"dolt_mode": "embedded"`) {
		t.Skipf("throwaway bd store is not embedded; refusing to run (%v): %s", err, meta)
	}
	return ctx, r
}

func escalatedBead(ctx context.Context, t *testing.T, r *CLIRunner, title string) string {
	t.Helper()
	out, err := r.Run(ctx, "q", title)
	if err != nil {
		t.Fatalf("bd q: %v\n%s", err, out)
	}
	id := strings.TrimSpace(out)
	if out, err := r.Run(ctx, "update", id, "--add-label", LabelEscalated); err != nil {
		t.Fatalf("label: %v\n%s", err, out)
	}
	return id
}

func inReady(ctx context.Context, t *testing.T, r *CLIRunner, id string) bool {
	t.Helper()
	got, err := Ready(ctx, r)
	if err != nil {
		t.Fatalf("Ready: %v", err)
	}
	for _, iss := range got {
		if iss.ID == id {
			return true
		}
	}
	return false
}

func TestRealBdSettleTriageWaitStoresOpenDeferral(t *testing.T) {
	ctx, r := realBdStore(t)
	real := time.Now().UTC().Truncate(time.Second)

	cases := []struct {
		name  string
		kind  WaitKind
		count bool
		// prep leaves the bead in the state the settle reads.
		prep func(id string, until time.Time)
	}{
		{"end fallback", WaitByHandler, true, func(string, time.Time) {}},
		{"uncounted retry", WaitByHandler, false, func(string, time.Time) {}},
		{"triager's own deferral", WaitByTriager, true, func(id string, until time.Time) {
			if out, err := r.Run(ctx, "update", id, "--status", "open", "--defer", until.Format(time.RFC3339)); err != nil {
				t.Fatalf("triager defer: %v\n%s", err, out)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// A deferral still ahead: stored open, hidden from ready. Now is the
			// real clock, so the date is genuinely in the future.
			future := escalatedBead(ctx, t, r, tc.name+" future")
			tc.prep(future, real.Add(48*time.Hour))
			res, err := SettleTriageWait(ctx, r, future, WaitRequest{
				Now: real, Kind: tc.kind, EndKind: "test", Counted: tc.count,
				Defer: 6 * time.Hour, MinWait: time.Hour, MaxWaits: 5, MaxRetries: 5,
			})
			if err != nil || res.Outcome != WaitDeferred {
				t.Fatalf("settle future: outcome %v err %v", res.Outcome, err)
			}
			// Stored status is read before any bd ready call: ready may wake a
			// deferred bead and hide the defect.
			iss, err := ShowObj(ctx, r, future)
			if err != nil {
				t.Fatal(err)
			}
			if iss.Status != "open" {
				t.Fatalf("stored status = %q, want open", iss.Status)
			}
			if !iss.DeferredUntilAfter(real) {
				t.Fatalf("defer_until %q is not in the future", iss.DeferUntil)
			}

			// A deferral whose date has passed: Now is far in the past, so the
			// written date is behind the real clock (bd warns and stores it).
			past := escalatedBead(ctx, t, r, tc.name+" past")
			longAgo := real.Add(-72 * time.Hour)
			tc.prep(past, longAgo.Add(48*time.Hour)) // still ahead of longAgo, behind real
			res, err = SettleTriageWait(ctx, r, past, WaitRequest{
				Now: longAgo, Kind: tc.kind, EndKind: "test", Counted: tc.count,
				Defer: time.Hour, MinWait: time.Minute, MaxWaits: 5, MaxRetries: 5,
			})
			if err != nil || res.Outcome != WaitDeferred {
				t.Fatalf("settle past: outcome %v err %v", res.Outcome, err)
			}
			piss, err := ShowObj(ctx, r, past)
			if err != nil {
				t.Fatal(err)
			}
			if piss.Status != "open" {
				t.Fatalf("stored status of the past-dated bead = %q, want open", piss.Status)
			}

			if inReady(ctx, t, r, future) {
				t.Errorf("bead deferred ahead is in bd ready")
			}
			if !inReady(ctx, t, r, past) {
				t.Errorf("bead whose date passed is not in bd ready (no wake step ran)")
			}
			if after, err := ShowObj(ctx, r, past); err != nil || after.Status != "open" {
				t.Errorf("past-dated status after ready = %q (%v), want open", after.Status, err)
			}
		})
	}
}
