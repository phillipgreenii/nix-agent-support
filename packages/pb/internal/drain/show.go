package drain

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/phillipgreenii/pb/internal/bd"
)

// Outcomes of Show.
const (
	ShowClaimed = ClaimClaimed
	ShowHit     = ClaimContainerHit
	ShowNotMine = "not-mine"
)

// ErrNotFound: the bead does not exist (CLI exit 4).
var ErrNotFound = errors.New("bead not found")

// ErrNotMine: the bead is not in_progress under the actor (CLI exit 11).
var ErrNotMine = errors.New("bead is not claimed by this actor")

// ShowParams configures Show.
type ShowParams struct {
	Dir    string
	Bead   string
	Actor  string
	Probe  bool // run the container probe
	Design bool // also print the design field
}

// ShowResult is the outcome of Show.
type ShowResult struct {
	Outcome  string        `json:"outcome"`
	ID       string        `json:"id"`
	Type     string        `json:"type"`
	Priority int           `json:"priority"`
	Status   string        `json:"status"`
	Assignee string        `json:"assignee"`
	Check    string        `json:"check,omitempty"` // note | children | never-decomposed
	Next     string        `json:"next,omitempty"`  // drill-down
	Curated  string        `json:"curated"`         // yes | no
	Note     string        `json:"note,omitempty"`
	Children []bd.ChildRef `json:"children,omitempty"`
	Bead     *bd.FullBead  `json:"bead,omitempty"`
	// Fold is the count of responses waiting to be folded (or "unknown"); set
	// only by --probe on a claimed bead.
	Fold string `json:"fold,omitempty"`
}

// Show prints the claim-next projection for a bead claimed another way. An
// epic is never plain "claimed": with children it carries next=drill-down,
// without any it carries check=never-decomposed and no next (it is implemented
// directly). Read-only.
func Show(ctx context.Context, d Deps, p ShowParams) (ShowResult, error) {
	c := bd.Client{R: d.runner()}
	b, err := c.ShowFull(ctx, p.Dir, p.Bead)
	if err != nil {
		if isNotFound(err) {
			return ShowResult{}, fmt.Errorf("%w: %s", ErrNotFound, p.Bead)
		}
		return ShowResult{}, err
	}
	res := ShowResult{
		ID: b.ID, Type: b.IssueType, Priority: b.Priority, Status: b.Status, Assignee: b.Assignee,
		Curated: "no",
	}
	if v, ok := b.Metadata["pd_curated_rev"]; ok && s(v) != "" && s(v) != "null" && s(v) != `""` {
		res.Curated = "yes"
	}
	if b.Status != "in_progress" || b.Assignee != p.Actor {
		res.Outcome = ShowNotMine
		return res, ErrNotMine
	}
	res.Outcome = ShowClaimed
	switch {
	case b.IssueType == "epic":
		kids, err := c.Children(ctx, p.Dir, b.ID)
		if err != nil {
			return res, err
		}
		if len(kids) > 0 {
			res.Next, res.Children = "drill-down", kids
		} else {
			res.Check = "never-decomposed"
		}
	case p.Probe:
		pr, err := probeBead(ctx, c, p.Dir, b)
		if err != nil {
			return res, err
		}
		res.Outcome, res.Check, res.Note, res.Children = pr.Outcome, pr.Check, pr.Note, pr.Children
	}
	if p.Probe && res.Outcome == ShowClaimed {
		res.Fold = foldCount(ctx, d.runner(), p.Dir, b.ID, b.Metadata)
	}
	res.Bead = &b
	return res, nil
}

func s(v []byte) string { return strings.TrimSpace(string(v)) }

func isNotFound(err error) bool {
	m := err.Error()
	return strings.Contains(m, "not found") || strings.Contains(m, "no issues found")
}
