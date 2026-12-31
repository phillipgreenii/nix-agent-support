package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/x/cmdrun"
	"github.com/phillipgreenii/x/cmdruntest"
)

// fakeIssue is the stored form of a bead in the fake bd.
type fakeIssue struct {
	ID          string         `json:"id"`
	Type        string         `json:"issue_type"`
	Status      string         `json:"status"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	Assignee    string         `json:"assignee"`
	Priority    int            `json:"priority"`
	Labels      []string       `json:"labels"`
	Metadata    map[string]any `json:"metadata"`
	CloseReason string         `json:"close_reason"`
	DeferUntil  string         `json:"defer_until,omitempty"`
	CreatedAt   string         `json:"created_at,omitempty"`
	ClosedAt    string         `json:"closed_at,omitempty"`
}

// fakeBD stands in for the machine's bd: it keeps beads and blocks edges in
// memory and answers the verbs the helper uses, with switches for the failures
// the tests inject. It records every call.
type fakeBD struct {
	t          *testing.T
	registered bool
	envelope   bool // answer {"data": ...} instead of the bare form
	issues     map[string]*fakeIssue
	blockers   map[string][]string // blocked bead -> the ids it depends on
	nextID     int

	failCreate    bool
	failClose     map[string]bool
	extraLabel    string // a label the created request carries that was not asked for
	skipEdge      bool   // create does not write the blocks edge
	failUpdate    bool
	guardMismatch bool
	dropDefer     bool
	dropMeta      bool // update ignores --set-metadata (a read-back that disagrees)
	h2hMissing    bool // hand-to-human is not on PATH
	h2hNoHuman    bool // hand-to-human runs but does not leave the human label
	h2h           []cmdrun.Call
	bodies        []string // the --body-file text of each update, read when it ran
	clobberFold   int      // the next n writes of folded_requests are replaced by another writer's value

	creates []createRecord
	updates []string // "id: args" of each update
	closes  []string
	// closeArgs is the argument list of each close, in order.
	closeArgs  [][]string
	failDepAdd bool
	calls      []cmdrun.Call
}

type createRecord struct {
	args []string
	body string
}

func newFakeBD(t *testing.T) *fakeBD {
	return &fakeBD{
		t: t, registered: true, issues: map[string]*fakeIssue{}, blockers: map[string][]string{},
		failClose: map[string]bool{}, nextID: 100,
	}
}

func (b *fakeBD) addIssue(id, typ, status string, priority int) *fakeIssue {
	i := &fakeIssue{ID: id, Type: typ, Status: status, Priority: priority, Title: "t " + id, Metadata: map[string]any{}}
	b.issues[id] = i
	return i
}

func (b *fakeBD) fake() *cmdruntest.Fake {
	f := cmdruntest.New(b.t)
	f.On(cmdruntest.Any).Respond(b.respond)
	return f
}

func (b *fakeBD) ok(v any) cmdrun.Result {
	if b.envelope {
		v = map[string]any{"data": v, "schema_version": 1}
	}
	raw, err := json.Marshal(v)
	if err != nil {
		b.t.Fatal(err)
	}
	return cmdruntest.Out(string(raw))
}

func flagVal(args []string, name string) (string, bool) {
	for i, a := range args {
		if a == name && i+1 < len(args) {
			return args[i+1], true
		}
	}
	return "", false
}

func (b *fakeBD) respond(c cmdrun.Call) cmdrun.Result {
	b.calls = append(b.calls, c)
	if c.Name == "hand-to-human" {
		return b.handToHuman(c)
	}
	args := c.Args
	if len(args) >= 2 && args[0] == "-C" {
		args = args[2:]
	}
	if len(args) == 0 {
		return cmdruntest.Fail(2, "no verb")
	}
	switch args[0] {
	case "types":
		custom := []string{"handoff"}
		if b.registered {
			custom = append(custom, "support-request")
		}
		return b.ok(map[string]any{
			"core_types": []map[string]string{{"name": "task"}}, "custom_types": custom, "system_types": []string{"gate"},
		})
	case "show":
		var out []*fakeIssue
		for _, id := range args[1:] {
			if strings.HasPrefix(id, "--") {
				continue
			}
			i, ok := b.issues[id]
			if !ok {
				return cmdruntest.Fail(1, "Issue "+id+" not found")
			}
			out = append(out, i)
		}
		return b.ok(out)
	case "list", "ready":
		return b.query(args)
	case "dep":
		return b.dep(args[1:])
	case "create":
		return b.create(args[1:])
	case "update":
		return b.update(args[1:])
	case "close":
		id := args[1]
		if b.failClose[id] {
			return cmdruntest.Fail(1, "close failed")
		}
		i, ok := b.issues[id]
		if !ok {
			return cmdruntest.Fail(1, "Issue "+id+" not found")
		}
		i.Status, i.CloseReason = "closed", string(c.Stdin)
		b.closes = append(b.closes, id)
		b.closeArgs = append(b.closeArgs, slices.Clone(args))
		return b.ok(map[string]string{"id": id})
	}
	return cmdruntest.Fail(2, "fake bd: unknown verb "+args[0])
}

func (b *fakeBD) dep(args []string) cmdrun.Result {
	switch args[0] {
	case "list":
		id := args[1]
		if _, ok := b.issues[id]; !ok {
			return cmdruntest.Fail(1, "no issue found matching "+id)
		}
		rows := []map[string]any{}
		if slices.Contains(args, "--direction=up") {
			for _, dep := range slices.Sorted(maps.Keys(b.issues)) {
				if slices.Contains(b.blockers[dep], id) {
					d := b.issues[dep]
					rows = append(rows, map[string]any{"id": d.ID, "issue_type": d.Type, "status": d.Status})
				}
			}
			return b.ok(rows)
		}
		for _, dep := range b.blockers[id] {
			d := b.issues[dep]
			rows = append(rows, map[string]any{"id": d.ID, "issue_type": d.Type, "status": d.Status, "labels": d.Labels})
		}
		return b.ok(rows)
	case "add":
		if b.failDepAdd {
			return cmdruntest.Fail(1, "dep add failed")
		}
		issue, dep := args[1], args[2]
		if _, ok := b.issues[issue]; !ok {
			return cmdruntest.Fail(1, "no issue found matching "+issue)
		}
		b.blockers[issue] = append(b.blockers[issue], dep)
		return b.ok(map[string]string{})
	case "remove":
		issue, dep := args[1], args[2]
		if !slices.Contains(b.blockers[issue], dep) {
			return cmdruntest.Fail(1, "no such dependency")
		}
		b.blockers[issue] = slices.DeleteFunc(b.blockers[issue], func(s string) bool { return s == dep })
		return b.ok(map[string]string{})
	}
	return cmdruntest.Fail(2, "fake bd: unknown dep verb")
}

func (b *fakeBD) create(args []string) cmdrun.Result {
	if b.failCreate {
		return cmdruntest.Fail(1, "create failed")
	}
	bodyFile, _ := flagVal(args, "--body-file")
	raw, err := os.ReadFile(bodyFile)
	if err != nil {
		b.t.Errorf("bd create was given a body file that cannot be read: %v", err)
	}
	b.creates = append(b.creates, createRecord{args: slices.Clone(args), body: string(raw)})
	b.nextID++
	id := fmt.Sprintf("x-%d", b.nextID)
	prio, _ := flagVal(args, "--priority")
	var p int
	if _, err := fmt.Sscan(prio, &p); err != nil {
		b.t.Errorf("bd create was given priority %q", prio)
	}
	i := b.addIssue(id, "", "open", p)
	i.Type, _ = flagVal(args, "--type")
	i.Title, _ = flagVal(args, "--title")
	i.Description = string(raw)
	if m, ok := flagVal(args, "--metadata"); ok {
		_ = json.Unmarshal([]byte(m), &i.Metadata)
	}
	if l, ok := flagVal(args, "--labels"); ok && l != "" {
		i.Labels = strings.Split(l, ",")
	}
	if b.extraLabel != "" {
		i.Labels = append(i.Labels, b.extraLabel)
	}
	if deps, ok := flagVal(args, "--deps"); ok && !b.skipEdge {
		bead := strings.TrimPrefix(deps, "blocks:")
		b.blockers[bead] = append(b.blockers[bead], id)
	}
	return cmdruntest.Out(id + "\n")
}

func (b *fakeBD) update(args []string) cmdrun.Result {
	id := args[0]
	b.updates = append(b.updates, id+": "+strings.Join(args[1:], " "))
	i, ok := b.issues[id]
	if !ok {
		return cmdruntest.Fail(1, "no issue found matching "+id)
	}
	if guard, ok := flagVal(args, "--if-assignee"); ok && (i.Assignee != guard || b.guardMismatch) {
		return cmdruntest.Fail(13, "guard mismatch")
	}
	if b.failUpdate {
		return cmdruntest.Fail(1, "update failed")
	}
	if s, ok := flagVal(args, "--status"); ok {
		i.Status = s
	}
	if p, ok := flagVal(args, "--priority"); ok {
		_, _ = fmt.Sscan(p, &i.Priority)
	}
	if t, ok := flagVal(args, "--title"); ok {
		i.Title = t
	}
	if a, ok := flagVal(args, "--assignee"); ok {
		i.Assignee = a
	}
	for k, a := range args {
		switch a {
		case "--add-label":
			i.Labels = append(i.Labels, args[k+1])
		case "--remove-label":
			i.Labels = slices.DeleteFunc(i.Labels, func(l string) bool { return l == args[k+1] })
		case "--body-file":
			raw, err := os.ReadFile(args[k+1])
			if err != nil {
				b.t.Errorf("bd update was given a body file that cannot be read: %v", err)
			}
			i.Description = string(raw)
			b.bodies = append(b.bodies, string(raw))
		case "--defer":
			if !b.dropDefer {
				i.DeferUntil = args[k+1]
			}
		}
		if a == "--set-metadata" && !b.dropMeta {
			kv := strings.SplitN(args[k+1], "=", 2)
			i.Metadata[kv[0]] = kv[1]
			if kv[0] == "folded_requests" && b.clobberFold > 0 {
				b.clobberFold--
				i.Metadata[kv[0]] = `["other"]`
			}
		}
	}
	return b.ok(map[string]string{"id": id})
}

// cliResult is what one run of the helper produced.
type cliResult struct {
	stdout string
	stderr string
	code   int
}

func (r cliResult) firstLine() string {
	l, _, _ := strings.Cut(r.stdout, "\n")
	return l
}

// runCLI runs the helper against the fake bd.
func runCLI(t *testing.T, b *fakeBD, stdin string, args ...string) cliResult {
	t.Helper()
	var out, errb bytes.Buffer
	a := &app{
		Runner: b.fake().Runner(), Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errb,
		Now: func() time.Time { return time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC) },
	}
	code := run(context.Background(), args, a)
	return cliResult{stdout: out.String(), stderr: errb.String(), code: code}
}

// writeTexts writes each name=text to a file in a fresh directory and returns
// the flag arguments `--<name> <path>`.
func writeTexts(t *testing.T, texts map[string]string) []string {
	t.Helper()
	dir := t.TempDir()
	var args []string
	names := make([]string, 0, len(texts))
	for n := range texts {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		p := dir + "/" + n
		if err := os.WriteFile(p, []byte(texts[n]), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, "--"+n, p)
	}
	return args
}

// query answers bd list and bd ready: it filters on --type, --status, --label
// and --exclude-label (comma separated), and for ready hides a bead that has a
// blocker that is not closed. Every call must carry --limit 0.
func (b *fakeBD) query(args []string) cmdrun.Result {
	if v, ok := flagVal(args, "--limit"); !ok || v != "0" {
		b.t.Errorf("bd %s without --limit 0: %v", args[0], args)
	}
	typ, _ := flagVal(args, "--type")
	status, _ := flagVal(args, "--status")
	label, _ := flagVal(args, "--label")
	excl, _ := flagVal(args, "--exclude-label")
	createdAfter, _ := flagVal(args, "--created-after")
	closedAfter, _ := flagVal(args, "--closed-after")
	metaField, _ := flagVal(args, "--metadata-field")
	rows := []*fakeIssue{}
	for _, id := range slices.Sorted(maps.Keys(b.issues)) {
		i := b.issues[id]
		if createdAfter != "" && (i.CreatedAt == "" || i.CreatedAt < createdAfter) {
			continue
		}
		if closedAfter != "" && (i.ClosedAt == "" || i.ClosedAt < closedAfter) {
			continue
		}
		if k, v, ok := strings.Cut(metaField, "="); ok && i.Metadata[k] != v {
			continue
		}
		switch {
		case typ != "" && i.Type != typ:
			continue
		case status != "" && i.Status != status:
			continue
		case label != "" && !slices.Contains(i.Labels, label):
			continue
		}
		if excl != "" && slices.ContainsFunc(strings.Split(excl, ","), func(l string) bool { return slices.Contains(i.Labels, l) }) {
			continue
		}
		if args[0] == "ready" {
			if i.Status != "open" || slices.ContainsFunc(b.blockers[id], func(d string) bool { return b.issues[d].Status != "closed" }) {
				continue
			}
		}
		rows = append(rows, i)
	}
	return b.ok(rows)
}

// handToHuman stands in for the hand-to-human command: it adds human and
// attention, removes escalated and each --also-remove, and records the call.
func (b *fakeBD) handToHuman(c cmdrun.Call) cmdrun.Result {
	b.h2h = append(b.h2h, c)
	if b.h2hMissing {
		return cmdrun.Result{Code: -1, StartErr: fmt.Errorf("exec: \"hand-to-human\": executable file not found in $PATH")}
	}
	i := b.issues[c.Args[0]]
	remove := []string{"escalated"}
	for k, a := range c.Args {
		if a == "--also-remove" {
			remove = append(remove, c.Args[k+1])
		}
	}
	i.Labels = slices.DeleteFunc(i.Labels, func(l string) bool { return slices.Contains(remove, l) })
	if !b.h2hNoHuman {
		i.Labels = append(i.Labels, "human", "attention")
	}
	return cmdruntest.Out("")
}
