package drain

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/phillipgreenii/pb/internal/bd"
	"github.com/phillipgreenii/pb/internal/run"
)

// Reasons of a refused stamp.
const (
	StampMismatch  = "mismatch"
	StampStale     = "stale"
	StampMalformed = "malformed"
	StampNoDocket  = "no-docket"
)

// ErrStampRefused: the packet's curation stamp is refused (CLI exit 29).
var ErrStampRefused = errors.New("stamp refused")

// ErrStampIncomplete: the bead is deferred and released, but the docket comment
// or pd_stale could not be written, or there is no docket (CLI exit 30).
var ErrStampIncomplete = errors.New("deferred and released, but the docket record is incomplete")

var intRe = regexp.MustCompile(`^[0-9]+$`)

// revState classifies one metadata value read as json.RawMessage.
type revState int

const (
	revAbsent revState = iota
	revOK
	revMalformed
)

// parseRev reads a stamp value as an integer. A JSON number or a string holding
// digits is accepted ("3" and 3); null or absent is revAbsent; a float, an
// object or a non-numeric string is revMalformed.
func parseRev(raw json.RawMessage, present bool) (int, revState) {
	t := bytes.TrimSpace(raw)
	if !present || len(t) == 0 || string(t) == "null" {
		return 0, revAbsent
	}
	lit := string(t)
	if t[0] == '"' {
		var sv string
		if json.Unmarshal(t, &sv) != nil {
			return 0, revMalformed
		}
		lit = sv
	}
	if !intRe.MatchString(lit) {
		return 0, revMalformed
	}
	n, err := strconv.Atoi(lit)
	if err != nil {
		return 0, revMalformed
	}
	return n, revOK
}

func metaSet(m map[string]json.RawMessage, k string) bool {
	raw, ok := m[k]
	if !ok {
		return false
	}
	switch strings.TrimSpace(string(raw)) {
	case "", "null", `""`, "false":
		return false
	}
	return true
}

// StampCheckParams configures StampCheck.
type StampCheckParams struct {
	Dir  string
	Bead string
}

// StampCheckResult is the outcome of StampCheck.
type StampCheckResult struct {
	Curated      string `json:"curated"`         // yes | no
	Stamp        string `json:"stamp,omitempty"` // current | refused
	Reason       string `json:"reason,omitempty"`
	PdCuratedRev string `json:"pd_curated_rev,omitempty"`
	PdRev        string `json:"pd_rev,omitempty"`
	Docket       string `json:"docket,omitempty"`
	PdStale      string `json:"pd_stale,omitempty"` // set | unset
}

func revText(n int, st revState) string {
	if st != revOK {
		return "?"
	}
	return strconv.Itoa(n)
}

// StampCheck decides whether a bead's plan-decompose curation stamp is current:
// metadata.pd_curated_rev against the parent docket's pd_rev, compared as
// numbers, plus the packet's pd_stale. Read-only.
func StampCheck(ctx context.Context, d Deps, p StampCheckParams) (StampCheckResult, error) {
	c := bd.Client{R: d.runner()}
	b, err := showBead(ctx, c, p.Dir, p.Bead)
	if err != nil {
		return StampCheckResult{}, err
	}
	return stampOf(ctx, c, p.Dir, b)
}

func showBead(ctx context.Context, c bd.Client, dir, id string) (bd.FullBead, error) {
	b, err := c.ShowFull(ctx, dir, id)
	if err != nil {
		if isNotFound(err) {
			return b, fmt.Errorf("%w: %s", ErrNotFound, id)
		}
		return b, fmt.Errorf("%w: %v", ErrBDUnavailable, err)
	}
	return b, nil
}

func stampOf(ctx context.Context, c bd.Client, dir string, b bd.FullBead) (StampCheckResult, error) {
	raw, present := b.Metadata["pd_curated_rev"]
	cur, cst := parseRev(raw, present)
	if cst == revAbsent {
		return StampCheckResult{Curated: "no"}, nil
	}
	res := StampCheckResult{Curated: "yes", PdCuratedRev: revText(cur, cst), PdRev: "?", Docket: "?", PdStale: "unset"}
	if metaSet(b.Metadata, "pd_stale") {
		res.PdStale = "set"
	}
	refuse := func(reason string) (StampCheckResult, error) {
		res.Stamp, res.Reason = "refused", reason
		return res, ErrStampRefused
	}
	if cst == revMalformed {
		return refuse(StampMalformed)
	}
	if b.Parent == "" {
		return refuse(StampNoDocket)
	}
	res.Docket = b.Parent
	dk, err := showBead(ctx, c, dir, b.Parent)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return refuse(StampNoDocket)
		}
		return res, err
	}
	rraw, rpresent := dk.Metadata["pd_rev"]
	rev, rst := parseRev(rraw, rpresent)
	switch rst {
	case revAbsent:
		return refuse(StampNoDocket)
	case revMalformed:
		return refuse(StampMalformed)
	}
	res.PdRev = strconv.Itoa(rev)
	switch {
	case cur != rev:
		return refuse(StampMismatch)
	case res.PdStale == "set":
		return refuse(StampStale)
	}
	res.Stamp = "current"
	return res, nil
}

// StampRefuseParams configures StampRefuse.
type StampRefuseParams struct {
	Dir           string
	Bead          string
	Repo          string // absolute canonical clone
	Actor         string
	Branch        string
	DocketComment string // auto | skip
}

// StampRefuseResult is the outcome of StampRefuse.
type StampRefuseResult struct {
	Outcome       string `json:"outcome"` // deferred | not-mine
	Reclaim       string `json:"reclaim,omitempty"`
	PdStale       string `json:"pd_stale,omitempty"`       // set | kept | skipped
	DocketComment string `json:"docket_comment,omitempty"` // posted | already | skipped | failed | no-docket
	Released      string `json:"released"`                 // yes | no
	CommentText   string `json:"comment_text,omitempty"`
}

// StampRefuse parks a packet whose stamp check refused: it removes the worktree
// when safe, defers and releases the bead in ONE bd update (never status open,
// no label, no dependency), records pd_stale once, and leaves a deduplicated
// reconcile comment on the docket. It writes nothing for a bead another actor
// holds.
func StampRefuse(ctx context.Context, d Deps, p StampRefuseParams) (StampRefuseResult, error) {
	c := bd.Client{R: d.runner()}
	res := StampRefuseResult{Reclaim: "failed", PdStale: "skipped", DocketComment: "skipped", Released: "no"}
	b, err := showBead(ctx, c, p.Dir, p.Bead)
	if err != nil {
		return res, err
	}
	if b.Assignee != "" && b.Assignee != p.Actor {
		res.Outcome = ShowNotMine
		return res, ErrNotMine
	}
	if rr, rerr := Reclaim(ctx, d.runner(), ReclaimParams{
		RepoPath: p.Repo, BeadID: p.Bead, Branch: p.Branch, Actor: p.Actor, Dir: p.Dir,
	}); rerr == nil {
		res.Reclaim = rr.Outcome
	}

	raw, present := b.Metadata["pd_curated_rev"]
	cur, cst := parseRev(raw, present)
	var dk bd.FullBead
	rev, rst := 0, revAbsent
	haveDocket := false
	if b.Parent != "" {
		if got, derr := showBead(ctx, c, p.Dir, b.Parent); derr == nil {
			dk = got
			rraw, rp := dk.Metadata["pd_rev"]
			rev, rst = parseRev(rraw, rp)
			haveDocket = rst != revAbsent
		}
	}

	upd := bd.UpdateOpts{
		Status: "deferred", ClearAssignee: true, IfAssignee: b.Assignee, IfAssigneeSet: true, Actor: p.Actor,
	}
	if haveDocket && rst == revOK {
		if metaSet(b.Metadata, "pd_stale") {
			res.PdStale = "kept"
		} else {
			upd.SetMetadata = []string{"pd_stale=" + strconv.Itoa(rev)}
			res.PdStale = "set"
		}
	}
	switch uerr := c.Update(ctx, p.Dir, p.Bead, upd); {
	case uerr == nil:
	case errors.Is(uerr, bd.ErrPrecondition):
		res.Outcome, res.PdStale = ShowNotMine, "skipped"
		return res, ErrNotMine
	default:
		res.PdStale = "skipped"
		return res, fmt.Errorf("%w: %v", errDeferFailed, uerr)
	}
	res.Outcome, res.Released = "deferred", "yes"

	if !haveDocket {
		res.DocketComment = "no-docket"
		return res, ErrStampIncomplete
	}
	res.CommentText = fmt.Sprintf(
		"stamp check refused %s (pd_curated_rev=%s, pd_rev=%s): reconcile owed (stamp catch-up if the last reconcile completed)",
		p.Bead, revText(cur, cst), revText(rev, rst),
	)
	if p.DocketComment == "skip" {
		return res, nil
	}
	for _, cm := range dk.Comments {
		if strings.TrimSpace(cm.Text) == res.CommentText {
			res.DocketComment = "already"
			return res, nil
		}
	}
	if cerr := c.Comment(ctx, p.Dir, dk.ID, res.CommentText, p.Actor); cerr != nil {
		res.DocketComment = "failed"
		return res, ErrStampIncomplete
	}
	res.DocketComment = "posted"
	return res, nil
}

// errDeferFailed: the defer itself failed, nothing was released (CLI exit 1).
var errDeferFailed = errors.New("the defer failed, bead not released")

var _ = run.ErrStart
