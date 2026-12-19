//go:build contract

package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/x/jsonllogger/jsonlloggertest"

	"github.com/phillipgreenii/pg-router/api/participant"
	"github.com/phillipgreenii/pg-router/internal/handlers/beads"
	"github.com/phillipgreenii/pg-router/internal/handlers/dtest"
	"github.com/phillipgreenii/pg-router/internal/handlers/wire"
)

// Real-bd regression guard for the `triage` dispatch precheck (INV-CCH-22,
// bead pg2-p9lcg), behind the `contract` build tag (global rule V-3).
//
// WHY THIS FILE EXISTS: whether a bead "still matches the triager's discovery
// query" is a property of what the REAL `bd show` returns for a bead the real
// `bd` closed, labelled, deferred or blocked; the fake `bd` scripts of
// dispatch_precheck_test.go only impersonate that shape. These tests drive the
// real serveDispatch against a REAL `bd` in a throwaway store (dtest.NewRealBD:
// embedded dolt private to a t.TempDir(), no shared server) and read the bead
// back to prove a decline wrote nothing to it.
//
// "Launch path reached" is told from "declined" the way the fake-bd tests tell
// it: the dispatch PATH holds only `bd`, no `ccpool`, so a dispatch that gets
// past the precheck stops at its first ccpool call and declines with reason
// pool-unreadable.
//
// Hermetic environment: the PROCESS environment (which runDispatch's bd runner
// inherits) is rebuilt from an ALLOWLIST (see allowlistProcessEnv), so no GIT_*
// variable a commit hook exports and no BEADS_*/BD_*/WORKSPACE_ROOT binding can
// reach the child bd, the same approach as pg-desk's hermeticChildEnv.
//
// Run it directly with
//
//	nice -n 10 go test -p 4 -count=1 -tags contract -timeout 10m -run Triage_RealBD ./cmd/pg-router-handler-ccpool/

// processEnvAllowlist is the complete list of parent-environment names the
// dispatch under test may inherit. It MUST NOT name anything that selects a git
// repository or a beads workspace.
var processEnvAllowlist = map[string]bool{
	"TMPDIR": true, "USER": true, "LOGNAME": true, "LANG": true, "TZ": true, "TERM": true,
}

// allowlistProcessEnv replaces the process environment with the allowlisted
// names plus the given PATH and a private HOME, and restores the original at
// cleanup. Nothing else survives.
func allowlistProcessEnv(t *testing.T, path, home string) {
	t.Helper()
	saved := os.Environ()
	os.Clearenv()
	for _, kv := range saved {
		k, v, _ := strings.Cut(kv, "=")
		if processEnvAllowlist[k] || strings.HasPrefix(k, "LC_") {
			_ = os.Setenv(k, v)
		}
	}
	_ = os.Setenv("PATH", path)
	_ = os.Setenv("HOME", home)
	_ = os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	_ = os.Setenv("BEADS_DOLT_AUTO_START", "0")
	_ = os.Setenv("BD_NON_INTERACTIVE", "1")
	_ = os.Setenv("BD_JSON_ENVELOPE", "1")
	t.Cleanup(func() {
		os.Clearenv()
		for _, kv := range saved {
			k, v, _ := strings.Cut(kv, "=")
			_ = os.Setenv(k, v)
		}
	})
}

// TestTriage_RealBD_AllowlistEnvDropsHookVariables pins the hermetic setup itself: a
// git-hook-shaped parent environment must not survive allowlistProcessEnv.
func TestTriage_RealBD_AllowlistEnvDropsHookVariables(t *testing.T) {
	t.Setenv("GIT_DIR", "/outer/repo/.git")
	t.Setenv("GIT_INDEX_FILE", "/outer/repo/.git/index")
	t.Setenv("BEADS_DIR", "/outer/repo/.beads")
	t.Setenv("WORKSPACE_ROOT", "/outer")
	t.Setenv("BD_ACTOR", "outer")
	t.Setenv("SOMETHING_ELSE", "1")
	allowlistProcessEnv(t, "/bin", t.TempDir())
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if (strings.HasPrefix(k, "GIT_") && k != "GIT_CONFIG_NOSYSTEM") || k == "BEADS_DIR" || k == "WORKSPACE_ROOT" || k == "BD_ACTOR" || k == "SOMETHING_ELSE" {
			t.Errorf("%s leaked into the allowlisted process environment", k)
		}
	}
}

// triageBeadFixture creates one bead per scenario in the real store.
type triageBeadFixture struct {
	ctx context.Context
	r   *beads.CLIRunner
}

func (f triageBeadFixture) bd(t *testing.T, args ...string) string {
	t.Helper()
	out, err := f.r.Run(f.ctx, args...)
	if err != nil {
		t.Fatalf("bd %v: %v\n%s", args, err, out)
	}
	return out
}

func (f triageBeadFixture) bead(t *testing.T, title string, labels ...string) string {
	t.Helper()
	args := []string{"q", title}
	for _, l := range labels {
		args = append(args, "-l", l)
	}
	id := strings.TrimSpace(f.bd(t, args...))
	if id == "" {
		t.Fatalf("bd q %q returned no id", title)
	}
	return id
}

// show is the bead exactly as the real bd reports it, used to prove a decline
// wrote nothing.
func (f triageBeadFixture) show(t *testing.T, id string) string {
	t.Helper()
	return f.bd(t, "show", id, "--json")
}

func TestTriage_RealBD_Dispatch(t *testing.T) {
	ctx, r := dtest.NewRealBD(t, "triage-actor")
	f := triageBeadFixture{ctx: ctx, r: r}

	openEscalated := f.bead(t, "open escalated", "escalated")
	peerHeld := f.bead(t, "open escalated, assigned to a peer", "escalated")
	f.bd(t, "update", peerHeld, "--assignee", "someone-else")
	closed := f.bead(t, "closed escalated", "escalated")
	f.bd(t, "close", closed)
	human := f.bead(t, "escalated for a human", "escalated", "human")
	deEscalated := f.bead(t, "de-escalated")
	handedToHuman := f.bead(t, "handed to a human, no longer escalated", "attention", "human")
	deferred := f.bead(t, "deferred escalated", "escalated")
	f.bd(t, "defer", deferred, "--until", "2999-01-01")
	blocked := f.bead(t, "blocked escalated", "escalated")
	blocker := f.bead(t, "an open blocker")
	f.bd(t, "dep", "add", blocked, blocker)

	// The fixture must be what the test says it is: the real discovery query
	// lists exactly the beads the precheck is meant to let through.
	listed := f.bd(t, "ready", "--label", "escalated", "--exclude-label", "human", "--json", "--limit", "0")
	for id, want := range map[string]bool{
		openEscalated: true, peerHeld: true,
		closed: false, human: false, deEscalated: false, handedToHuman: false, deferred: false, blocked: false,
	} {
		if got := strings.Contains(listed, `"`+id+`"`); got != want {
			t.Fatalf("discovery query lists %s = %v, want %v (fixture is not what the test assumes):\n%s", id, got, want, listed)
		}
	}

	binDir := filepath.Join(t.TempDir(), "bin")
	if err := os.Mkdir(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// The dispatch PATH holds only the tools bd's own wrapper needs: bd itself
	// and bash (its guard scripts start with `env bash`). No ccpool.
	for _, tool := range []string{"bd", "bash"} {
		p, err := exec.LookPath(tool)
		if err != nil {
			t.Skip(tool + " not on PATH")
		}
		if err := os.Symlink(p, filepath.Join(binDir, tool)); err != nil {
			t.Fatal(err)
		}
	}
	allowlistProcessEnv(t, binDir, t.TempDir())

	roleJSON := `{"ccpool":{"actor":"triage-actor","completion":"close-or-triage","precheck":"triage","beadsDir":` +
		mustJSON(t, r.Dir) + `,"onFailure":"support-request","onDispatchFail":"unclaim","promptBody":"hello"}}`
	triager := roleUnderTest{"triager", configFrom(t, roleJSON)}

	const unreadable = "sx-nosuchbead"
	tests := []struct {
		name       string
		id         string
		wantReason string
	}{
		{"open escalated bead launches as before", openEscalated, wire.BusyReasonPoolUnreadable},
		{"open escalated bead held by a peer launches as before", peerHeld, wire.BusyReasonPoolUnreadable},
		{"closed bead is completed as skipped", closed, "skipped-bead-closed"},
		{"escalated and human bead is commented, stripped and completed as skipped (pg2-n7pufu)", human, "skipped-bead-human-escalated"},
		{"de-escalated bead is completed as skipped", deEscalated, "skipped-bead-not-escalated"},
		{"human bead without escalated is completed as skipped (pg2-4u0d0u)", handedToHuman, "skipped-bead-not-escalated"},
		{"deferred bead is completed as skipped (moot, pg2 queue must not jam)", deferred, "skipped-bead-deferred-triage"},
		{"blocked bead is completed as skipped (moot, pg2 queue must not jam)", blocked, "skipped-bead-blocked-triage"},
		{"unreadable bead fails open", unreadable, wire.BusyReasonPoolUnreadable},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stateHome := t.TempDir()
			t.Setenv("XDG_STATE_HOME", stateHome)
			before := ""
			if tc.id != unreadable {
				before = f.show(t, tc.id)
			}
			lg, logs := jsonlloggertest.New(t)
			prevLog := slog.Default()
			slog.SetDefault(lg)
			defer slog.SetDefault(prevLog)
			code, got := dispatchWith(t, triager.name, triager.cfg, "", `{"id":"e-1","type":"dispatch","payload":{"id":"`+tc.id+`","type":"task"}}`)
			var reply struct {
				Reason  string `json:"reason"`
				Skipped string `json:"skipped"`
			}
			if err := json.Unmarshal([]byte(got), &reply); err != nil {
				t.Fatalf("stdout = %q, not valid JSON: %v", got, err)
			}
			// A MOOT outcome (closed, de-escalated) is completed as skipped (exit 0,
			// bead pg2-6t91v7); every other precheck outcome is still a busy decline.
			if moot := tc.wantReason == "skipped-bead-closed" || tc.wantReason == "skipped-bead-not-escalated" || tc.wantReason == "skipped-bead-human-escalated" || tc.wantReason == "skipped-bead-blocked-triage" || tc.wantReason == "skipped-bead-deferred-triage"; moot {
				if code != participant.ExitOK || reply.Skipped != tc.wantReason || reply.Reason != "" {
					t.Fatalf("got exit %d skipped %q reason %q, want ExitOK completed as skipped %q", code, reply.Skipped, reply.Reason, tc.wantReason)
				}
			} else if code != participant.ExitBusy || reply.Reason != tc.wantReason {
				t.Fatalf("got exit %d reason %q, want ExitBusy with %q", code, reply.Reason, tc.wantReason)
			}
			// The bead read must really have happened (or really failed): a launch
			// case that passed only because bd could not run would prove nothing.
			if refreshFailed := strings.Contains(logs.String(), "could not refresh item metadata"); refreshFailed != (tc.id == unreadable) {
				t.Fatalf("bead refresh failed = %v for %s, want %v:\n%s", refreshFailed, tc.id, tc.id == unreadable, logs.String())
			}
			skipRecords := precheckSkipRecords(t, filepath.Join(stateHome, "pg-router-ccpool-handler", "events.jsonl"))
			if tc.wantReason == wire.BusyReasonPoolUnreadable {
				if len(skipRecords) != 0 {
					t.Fatalf("a dispatch that launches must write no precheck_skip record, got %v", skipRecords)
				}
				return
			}
			if len(skipRecords) != 1 || skipRecords[0]["reason"] != tc.wantReason || skipRecords[0]["bead"] != tc.id {
				t.Fatalf("want exactly one precheck_skip record for %s with reason %q, got %v", tc.id, tc.wantReason, skipRecords)
			}
			if tc.id == human {
				// The one precheck that writes: escalated is gone, human stays, a comment
				// was added; a repeat is moot through not-escalated and writes nothing.
				after := f.show(t, tc.id)
				if strings.Contains(after, `"escalated"`) || !strings.Contains(after, `"human"`) || !strings.Contains(after, `"comment_count": 1`) {
					t.Fatalf("human+escalated bead after the precheck, want escalated stripped, human kept and a comment:\n%s", after)
				}
				code, got := dispatchWith(t, triager.name, triager.cfg, "", `{"id":"e-2","type":"dispatch","payload":{"id":"`+tc.id+`","type":"task"}}`)
				if code != participant.ExitOK || !strings.Contains(got, "skipped-bead-not-escalated") {
					t.Fatalf("repeat: exit %d %s, want moot skipped-bead-not-escalated", code, got)
				}
				if again := f.show(t, tc.id); again != after {
					t.Fatalf("the repeat wrote to the bead:\nbefore: %s\nafter:  %s", after, again)
				}
				return
			}
			if after := f.show(t, tc.id); after != before {
				t.Fatalf("a precheck decline wrote to the bead:\nbefore: %s\nafter:  %s", before, after)
			}
		})
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// precheckSkipRecords returns every precheck_skip record of the event log (none
// when the log does not exist).
func precheckSkipRecords(t *testing.T, path string) []map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("event log line %q: %v", line, err)
		}
		if rec["kind"] == "precheck_skip" {
			out = append(out, rec)
		}
	}
	return out
}

// Bead pg2-bbvs9: a review.ready dispatch for a bead the REAL bd reports as
// closed is completed as skipped-bead-closed (the review precheck's first check,
// INV-CCH-22) and launches nothing, and a same-event, same-head redelivery is
// absorbed the same way: no ccpool call (so no session), no pg-connector call,
// nothing written to the bead. This is the deterministic stand-in for the
// event-gated live "closed review bead redelivery" check. The test lives in
// this file because it shares the real-bd dispatch harness; its name carries
// the Triage_RealBD_ prefix so the bd-contract-test hook runs it.
//
// "No session launched" is proven by recording stubs: the dispatch PATH holds
// bd, bash, and `ccpool` / `pg-connector` stubs that log every call. The only
// ccpool calls a skipped dispatch may make are the read-only `list`s of the
// handler's startup reconcile; any other verb (a launch is `ccpool new`) fails
// the test. A positive control (the same dispatch for an OPEN bead) must get
// past the precheck, reaching the connector stub and declining pool-unreadable
// at the prior-session read, so the zero-call assertions cannot pass by the
// stubs being unreachable.
func TestTriage_RealBD_ReviewClosedBeadRedeliverySkipped(t *testing.T) {
	ctx, r := dtest.NewRealBD(t, "review-actor")
	f := triageBeadFixture{ctx: ctx, r: r}
	closed := f.bead(t, "closed review bead")
	f.bd(t, "close", closed)
	open := f.bead(t, "open review bead")

	binDir := filepath.Join(t.TempDir(), "bin")
	if err := os.Mkdir(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"bd", "bash"} {
		p, err := exec.LookPath(tool)
		if err != nil {
			t.Skip(tool + " not on PATH")
		}
		if err := os.Symlink(p, filepath.Join(binDir, tool)); err != nil {
			t.Fatal(err)
		}
	}
	logDir := t.TempDir()
	callLog := func(tool string) string { return filepath.Join(logDir, tool+".log") }
	for _, tool := range []string{"ccpool", "pg-connector"} {
		stub := "#!/bin/sh\necho \"$*\" >> '" + callLog(tool) + "'\nexit 2\n"
		if err := os.WriteFile(filepath.Join(binDir, tool), []byte(stub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// calls returns the logged invocations of tool, one argv string per call.
	calls := func(tool string) []string {
		b, err := os.ReadFile(callLog(tool))
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			t.Fatal(err)
		}
		return strings.Split(strings.TrimSpace(string(b)), "\n")
	}
	allowlistProcessEnv(t, binDir, t.TempDir())

	roleJSON := `{"ccpool":{"actor":"review-actor","completion":"close-or-handback","precheck":"review","beadsDir":` +
		mustJSON(t, r.Dir) + `,"onFailure":"support-request","onDispatchFail":"unclaim","promptBody":"hello"}}`
	review := roleUnderTest{"review", configFrom(t, roleJSON)}
	event := func(id string) string {
		return `{"id":"review.ready:` + id + `","type":"dispatch","payload":{"id":"` + id + `","type":"review-pr","metadata":{"repo":"o/r","pr_number":120058,"head_sha":"abc"}}}`
	}

	stateHome := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateHome)
	before := f.show(t, closed)
	for _, delivery := range []string{"first delivery", "same-event same-head redelivery"} {
		code, got := dispatchWith(t, review.name, review.cfg, "", event(closed))
		assertSkippedCompletion(t, code, decodeReply(t, got), "skipped-bead-closed")
		for _, c := range calls("ccpool") {
			if !strings.HasPrefix(c, "list ") {
				t.Fatalf("%s: a closed review bead made a non-list ccpool call (a launch): %q", delivery, c)
			}
		}
		if c := calls("pg-connector"); len(c) != 0 {
			t.Fatalf("%s: a closed review bead reached the connector: %v", delivery, c)
		}
		if after := f.show(t, closed); after != before {
			t.Fatalf("%s: the skip wrote to the closed bead:\nbefore: %s\nafter:  %s", delivery, before, after)
		}
	}
	recs := precheckSkipRecords(t, filepath.Join(stateHome, "pg-router-ccpool-handler", "events.jsonl"))
	if len(recs) != 2 {
		t.Fatalf("want one precheck_skip record per delivery (2), got %v", recs)
	}
	for _, rec := range recs {
		if rec["reason"] != "skipped-bead-closed" || rec["bead"] != closed {
			t.Fatalf("precheck_skip record = %v, want reason skipped-bead-closed for %s", rec, closed)
		}
	}

	// Positive control: the same dispatch for an open bead is NOT skipped and
	// gets past the precheck: it reads the PR through the connector stub and
	// reaches the launch path, which declines pool-unreadable because the ccpool
	// stub cannot list.
	code, got := dispatchWith(t, review.name, review.cfg, "", event(open))
	if reply := decodeReply(t, got); code != participant.ExitBusy || reply["reason"] != wire.BusyReasonPoolUnreadable {
		t.Fatalf("positive control: an open review bead must reach the launch path: exit %d reply %v", code, reply)
	}
	if len(calls("pg-connector")) == 0 {
		t.Fatal("positive control: an open review bead must reach the connector stub")
	}
}
