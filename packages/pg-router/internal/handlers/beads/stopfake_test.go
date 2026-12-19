package beads

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// fakeIssue is one bead of the stateful fake bd.
type fakeIssue struct {
	ID          string         `json:"id"`
	Title       string         `json:"title"`
	Status      string         `json:"status"`
	Type        string         `json:"issue_type"`
	Assignee    string         `json:"assignee"`
	Priority    int            `json:"priority"`
	Labels      []string       `json:"labels"`
	Metadata    map[string]any `json:"metadata,omitempty"`
	Description string         `json:"description"`
	CloseReason string         `json:"close_reason"`
	Deps        []Dependency   `json:"dependencies"`
	Comments    []string       `json:"-"`
}

// fakeBD is a stateful fake of the bd calls the filing primitive makes: show,
// create (with its --deps edge), dep list/add, update (with the claim guard),
// close, comment and config get.
type fakeBD struct {
	mu     sync.Mutex
	issues map[string]*fakeIssue
	calls  []string
	next   int
	// types is the `config get types.custom` output; typesErr fails it.
	types    string
	typesErr error
	// failOn fails every call whose joined argv contains it.
	failOn string
	// createLeavesNoEdge makes create drop its --deps edge (a read-back mismatch).
	createLeavesNoEdge bool
	// metaInListing makes `dep list` rows carry metadata as an object.
	metaInListing bool
}

func newFakeBD(work fakeIssue) *fakeBD {
	b := &fakeBD{issues: map[string]*fakeIssue{}, types: "merge-request,support-request", next: 100}
	b.add(work)
	return b
}

func (b *fakeBD) add(i fakeIssue) *fakeIssue {
	if i.Status == "" {
		i.Status = "open"
	}
	if i.Type == "" {
		i.Type = "task"
	}
	b.issues[i.ID] = &i
	return &i
}

// request adds a support-request of cause that blocks bead.
func (b *fakeBD) request(id, bead, cause, status, resolution string) *fakeIssue {
	meta := map[string]any{MetaKind: "fault", MetaFiledBy: FiledByHandler, MetaStopCause: cause, MetaStopSession: "old"}
	if resolution != "" {
		meta[MetaResolution] = resolution
	}
	r := b.add(fakeIssue{
		ID: id, Type: RequestType, Status: status, Title: "earlier ask", Metadata: meta,
		Description: "## Ask\n\nEarlier ask text\n\n## Context\n\nctx\n", Labels: []string{"escalated"},
	})
	if status == "closed" {
		r.CloseReason = "operator said: done"
	}
	b.issues[bead].Deps = append(b.issues[bead].Deps, Dependency{ID: id, DependencyType: blocksType})
	return r
}

// called reports the index of the first call containing sub, -1 when none.
func (b *fakeBD) called(sub string) int {
	for i, c := range b.calls {
		if strings.Contains(c, sub) {
			return i
		}
	}
	return -1
}

// count is how many calls contain sub.
func (b *fakeBD) count(sub string) int {
	n := 0
	for _, c := range b.calls {
		if strings.Contains(c, sub) {
			n++
		}
	}
	return n
}

func flagVal(args []string, flag string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			return args[i+1]
		}
	}
	return ""
}

func wrapData(v any) string {
	raw, _ := json.Marshal(map[string]any{"data": v})
	return string(raw)
}

// live is the issue as bd shows it: its dependencies carry the depended-on
// issue's CURRENT status.
func (b *fakeBD) live(i *fakeIssue) *fakeIssue {
	c := *i
	c.Deps = nil
	for _, d := range i.Deps {
		d.Status = b.issues[d.ID].Status
		c.Deps = append(c.Deps, d)
	}
	return &c
}

func (b *fakeBD) Run(_ context.Context, args ...string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	j := strings.Join(args, " ")
	b.calls = append(b.calls, j)
	if b.failOn != "" && strings.Contains(j, b.failOn) {
		return "", errors.New("bd down")
	}
	switch args[0] {
	case "config":
		return b.types, b.typesErr
	case "show":
		i, ok := b.issues[args[1]]
		if !ok {
			return "", &ExitError{Code: 1, Stderr: "Issue " + args[1] + " not found"}
		}
		return wrapData([]*fakeIssue{b.live(i)}), nil
	case "dep":
		return b.dep(args)
	case "create":
		return b.create(args)
	case "update":
		return "", b.update(args)
	case "close":
		i := b.issues[args[1]]
		i.Status, i.CloseReason = "closed", flagVal(args, "--reason")
		return "", nil
	case "comment":
		i := b.issues[args[1]]
		i.Comments = append(i.Comments, args[2])
		return "", nil
	}
	return "", fmt.Errorf("fakeBD: unscripted call %s", j)
}

func (b *fakeBD) dep(args []string) (string, error) {
	switch args[1] {
	case "list":
		var rows []map[string]any
		for _, d := range b.issues[args[2]].Deps {
			t := b.issues[d.ID]
			row := map[string]any{"id": d.ID, "issue_type": t.Type, "status": t.Status, "dependency_type": d.DependencyType}
			if b.metaInListing {
				row["metadata"] = t.Metadata
			} else if len(t.Metadata) > 0 {
				row["metadata"] = "{}" // an edge record's metadata is a string
			}
			rows = append(rows, row)
		}
		return wrapData(rows), nil
	case "add":
		w := b.issues[args[2]]
		w.Deps = append(w.Deps, Dependency{ID: args[3], DependencyType: blocksType})
		return "", nil
	}
	return "", fmt.Errorf("fakeBD: unscripted dep call %v", args)
}

func (b *fakeBD) create(args []string) (string, error) {
	b.next++
	id := fmt.Sprintf("req-%d", b.next)
	var prio int
	_, _ = fmt.Sscan(flagVal(args, "--priority"), &prio)
	meta := map[string]any{}
	_ = json.Unmarshal([]byte(flagVal(args, "--metadata")), &meta)
	var labels []string
	if l := flagVal(args, "--labels"); l != "" {
		labels = strings.Split(l, ",")
	}
	b.add(fakeIssue{
		ID: id, Type: flagVal(args, "--type"), Title: flagVal(args, "--title"),
		Description: flagVal(args, "--description"), Priority: prio, Labels: labels, Metadata: meta,
	})
	if target, ok := strings.CutPrefix(flagVal(args, "--deps"), "blocks:"); ok && !b.createLeavesNoEdge {
		b.issues[target].Deps = append(b.issues[target].Deps, Dependency{ID: id, DependencyType: blocksType})
	}
	return id + "\n", nil
}

func (b *fakeBD) update(args []string) error {
	i := b.issues[args[1]]
	if a := flagVal(args, "--if-assignee"); a != "" || strings.Contains(strings.Join(args, " "), "--if-assignee") {
		if i.Assignee != a || (flagVal(args, "--if-status") != "" && i.Status != flagVal(args, "--if-status")) {
			return &ExitError{Code: guardStaleExit, Stderr: "guard stale"}
		}
	}
	for k := 2; k < len(args); k++ {
		switch a := args[k]; {
		case a == "--add-label":
			i.Labels = append(i.Labels, args[k+1])
		case a == "--remove-label":
			var keep []string
			for _, l := range i.Labels {
				if l != args[k+1] {
					keep = append(keep, l)
				}
			}
			i.Labels = keep
		case strings.HasPrefix(a, "--status="):
			i.Status = strings.TrimPrefix(a, "--status=")
		case a == "--assignee=":
			i.Assignee = ""
		case a == "--set-metadata":
			kv := strings.SplitN(args[k+1], "=", 2)
			if i.Metadata == nil {
				i.Metadata = map[string]any{}
			}
			i.Metadata[kv[0]] = kv[1]
		}
	}
	return nil
}

// eventRec is one record a test log captured.
type eventRec struct {
	Level, Kind string
	F           map[string]any
}

type fakeLog struct{ recs []eventRec }

func (l *fakeLog) Emit(level, kind, _ string, f map[string]any) error {
	l.recs = append(l.recs, eventRec{level, kind, f})
	return nil
}

func (l *fakeLog) kinds() []string {
	var k []string
	for _, r := range l.recs {
		k = append(k, r.Kind)
	}
	return k
}
