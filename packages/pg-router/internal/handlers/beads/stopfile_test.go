package beads

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

const workDesc = "SECRET-DESCRIPTION-OF-THE-WORK-BEAD"

func workBead() fakeIssue {
	return fakeIssue{
		ID: "w-1", Title: "Do the thing", Status: "in_progress", Assignee: "dead-actor", Priority: 2,
		Labels: []string{"repo:alpha", "copy-me"}, Description: workDesc, Comments: []string{"SECRET-COMMENT"},
	}
}

func baseStop(log EventLog) StopInput {
	return StopInput{
		Role: "drain", Bead: "w-1", Session: "sess-1", Cause: CauseSessionDied,
		RequestLabels: []string{"example-label"},
		Content: StopContent{
			Ask:      "The session working w-1 died; check its work and let it resume.",
			Evidence: SessionEvidence(SessionFacts{ID: "sess-1", Role: "drain", CloseReason: "handler"}),
			Work:     "- worktree /x (branch drain/w-1): 2 commit(s) ahead of main\n",
		},
		Record: "stop record",
		Log:    log,
	}
}

// INV-CCH-46: the request and its edge are created in ONE create, the work bead
// and the request are read back, and the claim step runs only after that.
func TestFileStop_callOrderAndRequestShape(t *testing.T) {
	b := newFakeBD(workBead())
	log := &fakeLog{}
	in := baseStop(log)
	var atClaim []string
	in.ClaimStep = func(_ context.Context, v Verified) error {
		atClaim = slices.Clone(b.calls)
		if v.Request != "req-101" || v.Rung != RungEscalated || !v.Bead.HasOpenBlocker() {
			t.Errorf("claim step got %+v", v)
		}
		return nil
	}
	out, err := FileStop(context.Background(), b, in)
	if err != nil {
		t.Fatal(err)
	}
	if out.Result != StopFiled || out.Request != "req-101" || out.Rung != RungEscalated || out.Reused || out.Repeat {
		t.Fatalf("outcome = %+v", out)
	}
	if b.count("create ") != 1 || b.count("dep add") != 0 {
		t.Errorf("want one create and no separate dep add: %v", b.calls)
	}
	// Nothing that releases the claim or removes a label ran before the claim step,
	// and the last two calls before it are the two read-backs.
	if n := len(atClaim); n < 2 || atClaim[n-2] != "show w-1 --json" || atClaim[n-1] != "show req-101 --json" {
		t.Errorf("the read-back must be the last thing before the claim step: %v", atClaim)
	}
	for _, c := range atClaim {
		if strings.HasPrefix(c, "update") || strings.HasPrefix(c, "comment") {
			t.Errorf("a write ran before the read-back: %q", c)
		}
	}
	w := b.issues["w-1"]
	if w.Status != "in_progress" {
		t.Errorf("the primitive itself never releases the claim; status = %s", w.Status)
	}
	req := b.issues["req-101"]
	if req.Type != RequestType || req.Priority != 2 {
		t.Errorf("request type/priority = %s/%d", req.Type, req.Priority)
	}
	if got := strings.Join(req.Labels, ","); got != "escalated,example-label" {
		t.Errorf("labels = %q, want the rung's plus request_labels only (nothing copied)", got)
	}
	for k, want := range map[string]string{
		MetaKind: "fault", MetaFiledBy: "pg-router-handler", MetaStopCause: "session-died", MetaStopSession: "sess-1",
	} {
		if got := req.Metadata[k]; got != want {
			t.Errorf("metadata %s = %v, want %s", k, got, want)
		}
	}
	if len(req.Metadata) != 4 {
		t.Errorf("no metadata names the blocked bead or an earlier request: %v", req.Metadata)
	}
	if req.Title != in.Content.Ask {
		t.Errorf("title = %q, want the ask", req.Title)
	}
	if !slices.Equal(log.kinds(), []string{EventFiled}) {
		t.Fatalf("records = %v", log.kinds())
	}
	f := log.recs[0].F
	if f["role"] != "drain" || f["bead"] != "w-1" || f["session"] != "sess-1" || f["cause"] != "session-died" ||
		f["rung"] != "escalated" || f["support_request"] != "req-101" || f["reused"] != false || f["repeat"] != false {
		t.Errorf("support_request_filed = %v", f)
	}
}

func TestStartingRungTable(t *testing.T) {
	cases := []struct {
		cause      StopCause
		kind       string
		nonTriage  Rung
		wantLabels string
	}{
		{CauseBudgetStop, "fault", RungEscalated, "escalated"},
		{CauseSessionDied, "fault", RungEscalated, "escalated"},
		{CauseSessionTimeout, "fault", RungEscalated, "escalated"},
		{CauseNeedsInputStall, "fault", RungEscalated, "escalated"},
		{CauseUnclaimedEnd, "fault", RungEscalated, "escalated"},
		{CausePoolEviction, "fault", RungEscalated, "escalated"},
		{CauseSplitUnsplittable, "question", RungHuman, "human,attention"},
		{CauseSplitFailed, "fault", RungHuman, "human,attention"},
	}
	if len(cases) != len(Causes()) {
		t.Fatalf("the table covers %d causes, Causes() lists %d", len(cases), len(Causes()))
	}
	for _, c := range cases {
		if !c.cause.Valid() {
			t.Errorf("%s is not valid", c.cause)
		}
		if got := KindFor(c.cause); got != c.kind {
			t.Errorf("%s kind = %s, want %s", c.cause, got, c.kind)
		}
		if got := StartingRung(c.cause, false); got != c.nonTriage {
			t.Errorf("%s non-triage rung = %s, want %s", c.cause, got, c.nonTriage)
		}
		if got := StartingRung(c.cause, true); got != RungHuman {
			t.Errorf("%s triage rung = %s: every triage-role stop starts on the operator rung", c.cause, got)
		}
		if got := strings.Join(StartingRung(c.cause, false).Labels(), ","); got != c.wantLabels {
			t.Errorf("%s labels = %q, want %q", c.cause, got, c.wantLabels)
		}
	}
	if StopCause("nope").Valid() || StartingRung("nope", false) != RungHuman {
		t.Error("an unknown cause is invalid and starts on the operator rung")
	}
	if got := strings.Join(RungHuman.Labels(), ","); got != "human,attention" {
		t.Errorf("operator rung labels = %q", got)
	}
}

// A triage role's stop files on the operator rung with human and attention.
func TestFileStop_triageRoleStartsOnOperatorRung(t *testing.T) {
	b := newFakeBD(workBead())
	in := baseStop(nil)
	in.Cause, in.TriageRole = CauseBudgetStop, true
	out, err := FileStop(context.Background(), b, in)
	if err != nil || out.Rung != RungHuman || out.Repeat {
		t.Fatalf("outcome = %+v, %v", out, err)
	}
	if got := strings.Join(b.issues[out.Request].Labels, ","); got != "human,attention,example-label" {
		t.Errorf("labels = %q", got)
	}
}

func TestFileStop_questionKindForSplitUnsplittable(t *testing.T) {
	b := newFakeBD(workBead())
	in := baseStop(nil)
	in.Cause = CauseSplitUnsplittable
	in.Content = StopContent{Ask: "The bead cannot be split.", Options: "A: do x (pro, con)\nB: do y (pro, con)"}
	out, err := FileStop(context.Background(), b, in)
	if err != nil || out.Result != StopFiled {
		t.Fatalf("outcome = %+v, %v", out, err)
	}
	req := b.issues[out.Request]
	if req.Metadata[MetaKind] != "question" || !strings.Contains(req.Description, "## Options") {
		t.Errorf("kind/options wrong: %v\n%s", req.Metadata, req.Description)
	}
	if strings.Contains(req.Description, "## Evidence") || strings.Contains(req.Description, "Recommendation") {
		t.Errorf("a question carries no evidence section and no recommendation:\n%s", req.Description)
	}
}

func TestFileStop_requestLabelsGuard(t *testing.T) {
	b := newFakeBD(workBead())
	in := baseStop(nil)
	in.RequestLabels = []string{"human", "ok-one", "bad token", "escalated", "ok-one"}
	out, _ := FileStop(context.Background(), b, in)
	if got := strings.Join(b.issues[out.Request].Labels, ","); got != "escalated,ok-one" {
		t.Errorf("labels = %q", got)
	}
}

// INV-CCH-46 Repeats: an open same-cause request is reused; a closed one that
// was not withdrawn starts the new one on the operator rung with the earlier ask
// and response recounted; withdrawn, other-cause and other-type blockers are
// ignored; a request that also blocks another bead is still found.
func TestFileStop_repeatsFromTheBlockerListing(t *testing.T) {
	for _, meta := range []bool{false, true} {
		t.Run(map[bool]string{false: "metadata read per request", true: "metadata in the listing"}[meta], func(t *testing.T) {
			b := newFakeBD(workBead())
			b.metaInListing = meta
			b.add(fakeIssue{ID: "other-1", Title: "another bead"})
			b.request("old-1", "w-1", "session-died", "closed", "withdrawn")
			b.request("old-2", "w-1", "budget-stop", "closed", "answered")
			b.request("old-3", "w-1", "session-died", "closed", "answered")
			b.add(fakeIssue{ID: "dep-1", Type: "task", Status: "closed"})
			b.issues["w-1"].Deps = append(b.issues["w-1"].Deps, Dependency{ID: "dep-1", DependencyType: blocksType})
			log := &fakeLog{}
			out, err := FileStop(context.Background(), b, baseStop(log))
			if err != nil {
				t.Fatal(err)
			}
			if out.Result != StopFiled || !out.Repeat || out.Rung != RungHuman {
				t.Fatalf("outcome = %+v", out)
			}
			req := b.issues[out.Request]
			if got := strings.Join(req.Labels, ","); got != "human,attention,example-label" {
				t.Errorf("labels = %q", got)
			}
			for _, want := range []string{"repeat", "old-3", "Earlier ask text", "operator said: done", "same stop happened again"} {
				if !strings.Contains(req.Description, want) {
					t.Errorf("repeat body lacks %q:\n%s", want, req.Description)
				}
			}
			if strings.Contains(req.Description, "old-1") || strings.Contains(req.Description, "old-2") {
				t.Errorf("a withdrawn or other-cause request must not be recounted:\n%s", req.Description)
			}
			if log.recs[0].F["repeat"] != true || log.recs[0].F["rung"] != "human" {
				t.Errorf("record = %v", log.recs[0].F)
			}
		})
	}
}

func TestFileStop_onlyWithdrawnEarlierStartsOnStartingRung(t *testing.T) {
	b := newFakeBD(workBead())
	b.request("old-1", "w-1", "session-died", "closed", "withdrawn")
	out, err := FileStop(context.Background(), b, baseStop(nil))
	if err != nil || out.Repeat || out.Rung != RungEscalated || out.Result != StopFiled {
		t.Fatalf("outcome = %+v, %v", out, err)
	}
}

func TestFileStop_reusesAnOpenRequestOfThisCause(t *testing.T) {
	b := newFakeBD(workBead())
	r := b.request("open-1", "w-1", "session-died", "open", "")
	r.Labels = []string{"human", "attention"}
	// The request blocks another bead too: it is still found, from w-1's blockers.
	b.add(fakeIssue{ID: "other-1"})
	b.issues["other-1"].Deps = append(b.issues["other-1"].Deps, Dependency{ID: "open-1", DependencyType: blocksType})
	log := &fakeLog{}
	in := baseStop(log)
	claimed := false
	in.ClaimStep = func(context.Context, Verified) error { claimed = true; return nil }
	out, err := FileStop(context.Background(), b, in)
	if err != nil {
		t.Fatal(err)
	}
	if out.Result != StopReused || !out.Reused || out.Repeat || out.Request != "open-1" || out.Rung != RungHuman {
		t.Fatalf("outcome = %+v", out)
	}
	if b.count("create ") != 0 || b.count("dep add") != 0 {
		t.Errorf("a reuse creates nothing and the edge exists: %v", b.calls)
	}
	if !claimed {
		t.Error("the claim step still runs after the edge is verified")
	}
	if len(r.Comments) != 1 || r.Comments[0] != "stop record" {
		t.Errorf("the stop's record is ONE comment on the reused request: %v", r.Comments)
	}
	if len(b.issues["w-1"].Comments) != 1 {
		t.Errorf("no comment is written on the work bead: %v", b.issues["w-1"].Comments)
	}
	if f := log.recs[0].F; log.recs[0].Kind != EventFiled || f["reused"] != true || f["repeat"] != false || f["rung"] != "human" || f["support_request"] != "open-1" {
		t.Errorf("record = %v", log.recs[0])
	}
}

// After a reuse or a failed create the handler reads the work bead's
// dependencies and adds the edge with a separate call only when it is missing.
func TestEnsureEdge(t *testing.T) {
	b := newFakeBD(workBead())
	b.add(fakeIssue{ID: "req-9", Type: RequestType})
	if err := ensureEdge(context.Background(), b, "w-1", "req-9"); err != nil {
		t.Fatal(err)
	}
	if b.count("dep add w-1 req-9") != 1 {
		t.Errorf("the missing edge is added once: %v", b.calls)
	}
	if err := ensureEdge(context.Background(), b, "w-1", "req-9"); err != nil || b.count("dep add") != 1 {
		t.Errorf("an existing open edge adds nothing: %v %v", err, b.calls)
	}
	b.failOn = "dep add"
	b.add(fakeIssue{ID: "req-10", Type: RequestType})
	if err := ensureEdge(context.Background(), b, "w-1", "req-10"); err == nil {
		t.Error("a failed edge add is an error")
	}
}

func TestFileStop_nothingForAClosedBead(t *testing.T) {
	w := workBead()
	w.Status = "closed"
	b := newFakeBD(w)
	log := &fakeLog{}
	out, err := FileStop(context.Background(), b, baseStop(log))
	if err != nil || out.Result != StopClosedBead || len(b.calls) != 1 || len(log.recs) != 0 {
		t.Fatalf("outcome = %+v, %v, calls %v", out, err, b.calls)
	}
}

func TestFileStop_rereadFailureWritesNothing(t *testing.T) {
	b := newFakeBD(workBead())
	b.failOn = "show"
	if _, err := FileStop(context.Background(), b, baseStop(nil)); err == nil || len(b.calls) != 1 {
		t.Fatalf("err = %v, calls %v", err, b.calls)
	}
	if _, err := FileStop(context.Background(), b, StopInput{Bead: "w-1", Cause: "bogus"}); err == nil {
		t.Error("an unknown cause is an error")
	}
}

func TestFileStop_labeledWorkBeadGetsTodaysWriteAndNothingIsFiled(t *testing.T) {
	for _, l := range []string{"escalated", "human", "attention", "human-focus"} {
		w := workBead()
		w.Labels = append(w.Labels, l)
		b := newFakeBD(w)
		log := &fakeLog{}
		in := baseStop(log)
		wrote := 0
		in.LabelWrite = func(context.Context) error { wrote++; return nil }
		in.ClaimStep = func(context.Context, Verified) error { t.Error("no claim step for a labeled bead"); return nil }
		out, err := FileStop(context.Background(), b, in)
		if err != nil || out.Result != StopSkipped || out.Skip != SkipLabeledWorkBead || !out.Labeled || wrote != 1 {
			t.Fatalf("%s: outcome = %+v, %v, wrote %d", l, out, err, wrote)
		}
		if b.count("create") != 0 || b.count("config") != 0 {
			t.Errorf("%s: nothing is filed: %v", l, b.calls)
		}
		if len(log.recs) != 1 || log.recs[0].Kind != EventSkipped || log.recs[0].F["reason"] != "labeled-work-bead" {
			t.Errorf("%s: records = %v", l, log.recs)
		}
	}
}

func TestFileStop_requireOpenUnassigned(t *testing.T) {
	b := newFakeBD(workBead()) // in_progress
	log := &fakeLog{}
	in := baseStop(log)
	in.Cause, in.RequireOpenUnassigned = CauseUnclaimedEnd, true
	in.LabelWrite = func(context.Context) error { t.Error("no label write"); return nil }
	out, _ := FileStop(context.Background(), b, in)
	if out.Result != StopSkipped || out.Skip != SkipNotOpenUnassigned || b.count("create") != 0 {
		t.Fatalf("outcome = %+v", out)
	}
	if len(log.recs) != 1 || log.recs[0].F["reason"] != "not-open-unassigned" {
		t.Errorf("records = %v", log.recs)
	}
	w := workBead()
	w.Status, w.Assignee = "open", ""
	b = newFakeBD(w)
	out, _ = FileStop(context.Background(), b, in)
	if out.Result != StopFiled {
		t.Errorf("an open unassigned bead is filed: %+v", out)
	}
}

func TestFileStop_degradedModes(t *testing.T) {
	type tc struct {
		name   string
		setup  func(*fakeBD)
		reason DegradedReason
		// stray is whether a request was created and then withdrawn.
		stray bool
	}
	for _, c := range []tc{
		{"type unregistered", func(b *fakeBD) { b.types = "merge-request" }, DegradedTypeUnregistered, false},
		{"type value not set", func(b *fakeBD) { b.types = "(not set)\n" }, DegradedTypeUnregistered, false},
		{"types read fails", func(b *fakeBD) { b.typesErr = errors.New("exit 1") }, DegradedFileFailed, false},
		{"types unreadable", func(b *fakeBD) { b.types = "{\"oops\": 1}" }, DegradedFileFailed, false},
		{"create fails", func(b *fakeBD) { b.failOn = "create " }, DegradedFileFailed, false},
		{"edge missing at read-back", func(b *fakeBD) { b.createLeavesNoEdge = true }, DegradedFileFailed, true},
		{"blocker listing fails", func(b *fakeBD) { b.failOn = "dep list" }, DegradedFileFailed, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newFakeBD(workBead())
			c.setup(b)
			log := &fakeLog{}
			in := baseStop(log)
			wrote := 0
			in.LabelWrite = func(context.Context) error { wrote++; return nil }
			in.ClaimStep = func(context.Context, Verified) error { t.Error("no claim step in degraded mode"); return nil }
			out, err := FileStop(context.Background(), b, in)
			if err != nil {
				t.Fatal(err)
			}
			if out.Result != StopDegraded || out.Reason != c.reason || !out.Labeled || wrote != 1 {
				t.Fatalf("outcome = %+v, wrote %d", out, wrote)
			}
			if !slices.Equal(log.kinds(), []string{EventDegraded}) || log.recs[0].F["reason"] != string(c.reason) {
				t.Errorf("records = %v", log.recs)
			}
			if _, has := log.recs[0].F["unwithdrawn"]; has {
				t.Errorf("unwithdrawn is omitted when empty: %v", log.recs[0].F)
			}
			if c.stray {
				r := b.issues["req-101"]
				if r == nil || r.Status != "closed" || r.Metadata[MetaResolution] != "withdrawn" || r.Metadata[MetaResponder] != "agent" {
					t.Errorf("the stray request must be closed withdrawn: %+v", r)
				}
				if b.called("resolution=withdrawn") > b.called("close req-101") {
					t.Error("the resolution is written BEFORE the close")
				}
			}
			if b.issues["w-1"].Status != "in_progress" {
				t.Error("the primitive never releases the claim itself")
			}
		})
	}
}

func TestFileStop_degradedNamesAStrayItCannotWithdraw(t *testing.T) {
	b := newFakeBD(workBead())
	b.createLeavesNoEdge = true
	b.failOn = "close req-101"
	log := &fakeLog{}
	out, _ := FileStop(context.Background(), b, baseStop(log))
	if out.Result != StopDegraded || !slices.Equal(out.Unwithdrawn, []string{"req-101"}) {
		t.Fatalf("outcome = %+v", out)
	}
	w := b.issues["w-1"]
	// The fixture's own comment, then ONE comment naming the stray.
	if len(w.Comments) != 2 || !strings.Contains(w.Comments[1], "req-101") {
		t.Errorf("one comment on the work bead names the stray: %v", w.Comments)
	}
	if got, _ := log.recs[0].F["unwithdrawn"].([]string); !slices.Equal(got, []string{"req-101"}) {
		t.Errorf("record = %v", log.recs[0].F)
	}
}

// A reused request is never withdrawn by a failed read-back: it was not ours.
func TestFileStop_failedReadBackAfterReuseKeepsTheRequest(t *testing.T) {
	b := newFakeBD(workBead())
	b.metaInListing = true // so only the read-back reads the request
	b.request("open-1", "w-1", "session-died", "open", "")
	b.failOn = "show open-1"
	out, _ := FileStop(context.Background(), b, baseStop(nil))
	if out.Result != StopDegraded || b.count("close open-") != 0 {
		t.Fatalf("outcome = %+v, calls %v", out, b.calls)
	}
}

func TestFileStop_claimStepFailureKeepsTheRequest(t *testing.T) {
	b := newFakeBD(workBead())
	log := &fakeLog{}
	in := baseStop(log)
	boom := errors.New("release refused")
	in.ClaimStep = func(context.Context, Verified) error { return boom }
	out, err := FileStop(context.Background(), b, in)
	if err != nil || out.Result != StopFiled || !errors.Is(out.ClaimErr, boom) || b.count("close req-") != 0 {
		t.Fatalf("outcome = %+v, %v", out, err)
	}
	if len(log.recs) != 1 || log.recs[0].Kind != EventFiled {
		t.Errorf("the filing is still recorded: %v", log.recs)
	}
}

// No bead text is ever copied into the request except the work bead's id and
// title; the body carries the evidence and the closing sentence.
func TestFileStop_bodyForEveryCause(t *testing.T) {
	for _, cause := range Causes() {
		t.Run(string(cause), func(t *testing.T) {
			b := newFakeBD(workBead())
			in := baseStop(nil)
			in.Cause = cause
			if KindFor(cause) == KindQuestion {
				in.Content = StopContent{Ask: "choose", Options: "A (pro, con)\nB (pro, con)"}
			}
			out, err := FileStop(context.Background(), b, in)
			if err != nil || out.Result != StopFiled {
				t.Fatalf("outcome = %+v, %v", out, err)
			}
			body := b.issues[out.Request].Description
			if !strings.HasPrefix(body, "## Ask\n") {
				t.Errorf("the ask comes first:\n%s", body)
			}
			for _, want := range []string{
				"Stopped bead: w-1 (Do the thing).",
				"Blocks w-1; this request stands alone.",
				"Closing this request returns the stopped bead to the work queue and a new session starts on it.",
			} {
				if !strings.Contains(body, want) {
					t.Errorf("body lacks %q:\n%s", want, body)
				}
			}
			// The freshness line lists the bead's labels as read; nothing else of
			// the work bead is copied.
			for _, banned := range []string{workDesc, "SECRET-COMMENT"} {
				if strings.Contains(body, banned) {
					t.Errorf("body copies %q from the work bead:\n%s", banned, body)
				}
			}
			if KindFor(cause) == KindFault {
				for _, want := range []string{
					"## Evidence", "Freshness: not probed; filed by router code; the bead's status was in_progress, assignee dead-actor, labels repo:alpha, copy-me, as read at filing.",
					"close reason: handler", "## Work preserved at", "2 commit(s) ahead of main",
				} {
					if !strings.Contains(body, want) {
						t.Errorf("fault body lacks %q:\n%s", want, body)
					}
				}
				if strings.Index(body, "## Ask") > strings.Index(body, "## Evidence") ||
					strings.Index(body, "## Evidence") > strings.Index(body, "## Work preserved at") ||
					strings.Index(body, "## Work preserved at") > strings.Index(body, "## Context") ||
					strings.Index(body, "## Context") > strings.Index(body, "## Reference") {
					t.Errorf("sections are out of the helper's order:\n%s", body)
				}
			} else if !strings.Contains(body, "## Options") {
				t.Errorf("question body lacks its options:\n%s", body)
			}
		})
	}
}

func TestFileStop_defaultAskAndMissingRequiredPart(t *testing.T) {
	b := newFakeBD(workBead())
	in := baseStop(nil)
	in.Content.Ask = ""
	out, _ := FileStop(context.Background(), b, in)
	if got := b.issues[out.Request].Title; got != DefaultAsk(CauseSessionDied) || got == "" {
		t.Errorf("title = %q", got)
	}
	for _, c := range Causes() {
		if DefaultAsk(c) == "" {
			t.Errorf("%s has no default ask", c)
		}
	}
	// A fault with no evidence cannot be rendered: the filing degrades rather than
	// filing an empty request.
	b = newFakeBD(workBead())
	in = baseStop(nil)
	in.Content.Evidence = ""
	out, _ = FileStop(context.Background(), b, in)
	if out.Result != StopDegraded || b.count("create ") != 0 {
		t.Errorf("outcome = %+v", out)
	}
}

func TestFileStop_titleIsOneLineAndBounded(t *testing.T) {
	b := newFakeBD(workBead())
	in := baseStop(nil)
	in.Content.Ask = "line one\nline two\t" + strings.Repeat("é", 700)
	out, _ := FileStop(context.Background(), b, in)
	title := b.issues[out.Request].Title
	if strings.ContainsAny(title, "\n\t") || len([]rune(title)) != maxTitleRunes {
		t.Errorf("title has %d runes: %q", len([]rune(title)), title[:40])
	}
}

// Bead text reaches bd as discrete argv elements, never a shell: a hostile ask
// stays one element.
func TestFileStop_textIsOneArgvElement(t *testing.T) {
	var argv [][]string
	b := newFakeBD(workBead())
	in := baseStop(nil)
	in.Content.Ask = "x; rm -rf / $(whoami) `id` --priority 0"
	rec := runnerFunc(func(ctx context.Context, args ...string) (string, error) {
		argv = append(argv, slices.Clone(args))
		return b.Run(ctx, args...)
	})
	if _, err := FileStop(context.Background(), rec, in); err != nil {
		t.Fatal(err)
	}
	for _, a := range argv {
		if a[0] != "create" {
			continue
		}
		i := slices.Index(a, "--title")
		if a[i+1] != "x; rm -rf / $(whoami) `id` --priority 0" || len(a) != 16 {
			t.Errorf("create argv = %q", a)
		}
	}
}

type runnerFunc func(ctx context.Context, args ...string) (string, error)

func (f runnerFunc) Run(ctx context.Context, args ...string) (string, error) { return f(ctx, args...) }

func TestHandUp_onEachRung(t *testing.T) {
	mk := func(labels []string, status, assignee string) *fakeBD {
		b := newFakeBD(fakeIssue{ID: "q-1", Type: RequestType, Status: status, Assignee: assignee, Labels: labels, Priority: 1})
		return b
	}
	cases := []struct {
		name      string
		labels    []string
		keep      bool
		wantRung  Rung
		wantLabel string
		released  bool
		wantWrite bool
	}{
		{"neither: escalated added, claim released in the same update", []string{"x"}, false, RungEscalated, "x,escalated", true, true},
		{"neither with keepClaim: label only", []string{"x"}, true, RungEscalated, "x,escalated", false, true},
		{"escalated: human and attention, escalated removed", []string{"escalated"}, false, RungHuman, "human,attention", false, true},
		{"human: no label changes", []string{"human", "attention"}, false, RungHuman, "human,attention", false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := mk(c.labels, "in_progress", "dead-actor")
			log := &fakeLog{}
			in := baseStop(log)
			in.Bead, in.KeepClaim, in.Record = "q-1", c.keep, "the stop"
			in.ClaimStep = func(context.Context, Verified) error { t.Error("a hand-up has no claim step"); return nil }
			in.LabelWrite = func(context.Context) error { t.Error("a hand-up is not a label write"); return nil }
			out, err := FileStop(context.Background(), b, in)
			if err != nil {
				t.Fatal(err)
			}
			q := b.issues["q-1"]
			if out.Result != StopHandedUp || out.Request != "q-1" || out.Rung != c.wantRung || out.Labeled != c.wantWrite {
				t.Fatalf("outcome = %+v", out)
			}
			if got := strings.Join(q.Labels, ","); got != c.wantLabel {
				t.Errorf("labels = %q, want %q", got, c.wantLabel)
			}
			if released := q.Status == "open" && q.Assignee == ""; released != c.released {
				t.Errorf("released = %v, want %v", released, c.released)
			}
			if b.count("create") != 0 || len(q.Comments) != 1 || q.Comments[0] != "the stop" {
				t.Errorf("no bead is created and the stop is ONE comment: %v / %v", b.calls, q.Comments)
			}
			if b.count("update") > 1 {
				t.Errorf("the hand-up is ONE update: %v", b.calls)
			}
			if len(log.recs) != 0 {
				t.Errorf("a hand-up writes no support_request_filed record: %v", log.recs)
			}
		})
	}
}

func TestHandUp_guardedReleaseAndFailure(t *testing.T) {
	b := newFakeBD(fakeIssue{ID: "q-1", Type: RequestType, Status: "in_progress", Assignee: "dead-actor"})
	iss, _ := ShowObj(context.Background(), b, "q-1")
	if _, err := HandUp(context.Background(), b, iss, "", false); err != nil {
		t.Fatal(err)
	}
	if b.called("--if-assignee dead-actor --if-status in_progress") < 0 {
		t.Errorf("the release is guarded by the observed holder: %v", b.calls)
	}
	// A failed hand-up is an ordinary failed label write: no claim change, no
	// degraded record, the outcome names no request.
	b = newFakeBD(fakeIssue{ID: "q-1", Type: RequestType, Status: "in_progress", Assignee: "dead-actor"})
	b.failOn = "update"
	log := &fakeLog{}
	in := baseStop(log)
	in.Bead = "q-1"
	out, err := FileStop(context.Background(), b, in)
	if err != nil || out.Result != StopHandedUp || out.LabelErr == nil || out.Reported() || len(log.recs) != 0 {
		t.Fatalf("outcome = %+v, %v, records %v", out, err, log.recs)
	}
	if b.issues["q-1"].Status != "in_progress" {
		t.Error("a failed hand-up changes no claim")
	}
}

func TestStopRequests_classification(t *testing.T) {
	b := newFakeBD(workBead())
	b.request("a", "w-1", "budget-stop", "open", "")
	b.request("b", "w-1", "budget-stop", "closed", "withdrawn")
	b.request("c", "w-1", "budget-stop", "closed", "declined")
	b.request("d", "w-1", "session-died", "open", "")
	h, err := StopRequests(context.Background(), b, "w-1", CauseBudgetStop)
	if err != nil || h.Open == nil || h.Open.ID != "a" || h.Counted == nil || h.Counted.ID != "c" || h.Counted.Resolution != "declined" {
		t.Fatalf("history = %+v %+v, %v", h.Open, h.Counted, err)
	}
	h, _ = StopRequests(context.Background(), b, "w-1", CauseUnclaimedEnd)
	if h.Open != nil || h.Counted != nil {
		t.Errorf("another cause finds nothing: %+v", h)
	}
	b.failOn = "dep list"
	if _, err := StopRequests(context.Background(), b, "w-1", CauseBudgetStop); err == nil {
		t.Error("a failed listing is an error")
	}
}

func TestCloseRequest_resolutionBeforeCloseAndNoCloseOnFailedWrite(t *testing.T) {
	b := newFakeBD(workBead())
	b.add(fakeIssue{ID: "r-1", Type: RequestType})
	if err := CloseRequest(context.Background(), b, "r-1", "answered", "done"); err != nil {
		t.Fatal(err)
	}
	r := b.issues["r-1"]
	if r.Metadata[MetaResolution] != "answered" || r.Metadata[MetaResponder] != "agent" || r.Status != "closed" || r.CloseReason != "done" {
		t.Errorf("request = %+v", r)
	}
	if b.called("--set-metadata") > b.called("close r-1") {
		t.Errorf("order: %v", b.calls)
	}
	b.add(fakeIssue{ID: "r-2", Type: RequestType})
	b.failOn = "--set-metadata"
	if err := CloseRequest(context.Background(), b, "r-2", "answered", "done"); err == nil || b.issues["r-2"].Status == "closed" {
		t.Errorf("a request whose metadata write failed is not closed: %v", err)
	}
}

func TestRegisteredTypes(t *testing.T) {
	ok := func(out string, want ...string) {
		t.Helper()
		b := &fakeBD{types: out}
		got, err := RegisteredTypes(context.Background(), b)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%q -> %v, %v; want %v", out, got, err, want)
		}
	}
	ok("")
	ok("(not set)")
	ok("types.custom (not set)\n")
	ok("merge-request,support-request\n", "merge-request", "support-request")
	ok("merge-request, support-request", "merge-request", "support-request")
	for _, bad := range []string{"{\"a\":1}", "a,,b!", "[x]"} {
		if _, err := parseTypes(bad); err == nil {
			t.Errorf("%q must not read as a list of type names", bad)
		}
	}
	if _, err := RegisteredTypes(context.Background(), &fakeBD{typesErr: errors.New("exit 2")}); err == nil {
		t.Error("a failing read is an error")
	}
	if r := DetectDegraded(context.Background(), &fakeBD{types: "support-request"}); r != "" {
		t.Errorf("registered -> %q", r)
	}
	if r := DetectDegraded(context.Background(), &fakeBD{types: ""}); r != DegradedTypeUnregistered {
		t.Errorf("unregistered -> %q", r)
	}
	if r := DetectDegraded(context.Background(), &fakeBD{typesErr: errors.New("x")}); r != DegradedFileFailed {
		t.Errorf("failed -> %q", r)
	}
}

func TestIsPlainLabel(t *testing.T) {
	for _, l := range []string{"a", "repo:x", "a/b@c+d.e_f-g", "9lives"} {
		if !IsPlainLabel(l) {
			t.Errorf("%q should be plain", l)
		}
	}
	for _, l := range []string{"", "-a", ".a", "a b", "a;b", "escalated", "human", "attention", "é"} {
		if IsPlainLabel(l) {
			t.Errorf("%q should be rejected", l)
		}
	}
}
