package store

import (
	"context"
	"encoding/json"
	"fmt"
)

// MetaKeyPRSweepLastRun is the meta key that holds the outcome of the last
// heartbeat PR age sweep that selected a PR (docs/behavior/pg-desk/changes.md,
// "PR age sweep for open anchors"). It is one JSON document so a reader sees one
// pass's counts together.
const MetaKeyPRSweepLastRun = "prsweep.last_run"

// PRSweepErrorMax is the most characters of the first failure's error text that
// is stored.
const PRSweepErrorMax = 200

// PRSweepRun is what the last PR age sweep that selected a PR did.
type PRSweepRun struct {
	// At is the RFC 3339 UTC time the pass finished.
	At        string `json:"at"`
	Selected  int    `json:"selected"`
	Refreshed int    `json:"refreshed"`
	Announced int    `json:"announced"`
	Failed    int    `json:"failed"`
	// StoppedBy is "" or "budget".
	StoppedBy string `json:"stopped_by"`
	// FirstError is the first failure's error text, truncated; "" when none.
	FirstError string `json:"first_error"`
}

// truncateRunes cuts s to at most max runes, marking a cut with "...".
func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "..."
}

// RecordPRSweepRun persists the outcome of a sweep pass. A pass that selected
// no PR records nothing, so the last-run line keeps describing the last pass
// that did work. It reports whether a row was written.
func (s *Store) RecordPRSweepRun(ctx context.Context, r PRSweepRun) (bool, error) {
	if r.Selected <= 0 {
		return false, nil
	}
	r.FirstError = truncateRunes(r.FirstError, PRSweepErrorMax)
	b, err := json.Marshal(r)
	if err != nil {
		return false, fmt.Errorf("store: encode pr sweep last run: %w", err)
	}
	if err := s.SetMeta(ctx, MetaKeyPRSweepLastRun, string(b)); err != nil {
		return false, err
	}
	return true, nil
}

// LastPRSweepRun returns the persisted outcome of the last recorded sweep, with
// found=false when none has been recorded. An unreadable value is an error.
func (s *Store) LastPRSweepRun(ctx context.Context) (r PRSweepRun, found bool, err error) {
	v, found, err := s.GetMeta(ctx, MetaKeyPRSweepLastRun)
	if err != nil || !found {
		return PRSweepRun{}, false, err
	}
	if err := json.Unmarshal([]byte(v), &r); err != nil {
		return PRSweepRun{}, false, fmt.Errorf("store: decode meta %q: %w", MetaKeyPRSweepLastRun, err)
	}
	return r, true, nil
}
