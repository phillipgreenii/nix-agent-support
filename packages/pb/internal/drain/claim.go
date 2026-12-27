package drain

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/phillipgreenii/pb/internal/bd"
	"github.com/phillipgreenii/pb/internal/run"
)

// Outcomes of ClaimNext.
const (
	ClaimClaimed      = "claimed"       // a bead is claimed and cleared the container probe
	ClaimContainerHit = "container-hit" // claimed, but it is a container: the caller still holds the claim
	ClaimEmpty        = "empty"         // no non-template candidate
	// ClaimUnprobed: the claim succeeded but the probe read failed; the caller
	// still HOLDS the claim and must release it.
	ClaimUnprobed = "claimed-unprobed"
	// ClaimNone, ClaimNeverDecomposed and ClaimNotMine are the --descendant-of outcomes.
	ClaimNone            = "none"
	ClaimNeverDecomposed = "never-decomposed"
	ClaimNotMine         = "not-mine"
)

// DefaultExcludeLabels are the labels whose beads are never drain work: the
// escalated and human label sets of the bead label vocabulary, plus the
// refactor-campaign beads that carry their own protocol, and the no-drain beads
// a person set aside (that bead only, never its subtree).
var DefaultExcludeLabels = []string{
	"escalated", "attention", "human-focus", "human-focus-required", "human", "refactor-campaign", "no-drain",
}

const (
	containerNoteMarker = "Do NOT claim this container bead for direct work"
	containerNotePrefix = "[container note"
)

// ClaimParams configures ClaimNext.
type ClaimParams struct {
	Dir       string   // `bd -C` target (empty: bd's own cwd resolution)
	Actor     string   // claim actor (required)
	ReadyArgs []string // extra `bd ready` flags (NARROWING filters only)
	Skip      []string // ids not to claim (released earlier this session)
	Retries   int      // attempts of the list+claim sequence (default 3)
	// Typed narrowing (each only narrows; the built-in exclusions stay).
	Labels   []string // --label, repeatable (AND)
	Priority string   // --priority ("" = unset)
	Parent   string   // --parent
	Type     string   // --type
	// Descendant: claim a descendant of this epic, which the actor must hold; the
	// epic is released once the descendant is claimed (or none is found).
	Descendant string
	// Scratchpad (validated by the caller): the actor's container-hit state is
	// cleared on any outcome other than container-hit.
	Scratchpad string
	Backoff    time.Duration
	Sleep      func(time.Duration) // nil: time.Sleep
}

// ClaimResult is the outcome of ClaimNext.
type ClaimResult struct {
	Outcome  string        `json:"outcome"`
	ID       string        `json:"id,omitempty"`
	Type     string        `json:"type,omitempty"`
	Priority int           `json:"priority,omitempty"`
	Attempts int           `json:"attempts"`
	Check    string        `json:"check,omitempty"` // container-hit: note | children
	Note     string        `json:"note,omitempty"`  // container-hit, check note: the notes verbatim
	Children []bd.ChildRef `json:"children,omitempty"`
	Bead     *bd.FullBead  `json:"bead,omitempty"` // claimed: the understand projection source
	// Fold: claimed only, the count of responses waiting to be folded (or "unknown").
	Fold string `json:"fold,omitempty"`
	// Epic and EpicReleased (yes | no | failed) are set by a --descendant-of call.
	Epic         string `json:"epic,omitempty"`
	EpicReleased string `json:"epic_released,omitempty"`
}

// ErrEpicReleaseFailed: the descendant claim stands but giving the epic back
// failed (CLI exit 1); the caller releases it by hand.
var ErrEpicReleaseFailed = errors.New("claimed, but releasing the epic failed")

// ClaimNext is the drain CLAIM step: preview the ready candidates with the
// drain filters, skip templates (a claimed template is permanently stranded:
// every bd write refuses it) and the Skip ids, claim the first survivor, then
// run the container probe. A failed claim (a peer claimed it first, or a
// transient bd error) restarts the whole sequence from the list step; the same
// claim is never re-issued unchanged.
func ClaimNext(ctx context.Context, r run.Runner, p ClaimParams) (ClaimResult, error) {
	res, err := claimNext(ctx, r, p)
	if p.Scratchpad != "" && res.Outcome != ClaimContainerHit && p.Actor != "" {
		_ = ClearHits(p.Scratchpad, p.Actor)
	}
	return res, err
}

func claimNext(ctx context.Context, r run.Runner, p ClaimParams) (ClaimResult, error) {
	if p.Actor == "" {
		return ClaimResult{}, fmt.Errorf("claim-next needs an actor")
	}
	if p.Retries <= 0 {
		p.Retries = 3
	}
	sleep := p.Sleep
	if sleep == nil {
		sleep = time.Sleep
	}
	c := bd.Client{R: r}
	args := []string{"--exclude-label", strings.Join(DefaultExcludeLabels, ","), "--exclude-type", "epic"}
	for _, l := range p.Labels {
		args = append(args, "--label", l)
	}
	if p.Priority != "" {
		args = append(args, "--priority", p.Priority)
	}
	if p.Type != "" {
		args = append(args, "--type", p.Type)
	}
	parent := p.Parent
	if p.Descendant != "" {
		parent = p.Descendant
	}
	if parent != "" {
		args = append(args, "--parent", parent)
	}
	args = append(args, p.ReadyArgs...)

	epicRes := func(res ClaimResult, err error) (ClaimResult, error) { return res, err }
	if p.Descendant != "" {
		e, err := c.ShowFull(ctx, p.Dir, p.Descendant)
		if err != nil {
			return ClaimResult{ID: p.Descendant, Epic: p.Descendant, EpicReleased: "no"}, err
		}
		if e.Status != "in_progress" || e.Assignee != p.Actor {
			return ClaimResult{Outcome: ClaimNotMine, ID: p.Descendant, Epic: p.Descendant, EpicReleased: "no"}, ErrNotMine
		}
		kids, err := c.Children(ctx, p.Dir, p.Descendant)
		if err != nil {
			return ClaimResult{ID: p.Descendant, Epic: p.Descendant, EpicReleased: "no"}, err
		}
		if len(kids) == 0 {
			return ClaimResult{Outcome: ClaimNeverDecomposed, ID: p.Descendant, Epic: p.Descendant, EpicReleased: "no"}, nil
		}
		epicRes = func(res ClaimResult, err error) (ClaimResult, error) {
			res.Epic = p.Descendant
			rerr := c.Update(ctx, p.Dir, p.Descendant, bd.UpdateOpts{
				Status: "open", ClearAssignee: true, IfAssignee: p.Actor, IfAssigneeSet: true, Actor: p.Actor,
			})
			if rerr != nil {
				res.EpicReleased = "failed"
				if err == nil {
					err = fmt.Errorf("%w: %v (run: bd update %s --status open --assignee \"\" --if-assignee %s --actor %s)",
						ErrEpicReleaseFailed, rerr, p.Descendant, p.Actor, p.Actor)
				}
				return res, err
			}
			res.EpicReleased = "yes"
			return res, err
		}
	}
	skip := map[string]bool{}
	for _, id := range p.Skip {
		skip[id] = true
	}

	var lastErr error
	for attempt := 1; attempt <= p.Retries; attempt++ {
		if attempt > 1 {
			sleep(p.Backoff * time.Duration(attempt-1))
		}
		cands, err := c.ReadyCandidates(ctx, p.Dir, args)
		if err != nil {
			lastErr = err
			continue
		}
		id := ""
		for _, cand := range cands {
			if cand.IsTemplate || skip[cand.ID] {
				continue
			}
			id = cand.ID
			break
		}
		if id == "" {
			if p.Descendant != "" {
				return epicRes(ClaimResult{Outcome: ClaimNone, Attempts: attempt}, nil)
			}
			return ClaimResult{Outcome: ClaimEmpty, Attempts: attempt}, nil
		}
		if err := c.ClaimBead(ctx, p.Dir, id, p.Actor); err != nil {
			lastErr = err
			continue
		}
		res, err := probe(ctx, c, p.Dir, id)
		res.Attempts = attempt
		if err != nil {
			res.Outcome = ClaimUnprobed
		} else if res.Outcome == ClaimClaimed && res.Bead != nil {
			res.Fold = foldCount(ctx, r, p.Dir, id, res.Bead.Metadata)
		}
		return epicRes(res, err)
	}
	res := ClaimResult{Outcome: "error", Attempts: p.Retries}
	if p.Descendant != "" {
		res.ID, res.Epic, res.EpicReleased = p.Descendant, p.Descendant, "no"
	}
	return res, fmt.Errorf("claim-next: %d attempts failed: %w", p.Retries, lastErr)
}

// probe reads the claimed bead and runs the container guard: the container-note
// check, then (only when it did not match, and the bead is not type epic) the
// children-existence probe. It is read-only; the claim stays held.
func probe(ctx context.Context, c bd.Client, dir, id string) (ClaimResult, error) {
	b, err := c.ShowFull(ctx, dir, id)
	if err != nil {
		return ClaimResult{ID: id}, fmt.Errorf("claimed %s but could not read it (release it): %w", id, err)
	}
	return probeBead(ctx, c, dir, b)
}

// probeBead is the container guard over an already-read bead.
func probeBead(ctx context.Context, c bd.Client, dir string, b bd.FullBead) (ClaimResult, error) {
	id := b.ID
	res := ClaimResult{ID: id, Type: b.IssueType, Priority: b.Priority}
	if b.IssueType != "epic" {
		notes := strings.TrimSpace(b.Notes)
		if strings.Contains(b.Notes, containerNoteMarker) || strings.HasPrefix(notes, containerNotePrefix) {
			res.Outcome, res.Check, res.Note = ClaimContainerHit, "note", b.Notes
			return res, nil
		}
		kids, err := c.Children(ctx, dir, id)
		if err != nil {
			return res, fmt.Errorf("claimed %s but its children probe failed (release it): %w", id, err)
		}
		if len(kids) > 0 {
			res.Outcome, res.Check, res.Children = ClaimContainerHit, "children", kids
			return res, nil
		}
	}
	res.Outcome, res.Bead = ClaimClaimed, &b
	return res, nil
}

// Projection renders the compact understand projection of a claimed bead: the
// header, labels, deps, design length, description, acceptance criteria, notes
// and every comment untruncated.
func Projection(b bd.FullBead) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s [%s] %s P%d %s\n", b.ID, b.IssueType, b.Status, b.Priority, b.Title)
	fmt.Fprintf(&sb, "labels: %s\n", strings.Join(b.Labels, ", "))
	deps := make([]string, 0, len(b.Dependencies))
	for _, d := range b.Dependencies {
		deps = append(deps, d.Type+" "+d.ID)
	}
	fmt.Fprintf(&sb, "deps: %s\n", strings.Join(deps, ", "))
	if b.Design == "" {
		sb.WriteString("design: none\n")
	} else {
		fmt.Fprintf(&sb, "design: present, %d chars\n", len([]rune(b.Design)))
	}
	fmt.Fprintf(&sb, "\nDESCRIPTION\n%s\n\nACCEPTANCE CRITERIA\n%s\n\nNOTES\n%s\n\nCOMMENTS (%d)\n",
		b.Description, b.AcceptanceCriteria, b.Notes, len(b.Comments))
	for _, cm := range b.Comments {
		fmt.Fprintf(&sb, "--- %s %s\n%s\n", cm.CreatedAt, cm.Author, cm.Text)
	}
	return sb.String()
}
