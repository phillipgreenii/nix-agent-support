package drain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/phillipgreenii/pb/internal/run"
)

// ErrLandStopped: a stopped land exists for the branch (CLI exit 31).
var ErrLandStopped = errors.New("a stopped land exists for the branch")

// LandStatusParams configures LandStatus.
type LandStatusParams struct {
	Repo   string // absolute canonical clone
	Branch string // work branch (positional to pg-git-lander status)
}

// LandStopped is the part of one stopped[] entry of `pg-git-lander status
// --json` the verb prints.
type LandStopped struct {
	OpID      string   `json:"op_id"`
	Operation string   `json:"operation"`
	Branch    string   `json:"branch"`
	Stage     string   `json:"stage"`
	Reason    string   `json:"reason"`
	Next      []string `json:"next"`
}

// LandStatusResult is the outcome of LandStatus.
type LandStatusResult struct {
	Stopped string        `json:"stopped"` // none | yes
	Busy    string        `json:"busy"`    // yes | no
	Entries []LandStopped `json:"entries,omitempty"`
}

// LandStatus asks pg-git-lander whether a stopped land exists for the branch
// and prints the tool's own resume commands (next[]) as given. A lock held by
// a running land is information (busy=yes), never a stopped land.
func LandStatus(ctx context.Context, d Deps, p LandStatusParams) (LandStatusResult, error) {
	res := LandStatusResult{Stopped: "none", Busy: "no"}
	args := []string{"status"}
	if p.Branch != "" {
		args = append(args, p.Branch)
	}
	args = append(args, "--json", "--repo", p.Repo)
	out, err := d.runner().Run(ctx, "pg-git-lander", args, run.Options{})
	if err != nil {
		return res, toolErr("pg-git-lander status", err)
	}
	var doc struct {
		Stopped []struct {
			OpID      string   `json:"op_id"`
			Operation string   `json:"operation"`
			Branch    string   `json:"branch"`
			Stage     string   `json:"stage"`
			Reason    string   `json:"reason"`
			Next      []string `json:"next"`
		} `json:"stopped"`
		Locks []struct {
			State string `json:"state"`
		} `json:"locks"`
	}
	if err := json.Unmarshal([]byte(out.Stdout), &doc); err != nil {
		return res, fmt.Errorf("parse pg-git-lander status output: %w", err)
	}
	for _, l := range doc.Locks {
		if l.State == "running" {
			res.Busy = "yes"
		}
	}
	for _, s := range doc.Stopped {
		res.Entries = append(res.Entries, LandStopped(s))
	}
	if len(res.Entries) > 0 {
		res.Stopped = "yes"
		return res, ErrLandStopped
	}
	return res, nil
}
