package drain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/phillipgreenii/pb/internal/bd"
)

// Outcomes and reasons of ContainerHit.
const (
	HitReclaim = "reclaim"
	HitStuck   = "stuck"
	HitNotMine = "not-mine"

	// hitBudget is how many consecutive container hits a bead gets released
	// before the demotion branch is taken.
	hitBudget = 3
)

// ErrHitStuck: the container guard cannot release the bead (CLI exit 26, claim HELD).
var ErrHitStuck = errors.New("container guard: route to STUCK, claim held")

// ErrHitNotMine: the bead is no longer assigned to the actor (CLI exit 11).
var ErrHitNotMine = errors.New("bead is not claimed by this actor")

// ContainerHitParams configures ContainerHit.
type ContainerHitParams struct {
	Dir        string
	Bead       string
	Actor      string
	Scratchpad string // validated with CheckScratchpad
}

// ContainerHitResult is the outcome of ContainerHit.
type ContainerHitResult struct {
	Outcome       string   `json:"outcome"`
	ID            string   `json:"id"`
	Hits          int      `json:"hits"`
	Reason        string   `json:"reason"`
	Priority      int      `json:"priority"`
	ChildPriority string   `json:"child_priority"` // a number, or none
	Claim         string   `json:"claim"`          // released | held
	CommentFailed bool     `json:"comment_failed,omitempty"`
	Evidence      []string `json:"evidence,omitempty"`
}

type hitState struct {
	Consecutive int      `json:"consecutive"`
	Demoted     []string `json:"demoted"`
}

// HitsPath is the actor's own state file inside the scratchpad.
func HitsPath(scratchpad, actor string) string {
	return filepath.Join(scratchpad, "container-hits."+actor+".json")
}

// ClearHits removes the actor's container-hit state (the claim-next path calls
// it on any outcome other than container-hit). A missing file is fine.
func ClearHits(scratchpad, actor string) error {
	err := os.Remove(HitsPath(scratchpad, actor))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// readHits loads the state. A missing file is zero hits; an unparsable one reads
// as consecutive = 3 so the next hit takes the demotion branch (conservative,
// never an unbounded release loop).
func readHits(path string) hitState {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return hitState{}
	}
	var st hitState
	if err != nil || json.Unmarshal(b, &st) != nil || st.Consecutive < 0 {
		return hitState{Consecutive: hitBudget}
	}
	return st
}

func writeHits(path string, st hitState) error {
	if st.Demoted == nil {
		st.Demoted = []string{}
	}
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return writeAtomic(path, b)
}

// ContainerHit is the whole container-guard response in one call: the first
// three hits release the claim; the fourth demotes the container below its
// live children (a numerically larger priority, never a raise) and releases it
// in the SAME bd update; a hit on an already-demoted bead, or one that cannot
// be demoted, is stuck with the claim held.
func ContainerHit(ctx context.Context, d Deps, p ContainerHitParams) (ContainerHitResult, error) {
	if err := CheckScratchpad(p.Scratchpad, os.Getenv); err != nil {
		return ContainerHitResult{}, err
	}
	c := bd.Client{R: d.runner()}
	res := ContainerHitResult{ID: p.Bead, ChildPriority: "none"}
	b, err := c.ShowFull(ctx, p.Dir, p.Bead)
	if err != nil {
		if isNotFound(err) {
			return res, fmt.Errorf("%w: %s", ErrNotFound, p.Bead)
		}
		return res, fmt.Errorf("%w: %v", ErrBDUnavailable, err)
	}
	res.Priority = b.Priority
	path := HitsPath(p.Scratchpad, p.Actor)
	st := readHits(path)
	prior := st.Consecutive
	st.Consecutive++
	res.Hits = st.Consecutive

	guard := bd.UpdateOpts{
		Status: "open", ClearAssignee: true, IfAssignee: p.Actor, IfAssigneeSet: true, Actor: p.Actor,
	}
	save := func() {
		if werr := writeHits(path, st); werr != nil {
			fmt.Fprintf(os.Stderr, "pb: warning: cannot write %s: %v\n", path, werr)
		}
	}
	notMine := func() (ContainerHitResult, error) {
		// A previous run of this verb may already have released it (crash between
		// the update and the state write): recognise that, increment nothing.
		cur, rerr := c.ShowFull(ctx, p.Dir, p.Bead)
		if rerr == nil && cur.Status == "open" && cur.Assignee == "" {
			res.Outcome, res.Reason, res.Claim, res.Hits = HitReclaim, "already-released", "released", prior
			return res, nil
		}
		res.Outcome = HitNotMine
		return res, ErrHitNotMine
	}

	if st.Consecutive <= hitBudget {
		switch err := c.Update(ctx, p.Dir, p.Bead, guard); {
		case err == nil:
		case errors.Is(err, bd.ErrPrecondition):
			return notMine()
		default:
			return res, fmt.Errorf("%w: %v", ErrBDUnavailable, err)
		}
		res.Outcome, res.Reason, res.Claim = HitReclaim, "budget", "released"
		save()
		return res, nil
	}

	kids, err := c.Children(ctx, p.Dir, p.Bead)
	if err != nil {
		return res, fmt.Errorf("%w: %v", ErrBDUnavailable, err)
	}
	n, live := 0, false
	for _, k := range kids {
		if k.Status == "closed" {
			continue
		}
		if !live || k.Priority < n {
			n, live = k.Priority, true
		}
	}
	if live {
		res.ChildPriority = strconv.Itoa(n)
	}
	stuck := func(reason string) (ContainerHitResult, error) {
		res.Outcome, res.Reason, res.Claim = HitStuck, reason, "held"
		for _, k := range kids {
			res.Evidence = append(res.Evidence, fmt.Sprintf("child %s %s P%d", k.ID, k.Status, k.Priority))
		}
		if len(kids) == 0 {
			res.Evidence = append(res.Evidence, "container note: "+b.Notes)
		}
		save()
		return res, ErrHitStuck
	}
	switch {
	case slices.Contains(st.Demoted, p.Bead):
		return stuck("post-demotion")
	case !live || n <= b.Priority:
		return stuck("no-demotion-possible")
	}
	dem := guard
	dem.Priority = strconv.Itoa(n)
	switch err := c.Update(ctx, p.Dir, p.Bead, dem); {
	case err == nil:
	case errors.Is(err, bd.ErrPrecondition):
		return notMine()
	default:
		return res, fmt.Errorf("%w: %v", ErrBDUnavailable, err)
	}
	res.Outcome, res.Reason, res.Claim = HitReclaim, "demoted", "released"
	text := fmt.Sprintf("container-guard: demoted P%d to P%d after 4 consecutive claims; children at P%d", b.Priority, n, n)
	if cerr := c.Comment(ctx, p.Dir, p.Bead, text, p.Actor); cerr != nil {
		res.CommentFailed = true
	}
	st.Demoted = append(st.Demoted, p.Bead)
	save()
	return res, nil
}
