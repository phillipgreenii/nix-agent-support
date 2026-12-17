package apply

import (
	"context"
	"fmt"
	"strings"

	"github.com/phillipgreenii/pg-decider/internal/action"
	"github.com/phillipgreenii/pg-decider/internal/workitem"
)

// The terminal sweep (pg2-w4as2e). all.closed is a pure rule of the view, so
// it plans closes only for the children the view links to the PR. A child filed
// under the anchor by a review session, or by the decider's own escalation
// path, carries no repo/pr_number and is not in the view; bd then refuses the
// anchor (open children) and any planned child that such a bead blocks. Rather
// than give the rule a tracker call, the apply layer, which already makes live
// reads for the focus hold, reads the anchor's live open children once, at the
// first all.closed close of the run, and closes every one of them itself, a
// blocker before the bead it blocks (bd refuses to close a blocked bead). The
// planned closes then find their target already closed and report applied
// without a second call. A failed live read falls back to the planned closes
// alone (the pre-sweep behavior); a child the sweep could not close is left to
// its planned close or to the anchor close, which report the bd refusal.
const anchorCloseRule = "all.closed"

// isTerminalClose reports whether a is one of all.closed's closes.
func isTerminalClose(a action.Action) bool {
	return a.Op == action.OpClose && a.Rule == anchorCloseRule
}

// terminalAnchor finds the anchor close among the run's actions.
func (r *runner) terminalAnchor() (string, bool) {
	for _, a := range r.in.Actions {
		if isTerminalClose(a) && a.Kind == string(workitem.KindAnchor) && a.Target != nil && *a.Target != "" {
			return *a.Target, true
		}
	}
	return "", false
}

// sweepAnchorChildren runs once per run, before the first all.closed close.
func (r *runner) sweepAnchorChildren(ctx context.Context, a action.Action) {
	if r.swept != nil {
		return
	}
	r.swept = map[string]bool{}
	anchorID, ok := r.terminalAnchor()
	if !ok {
		return
	}
	env := r.in.Env
	kids, err := liveChildren(ctx, env, anchorID)
	if err != nil {
		fmt.Fprintf(env.stderr(), "pg-decider: all.closed: live read of the children of %s failed, closing only the planned items: %v\n", anchorID, err)
		return
	}
	skip := map[string]bool{}
	if r.in.View != nil { // a focus bead is not the anchor's child, whatever its parent field says
		for _, it := range workitem.BuildIndex(r.in.View).ByKind(workitem.KindFocusItem) {
			skip[it.ID] = true
		}
	}
	var pending []string
	for _, id := range kids {
		if id != anchorID && !skip[id] {
			pending = append(pending, id)
		}
	}
	// Each round closes what bd accepts; a bead refused because it is blocked
	// is retried after its blocker closed. It ends when a round closes nothing.
	inAnchor := map[string]bool{anchorID: true}
	for _, id := range kids {
		inAnchor[id] = true
	}
	for len(pending) > 0 {
		var left []string
		for _, id := range pending {
			c := action.Action{Op: action.OpClose, Rule: anchorCloseRule, Target: &id, Fields: action.Fields{Description: a.Fields.Description}}
			if _, err := call(ctx, env, closeArgs(env, id, c)); err != nil {
				left = append(left, id)
				continue
			}
			r.swept[id] = true
			r.refresh(ctx, id)
		}
		if len(left) == len(pending) {
			r.escalateOutsideBlocker(ctx, anchorID, left, inAnchor)
			return
		}
		pending = left
	}
}

// Escalation of a child blocked from outside the anchor. When the children the
// sweep could not close are held by a bead that is not a child of the anchor,
// the sweep neither forces the close, drops the edge nor closes the outside
// bead (each would overwrite a person's open bead on a judgement call). It
// raises ONE escalation for the anchor and stops closing: the blocked children
// and the anchor are skipped, not failed, so the failure hook does not count a
// streak and escalate a second time. The escalation is unparented (a child of
// the anchor would be swept shut with it), carries the `escalated` label, and
// is recorded as a decider annotation holding the anchor id, so a later tick
// that reads the view finds it and files nothing.
const (
	anchorBlockedKey = "anchor_close_blocked"
	escalatedLabel   = "escalated"
)

// stuckChild is a child the sweep could not close and the open outside bead
// (or the stuck sibling) that holds it.
type stuckChild struct{ id, blocker string }

func (r *runner) escalateOutsideBlocker(ctx context.Context, anchorID string, left []string, inAnchor map[string]bool) {
	env := r.in.Env
	var stuck []stuckChild
	var first *stuckChild
	byID := map[string]bool{}
	for _, id := range left {
		byID[id] = true
	}
	deps := map[string][]string{}
	for _, id := range left {
		live, err := liveShow(ctx, env, id)
		if err != nil {
			fmt.Fprintf(env.stderr(), "pg-decider: all.closed: live read of %s failed, leaving its close to the planned item: %v\n", id, err)
			continue
		}
		for _, d := range live.Deps {
			if d.Type == "blocks" {
				deps[id] = append(deps[id], d.ID)
			}
		}
	}
	outside := map[string]string{} // child -> its open outside blocker
	for _, id := range left {
		for _, b := range deps[id] {
			if inAnchor[b] {
				continue
			}
			if bl, err := liveShow(ctx, env, b); err == nil && !strings.EqualFold(bl.State, "closed") {
				outside[id] = b
				break
			}
		}
	}
	// A child held only by a stuck sibling is stuck too.
	held := map[string]string{}
	for id, b := range outside {
		held[id] = b
	}
	for changed := true; changed; {
		changed = false
		for _, id := range left {
			if _, ok := held[id]; ok {
				continue
			}
			for _, b := range deps[id] {
				if byID[b] && held[b] != "" {
					held[id] = held[b]
					changed = true
					break
				}
			}
		}
	}
	for _, id := range left {
		if b, ok := held[id]; ok {
			sc := stuckChild{id: id, blocker: b}
			stuck = append(stuck, sc)
			if first == nil && outside[id] != "" {
				first = &stuck[len(stuck)-1]
			}
		}
	}
	if first == nil {
		return // no outside blocker: today's handling
	}
	if r.in.View != nil && r.in.View.Annotations.Decider[r.in.Type+"-decider"][anchorBlockedKey] == anchorID {
		r.markBlocked(anchorID, stuck, len(stuck) == len(left)) // already escalated on an earlier tick
		return
	}
	f := action.Fields{
		Title:     fmt.Sprintf("pg-decider: %s cannot close: %s is blocked by %s outside its anchor", r.in.ID, first.id, first.blocker),
		IssueType: "task",
		Description: fmt.Sprintf("The pull request %s is merged or closed, but its anchor %s cannot close: the child %s is blocked by %s, which is not a child of the anchor. "+
			"The decider did not force the close, drop the edge or close %s. Choose one:\n"+
			"- close %s if the merge made it moot;\n- reparent %s under the anchor if it is directly about this PR (it then closes with the anchor);\n"+
			"- drop the blocks edge from %s to %s;\n- force-close %s.\n",
			r.in.ID, anchorID, first.id, first.blocker, first.blocker, first.blocker, first.blocker, first.id, first.blocker, first.id),
		Labels: []string{escalatedLabel},
	}
	if _, err := CreateIssue(ctx, env, f); err != nil {
		fmt.Fprintf(env.stderr(), "pg-decider: all.closed: raising the escalation for %s failed, the planned closes report the bd refusal: %v\n", anchorID, err)
		return
	}
	if err := Annotate(ctx, env, r.in.Type, r.in.ID, "decider."+r.in.Type+"-decider."+anchorBlockedKey, anchorID); err != nil {
		fmt.Fprintf(env.stderr(), "pg-decider: all.closed: recording the escalation of %s failed (the next tick may file a second): %v\n", anchorID, err)
	}
	r.markBlocked(anchorID, stuck, len(stuck) == len(left))
}

// markBlocked makes the planned closes of the stuck children, and of the anchor
// when every unclosed child is stuck, report skipped-stale instead of calling
// bd for the refusal again.
func (r *runner) markBlocked(anchorID string, stuck []stuckChild, all bool) {
	r.blocked = map[string]bool{}
	for _, s := range stuck {
		r.blocked[s.id] = true
	}
	if all {
		r.blocked[anchorID] = true
	}
}
