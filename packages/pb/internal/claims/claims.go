// Package claims releases the claims of dormant loop sessions: an in_progress
// bead whose assignee is a <session-uuid>-drain, -unblock or -unstick actor
// (the shapes `pb actor` produces) whose session has no live process and whose
// transcript has been idle for the threshold.
package claims

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/phillipgreenii/pb/internal/bd"
	"github.com/phillipgreenii/pb/internal/run"
)

// DefaultThreshold is how long a dead session's transcript must have been idle.
const DefaultThreshold = 6 * time.Hour

// psTimeout bounds each `ps` probe.
const psTimeout = 10 * time.Second

// loopActorRe matches ONLY the actor shapes `pb actor --role drain|unblock`
// produces, plus the -unstick actor a manual /pb:unstick-beads run uses. Any
// other assignee (a person, a pg-router pool actor such as
// pgii-pool__drain-pg2, a -handoff actor) never matches.
var loopActorRe = regexp.MustCompile(`^([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})-(drain|unblock|unstick)$`)

// SessionID returns the session uuid of a loop actor, or "" when assignee is
// not a -drain/-unblock/-unstick actor.
func SessionID(assignee string) string {
	m := loopActorRe.FindStringSubmatch(assignee)
	if m == nil {
		return ""
	}
	return m[1]
}

// Params selects one pass.
type Params struct {
	Dir         string        // tracker root for bd -C (empty: bd's own resolution)
	Actor       string        // actor id for the bd comment and update
	SessionsDir string        // ~/.claude/sessions
	ProjectsDir string        // ~/.claude/projects
	Threshold   time.Duration // transcript idle time needed to release
	Now         time.Time
	DryRun      bool
}

// Outcome values of one candidate.
const (
	OutcomeReleased  = "released"
	OutcomeWouldFree = "would-release"
	OutcomeLive      = "skipped-live"
	OutcomeIdleFresh = "skipped-fresh"
	OutcomeChanged   = "skipped-changed"
)

// Row is the result for one claimed bead.
type Row struct {
	Bead     string `json:"bead"`
	Assignee string `json:"assignee"`
	Session  string `json:"session"`
	Outcome  string `json:"outcome"`
	Idle     string `json:"idle_since,omitempty"`
}

type claimRow struct {
	ID       string `json:"id"`
	Assignee string `json:"assignee"`
}

// ListInProgress lists every in_progress bead with its assignee.
func listInProgress(ctx context.Context, r run.Runner, dir string) ([]claimRow, error) {
	args := []string{}
	if dir != "" {
		args = append(args, "-C", dir)
	}
	args = append(args, "list", "--status", "in_progress", "-n", "0", "--json")
	res, err := r.Run(ctx, "bd", args, run.Options{Env: append(os.Environ(), "BD_JSON_ENVELOPE=1"), Timeout: bd.ReadyTimeout})
	if err != nil {
		return nil, fmt.Errorf("bd list --status in_progress: %w", err)
	}
	raw := json.RawMessage(res.Stdout)
	var env map[string]json.RawMessage
	if json.Unmarshal(raw, &env) == nil {
		if d, ok := env["data"]; ok {
			raw = d
		}
	}
	var rows []claimRow
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, fmt.Errorf("parse bd list json: %w", err)
	}
	return rows, nil
}

type sessionRecord struct {
	PID       int    `json:"pid"`
	SessionID string `json:"sessionId"`
	ProcStart string `json:"procStart"`
}

// normTime collapses whitespace so `ps -o lstart=` ("Fri Dec  8 ...", padded
// day) and the session record's procStart compare equal.
func normTime(s string) string { return strings.Join(strings.Fields(s), " ") }

// sessionLive reports whether a session record for id has a running pid whose
// start time matches the record's procStart. A reused pid (different start
// time) counts as dead.
func sessionLive(ctx context.Context, r run.Runner, sessionsDir, id string) (bool, error) {
	files, err := filepath.Glob(filepath.Join(sessionsDir, "*.json"))
	if err != nil {
		return false, err
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var rec sessionRecord
		if json.Unmarshal(b, &rec) != nil || rec.SessionID != id || rec.PID <= 0 {
			continue
		}
		res, err := r.Run(ctx, "ps", []string{"-o", "lstart=", "-p", fmt.Sprint(rec.PID)}, run.Options{Timeout: psTimeout})
		if err != nil {
			continue // no such pid (ps exits 1): dead
		}
		got := normTime(res.Stdout)
		if got != "" && got == normTime(rec.ProcStart) {
			return true, nil
		}
	}
	return false, nil
}

// transcriptMTime returns the newest mtime of ~/.claude/projects/*/<id>.jsonl,
// and false when there is none.
func transcriptMTime(projectsDir, id string) (time.Time, bool) {
	files, _ := filepath.Glob(filepath.Join(projectsDir, "*", id+".jsonl"))
	var newest time.Time
	found := false
	for _, f := range files {
		if st, err := os.Stat(f); err == nil && (!found || st.ModTime().After(newest)) {
			newest, found = st.ModTime(), true
		}
	}
	return newest, found
}

// ReclaimDormant runs one pass and returns a row per loop-actor claim.
func ReclaimDormant(ctx context.Context, r run.Runner, p Params) ([]Row, error) {
	rows, err := listInProgress(ctx, r, p.Dir)
	if err != nil {
		return nil, err
	}
	c := bd.Client{R: r}
	liveCache := map[string]bool{}
	var out []Row
	var firstErr error
	for _, b := range rows {
		id := SessionID(b.Assignee)
		if id == "" {
			continue
		}
		row := Row{Bead: b.ID, Assignee: b.Assignee, Session: id}
		live, seen := liveCache[id]
		if !seen {
			live, err = sessionLive(ctx, r, p.SessionsDir, id)
			if err != nil {
				return out, err
			}
			liveCache[id] = live
		}
		if live {
			row.Outcome = OutcomeLive
			out = append(out, row)
			continue
		}
		mt, found := transcriptMTime(p.ProjectsDir, id)
		idle := "no transcript found"
		if found {
			idle = mt.UTC().Format(time.RFC3339)
			row.Idle = idle
			if p.Now.Sub(mt) < p.Threshold {
				row.Outcome = OutcomeIdleFresh
				out = append(out, row)
				continue
			}
		}
		if p.DryRun {
			row.Outcome = OutcomeWouldFree
			out = append(out, row)
			continue
		}
		text := fmt.Sprintf("session %s has no live process; transcript idle since %s; dormant, may resume", id, idle)
		if err := c.Comment(ctx, p.Dir, b.ID, text, p.Actor); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		err := c.Update(ctx, p.Dir, b.ID, bd.UpdateOpts{
			Status: "open", ClearAssignee: true, IfAssignee: b.Assignee, IfAssigneeSet: true, Actor: p.Actor,
		})
		switch {
		case err == nil:
			row.Outcome = OutcomeReleased
		case isPrecondition(err):
			row.Outcome = OutcomeChanged // the owner or another reclaimer changed it meanwhile
		default:
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		out = append(out, row)
	}
	return out, firstErr
}

func isPrecondition(err error) bool { return errors.Is(err, bd.ErrPrecondition) }
