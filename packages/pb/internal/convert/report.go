package convert

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// The four outcomes a worker decides per bead.
const (
	OutcomeLeave      = "leave"
	OutcomeFoldIn     = "fold-in"
	OutcomeConvert    = "convert"
	OutcomeCannotTell = "cannot-tell"
)

// RequestEntry is one request a worker filed or proposes for a bead. State is
// filed (filed in this run), proposed (a dry run would file it) or existing
// (an earlier conversion run already filed it).
type RequestEntry struct {
	ID    string `json:"id,omitempty"`
	Kind  string `json:"kind,omitempty"`
	Rung  string `json:"rung,omitempty"`
	State string `json:"state,omitempty"`
	Title string `json:"title,omitempty"`
}

// Result is the per-bead result file a worker writes.
type Result struct {
	Bead     string         `json:"bead"`
	Outcome  string         `json:"outcome"`
	Reason   string         `json:"reason,omitempty"`
	Requests []RequestEntry `json:"requests,omitempty"`
}

// Report is the assembled report.
type Report struct {
	Leave, FoldIn, Convert, CannotTell int
	Entries                            []Result
	// NoResult lists prepared beads with no result file.
	NoResult []string
}

func validOutcome(o string) bool {
	switch o {
	case OutcomeLeave, OutcomeFoldIn, OutcomeConvert, OutcomeCannotTell:
		return true
	}
	return false
}

// BuildReport reads every results/*.json under workdir, in bead-id order. A
// result file that cannot be read, or that names an unknown outcome, counts as
// cannot-tell with the reason recorded, so the operator sees it.
func BuildReport(workdir string, prep Prepared) (Report, error) {
	var rep Report
	files, err := filepath.Glob(filepath.Join(workdir, ResultsDir, "*.json"))
	if err != nil {
		return rep, err
	}
	have := map[string]bool{}
	for _, f := range files {
		base := strings.TrimSuffix(filepath.Base(f), ".json")
		var res Result
		b, rerr := os.ReadFile(f)
		if rerr == nil {
			rerr = json.Unmarshal(b, &res)
		}
		switch {
		case rerr != nil:
			res = Result{Bead: base, Outcome: OutcomeCannotTell, Reason: "unreadable result file: " + rerr.Error()}
		case res.Bead == "":
			res = Result{Bead: base, Outcome: OutcomeCannotTell, Reason: "result file names no bead"}
		case !validOutcome(res.Outcome):
			res = Result{Bead: res.Bead, Outcome: OutcomeCannotTell, Reason: fmt.Sprintf("unknown outcome %q", res.Outcome)}
		}
		have[res.Bead] = true
		rep.Entries = append(rep.Entries, res)
		switch res.Outcome {
		case OutcomeLeave:
			rep.Leave++
		case OutcomeFoldIn:
			rep.FoldIn++
		case OutcomeConvert:
			rep.Convert++
		default:
			rep.CannotTell++
		}
	}
	sort.Slice(rep.Entries, func(i, j int) bool { return rep.Entries[i].Bead < rep.Entries[j].Bead })
	for _, b := range prep.Batches {
		for _, id := range b.IDs {
			if !have[id] {
				rep.NoResult = append(rep.NoResult, id)
			}
		}
	}
	sort.Strings(rep.NoResult)
	return rep, nil
}

// FirstLine is the report's first stdout line.
func (r Report) FirstLine() string {
	return fmt.Sprintf("outcome=reported leave=%d fold-in=%d convert=%d cannot-tell=%d",
		r.Leave, r.FoldIn, r.Convert, r.CannotTell)
}

// Render prints one entry per bead with its id, outcome and, for convert, each
// request the worker filed or proposes.
func (r Report) Render() string {
	var sb strings.Builder
	for _, e := range r.Entries {
		fmt.Fprintf(&sb, "%s %s", e.Bead, e.Outcome)
		if e.Reason != "" {
			fmt.Fprintf(&sb, ": %s", e.Reason)
		}
		sb.WriteString("\n")
		if e.Outcome != OutcomeConvert {
			continue
		}
		for _, q := range e.Requests {
			fmt.Fprintf(&sb, "  request %s kind=%s rung=%s state=%s title=%s\n",
				dash(q.ID), dash(q.Kind), dash(q.Rung), dash(q.State), q.Title)
		}
	}
	if len(r.NoResult) > 0 {
		fmt.Fprintf(&sb, "no result (not worked yet): %s\n", strings.Join(r.NoResult, ","))
	}
	return sb.String()
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
