package watchdog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/phillipgreenii/pg-router/internal/handlers/beads"
	"github.com/phillipgreenii/pg-router/internal/handlers/eventlog"
)

// reqIssue is one bead of the stateful fake bd the support-request filing path
// needs.
type reqIssue struct {
	ID       string             `json:"id"`
	Title    string             `json:"title"`
	Status   string             `json:"status"`
	Type     string             `json:"issue_type"`
	Assignee string             `json:"assignee"`
	Priority int                `json:"priority"`
	Labels   []string           `json:"labels"`
	Metadata map[string]any     `json:"metadata,omitempty"`
	Deps     []beads.Dependency `json:"dependencies"`
	Comments []string           `json:"-"`
}

type reqBD struct {
	calls  []string
	issues map[string]*reqIssue
	types  string
	next   int
	failOn string
}

func newReqBD(work reqIssue) *reqBD {
	b := &reqBD{issues: map[string]*reqIssue{}, types: "support-request", next: 100}
	if work.Status == "" {
		work.Status = "in_progress"
	}
	if work.Assignee == "" && work.Status == "in_progress" {
		work.Assignee = "worker"
	}
	b.issues[work.ID] = &work
	return b
}

func (b *reqBD) idx(sub string) int {
	for i, c := range b.calls {
		if strings.Contains(c, sub) {
			return i
		}
	}
	return -1
}

func (b *reqBD) count(sub string) int {
	n := 0
	for _, c := range b.calls {
		if strings.Contains(c, sub) {
			n++
		}
	}
	return n
}

func argVal(args []string, flag string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			return args[i+1]
		}
	}
	return ""
}

func (b *reqBD) Run(_ context.Context, args ...string) (string, error) {
	j := strings.Join(args, " ")
	b.calls = append(b.calls, j)
	if b.failOn != "" && strings.Contains(j, b.failOn) {
		return "", errors.New("bd down")
	}
	switch args[0] {
	case "config":
		return b.types, nil
	case "show":
		i, ok := b.issues[args[1]]
		if !ok {
			return "", errors.New("not found")
		}
		c := *i
		c.Deps = nil
		for _, d := range i.Deps {
			d.Status = b.issues[d.ID].Status
			c.Deps = append(c.Deps, d)
		}
		raw, _ := json.Marshal(map[string]any{"data": []*reqIssue{&c}})
		return string(raw), nil
	case "dep":
		if args[1] == "list" {
			var rows []map[string]any
			for _, d := range b.issues[args[2]].Deps {
				t := b.issues[d.ID]
				rows = append(rows, map[string]any{"id": d.ID, "issue_type": t.Type, "status": t.Status, "dependency_type": d.DependencyType, "metadata": t.Metadata})
			}
			raw, _ := json.Marshal(map[string]any{"data": rows})
			return string(raw), nil
		}
		b.issues[args[2]].Deps = append(b.issues[args[2]].Deps, beads.Dependency{ID: args[3], DependencyType: "blocks"})
	case "create":
		b.next++
		id := fmt.Sprintf("req-%d", b.next)
		meta := map[string]any{}
		_ = json.Unmarshal([]byte(argVal(args, "--metadata")), &meta)
		var labels []string
		if l := argVal(args, "--labels"); l != "" {
			labels = strings.Split(l, ",")
		}
		var prio int
		_, _ = fmt.Sscan(argVal(args, "--priority"), &prio)
		b.issues[id] = &reqIssue{ID: id, Type: argVal(args, "--type"), Title: argVal(args, "--title"), Status: "open", Priority: prio, Labels: labels, Metadata: meta}
		if t, ok := strings.CutPrefix(argVal(args, "--deps"), "blocks:"); ok {
			b.issues[t].Deps = append(b.issues[t].Deps, beads.Dependency{ID: id, DependencyType: "blocks"})
		}
		return id + "\n", nil
	case "update":
		i := b.issues[args[1]]
		if slices.Contains(args, "--if-assignee") && (i.Assignee != argVal(args, "--if-assignee") || i.Status != argVal(args, "--if-status")) {
			return "", &beads.ExitError{Code: 13, Stderr: "stale"}
		}
		for k := 2; k < len(args); k++ {
			switch a := args[k]; {
			case a == "--add-label":
				i.Labels = append(i.Labels, args[k+1])
			case a == "--remove-label":
				i.Labels = slices.DeleteFunc(i.Labels, func(l string) bool { return l == args[k+1] })
			case strings.HasPrefix(a, "--status="):
				i.Status = strings.TrimPrefix(a, "--status=")
			case a == "--assignee=":
				i.Assignee = ""
			}
		}
	case "comment":
		i := b.issues[args[1]]
		i.Comments = append(i.Comments, args[2])
	}
	return "", nil
}

func (b *reqBD) has(id, label string) bool { return slices.Contains(b.issues[id].Labels, label) }

func (b *reqBD) onlyRequest(t *testing.T) *reqIssue {
	t.Helper()
	var got *reqIssue
	for id, i := range b.issues {
		if strings.HasPrefix(id, "req-") {
			if got != nil {
				t.Fatalf("more than one request created: %v", b.calls)
			}
			got = i
		}
	}
	return got
}

func filingWD(bd *reqBD, role string, threshold int) (*Watchdog, string) {
	wd := newEscWD(&stopBD{}, role, threshold)
	wd.BD = bd
	wd.FileRequests = true
	wd.RequestLabels = []string{"example-repo"}
	wd.RepoRoot = "/nonexistent-repo-root"
	path := ""
	return wd, path
}

func withLog(t *testing.T, wd *Watchdog) func() []map[string]any {
	t.Helper()
	logPath := t.TempDir() + "/events.jsonl"
	lw, err := eventlog.New(logPath)
	if err != nil {
		t.Fatal(err)
	}
	wd.Log = lw
	return func() []map[string]any {
		_ = lw.Close()
		raw, _ := os.ReadFile(logPath)
		var recs []map[string]any
		for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			var r map[string]any
			if json.Unmarshal([]byte(line), &r) == nil {
				recs = append(recs, r)
			}
		}
		return recs
	}
}

func recOf(recs []map[string]any, kind string) map[string]any {
	for _, r := range recs {
		if r["kind"] == kind {
			if f, ok := r["fields"].(map[string]any); ok {
				return f
			}
			return r
		}
	}
	return nil
}

func workBead(labels ...string) reqIssue {
	return reqIssue{ID: "zr-1", Title: "the work", Priority: 2, Labels: labels}
}

func hasComment(i *reqIssue, prefix string) bool {
	return slices.ContainsFunc(i.Comments, func(c string) bool { return strings.HasPrefix(c, prefix) })
}

// The threshold on an unlabeled work bead files ONE request that blocks it, and
// only after the read-back releases the claim; the bead gets none of escalated,
// human or attention and none of the comments the filing stop used to write.
func TestTerminal_filing_thresholdFilesARequestAndReleasesAfterReadBack(t *testing.T) {
	bd := newReqBD(workBead("budget-stop:s0"))
	wd, _ := filingWD(bd, "worker", 2)
	recs := withLog(t, wd)
	wd.terminal(context.Background(), "s", "zr-1", stopBE("worker"))

	req := bd.onlyRequest(t)
	if req == nil || req.Type != beads.RequestType || req.Metadata["stop_cause"] != "budget-stop" || req.Metadata["kind"] != "fault" {
		t.Fatalf("request = %+v; calls=%v", req, bd.calls)
	}
	if !slices.Equal(req.Labels, []string{"escalated", "example-repo"}) {
		t.Errorf("request labels = %v, want the rung's plus the role's request_labels", req.Labels)
	}
	if bd.count("create ") != 1 || !strings.Contains(bd.calls[bd.idx("create ")], "--deps blocks:zr-1") {
		t.Errorf("want ONE create carrying the blocks edge; calls=%v", bd.calls)
	}
	release, readBack := bd.idx("update zr-1 --status=open --assignee="), bd.idx("show req-101")
	if release < 0 || readBack < 0 || release < readBack {
		t.Errorf("the release must follow the read-back of the request; calls=%v", bd.calls)
	}
	w := bd.issues["zr-1"]
	if w.Status != "open" || w.Assignee != "" {
		t.Errorf("work bead must be open and unassigned: %+v", w)
	}
	for _, l := range []string{"escalated", "human", "attention"} {
		if bd.has("zr-1", l) {
			t.Errorf("work bead must not carry %s: %v", l, w.Labels)
		}
	}
	if !bd.has("zr-1", "budget-stop:s") {
		t.Errorf("the budget-stop label is still written: %v", w.Labels)
	}
	if len(w.Comments) != 0 {
		t.Errorf("the filing stop writes none of its comments on the bead: %v", w.Comments)
	}
	rs := recs()
	if f := recOf(rs, "budget_escalation"); f == nil || f["support_request"] != "req-101" || f["rung"] != "escalated" {
		t.Errorf("budget_escalation = %v", f)
	}
	if hs := recOf(rs, "hard_stop"); hs == nil || hs["escalation"] != "escalated" {
		t.Errorf("hard_stop = %v", hs)
	}
}

// Earlier stops below the threshold keep today's comments and file nothing.
func TestTerminal_filing_earlierStopWritesTheCommentsAndFilesNothing(t *testing.T) {
	bd := newReqBD(workBead())
	wd, _ := filingWD(bd, "worker", 3)
	wd.terminal(context.Background(), "s", "zr-1", stopBE("worker"))
	w := bd.issues["zr-1"]
	if bd.count("create ") != 0 {
		t.Errorf("nothing is filed below the threshold; calls=%v", bd.calls)
	}
	if !hasComment(w, "interrupted — budget") || !hasComment(w, "budget stop 1 of 3 (session s)") {
		t.Errorf("earlier stop keeps its comments: %v", w.Comments)
	}
	if !bd.has("zr-1", "budget-stop:s") || w.Status != "open" {
		t.Errorf("label and release as today: %+v", w)
	}
}

// A triage role's stop on a bead carrying needs-split-review is the budget-stop
// cause on the operator rung; needs-split-review is removed LAST.
func TestTerminal_filing_triageRoleStartsOnOperatorRungAndRemovesNeedsSplitReviewLast(t *testing.T) {
	bd := newReqBD(workBead("needs-split-review"))
	wd, _ := filingWD(bd, "split-triage", 1)
	recs := withLog(t, wd)
	wd.terminal(context.Background(), "s", "zr-1", stopBE("split-triage"))

	req := bd.onlyRequest(t)
	if req == nil || !slices.Equal(req.Labels, []string{"human", "attention", "example-repo"}) {
		t.Fatalf("request = %+v; calls=%v", req, bd.calls)
	}
	release, remove := bd.idx("update zr-1 --status=open --assignee="), bd.idx("update zr-1 --remove-label needs-split-review")
	if release < 0 || remove < 0 || remove < release {
		t.Errorf("needs-split-review must be removed after the release; calls=%v", bd.calls)
	}
	if bd.has("zr-1", "needs-split-review") || bd.has("zr-1", "human") {
		t.Errorf("work bead labels = %v", bd.issues["zr-1"].Labels)
	}
	if f := recOf(recs(), "budget_escalation"); f == nil || f["rung"] != "human" {
		t.Errorf("budget_escalation = %v", f)
	}
}

// A stop on a dispatched support-request hands it up one rung and files nothing.
func TestTerminal_filing_dispatchedRequestIsHandedUp(t *testing.T) {
	bd := newReqBD(reqIssue{ID: "zr-1", Type: beads.RequestType, Title: "an ask", Priority: 1})
	wd, _ := filingWD(bd, "worker", 1)
	recs := withLog(t, wd)
	wd.terminal(context.Background(), "s", "zr-1", stopBE("worker"))
	if bd.count("create ") != 0 {
		t.Errorf("a request is never filed against a request; calls=%v", bd.calls)
	}
	r := bd.issues["zr-1"]
	if !bd.has("zr-1", "escalated") || r.Status != "open" || r.Assignee != "" {
		t.Errorf("hand-up adds escalated and releases the claim: %+v", r)
	}
	if !hasComment(r, "interrupted — budget; budget stop 1 of 1") || len(r.Comments) != 1 {
		t.Errorf("the stop record is ONE comment on the request: %v", r.Comments)
	}
	rs := recs()
	if recOf(rs, "support_request_filed") != nil {
		t.Errorf("a hand-up writes no support_request_filed record")
	}
	if f := recOf(rs, "budget_escalation"); f == nil || f["rung"] != "escalated" || f["support_request"] != nil {
		t.Errorf("budget_escalation = %v", f)
	}
}

// A triage role's stop on a work bead that carries escalated: today's write,
// nothing filed, one labeled-work-bead record.
func TestTerminal_filing_labeledWorkBeadGetsTodaysWrite(t *testing.T) {
	bd := newReqBD(workBead("escalated", "needs-split-review"))
	wd, _ := filingWD(bd, "split-triage", 1)
	recs := withLog(t, wd)
	wd.terminal(context.Background(), "s", "zr-1", stopBE("split-triage"))
	if bd.count("create ") != 0 {
		t.Errorf("nothing is filed; calls=%v", bd.calls)
	}
	w := bd.issues["zr-1"]
	if !bd.has("zr-1", "human") || !bd.has("zr-1", "attention") || bd.has("zr-1", "escalated") || bd.has("zr-1", "needs-split-review") {
		t.Errorf("today's hand-to-human write: %v", w.Labels)
	}
	if !hasComment(w, "interrupted — budget") || !hasComment(w, "budget stop 1 of 1") || !hasComment(w, "budget stops reached threshold") {
		t.Errorf("today's comments are written: %v", w.Comments)
	}
	if w.Status != "open" {
		t.Errorf("claim released as today: %+v", w)
	}
	rs := recs()
	if f := recOf(rs, "support_request_skipped"); f == nil || f["reason"] != "labeled-work-bead" || f["cause"] != "budget-stop" {
		t.Errorf("skipped record = %v", f)
	}
}

// A tracker without the type, or a failing create, takes degraded mode: today's
// labels and comments, one degraded record with the reason.
func TestTerminal_filing_degradedModes(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		setup        func(*reqBD)
	}{
		{"type unregistered", "type-unregistered", func(b *reqBD) { b.types = "merge-request" }},
		{"create fails", "file-failed", func(b *reqBD) { b.failOn = "create " }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bd := newReqBD(workBead())
			tc.setup(bd)
			wd, _ := filingWD(bd, "worker", 1)
			recs := withLog(t, wd)
			wd.terminal(context.Background(), "s", "zr-1", stopBE("worker"))
			w := bd.issues["zr-1"]
			if !bd.has("zr-1", "escalated") || !hasComment(w, "interrupted — budget") || !hasComment(w, "budget stops reached threshold") {
				t.Errorf("degraded mode writes today's labels and comments: %v %v", w.Labels, w.Comments)
			}
			if w.Status != "open" {
				t.Errorf("claim released as today: %+v", w)
			}
			rs := recs()
			if f := recOf(rs, "support_request_degraded"); f == nil || f["reason"] != tc.reason {
				t.Errorf("degraded record = %v", f)
			}
			if f := recOf(rs, "budget_escalation"); f == nil || f["support_request"] != nil || f["rung"] != "escalated" {
				t.Errorf("budget_escalation = %v", f)
			}
		})
	}
}

// A role whose on_failure is not support-request keeps today's labels.
func TestTerminal_filing_offKeepsTodaysLabels(t *testing.T) {
	bd := newReqBD(workBead())
	wd, _ := filingWD(bd, "worker", 1)
	wd.FileRequests = false
	wd.terminal(context.Background(), "s", "zr-1", stopBE("worker"))
	if bd.count("create ") != 0 || !bd.has("zr-1", "escalated") {
		t.Errorf("today's escalated label is expected; calls=%v", bd.calls)
	}
}

// A bead closed before the stop gets no write and no release.
func TestTerminal_filing_closedBeadGetsNoWrite(t *testing.T) {
	bd := newReqBD(reqIssue{ID: "zr-1", Status: "closed", Priority: 2})
	wd, _ := filingWD(bd, "worker", 1)
	wd.terminal(context.Background(), "s", "zr-1", stopBE("worker"))
	if bd.count("create ") != 0 || bd.idx("--status=open") >= 0 || len(bd.issues["zr-1"].Comments) != 0 {
		t.Errorf("closed bead: no create, no release, no comment; calls=%v", bd.calls)
	}
}
