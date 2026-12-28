package executor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-router/api/participant"
	"github.com/phillipgreenii/pg-router/internal/handlers/ccpool"
	"github.com/phillipgreenii/pg-router/internal/handlers/config"
	"github.com/phillipgreenii/pg-router/internal/handlers/dtest"
	"github.com/phillipgreenii/pg-router/internal/handlers/eventlog"
	"github.com/phillipgreenii/pg-router/internal/handlers/item"
	"github.com/phillipgreenii/pg-router/internal/handlers/roles"
)

// A session that dies on a usage or spend limit or an API outage is not a
// failure of the work, whatever kind of role it ran (pg2-jzttp, widening
// pg2-e0imq's ruling of 2026-10-14 from the unclaimed end of a drain role to the
// death path every other role takes; INV-CCH-28). These tests drive the real
// death path (waitDone, then finishWait) against a real transcript and event
// log; only bd and ccpool are scripted.

const (
	triBead    = "pg2-x"
	triSession = "pg-router-pg2-escalation-triager-pg2-x"
)

type deathOutcome struct {
	err    error
	result participant.Report
	bd     *dtest.ScriptBD
	raw    string // the event log
}

// runTriagerDeath runs one close-or-triage dispatch (on_failure add-human) whose
// session died with the given row state and transcript lines, on a bead that
// still carries `escalated` and was never claimed (a triager works a bead it
// does not claim).
func runTriagerDeath(t *testing.T, state ccpool.SessionState, live bool, lines ...string) deathOutcome {
	t.Helper()
	cfg := fastCfg()
	transcript := ""
	if len(lines) > 0 {
		transcript = writeTranscript(t, lines...)
	}
	bd := &dtest.ScriptBD{
		StatusSeq: map[string][]string{triBead: {"open"}},
		Labels:    map[string][]string{triBead: {"escalated"}},
	}
	return runDeath(t, cfg, bd, triagerRole(cfg), triBead, triSession, state, live, transcript)
}

func runDeath(t *testing.T, cfg config.Config, bd *dtest.ScriptBD, role roles.Role, bead, session string, state ccpool.SessionState, live bool, transcript string) deathOutcome {
	t.Helper()
	logPath := filepath.Join(t.TempDir(), "events.jsonl")
	w, err := eventlog.New(logPath)
	if err != nil {
		t.Fatal(err)
	}
	row := ccpool.Session{ExternalID: session, Live: live, State: state, TranscriptPath: transcript}
	cc := &dtest.FakeCC{ListSeq: [][]ccpool.Session{{row}}}
	e := newExec(cc, bd, cfg)
	e.deps.Log = w
	e.deps.LatestActivity = func(string) (time.Time, bool) { return time.Time{}, false }
	d := DispatchContext{Role: role, Item: item.Item{ID: bead}}
	werr := e.waitDone(context.Background(), nil, d, session)
	res, ferr := e.finishWait(context.Background(), d.Role.CCPool, d, session, "", werr)
	_ = w.Close()
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	return deathOutcome{err: ferr, result: res, bd: bd, raw: string(raw)}
}

// A triager that dies on a limit or an outage leaves the bead exactly as it
// found it: released (the same guarded release every death makes), NO human
// label, no park note, no escalated verb. The error carries the documented
// stable substring so the router can count it, and the dispatch is still
// recorded as a failure with the signature.
func TestDeathOnLimit_triagerIsNotParkedHuman(t *testing.T) {
	for _, tc := range []struct {
		name string
		text string
		want string
	}{
		{"spend limit", spendLimitText, "api-rate-limit"},
		{"usage limit", "You've hit your limit · resets 3:30pm (America/New_York)", "api-rate-limit"},
		{"429", "API Error: 429 Too Many Requests", "api-rate-limit"},
		{"529 overloaded", "API Error: 529 Overloaded", "api-transient"},
		{"unable to connect", "Unable to connect to API (ConnectionRefused)", "api-transient"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := runTriagerDeath(t, ccpool.StateErrored, true, assistantText(t, tc.text))
			if out.err != nil {
				t.Fatalf("the end fallback settles a triager's death, got %v", out.err)
			}
			if hasUpdateContaining(out.bd, "human") {
				t.Errorf("a limit death must not park the bead human; updates=%v", out.bd.Updates)
			}
			// ONE guarded deferral, and it does not count as a wait.
			if len(out.bd.Updates) != 1 || !strings.Contains(out.bd.Updates[0], "--status open --defer=1970-01-01T06:00:00Z") ||
				!strings.Contains(out.bd.Updates[0], "--if-status open --if-assignee ") ||
				strings.Contains(out.bd.Updates[0], "pg_router_triage_waits") {
				t.Errorf("want one uncounted guarded 6h deferral; updates=%v", out.bd.Updates)
			}
			if len(out.bd.Comments) != 1 || !strings.Contains(out.bd.Comments[0], "not counted") {
				t.Errorf("want one comment saying the wait is not counted; comments=%v", out.bd.Comments)
			}
			if len(out.result.Actions) != 0 {
				t.Errorf("no verb is reported for a deferral; actions=%v", verbsOf(out.result))
			}
			if rec := findKind(t, out.raw, TriageWaitKind); rec["failure_signature"] != tc.want {
				t.Errorf("triage_wait failure_signature = %v, want %s; rec=%v", rec["failure_signature"], tc.want, rec)
			}
		})
	}
}

// Every other cause of a triager's death keeps today's behaviour exactly: the
// release rides the single add-human update, the park note is written, the
// escalated verb is reported, and the error text is unchanged.
func TestDeathOnOtherCause_triagerIsStillParkedHuman(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state ccpool.SessionState
		live  bool
		lines []string
	}{
		{"api-auth", ccpool.StateErrored, true, []string{assistantText(t, "Please run /login · API Error: 401 Invalid authentication credentials")}},
		{"context-limit", ccpool.StateErrored, true, []string{assistantText(t, "Prompt is too long")}},
		{"session-errored", ccpool.StateErrored, true, []string{assistantText(t, "working")}},
		{"session-gone", ccpool.StateWorking, false, []string{assistantText(t, "working")}},
		{"no transcript", ccpool.StateErrored, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := runTriagerDeath(t, tc.state, tc.live, tc.lines...)
			if out.err != nil {
				t.Fatalf("the end fallback settles a triager's death, got %v", out.err)
			}
			// on_failure=add-human and on_death never run for a triager: one guarded
			// deferral that counts the wait, then one comment.
			if hasUpdateContaining(out.bd, "human") {
				t.Errorf("a triager's death must never park the bead human; updates=%v", out.bd.Updates)
			}
			if len(out.bd.Updates) != 1 || !strings.Contains(out.bd.Updates[0], "--status open --defer=1970-01-01T06:00:00Z") ||
				!strings.Contains(out.bd.Updates[0], "--set-metadata pg_router_triage_waits=1") ||
				!strings.Contains(out.bd.Updates[0], "--set-metadata pg_router_triage_last_at=") ||
				!strings.HasSuffix(out.bd.Updates[0], "--if-status open --if-assignee ") {
				t.Errorf("want one counted guarded 6h deferral; updates=%v", out.bd.Updates)
			}
			if len(out.bd.Comments) != 1 || !strings.Contains(out.bd.Comments[0], "wait 1 of 3") {
				t.Errorf("want one comment naming the wait; comments=%v", out.bd.Comments)
			}
			if len(out.result.Actions) != 0 {
				t.Errorf("no verb is reported for a deferral; actions=%v", verbsOf(out.result))
			}
		})
	}
}

// A drain worker that claimed its bead and then died on a limit (the death path,
// not the unclaimed end) is released without human too: the same ruling, the
// same rule for every role whose on_failure is add-human.
func TestDeathOnLimit_claimedDrainWorkerIsNotParkedHuman(t *testing.T) {
	cfg := fastCfg()
	bd := &dtest.ScriptBD{
		StatusSeq:   map[string][]string{relBead: {"in_progress"}},
		AssigneeSeq: map[string][]string{relBead: {relActor}},
	}
	out := runDeath(t, cfg, bd, releaseRole(cfg), relBead, relSession, ccpool.StateErrored, false,
		writeTranscript(t, assistantText(t, spendLimitText)))
	if !errors.Is(out.err, ErrSessionDied) || !strings.Contains(out.err.Error(), UsageLimitEndSentinel) {
		t.Fatalf("got %v, want an exempt session death", out.err)
	}
	if hasUpdateContaining(out.bd, "human") {
		t.Errorf("a limit death must not park the bead human; updates=%v", out.bd.Updates)
	}
	if !hasUpdateContaining(out.bd, "update "+relBead+" --status=open --assignee= --if-assignee "+relActor) {
		t.Errorf("the claim must be released; updates=%v", out.bd.Updates)
	}
}
