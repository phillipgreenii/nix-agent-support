package rules

import (
	"fmt"
	"log"
	"strconv"
	"strings"

	"github.com/phillipgreenii/pg-decider/internal/action"
	"github.com/phillipgreenii/pg-decider/internal/view"
	"github.com/phillipgreenii/pg-decider/internal/workitem"
)

// The auto-timeout close note. pg-desk classifies a close as auto-timeout when
// the closer matches its auto_close_bot_rules for the PR's repository (the
// decider never classifies and holds no login list); all.closed then closes the
// anchor and children exactly as for any close and, in the same action list,
// writes ONE recovery comment on the anchor and records the close event's node
// id on the anchor. Nothing afterwards treats such a close as a special state:
// no deferral, no parked marker.

const (
	// anchorCloseKindAutoTimeout is the decorations.close_kind value of a
	// timeout-cleanup close.
	anchorCloseKindAutoTimeout = "auto-timeout"
	// anchorAutoClosedKey is the anchor metadata key holding the node id of the
	// close event the recovery comment was written for. It is the idempotency
	// marker: no comment is written for an event id already recorded, and a
	// later close of a reopened PR is a new event with a new id.
	anchorAutoClosedKey = "auto_closed_event_id"
)

// anchorRecoveryDue reports whether the view calls for a recovery comment on
// anchor: an auto-timeout close with a close event id not yet recorded on it. A
// view that classifies the close auto-timeout but names no event id gets no
// comment, because the marker could not be written and a retry would repeat it.
func anchorRecoveryDue(v *view.DeskView, anchor workitem.Item) bool {
	d := v.Decorations
	return d.CloseKind == anchorCloseKindAutoTimeout && d.ClosedEventID != "" &&
		anchor.Metadata[anchorAutoClosedKey] != d.ClosedEventID
}

// anchorRecoveryActions are the comment and the marker update, in that order,
// placed ahead of the closes. The comment depends on nothing; the marker
// requires the comment, so it is written only once the comment landed and a
// failed comment is retried without a duplicate, whatever the closes did.
func anchorRecoveryActions(v *view.DeskView, anchorID string, facts func() map[string]any) []action.Action {
	f := facts()
	f["close_kind"] = v.Decorations.CloseKind
	f["closed_event_id"] = v.Decorations.ClosedEventID
	return []action.Action{
		{
			Op: action.OpComment, Kind: string(workitem.KindAnchor), Target: anchorTarget(anchorID),
			Fields: action.Fields{Body: anchorRecoveryComment(v)}, Facts: f,
		},
		{
			Op: action.OpUpdate, Kind: string(workitem.KindAnchor), Target: anchorTarget(anchorID),
			Fields:        action.Fields{Metadata: map[string]string{anchorAutoClosedKey: v.Decorations.ClosedEventID}},
			Facts:         f,
			RequiresPrior: true,
		},
	}
}

// anchorRecoveryComment is the one comment: a one-line lead, a short fixed
// field list and the recovery steps. Commits are never named by SHA.
func anchorRecoveryComment(v *view.DeskView) string {
	s := v.Snapshot
	n := strconv.Itoa(s.Number)
	closer := v.Decorations.ClosedBy
	if closer == "" {
		closer = "the cleanup account"
	}
	title := strings.ReplaceAll(s.Title, `"`, `\"`)
	var b strings.Builder
	fmt.Fprintf(&b, "Closed by %s (timeout cleanup), not an operator decision. Restorable.\n\n", closer)
	fmt.Fprintf(&b, "PR: %s#%s\n", s.Repo, n)
	fmt.Fprintf(&b, "Head branch: %s\n", s.Branch)
	fmt.Fprintf(&b, "Base branch: %s\n", s.Base)
	fmt.Fprintf(&b, "Closed at: %s\n", v.Decorations.ClosedAt)
	fmt.Fprintf(&b, "Remote branch: deleted\n\n")
	fmt.Fprintf(&b, "To restore (GitHub reopens a PR only once its head branch exists again):\n")
	fmt.Fprintf(&b, "1. Fetch the PR's last head: git fetch origin refs/pull/%s/head\n", n)
	fmt.Fprintf(&b, "2. Use the local branch %s if it is still present; otherwise create it: git branch %s FETCH_HEAD\n", s.Branch, s.Branch)
	fmt.Fprintf(&b, "3. Push the branch: git push origin %s\n", s.Branch)
	fmt.Fprintf(&b, "4. Reopen: gh pr reopen %s -R %s\n", n, s.Repo)
	fmt.Fprintf(&b, "   If GitHub refuses, open a replacement: gh pr create --draft -R %s --base %s --head %s --title \"%s\"\n", s.Repo, s.Base, s.Branch, title)
	return b.String()
}

// anchorWarn logs a diagnostic; a variable so a test can capture it.
var anchorWarn = func(format string, args ...any) { log.Printf("pg-decider: all.closed: "+format, args...) }

// anchorWarnUnclassifiedClose logs when a closed (not merged) PR's close
// cannot be told apart from an operator close: the closer is unknown, or the
// view says auto-timeout without a close event id to key the comment on. The
// anchor and children close as for any close; nothing guesses.
func anchorWarnUnclassifiedClose(v *view.DeskView, st string) {
	if st != anchorPRStateClosed {
		return
	}
	d := v.Decorations
	switch {
	case d.CloseKind == "unknown":
		anchorWarn("%s#%d closed by an unknown closer; closing without a recovery comment", v.Snapshot.Repo, v.Snapshot.Number)
	case d.CloseKind == anchorCloseKindAutoTimeout && d.ClosedEventID == "":
		anchorWarn("%s#%d auto-timeout close without a close event id; closing without a recovery comment", v.Snapshot.Repo, v.Snapshot.Number)
	}
}
