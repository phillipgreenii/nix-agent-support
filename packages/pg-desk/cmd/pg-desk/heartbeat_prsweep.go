package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	apievent "github.com/phillipgreenii/pg-router/api/event"
	"github.com/phillipgreenii/x/cmdrun"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/connector"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

// The heartbeat's PR age sweep (docs/behavior/pg-desk/changes.md, "PR age
// sweep for open anchors"). The daemon feeds the PR lane with change events
// only, so a quiet PR is never re-read on its own, and a lost `merged` or
// `closed` hydration leaves the store saying "open" with an open anchor for
// ever. The sweep re-hydrates, oldest first, the open-anchor PRs whose last
// hydration is older than sweep.max_age, which is the same age bound the thread
// sweep uses. It is the recovery the pg_desk_pr_open_anchor_oldest_hydration_age_seconds
// alert asks for, run for the operator instead of by hand with `pg-desk pr
// refresh`. Like the catch-up it MUST NOT make a heartbeat late or missed, so
// it is bounded in rows and in time and never fails the heartbeat.
const (
	// PRSweepMaxRows is the most PRs one heartbeat re-hydrates. A heartbeat
	// runs each minute, so this is a rate, not a backlog limit: at 3 a minute
	// 180 open-anchor PRs a hour are swept, far above what sweep.max_age needs.
	PRSweepMaxRows = 3
	// PRSweepBudget is the cap of the sweep's time budget: all the period leaves
	// once the ledger read and the margin are kept free, so a heartbeat that
	// reaches the sweep at once can spend it; a later start leaves less (see
	// prSweepBudgetLeft). It was 10 s, which cancelled the re-read of a hidden
	// finished PR (its pr show takes about that long) every time, so the PR never
	// closed its anchor and only stepped aside for PRSweepRetryAfter.
	PRSweepBudget = heartbeatPeriod - heartbeatLedgerShowTimeout - catchUpMargin
	// PRSweepRetryAfter is how long a PR whose hydration just failed is left
	// alone, so one PR that keeps failing does not hold the front of the queue.
	PRSweepRetryAfter = 30 * time.Minute
)

// prSweepBudgetLeft is the time the sweep may run when the heartbeat began at
// start and it is now: PRSweepBudget, cut so that the step after it (the ledger
// read) plus catchUpMargin still finishes inside the period. A result below
// catchUpMinBudget means skip.
func prSweepBudgetLeft(start, now time.Time) time.Duration {
	left := heartbeatPeriod - heartbeatLedgerShowTimeout - catchUpMargin - now.Sub(start)
	if left > PRSweepBudget {
		return PRSweepBudget
	}
	return left
}

// prSweepOutcome is what one sweep pass did.
type prSweepOutcome struct {
	selected, refreshed, announced, failed int
	// stoppedBy is "" or "budget".
	stoppedBy string
	// firstErr is the first failure's error text, "" when none failed.
	firstErr string
	// calls counts the sweep's side-effect calls by (site, callee, reason).
	calls map[sweepCall]int
}

// The sites and callees the calls trailer reports.
const (
	siteAnnounce  = "pr-sweep.announce"
	siteRefresh   = "pr-sweep.refresh"
	calleeRouter  = "pg-router"
	calleeConnect = "pg-connector"
	// reasonRefused is the reason of a callee that ran but answered degraded;
	// cmdrun.Reason never returns it.
	reasonRefused = "refused"
)

// sweepCall is one trailer entry key.
type sweepCall struct{ Site, Callee, Reason string }

// noteCall counts one call with its outcome.
func (o *prSweepOutcome) noteCall(site, callee, reason string) {
	if o.calls == nil {
		o.calls = map[sweepCall]int{}
	}
	o.calls[sweepCall{site, callee, reason}]++
}

// errReason classifies a call error: the Result it carries when it has one
// (cmdrun.Reason), else cmdrun.ReasonOf.
func errReason(err error) string {
	var ce *connector.CallError
	if errors.As(err, &ce) {
		return cmdrun.Reason(ce.Result)
	}
	return cmdrun.ReasonOf(err)
}

// callsTrailer is the heartbeat's last stdout line: one JSON object with the
// sweep's calls, "" when it made none.
func (o *prSweepOutcome) callsTrailer() string {
	if len(o.calls) == 0 {
		return ""
	}
	type entry struct {
		Site   string `json:"site"`
		Callee string `json:"callee"`
		Reason string `json:"reason"`
		N      int    `json:"n"`
	}
	entries := make([]entry, 0, len(o.calls))
	for k, n := range o.calls {
		entries = append(entries, entry{k.Site, k.Callee, k.Reason, n})
	}
	sort.Slice(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if a.Site != b.Site {
			return a.Site < b.Site
		}
		if a.Callee != b.Callee {
			return a.Callee < b.Callee
		}
		return a.Reason < b.Reason
	})
	b, err := json.Marshal(map[string]any{"calls": entries})
	if err != nil {
		return ""
	}
	return string(b)
}

// noteFailure counts one failed PR and keeps the first failure's text.
func (o *prSweepOutcome) noteFailure(err error, degraded string) {
	o.failed++
	if o.firstErr != "" {
		return
	}
	switch {
	case err != nil:
		o.firstErr = errReason(err) + ": " + err.Error()
	case degraded != "":
		o.firstErr = reasonRefused + ": degraded: " + degraded
	}
}

// runPRSweep is the heartbeat's PR sweep step. It never returns an error: a
// problem is at most one stderr line.
func runPRSweep(cmd *cobra.Command, st *store.Store, start time.Time) {
	errOut := cmd.ErrOrStderr()
	if Version == "dev" {
		return
	}
	budget := prSweepBudgetLeft(start, heartbeatClock())
	if budget < catchUpMinBudget {
		_, _ = fmt.Fprintf(errOut, "heartbeat: pr age sweep skipped: the period has %s left\n", budget.Round(time.Second))
		return
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), budget)
	defer cancel()
	out, err := prSweep(ctx, cmd, st, PRSweepMaxRows)
	if trailer := out.callsTrailer(); trailer != "" {
		defer func() { _, _ = fmt.Fprintln(cmd.OutOrStdout(), trailer) }()
	}
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "heartbeat: pr age sweep: %v\n", err)
		return
	}
	if out.selected > 0 {
		run := store.PRSweepRun{
			At: heartbeatClock().UTC().Format(time.RFC3339), Selected: out.selected, Refreshed: out.refreshed,
			Announced: out.announced, Failed: out.failed, StoppedBy: out.stoppedBy, FirstError: out.firstErr,
		}
		if _, rerr := st.RecordPRSweepRun(cmd.Context(), run); rerr != nil {
			_, _ = fmt.Fprintf(errOut, "heartbeat: pr age sweep: record last run: %v\n", rerr)
		}
	}
	if out.selected > 0 || out.failed > 0 || out.stoppedBy != "" {
		_, _ = fmt.Fprintf(errOut, "heartbeat: pr age sweep: %d selected, %d refreshed, %d announced, %d failed (stopped by %q)\n",
			out.selected, out.refreshed, out.announced, out.failed, out.stoppedBy)
	}
}

// prSweepEvent builds the pr.changed event that has the pr-change role hydrate
// and decide one hidden finished PR. The event id carries the hour, so the
// router folds a repeat inside it.
func prSweepEvent(id string, now time.Time) (string, error) {
	bucket := strconv.FormatInt(now.Unix()/3600, 10)
	h := fnv.New64a()
	_, _ = h.Write([]byte(id + "|pr-sweep|" + bucket))
	suffix := fmt.Sprintf("%012x", h.Sum64()&0xffffffffffff)
	if suffix == "000000000000" {
		suffix = "000000000001"
	}
	b, err := apievent.Encode(apievent.Event{
		ID:        "pr-sweep:" + id + "@" + bucket,
		Type:      "pr.changed",
		At:        now.UTC().Format(time.RFC3339),
		ExpiresAt: now.UTC().Add(focusAnnounceTTL).Format(time.RFC3339),
		Payload: itemPayload(apievent.Item{
			ID:    id + "@" + suffix,
			Type:  "pr",
			Title: id,
			Metadata: map[string]any{
				"entity_type": "pr",
				"entity_id":   id,
				"kinds":       []string{"pr_sweep"},
				"origin":      "pg-desk",
			},
		}),
	})
	return string(b), err
}

// prSweep re-hydrates at most maxRows open-anchor PRs whose last hydration is
// older than sweep.max_age, oldest first, stopping between rows when ctx is
// done. Each PR is read through refreshEntity (the one hydration path a
// targeted refresh uses), so a failed or degraded read writes nothing and the
// PR stays due; the attempt time is stamped before the read so a failing PR
// steps aside for PRSweepRetryAfter.
func prSweep(ctx context.Context, cmd *cobra.Command, st *store.Store, maxRows int) (prSweepOutcome, error) {
	var out prSweepOutcome
	cfg, err := deskConfigLoad(ctx)
	if err != nil {
		return out, fmt.Errorf("load config: %w", err)
	}
	if len(cfg.Repos) == 0 {
		return out, errors.New("no repository configured")
	}
	repo := cfg.PrimaryRepo()
	if err := requireNewSchemaForTypedVerb(ctx, st); err != nil {
		return out, err
	}
	// A second sweep skips rather than queueing behind this one.
	unlock, err := store.NewLocker(store.LockerOptions{LockDir: filepath.Dir(st.Path()), Timeout: time.Millisecond}).Lock(repo, "pr-sweep", "heartbeat")
	if err != nil {
		if errors.Is(err, store.ErrLockTimeout) {
			return out, nil
		}
		return out, err
	}
	defer unlock()

	now := heartbeatClock()
	due, err := st.SweepPRAnchorsDetailed(ctx, now, cfg.SweepMaxAge(), PRSweepRetryAfter, maxRows)
	if err != nil {
		return out, err
	}
	out.selected = len(due)
	for _, d := range due {
		id := d.ID
		if ctx.Err() != nil {
			out.stoppedBy = "budget"
			break
		}
		attempt := heartbeatClock().UTC().Format(time.RFC3339Nano)
		if err := st.SetEntityReadTimes(ctx, repo, entityTypePR, id, &attempt, nil); err != nil && !errors.Is(err, store.ErrNoEntity) {
			return out, err
		}
		if d.HiddenFinished {
			// A re-hydration of a stored-finished PR writes no change, so no event
			// reaches the pr-change role and the decider never runs its closure
			// rule. Announce the PR to the router instead: the role hydrates and
			// decides it. hydrated_at stays put, so a failed announcement or
			// decision leaves the PR due again after PRSweepRetryAfter.
			ev, eerr := prSweepEvent(id, now)
			if eerr == nil {
				eerr = focusInject(ctx, ev)
				out.noteCall(siteAnnounce, calleeRouter, errReason(eerr))
			}
			if eerr != nil {
				out.noteFailure(eerr, "")
				continue
			}
			out.announced++
			continue
		}
		res, herr := refreshEntity(ctx, cfg, st, entityTypePR, id)
		switch {
		case herr != nil:
			out.noteCall(siteRefresh, calleeConnect, errReason(herr))
		case res.Degraded != "":
			out.noteCall(siteRefresh, calleeConnect, reasonRefused)
		default:
			out.noteCall(siteRefresh, calleeConnect, cmdrun.ReasonOK)
		}
		if herr != nil || res.Degraded != "" {
			out.noteFailure(herr, res.Degraded)
			continue
		}
		out.refreshed++
	}
	return out, nil
}
