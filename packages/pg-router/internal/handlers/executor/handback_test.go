package executor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-router/api/participant"
	"github.com/phillipgreenii/pg-router/internal/handlers/ccpool"
	"github.com/phillipgreenii/pg-router/internal/handlers/dtest"
	"github.com/phillipgreenii/pg-router/internal/handlers/eventlog"
	"github.com/phillipgreenii/pg-router/internal/handlers/item"
	"github.com/phillipgreenii/pg-router/internal/handlers/parknote"
)

const hbSession = "pg-router-worker-zr-hb"

// hbBD is a stateful fake bd for one bead: labels, metadata and comments persist
// across the simulated dispatches, the way the real bead carries the hand-back
// record (the handler keeps no database).
type hbBD struct {
	mu       sync.Mutex
	labels   map[string]bool
	meta     map[string]string
	comments []string
	updates  []string
	reads    int
	// finalStatus is what the bead reads after the first read (which is
	// in_progress, latching the claim): "open" is a hand-back, "closed" a close.
	finalStatus string
}

func newHbBD() *hbBD {
	return &hbBD{labels: map[string]bool{}, meta: map[string]string{}, finalStatus: "open"}
}

// startDispatch rewinds the read counter for a new dispatch of the bead.
func (b *hbBD) startDispatch(finalStatus, comment string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reads, b.finalStatus = 0, finalStatus
	if comment != "" {
		b.comments = append(b.comments, comment)
	}
}

func (b *hbBD) labelList() []string {
	var out []string
	for l := range b.labels {
		out = append(out, l)
	}
	sort.Strings(out)
	return out
}

func (b *hbBD) Run(_ context.Context, args ...string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch args[0] {
	case "show":
		status := "in_progress"
		if b.reads > 0 {
			status = b.finalStatus
		}
		b.reads++
		md := map[string]any{}
		for k, v := range b.meta {
			md[k] = v
		}
		iss := map[string]any{"id": "zr-hb", "status": status, "labels": b.labelList(), "metadata": md, "comment_count": len(b.comments)}
		out, _ := json.Marshal(map[string]any{"data": []any{iss}})
		return string(out), nil
	case "comments":
		var cs []map[string]string
		for i, c := range b.comments {
			cs = append(cs, map[string]string{"text": c, "created_at": fmt.Sprintf("2026-12-16T00:%02d:00Z", i)})
		}
		out, _ := json.Marshal(map[string]any{"data": cs})
		return string(out), nil
	case "comment":
		b.comments = append(b.comments, args[2])
	case "update":
		b.updates = append(b.updates, strings.Join(args, " "))
		for i := 2; i < len(args); i++ {
			switch args[i] {
			case "--add-label":
				i++
				b.labels[args[i]] = true
			case "--remove-label":
				i++
				delete(b.labels, args[i])
			case "--set-metadata":
				i++
				k, v, _ := strings.Cut(args[i], "=")
				b.meta[k] = v
			}
		}
	}
	return "", nil
}

func (b *hbBD) hasUpdate(sub string) bool {
	for _, u := range b.updates {
		if strings.Contains(u, sub) {
			return true
		}
	}
	return false
}

func (b *hbBD) strikeLabels() []string {
	var out []string
	for _, l := range b.labelList() {
		if strings.HasPrefix(l, "handback:") {
			out = append(out, l)
		}
	}
	return out
}

type fakeHolder struct {
	mu      sync.Mutex
	auth    []string
	notAuth int
}

func (h *fakeHolder) ReportGitAuth(root, ev string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.auth = append(h.auth, root+"|"+ev)
}

func (h *fakeHolder) ReportNotGitAuth(string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.notAuth++
}

type hbRig struct {
	t      *testing.T
	bd     *hbBD
	holder *fakeHolder
	head   string
	n      int
}

func newHbRig(t *testing.T) *hbRig {
	return &hbRig{t: t, bd: newHbBD(), holder: &fakeHolder{}, head: "head-1"}
}

// run simulates one dispatch of the worker role ending as finalStatus ("open" is
// a hand-back, "closed" a close) with the worker's comment, and the work
// branch at r.head. It returns the report and the dispatch_end record.
func (r *hbRig) run(finalStatus, comment string) (participant.Report, map[string]any) {
	r.t.Helper()
	r.n++
	session := fmt.Sprintf("%s-%d", hbSession, r.n)
	r.bd.startDispatch(finalStatus, comment)
	cfg := fastCfg()
	logPath := filepath.Join(r.t.TempDir(), "events.jsonl")
	w, err := eventlog.New(logPath)
	if err != nil {
		r.t.Fatal(err)
	}
	cc := &dtest.FakeCC{ListSeq: [][]ccpool.Session{{{ExternalID: session, Live: true, State: ccpool.StateWorking}}}}
	clk := &dtest.ManualClock{T: time.Unix(0, 0)}
	noActivity := func(string) (time.Time, bool) { return time.Time{}, false }
	head := r.head
	e := &ccpoolRun{deps: Deps{
		CC: cc, BD: r.bd, Cfg: cfg, Now: clk.Now, Tick: clk.TickAdvancing(), Log: w, LatestActivity: noActivity,
		OriginHold: r.holder,
		HandbackWork: func(context.Context, parknote.Input) parknote.HandbackState {
			return parknote.HandbackState{Head: head, Unpushed: []string{"patch-id abc123"}}
		},
	}}
	d := DispatchContext{Role: workerRole(cfg), Item: item.Item{ID: "zr-hb"}}
	d.Role.CCPool.Budget = noBudget(d.Role).CCPool.Budget
	werr := e.waitDone(context.Background(), nil, d, session)
	if werr != nil {
		r.t.Fatalf("a hand-back or close is a completed wait, got %v", werr)
	}
	e.started, e.startSession = true, session
	res, err := e.finishWait(context.Background(), d.Role.CCPool, d, session, "", werr)
	if err != nil {
		r.t.Fatalf("finishWait: %v", err)
	}
	e.recordOutcome(d, nil)
	_ = w.Close()
	raw, err := os.ReadFile(logPath)
	if err != nil {
		r.t.Fatal(err)
	}
	return res, findKind(r.t, string(raw), DispatchEndKind)
}

func verbs(res participant.Report) string {
	var v []string
	for _, a := range res.Actions {
		v = append(v, string(a.Verb))
	}
	return strings.Join(v, ",")
}

func TestHandback_firstOnlyStampsAndTheSecondAtTheSameHeadIsAStrike(t *testing.T) {
	r := newHbRig(t)
	res, end := r.run("open", "HANDBACK reason=transient: registry timed out")
	if verbs(res) != "handed-back" {
		t.Errorf("verbs = %q, want handed-back (the completion kind reaches the report)", verbs(res))
	}
	if end["outcome"] != OutcomeHandedBack || end["failure_signature"] != "transient" {
		t.Errorf("dispatch_end = %v, want outcome handed-back with signature transient", end)
	}
	if r.bd.meta["handback_head"] != "head-1" || len(r.bd.strikeLabels()) != 0 {
		t.Errorf("first hand-back: stamp=%q strikes=%v, want a stamp and no strike", r.bd.meta["handback_head"], r.bd.strikeLabels())
	}
	if r.bd.hasUpdate("escalated") {
		t.Fatal("must not escalate on the first hand-back")
	}

	res, end = r.run("open", "HANDBACK reason=transient: timed out again")
	if got := r.bd.strikeLabels(); len(got) != 1 || got[0] != "handback:"+hbSession+"-2" {
		t.Fatalf("second hand-back at the same head: strikes = %v, want one handback:<session> label", got)
	}
	if end["strikes"] != float64(1) || end["escalated"] != false || end["progress"] != false {
		t.Errorf("dispatch_end = %v, want strikes 1, not escalated, no progress", end)
	}
	if r.bd.hasUpdate("escalated") || verbs(res) != "handed-back" {
		t.Fatalf("one strike must not escalate; updates=%v verbs=%q", r.bd.updates, verbs(res))
	}
}

func TestHandback_escalatesAtTheSecondConsecutiveNoProgressHandback(t *testing.T) {
	r := newHbRig(t)
	r.run("open", "HANDBACK reason=other: first")
	r.run("open", "HANDBACK reason=other: second")
	res, end := r.run("open", "HANDBACK reason=transient: third")
	if end["strikes"] != float64(2) || end["escalated"] != true {
		t.Fatalf("dispatch_end = %v, want strikes 2 escalated", end)
	}
	if verbs(res) != "handed-back,escalated" {
		t.Errorf("verbs = %q, want handed-back,escalated", verbs(res))
	}
	if !r.bd.hasUpdate("update zr-hb --add-label escalated --status=open --assignee=") {
		t.Fatalf("one update must add escalated and release; updates=%v", r.bd.updates)
	}
	if r.bd.hasUpdate("--add-label human") || r.bd.labels["human"] {
		t.Error("never human: only the escalation-triager hands a bead to a person")
	}
	last := r.bd.comments[len(r.bd.comments)-1]
	for _, want := range []string{"handed back 2 times", "patch-id abc123", "git patch-id --stable", "unknown,unknown,transient"} {
		if !strings.Contains(last, want) {
			t.Errorf("findings comment lacks %q:\n%s", want, last)
		}
	}
	if strings.Contains(last, "head-1") {
		t.Errorf("the comment must name commits by patch id, never by commit id:\n%s", last)
	}
	// The comment is written before the escalating update (the triager sees it).
	if !hasPrefixIn(r.bd.comments, "Handler findings: this bead was handed back") {
		t.Errorf("no findings comment among %v", r.bd.comments)
	}
}

func hasPrefixIn(list []string, prefix string) bool {
	for _, s := range list {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

func TestHandback_aHandbackThatAdvancedTheBranchResetsTheStrikes(t *testing.T) {
	r := newHbRig(t)
	r.run("open", "HANDBACK reason=transient: a")
	r.run("open", "HANDBACK reason=transient: b") // strike 1 at head-1
	if len(r.bd.strikeLabels()) != 1 {
		t.Fatalf("setup: strikes = %v", r.bd.strikeLabels())
	}
	r.head = "head-2" // the worker committed this time
	_, end := r.run("open", "HANDBACK reason=transient: c")
	if end["progress"] != true || end["strikes"] != float64(0) {
		t.Fatalf("dispatch_end = %v, want progress and no strikes", end)
	}
	if len(r.bd.strikeLabels()) != 0 || r.bd.meta["handback_head"] != "head-2" {
		t.Fatalf("progress must clear the strikes and re-stamp: strikes=%v stamp=%q", r.bd.strikeLabels(), r.bd.meta["handback_head"])
	}
	// The count starts over: one more at head-2 is strike 1, not an escalation.
	_, end = r.run("open", "HANDBACK reason=transient: d")
	if end["strikes"] != float64(1) || end["escalated"] != false || r.bd.hasUpdate("escalated") {
		t.Fatalf("after a reset one no-progress hand-back is strike 1; end=%v updates=%v", end, r.bd.updates)
	}
}

func TestHandback_aCloseClearsTheStrikesAndAHandbackKeepsPoolEvicted(t *testing.T) {
	r := newHbRig(t)
	r.bd.labels["pool-evicted"] = true
	r.run("open", "HANDBACK reason=transient: a")
	r.run("open", "HANDBACK reason=transient: b")
	if !r.bd.labels["pool-evicted"] || r.bd.hasUpdate("--remove-label pool-evicted") {
		t.Fatalf("a hand-back must NOT clear pool-evicted; updates=%v", r.bd.updates)
	}
	if len(r.bd.strikeLabels()) != 1 {
		t.Fatalf("setup: strikes = %v", r.bd.strikeLabels())
	}
	res, end := r.run("closed", "")
	if end["outcome"] != OutcomeCompleted || verbs(res) != "closed" {
		t.Errorf("a close is a plain completion; end=%v verbs=%q", end, verbs(res))
	}
	if r.bd.labels["pool-evicted"] {
		t.Errorf("a close clears pool-evicted; labels=%v", r.bd.labelList())
	}
	if len(r.bd.strikeLabels()) != 0 {
		t.Errorf("a close clears the handback strikes; labels=%v", r.bd.labelList())
	}
}

func TestHandback_gitAuthCountsNoStrikeAndHoldsTheOrigin(t *testing.T) {
	r := newHbRig(t)
	r.run("open", "HANDBACK reason=transient: a")
	for i := 0; i < 3; i++ {
		_, end := r.run("open", "HANDBACK reason=git-auth: git push failed: error connecting with ssh-agent")
		if end["failure_signature"] != "git-auth" || end["counted"] != false {
			t.Fatalf("dispatch_end = %v, want git-auth, not counted", end)
		}
	}
	if len(r.bd.strikeLabels()) != 0 || r.bd.hasUpdate("escalated") {
		t.Fatalf("git-auth hand-backs count no strike and never escalate: strikes=%v updates=%v", r.bd.strikeLabels(), r.bd.updates)
	}
	if len(r.holder.auth) != 3 {
		t.Fatalf("each git-auth hand-back reports the origin: %v", r.holder.auth)
	}
	if !strings.Contains(r.holder.auth[0], "/repo|HANDBACK reason=git-auth") {
		t.Errorf("hold report = %q, want the repo root and the evidence line", r.holder.auth[0])
	}
	// A hand-back that is not git-auth resets the origin's backoff.
	before := r.holder.notAuth
	r.run("open", "HANDBACK reason=transient: b")
	if r.holder.notAuth != before+1 {
		t.Errorf("a hand-back without git-auth must reset the hold (ReportNotGitAuth), calls %d -> %d", before, r.holder.notAuth)
	}
	r.run("closed", "")
	if r.holder.notAuth != before+2 {
		t.Errorf("a close must reset the hold too")
	}
}

func TestHandback_rawCommentClassifiedWhenThereIsNoHandbackLine(t *testing.T) {
	r := newHbRig(t)
	_, end := r.run("open", "tried to push: Permission denied (publickey).\nfatal: Could not read from remote repository.")
	if end["failure_signature"] != "git-auth" || end["counted"] != false {
		t.Fatalf("dispatch_end = %v, want the raw comment classified git-auth", end)
	}
	if len(r.holder.auth) != 1 {
		t.Errorf("a raw git-auth comment holds the origin: %v", r.holder.auth)
	}
}

// A claimed worker that dies on git-auth is released (never human, never
// escalated) and holds the origin, like a git-auth hand-back (INV-CCH-10).
func TestDeath_gitAuthIsNoStrikeAndHoldsTheOrigin(t *testing.T) {
	cfg := fastCfg()
	bd := &dtest.ScriptBD{StatusSeq: map[string][]string{"zr-w": {"in_progress"}}}
	transcript := writeTranscript(t, toolResult(t, oauthFailure))
	row := ccpool.Session{ExternalID: sigSession, Live: false, State: ccpool.StateIdle, TranscriptPath: transcript}
	cc := &dtest.FakeCC{ListSeq: [][]ccpool.Session{{row}}}
	holder := &fakeHolder{}
	e := newExec(cc, bd, cfg)
	e.deps.OriginHold = holder
	e.deps.LatestActivity = func(string) (time.Time, bool) { return time.Time{}, false }
	d := DispatchContext{Role: workerRole(cfg), Item: item.Item{ID: "zr-w"}}
	werr := e.waitDone(context.Background(), nil, d, sigSession)
	res, ferr := e.finishWait(context.Background(), d.Role.CCPool, d, sigSession, "", werr)
	if !errors.Is(ferr, ErrSessionDied) {
		t.Fatalf("got %v, want a session death", ferr)
	}
	for _, u := range bd.Updates {
		if strings.Contains(u, "human") || strings.Contains(u, "escalated") {
			t.Errorf("a git-auth death counts no strike; update %q", u)
		}
	}
	if !hasUpdateContaining(bd, "--status=open --assignee=") {
		t.Errorf("the claim must be released; updates=%v", bd.Updates)
	}
	if verbs(res) != "unclaimed" {
		t.Errorf("verbs = %q, want only unclaimed", verbs(res))
	}
	if len(holder.auth) != 1 {
		t.Fatalf("a git-auth death holds the origin: %v", holder.auth)
	}
}
