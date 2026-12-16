package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// listable sets up bead x-1 blocked by four requests and one task:
// r-open (open, escalated), r-ans (closed, answered, filed by conversion),
// r-wd (closed, withdrawn) and r-bare (closed, no resolution), plus t-1.
func listable(t *testing.T) *fakeBD {
	b := newFakeBD(t)
	b.addIssue("x-1", "task", "open", 2)
	o := b.addIssue("r-open", "support-request", "open", 2)
	o.Labels = []string{"escalated"}
	o.Metadata["kind"], o.Metadata["filed_by"] = "question", "agent"
	a := b.addIssue("r-ans", "support-request", "closed", 2)
	a.Metadata["kind"], a.Metadata["resolution"], a.Metadata["responder"] = "action", "answered", "operator"
	a.Metadata["filed_by"] = "conversion"
	a.CloseReason, a.Description, a.Labels = "do it", "## Ask\nplease", []string{"human"}
	w := b.addIssue("r-wd", "support-request", "closed", 2)
	w.Metadata["kind"], w.Metadata["resolution"] = "fault", "withdrawn"
	bare := b.addIssue("r-bare", "support-request", "closed", 2)
	bare.Metadata["kind"] = "question"
	b.addIssue("t-1", "task", "closed", 2)
	b.blockers["x-1"] = []string{"r-open", "r-ans", "r-wd", "r-bare", "t-1"}
	return b
}

func ids(r cliResult) []string {
	var out []string
	for _, l := range strings.Split(strings.TrimSpace(r.stdout), "\n")[1:] {
		out = append(out, strings.TrimPrefix(strings.Fields(l)[0], "id="))
	}
	return out
}

func TestListReturnsEveryRequestOpenAndClosedWithItsLineForm(t *testing.T) {
	b := listable(t)
	r := runCLI(t, b, "", "list", "--bead", "x-1")
	if r.code != 0 || r.firstLine() != "outcome=ok count=4" {
		t.Fatalf("exit %d line %q (%s)", r.code, r.firstLine(), r.stderr)
	}
	if got := strings.Join(ids(r), ","); got != "r-open,r-ans,r-wd,r-bare" {
		t.Fatalf("ids %s", got)
	}
	lines := strings.Split(strings.TrimSpace(r.stdout), "\n")
	want := "id=r-open status=open kind=question resolution=- responder=- rung=escalated filed_by=agent title=\"t r-open\""
	if lines[1] != want {
		t.Fatalf("line %q, want %q", lines[1], want)
	}
	if !strings.Contains(lines[2], "resolution=answered responder=operator rung=human filed_by=conversion") {
		t.Fatalf("line %q", lines[2])
	}
	if !strings.Contains(lines[3], "resolution=withdrawn") {
		t.Fatalf("a withdrawn request is listed with its resolution: %q", lines[3])
	}
}

func TestListStatusAndFiledBySelect(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"open":         {[]string{"--status", "open"}, "r-open"},
		"closed":       {[]string{"--status", "closed"}, "r-ans,r-wd,r-bare"},
		"filed-by":     {[]string{"--filed-by", "conversion"}, "r-ans"},
		"filed-by mix": {[]string{"--filed-by", "conversion", "--status", "open"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			r := runCLI(t, listable(t), "", append([]string{"list", "--bead", "x-1"}, tc.args...)...)
			if r.code != 0 || strings.Join(ids(r), ",") != tc.want {
				t.Fatalf("exit %d ids %v want %s", r.code, ids(r), tc.want)
			}
		})
	}
}

func TestListJSONItemsCarryBodyAndResponse(t *testing.T) {
	r := runCLI(t, listable(t), "", "list", "--bead", "x-1", "--json", "--filed-by", "conversion")
	_, rest, _ := strings.Cut(r.stdout, "\n\n")
	var got struct {
		Count int `json:"count"`
		Items []map[string]string
	}
	if err := json.Unmarshal([]byte(rest), &got); err != nil {
		t.Fatalf("%v: %q", err, r.stdout)
	}
	if got.Count != 1 || len(got.Items) != 1 || got.Items[0]["body"] != "## Ask\nplease" || got.Items[0]["response"] != "do it" {
		t.Fatalf("%+v", got)
	}
	// The plain text lines never carry body or response.
	if p := runCLI(t, listable(t), "", "list", "--bead", "x-1"); strings.Contains(p.stdout, "body=") {
		t.Fatalf("text listing carries body: %q", p.stdout)
	}
}

func TestListWorksOnARequestAndReadsBothEnvelopes(t *testing.T) {
	b := listable(t)
	b.envelope = true
	b.addIssue("ctx-1", "support-request", "closed", 2)
	b.blockers["r-open"] = []string{"ctx-1"}
	r := runCLI(t, b, "", "list", "--bead", "r-open")
	if r.firstLine() != "outcome=ok count=1" || ids(r)[0] != "ctx-1" {
		t.Fatalf("line %q ids %v", r.firstLine(), ids(r))
	}
}

func TestListUsageNotFoundAndUnregistered(t *testing.T) {
	b := listable(t)
	for name, args := range map[string][]string{
		"no bead":    {"list"},
		"bad status": {"list", "--bead", "x-1", "--status", "nope"},
		"free text":  {"list", "--bead", "x-1", "--filed-by", "a b"},
	} {
		if r := runCLI(t, b, "", args...); r.code != 2 || !strings.HasPrefix(r.firstLine(), "outcome=usage") {
			t.Errorf("%s: exit %d line %q", name, r.code, r.firstLine())
		}
	}
	if len(b.calls) != 0 {
		t.Fatalf("a usage error made bd calls")
	}
	if r := runCLI(t, b, "", "list", "--bead", "nope-1"); r.code != 4 || r.firstLine() != "outcome=not-found id=nope-1" {
		t.Errorf("exit %d line %q", r.code, r.firstLine())
	}
	b.registered = false
	r := runCLI(t, b, "", "list", "--bead", "x-1")
	if r.code != 6 || !strings.HasPrefix(r.firstLine(), "outcome=unregistered") {
		t.Errorf("exit %d line %q", r.code, r.firstLine())
	}
}

func TestPendingListsOnlyClosedResponsesNotWithdrawnNotFolded(t *testing.T) {
	b := listable(t)
	r := runCLI(t, b, "", "pending", "--bead", "x-1")
	if r.firstLine() != "outcome=ok count=2" || strings.Join(ids(r), ",") != "r-ans,r-bare" {
		t.Fatalf("line %q ids %v", r.firstLine(), ids(r))
	}
	b.issues["x-1"].Metadata["folded_requests"] = `["r-ans"]`
	r = runCLI(t, b, "", "pending", "--bead", "x-1")
	if strings.Join(ids(r), ",") != "r-bare" {
		t.Fatalf("after fold: %v", ids(r))
	}
	// the stored form that is a JSON array rather than a string
	b.issues["x-1"].Metadata["folded_requests"] = []any{"r-ans", "r-bare"}
	if r = runCLI(t, b, "", "pending", "--bead", "x-1"); r.firstLine() != "outcome=ok count=0" {
		t.Fatalf("array form: %q", r.firstLine())
	}
}

func TestPendingForARequestWhoseContextRequestClosed(t *testing.T) {
	b := listable(t)
	b.addIssue("ctx-1", "support-request", "closed", 2).Metadata["resolution"] = "answered"
	b.addIssue("ctx-2", "support-request", "open", 2)
	b.blockers["r-open"] = []string{"ctx-1", "ctx-2"}
	r := runCLI(t, b, "", "pending", "--bead", "r-open")
	if r.firstLine() != "outcome=ok count=1" || ids(r)[0] != "ctx-1" {
		t.Fatalf("line %q ids %v", r.firstLine(), ids(r))
	}
}

func TestPendingJSONItemsCarryResponse(t *testing.T) {
	r := runCLI(t, listable(t), "", "pending", "--bead", "x-1", "--json")
	_, rest, _ := strings.Cut(r.stdout, "\n\n")
	var got struct{ Items []map[string]string }
	if err := json.Unmarshal([]byte(rest), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 2 || got.Items[0]["response"] != "do it" || got.Items[0]["body"] != "## Ask\nplease" {
		t.Fatalf("%+v", got.Items)
	}
}

func TestBlocksRunsTheUpListing(t *testing.T) {
	b := listable(t)
	b.addIssue("x-2", "bug", "in_progress", 2)
	b.blockers["x-2"] = []string{"r-open"}
	r := runCLI(t, b, "", "blocks", "--request", "r-open")
	if r.code != 0 || r.firstLine() != "outcome=ok count=2" {
		t.Fatalf("exit %d line %q (%s)", r.code, r.firstLine(), r.stderr)
	}
	lines := strings.Split(strings.TrimSpace(r.stdout), "\n")
	if lines[1] != "id=x-1 type=task status=open title=\"t x-1\"" || !strings.HasPrefix(lines[2], "id=x-2 type=bug status=in_progress") {
		t.Fatalf("lines %q", lines)
	}
	var up bool
	for _, c := range b.calls {
		up = up || (len(c.Args) > 1 && c.Args[0] == "dep" && strings.Contains(strings.Join(c.Args, " "), "--direction=up"))
	}
	if !up {
		t.Fatal("no bd dep list --direction=up call")
	}
	if r := runCLI(t, b, "", "blocks", "--request", "x-1"); r.code != 5 || r.firstLine() != "outcome=refused reason=not-a-request" {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
}

func TestOpenQueries(t *testing.T) {
	b := listable(t)
	b.addIssue("r-human", "support-request", "open", 2).Labels = []string{"escalated", "human"}
	b.addIssue("r-none", "support-request", "open", 2)
	b.addIssue("r-blocked", "support-request", "open", 2)
	b.blockers["r-blocked"] = []string{"r-none"}
	for name, tc := range map[string]struct {
		args []string
		want string
		cmd  string
	}{
		"all":       {nil, "r-blocked,r-human,r-none,r-open", "list"},
		"human":     {[]string{"--rung", "human"}, "r-human", "ready"},
		"escalated": {[]string{"--rung", "escalated"}, "r-open", "ready"},
		"none":      {[]string{"--rung", "none"}, "r-none", "ready"},
	} {
		t.Run(name, func(t *testing.T) {
			b.calls = nil
			r := runCLI(t, b, "", append([]string{"open"}, tc.args...)...)
			if r.code != 0 || strings.Join(ids(r), ",") != tc.want {
				t.Fatalf("exit %d ids %v, want %s (%s)", r.code, ids(r), tc.want, r.stderr)
			}
			last := b.calls[len(b.calls)-1].Args
			if last[0] != tc.cmd {
				t.Fatalf("query %v, want bd %s", last, tc.cmd)
			}
		})
	}
	if r := runCLI(t, b, "", "open", "--rung", "x"); r.code != 2 {
		t.Fatalf("bad rung: exit %d", r.code)
	}
}
