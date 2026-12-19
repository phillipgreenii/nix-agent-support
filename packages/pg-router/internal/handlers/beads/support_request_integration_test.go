//go:build integration

package beads

// Real-bd tests of the filing primitive (FileStop), run against a REAL `bd` in a
// throwaway embedded store (see bdRepoWithRequestType) in the handler's opt-in
// integration suite. A fake runner only impersonates bd; what these pin is what
// the real tool does: the one-call create with its edge, what a blocker listing
// returns, what a claimed bead reports once it has an open blocker, and the
// layout the support-request helper writes.

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// newWorkBead creates a work bead at priority 2 with the given labels and
// returns its id.
func newWorkBead(ctx context.Context, t *testing.T, r *CLIRunner, title string, labels ...string) string {
	t.Helper()
	args := []string{"create", "--title", title, "--priority", "2", "--description", "SECRET-DESCRIPTION-OF-THE-WORK-BEAD"}
	for _, l := range labels {
		args = append(args, "-l", l)
	}
	args = append(args, "--silent")
	out, err := r.Run(ctx, args...)
	if err != nil {
		t.Fatalf("create work bead: %v\n%s", err, out)
	}
	id := strings.TrimSpace(out)
	if id == "" {
		t.Fatalf("create returned no id")
	}
	return id
}

func claim(ctx context.Context, t *testing.T, r *CLIRunner, id string) {
	t.Helper()
	if out, err := r.Run(ctx, "update", id, "--claim"); err != nil {
		t.Fatalf("claim %s: %v\n%s", id, err, out)
	}
}

func mustShow(ctx context.Context, t *testing.T, r Runner, id string) Issue {
	t.Helper()
	iss, err := ShowObj(ctx, r, id)
	if err != nil {
		t.Fatalf("show %s: %v", id, err)
	}
	return iss
}

func readyIDs(ctx context.Context, t *testing.T, r Runner) []string {
	t.Helper()
	got, err := Ready(ctx, r)
	if err != nil {
		t.Fatalf("ready: %v", err)
	}
	var ids []string
	for _, i := range got {
		ids = append(ids, i.ID)
	}
	return ids
}

func faultStop(bead string, cause StopCause) StopInput {
	return StopInput{
		Role: "drain", Bead: bead, Session: "sess-1", Cause: cause,
		RequestLabels: []string{"example-label"},
		Content: StopContent{
			Ask:      "The session working " + bead + " died; check its work and let it resume.",
			Evidence: SessionEvidence(SessionFacts{ID: "sess-1", Role: "drain", CloseReason: "handler"}),
			Work:     "- worktree /x (branch drain/" + bead + "): 2 commit(s) ahead of main\n",
		},
		Record: "stop record",
	}
}

func sortedLabels(i Issue) []string {
	l := slices.Clone(i.Labels)
	slices.Sort(l)
	return l
}

func TestSupportRequest_RealBD_FileBlocksWorkBead(t *testing.T) {
	ctx, r := bdRepoWithRequestType(t)
	work := newWorkBead(ctx, t, r, "Do the thing", "repo:alpha", "copy-me")
	if !slices.Contains(readyIDs(ctx, t, r), work) {
		t.Fatalf("precondition: %s must be ready", work)
	}

	log := &fakeLog{}
	in := faultStop(work, CauseSessionDied)
	in.Log = log
	out, err := FileStop(ctx, r, in)
	if err != nil {
		t.Fatal(err)
	}
	if out.Result != StopFiled || out.Request == "" || out.Rung != RungEscalated || out.Reused || out.Repeat {
		t.Fatalf("outcome = %+v", out)
	}

	req := mustShow(ctx, t, r, out.Request)
	if req.Type != RequestType || req.Status != "open" || req.Priority != 2 || req.Title != in.Content.Ask {
		t.Errorf("request type/status/priority/title = %q/%q/%d/%q", req.Type, req.Status, req.Priority, req.Title)
	}
	for k, want := range map[string]string{
		MetaKind: "fault", MetaFiledBy: FiledByHandler, MetaStopCause: "session-died", MetaStopSession: "sess-1",
	} {
		if got := req.MetaString(k); got != want {
			t.Errorf("metadata %s = %q, want %q (metadata %v)", k, got, want, req.Metadata)
		}
	}
	if strings.Contains(req.Description, "SECRET-DESCRIPTION") {
		t.Errorf("the request body copied the work bead's description:\n%s", req.Description)
	}

	// The work bead is blocked by the request and leaves the ready queue.
	w := mustShow(ctx, t, r, work)
	if !w.HasOpenBlocker() || !hasOpenEdge(w, out.Request) {
		t.Errorf("work bead has no open blocks dependency on %s: %+v", out.Request, w.Dependencies)
	}
	if ids := readyIDs(ctx, t, r); slices.Contains(ids, work) {
		t.Errorf("a blocked work bead must leave bd ready; ready = %v", ids)
	}

	// Closing the request returns the work bead to the queue.
	if err := CloseRequest(ctx, r, out.Request, "answered", "done"); err != nil {
		t.Fatal(err)
	}
	if ids := readyIDs(ctx, t, r); !slices.Contains(ids, work) {
		t.Errorf("closing the request must return the work bead to bd ready; ready = %v", ids)
	}
	if !slices.Equal(log.kinds(), []string{EventFiled}) {
		t.Errorf("records = %v", log.kinds())
	}
}

func TestSupportRequest_RealBD_CreateDepsMatchesDepAdd(t *testing.T) {
	ctx, r := bdRepoWithRequestType(t)
	a := newWorkBead(ctx, t, r, "bead A")
	b := newWorkBead(ctx, t, r, "bead B")

	viaDeps, err := r.Run(ctx, "create", "--type", RequestType, "--title", "one call", "--description", "x",
		"--deps", "blocks:"+a, "--silent")
	if err != nil {
		t.Fatalf("create --deps: %v\n%s", err, viaDeps)
	}
	plain, err := r.Run(ctx, "create", "--type", RequestType, "--title", "two calls", "--description", "x", "--silent")
	if err != nil {
		t.Fatalf("create: %v\n%s", err, plain)
	}
	viaDeps, plain = strings.TrimSpace(viaDeps), strings.TrimSpace(plain)
	if out, err := r.Run(ctx, "dep", "add", b, plain); err != nil {
		t.Fatalf("dep add: %v\n%s", err, out)
	}

	da, db := mustShow(ctx, t, r, a).Dependencies, mustShow(ctx, t, r, b).Dependencies
	if len(da) != 1 || len(db) != 1 {
		t.Fatalf("each bead must have exactly one dependency: a=%+v b=%+v", da, db)
	}
	if da[0].ID != viaDeps || db[0].ID != plain {
		t.Errorf("edges name the wrong request: a=%+v want %s; b=%+v want %s", da, viaDeps, db, plain)
	}
	if da[0].DependencyType != blocksType || db[0].DependencyType != blocksType || da[0].Status != db[0].Status {
		t.Errorf("--deps blocks: must give the same edge as dep add: a=%+v b=%+v", da[0], db[0])
	}
	// The same listing and the same ready-queue effect.
	for _, c := range []struct{ bead, req string }{{a, viaDeps}, {b, plain}} {
		out, err := r.Run(ctx, "dep", "list", c.bead, "--json")
		if err != nil || !strings.Contains(out, c.req) {
			t.Errorf("dep list %s should list %s: %v\n%s", c.bead, c.req, err, out)
		}
	}
	if ids := readyIDs(ctx, t, r); slices.Contains(ids, a) || slices.Contains(ids, b) {
		t.Errorf("both beads are blocked and must not be ready; ready = %v", ids)
	}
}

func TestSupportRequest_RealBD_BlockerListingFindsRequests(t *testing.T) {
	ctx, r := bdRepoWithRequestType(t)
	work := newWorkBead(ctx, t, r, "Do the thing")
	other := newWorkBead(ctx, t, r, "Another bead")
	plainBlocker := newWorkBead(ctx, t, r, "An ordinary blocker bead")
	if out, err := r.Run(ctx, "dep", "add", work, plainBlocker); err != nil {
		t.Fatalf("dep add: %v\n%s", err, out)
	}

	// An open session-died request, a closed answered budget-stop request.
	open, err := FileStop(ctx, r, faultStop(work, CauseSessionDied))
	if err != nil || open.Result != StopFiled {
		t.Fatalf("file open: %+v %v", open, err)
	}
	closedIn := faultStop(work, CauseBudgetStop)
	closed, err := FileStop(ctx, r, closedIn)
	if err != nil || closed.Result != StopFiled {
		t.Fatalf("file closed: %+v %v", closed, err)
	}
	if err := CloseRequest(ctx, r, closed.Request, "answered", "the triager answered"); err != nil {
		t.Fatal(err)
	}
	// A request of the same cause that ALSO blocks another bead is still found.
	if out, err := r.Run(ctx, "dep", "add", other, open.Request); err != nil {
		t.Fatalf("dep add other: %v\n%s", err, out)
	}

	// The raw listing returns open and closed blockers with type and status.
	raw, err := r.Run(ctx, "dep", "list", work, "--json")
	if err != nil {
		t.Fatalf("dep list: %v\n%s", err, raw)
	}
	var rows []blockerRow
	if err := json.Unmarshal(unwrapData([]byte(raw)), &rows); err != nil {
		t.Fatalf("decode listing: %v\n%s", err, raw)
	}
	byID := map[string]blockerRow{}
	for _, row := range rows {
		byID[row.ID] = row
	}
	if got := byID[open.Request]; got.Type != RequestType || got.Status == "closed" || got.Status == "" {
		t.Errorf("open request row = %+v", got)
	}
	if got := byID[closed.Request]; got.Type != RequestType || got.Status != "closed" {
		t.Errorf("closed request row = %+v", got)
	}
	if got := byID[plainBlocker]; got.Type == RequestType || got.Type == "" {
		t.Errorf("ordinary blocker row = %+v", got)
	}
	// Where stop_cause and resolution are read from: record it, and require that
	// StopRequests gets both right whichever source it used.
	t.Logf("the blocker listing carries metadata for the request rows: open=%t closed=%t",
		len(byID[open.Request].Metadata) > 0, len(byID[closed.Request].Metadata) > 0)

	h, err := StopRequests(ctx, r, work, CauseSessionDied)
	if err != nil {
		t.Fatal(err)
	}
	if h.Open == nil || h.Open.ID != open.Request || h.Counted != nil {
		t.Errorf("session-died history = %+v", h)
	}
	h, err = StopRequests(ctx, r, work, CauseBudgetStop)
	if err != nil {
		t.Fatal(err)
	}
	if h.Open != nil || h.Counted == nil || h.Counted.ID != closed.Request || h.Counted.Resolution != "answered" || h.Counted.StopCause != "budget-stop" {
		t.Errorf("budget-stop history = %+v counted=%+v", h, h.Counted)
	}
	if h, err = StopRequests(ctx, r, work, CausePoolEviction); err != nil || h.Open != nil || h.Counted != nil {
		t.Errorf("another cause must be ignored: %+v %v", h, err)
	}
	// The other bead sees the shared request too (the edge is the only link).
	if h, err = StopRequests(ctx, r, other, CauseSessionDied); err != nil || h.Open == nil || h.Open.ID != open.Request {
		t.Errorf("a request that blocks two beads must be found from each: %+v %v", h, err)
	}
}

func TestSupportRequest_RealBD_LabelsAreRungAndConfigured(t *testing.T) {
	ctx, r := bdRepoWithRequestType(t)
	for _, c := range []struct {
		cause StopCause
		want  []string
	}{
		{CauseSessionDied, []string{"escalated", "example-label"}},
		{CauseSplitFailed, []string{"attention", "example-label", "human"}},
	} {
		t.Run(string(c.cause), func(t *testing.T) {
			work := newWorkBead(ctx, t, r, "Work "+string(c.cause), "repo:alpha", "copy-me", "worker-ready", "budget-stop:old")
			in := faultStop(work, c.cause)
			out, err := FileStop(ctx, r, in)
			if err != nil || out.Result != StopFiled {
				t.Fatalf("file: %+v %v", out, err)
			}
			req := mustShow(ctx, t, r, out.Request)
			if got := sortedLabels(req); !slices.Equal(got, c.want) {
				t.Errorf("request labels = %v, want exactly %v (nothing copied from the work bead)", got, c.want)
			}
			// The work bead keeps its own labels and gains none.
			w := mustShow(ctx, t, r, work)
			if got := sortedLabels(w); !slices.Equal(got, []string{"budget-stop:old", "copy-me", "repo:alpha", "worker-ready"}) {
				t.Errorf("work bead labels changed: %v", got)
			}
		})
	}
}

func TestSupportRequest_RealBD_RepeatIgnoresWithdrawn(t *testing.T) {
	ctx, r := bdRepoWithRequestType(t)
	work := newWorkBead(ctx, t, r, "Do the thing")

	// 1. First stop files on the starting rung.
	first, err := FileStop(ctx, r, faultStop(work, CauseSessionDied))
	if err != nil || first.Result != StopFiled || first.Repeat || first.Rung != RungEscalated {
		t.Fatalf("first: %+v %v", first, err)
	}
	// 2. An open same-cause request is reused: no second bead, record as a comment.
	again, err := FileStop(ctx, r, faultStop(work, CauseSessionDied))
	if err != nil || again.Result != StopReused || again.Request != first.Request || !again.Reused || again.Repeat {
		t.Fatalf("reuse: %+v %v", again, err)
	}
	// 3. A withdrawn one is ignored: the next stop files fresh on the starting rung.
	if err := WithdrawRequest(ctx, r, first.Request); err != nil {
		t.Fatal(err)
	}
	if st := mustShow(ctx, t, r, first.Request); st.Status != "closed" || st.MetaString(MetaResolution) != ResolutionWithdrawn {
		t.Fatalf("withdraw: status %q resolution %q", st.Status, st.MetaString(MetaResolution))
	}
	second, err := FileStop(ctx, r, faultStop(work, CauseSessionDied))
	if err != nil || second.Result != StopFiled || second.Repeat || second.Rung != RungEscalated || second.Request == first.Request {
		t.Fatalf("after a withdrawn request: %+v %v", second, err)
	}
	// 4. A request of another cause does not count.
	otherCause, err := FileStop(ctx, r, faultStop(work, CausePoolEviction))
	if err != nil || otherCause.Repeat || otherCause.Request == second.Request {
		t.Fatalf("another cause: %+v %v", otherCause, err)
	}
	// 5. A closed, answered one counts: the next stop is a repeat on the operator
	// rung and its body recounts the earlier ask and response.
	if err := CloseRequest(ctx, r, second.Request, "answered", "restart it with the narrower scope"); err != nil {
		t.Fatal(err)
	}
	third, err := FileStop(ctx, r, faultStop(work, CauseSessionDied))
	if err != nil || third.Result != StopFiled || !third.Repeat || third.Rung != RungHuman {
		t.Fatalf("repeat after an answer: %+v %v", third, err)
	}
	req := mustShow(ctx, t, r, third.Request)
	if got := sortedLabels(req); !slices.Equal(got, []string{"attention", "example-label", "human"}) {
		t.Errorf("repeat labels = %v", got)
	}
	for _, want := range []string{second.Request, "died; check its work", "restart it with the narrower scope"} {
		if !strings.Contains(req.Description, want) {
			t.Errorf("the repeat body must recount the earlier ask and response (missing %q):\n%s", want, req.Description)
		}
	}
	// 6. A declined one counts like any other response (a fresh bead, so the
	// earlier answered request does not share the listing).
	work = newWorkBead(ctx, t, r, "Do the other thing")
	declined, err := FileStop(ctx, r, faultStop(work, CauseSessionDied))
	if err != nil || declined.Result != StopFiled {
		t.Fatalf("declined: %+v %v", declined, err)
	}
	if err := CloseRequest(ctx, r, declined.Request, "declined", "not worth doing"); err != nil {
		t.Fatal(err)
	}
	fourth, err := FileStop(ctx, r, faultStop(work, CauseSessionDied))
	if err != nil || fourth.Result != StopFiled || !fourth.Repeat || fourth.Rung != RungHuman {
		t.Fatalf("repeat after a refusal: %+v %v", fourth, err)
	}
	if !strings.Contains(mustShow(ctx, t, r, fourth.Request).Description, "not worth doing") {
		t.Errorf("the body must recount the refusal")
	}
}

func TestSupportRequest_RealBD_HandUpRungs(t *testing.T) {
	ctx, r := bdRepoWithRequestType(t)
	count := func() int {
		got, err := List(ctx, r, "--all", "--limit", "0")
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		return len(got)
	}
	newRequest := func(title string, labels ...string) string {
		args := []string{"create", "--type", RequestType, "--title", title, "--description", "x", "--silent"}
		for _, l := range labels {
			args = append(args, "-l", l)
		}
		out, err := r.Run(ctx, args...)
		if err != nil {
			t.Fatalf("create request: %v\n%s", err, out)
		}
		return strings.TrimSpace(out)
	}
	handUp := func(id string) StopOutcome {
		t.Helper()
		out, err := FileStop(ctx, r, StopInput{
			Role: "drain", Bead: id, Session: "sess-1", Cause: CauseSessionDied, Record: "hand-up record",
			Content: faultStop(id, CauseSessionDied).Content,
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	t.Run("unlabeled gets escalated and its claim released", func(t *testing.T) {
		id := newRequest("req unlabeled")
		claim(ctx, t, r, id)
		before := count()
		out := handUp(id)
		if out.Result != StopHandedUp || out.Rung != RungEscalated || !out.Labeled || out.Request != id {
			t.Fatalf("outcome = %+v", out)
		}
		got := mustShow(ctx, t, r, id)
		if !got.HasLabel(LabelEscalated) || got.HasLabel(LabelHuman) || got.Status != "open" || got.Assignee != "" {
			t.Errorf("after hand-up: labels=%v status=%q assignee=%q", got.Labels, got.Status, got.Assignee)
		}
		if after := count(); after != before {
			t.Errorf("a hand-up must create no bead: %d -> %d", before, after)
		}
	})
	t.Run("escalated goes to the operator rung", func(t *testing.T) {
		id := newRequest("req escalated", LabelEscalated)
		out := handUp(id)
		if out.Result != StopHandedUp || out.Rung != RungHuman || !out.Labeled {
			t.Fatalf("outcome = %+v", out)
		}
		got := mustShow(ctx, t, r, id)
		if got.HasLabel(LabelEscalated) || !got.HasLabel(LabelHuman) || !got.HasLabel(LabelAttention) {
			t.Errorf("after hand-up: labels=%v", got.Labels)
		}
	})
	t.Run("human changes no label", func(t *testing.T) {
		id := newRequest("req human", LabelHuman, LabelAttention)
		out := handUp(id)
		if out.Result != StopHandedUp || out.Rung != RungHuman || out.Labeled {
			t.Fatalf("outcome = %+v", out)
		}
		if got := sortedLabels(mustShow(ctx, t, r, id)); !slices.Equal(got, []string{"attention", "human"}) {
			t.Errorf("labels = %v", got)
		}
	})
}

// A tracker that does not register the type: the primitive runs the case's
// label write and files nothing.
func TestSupportRequest_RealBD_DegradedTypeUnregistered(t *testing.T) {
	ctx, r := bdRepo(t)
	r.Actor = "worker-actor"
	work := newWorkBead(ctx, t, r, "Do the thing", "repo:alpha")
	claim(ctx, t, r, work)

	if types, err := RegisteredTypes(ctx, r); err != nil || slices.Contains(types, RequestType) {
		t.Fatalf("precondition: the type must not be registered; types=%v err=%v", types, err)
	}
	log := &fakeLog{}
	in := faultStop(work, CauseSessionDied)
	in.Log = log
	in.LabelWrite = func(ctx context.Context) error {
		_, err := r.Run(ctx, "update", work, "--add-label", LabelHuman, "--status=open", "--assignee=",
			"--if-assignee", "worker-actor", "--if-status", "in_progress")
		return err
	}
	claimStepRan := false
	in.ClaimStep = func(context.Context, Verified) error { claimStepRan = true; return nil }
	out, err := FileStop(ctx, r, in)
	if err != nil {
		t.Fatal(err)
	}
	if out.Result != StopDegraded || out.Reason != DegradedTypeUnregistered || !out.Labeled || out.LabelErr != nil || claimStepRan {
		t.Fatalf("outcome = %+v claimStepRan=%t", out, claimStepRan)
	}
	w := mustShow(ctx, t, r, work)
	if !w.HasLabel(LabelHuman) || w.Status != "open" || w.Assignee != "" || w.HasOpenBlocker() {
		t.Errorf("label end state: labels=%v status=%q assignee=%q blockers=%v", w.Labels, w.Status, w.Assignee, w.Dependencies)
	}
	all, err := List(ctx, r, "--all", "--limit", "0")
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range all {
		if i.Type == RequestType {
			t.Errorf("degraded mode must file no request; found %s", i.ID)
		}
	}
	if !slices.Equal(log.kinds(), []string{EventDegraded}) || log.recs[0].F["reason"] != "type-unregistered" {
		t.Errorf("records = %v", log.recs)
	}
}

// What the real bd reports for an in_progress bead that gains an open blocker
// (case 3: the wait bound keeps the claim).
func TestSupportRequest_RealBD_ClaimedBeadGainsBlocker(t *testing.T) {
	ctx, r := bdRepoWithRequestType(t)
	work := newWorkBead(ctx, t, r, "Do the thing")
	claim(ctx, t, r, work)

	in := faultStop(work, CauseSessionTimeout)
	in.KeepClaim = true
	out, err := FileStop(ctx, r, in) // no claim step: the claim is kept
	if err != nil || out.Result != StopFiled {
		t.Fatalf("file: %+v %v", out, err)
	}
	w := mustShow(ctx, t, r, work)
	if w.Status != "in_progress" || w.Assignee != "worker-actor" {
		t.Errorf("a wait-bound stop keeps the claim: status=%q assignee=%q", w.Status, w.Assignee)
	}
	if !w.HasOpenBlocker() || !hasOpenEdge(w, out.Request) {
		t.Errorf("the claimed bead must report the open blocker: %+v", w.Dependencies)
	}
	// Both a claimed and a blocked bead stay out of the ready queue; releasing
	// the claim keeps it blocked until the request closes.
	if ids := readyIDs(ctx, t, r); slices.Contains(ids, work) {
		t.Errorf("claimed and blocked bead is ready: %v", ids)
	}
	if err := UnclaimObserved(ctx, r, w); err != nil {
		t.Fatalf("guarded release: %v", err)
	}
	w = mustShow(ctx, t, r, work)
	if w.Status != "open" || w.Assignee != "" || !w.HasOpenBlocker() {
		t.Errorf("after the release: status=%q assignee=%q blocker=%t", w.Status, w.Assignee, w.HasOpenBlocker())
	}
	if ids := readyIDs(ctx, t, r); slices.Contains(ids, work) {
		t.Errorf("a released but blocked bead must stay out of ready: %v", ids)
	}
}

// sections splits a request body on its "## " headings.
func sections(body string) map[string]string {
	out := map[string]string{}
	var name string
	var buf []string
	flush := func() {
		if name != "" {
			out[name] = strings.TrimSpace(strings.Join(buf, "\n"))
		}
	}
	for _, line := range strings.Split(body, "\n") {
		if h, ok := strings.CutPrefix(line, "## "); ok {
			flush()
			name, buf = strings.TrimSpace(h), nil
			continue
		}
		buf = append(buf, line)
	}
	flush()
	return out
}

// The Go renderer reproduces the support-request helper's layout: the same
// structured input filed through the helper and through FileStop yields the same
// type, body, kind and edge.
func TestSupportRequest_RealBD_HelperEquivalence(t *testing.T) {
	helper, err := exec.LookPath("support-request")
	if err != nil {
		t.Skip("support-request helper not on PATH")
	}
	ctx, r := bdRepoWithRequestType(t)
	a := newWorkBead(ctx, t, r, "Bead A")
	b := newWorkBead(ctx, t, r, "Bead A")

	in := faultStop(a, CauseSessionDied)
	out, err := FileStop(ctx, r, in)
	if err != nil || out.Result != StopFiled {
		t.Fatalf("file: %+v %v", out, err)
	}
	goReq := mustShow(ctx, t, r, out.Request)
	secs := sections(goReq.Description)

	// Feed the helper the same parts, as files (free text never on a flag).
	dir := t.TempDir()
	write := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	// The Go body's Context section ends with what the helper adds itself, so the
	// helper is given the part the Go code wrote before the reference.
	args := []string{
		"--actor", "worker-actor", "--bd-dir", r.Dir, "file", "--blocks", b, "--kind", "fault", "--rung", "escalated",
		"--title-file", write("title", goReq.Title),
		"--ask-file", write("ask", secs["Ask"]),
		"--evidence-file", write("evidence", secs["Evidence"]),
		"--preserved-file", write("preserved", secs["Work preserved at"]),
		"--context-file", write("context", secs["Context"]),
		"--label", "example-label",
		"--meta", "filed_by=" + FiledByHandler, "--meta", "stop_cause=session-died", "--meta", "stop_session=sess-1",
	}
	cmd := exec.CommandContext(ctx, helper, args...)
	cmd.Env = append(os.Environ(), "BEADS_DOLT_AUTO_START=0")
	cmd.Dir = r.Dir
	raw, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("helper file: %v\n%s", err, raw)
	}
	first := strings.SplitN(string(raw), "\n", 2)[0]
	if !strings.HasPrefix(first, "outcome=") {
		t.Fatalf("helper first line = %q, want outcome=...", first)
	}
	// The helper's request is the open blocker of b.
	bw := mustShow(ctx, t, r, b)
	var helperID string
	for _, d := range bw.Dependencies {
		if d.DependencyType == blocksType && d.Status != "closed" {
			helperID = d.ID
		}
	}
	if helperID == "" {
		t.Fatalf("the helper filed no request blocking %s:\n%s", b, raw)
	}
	helperReq := mustShow(ctx, t, r, helperID)

	if helperReq.Type != goReq.Type || goReq.Type != RequestType {
		t.Errorf("types: helper %q, go %q", helperReq.Type, goReq.Type)
	}
	if helperReq.MetaString(MetaKind) != goReq.MetaString(MetaKind) || goReq.MetaString(MetaKind) != "fault" {
		t.Errorf("kind: helper %q, go %q", helperReq.MetaString(MetaKind), goReq.MetaString(MetaKind))
	}
	for _, k := range []string{MetaFiledBy, MetaStopCause, MetaStopSession} {
		if helperReq.MetaString(k) != goReq.MetaString(k) {
			t.Errorf("the helper must accept %s: helper %q, go %q", k, helperReq.MetaString(k), goReq.MetaString(k))
		}
	}
	// The body: the same sections in the same order with the same text; the
	// Reference line names each request's own work bead.
	norm := func(body string) string {
		return strings.ReplaceAll(strings.ReplaceAll(body, a, "<BEAD>"), b, "<BEAD>")
	}
	if g, h := norm(goReq.Description), norm(helperReq.Description); g != h {
		t.Errorf("body layout differs.\n--- go ---\n%s\n--- helper ---\n%s", g, h)
	}
	// The edge: each request blocks exactly its bead, with the same dependency shape.
	aw := mustShow(ctx, t, r, a)
	if len(aw.Dependencies) != 1 || len(bw.Dependencies) != 1 ||
		aw.Dependencies[0].DependencyType != bw.Dependencies[0].DependencyType ||
		aw.Dependencies[0].Status != bw.Dependencies[0].Status {
		t.Errorf("edges differ: go %+v helper %+v", aw.Dependencies, bw.Dependencies)
	}
	if got, want := sortedLabels(helperReq), sortedLabels(goReq); !slices.Equal(got, want) {
		t.Errorf("labels: helper %v, go %v", got, want)
	}
}
