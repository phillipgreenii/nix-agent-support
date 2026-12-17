// Package closekind classifies how a PR that is no longer open closed: merged,
// by the operator, by a timeout-cleanup account named in the configuration
// (auto-timeout), or unknown. It is pure: the closer comes from the PR snapshot
// and the rules from the configuration.
package closekind

import (
	"encoding/json"
	"strings"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
)

// The close kinds (pg-desk.view/v1 decorations.close_kind). A PR that is open
// has no close kind.
const (
	// KindMerged: the PR merged. It always wins: a merged PR also carries a
	// close event.
	KindMerged = "merged"
	// KindOperator: the PR was closed by an account no auto_close_bot_rules
	// entry names for its repository.
	KindOperator = "operator"
	// KindAutoTimeout: the closer matches an auto_close_bot_rules entry for the
	// PR's repository, a timeout cleanup, not an operator decision.
	KindAutoTimeout = "auto-timeout"
	// KindUnknown: the PR is closed but the closer is missing or unreadable.
	// Nothing is guessed.
	KindUnknown = "unknown"
)

// Info is what the composite view reports of how a PR closed.
type Info struct {
	Kind    string
	By      string
	At      string
	EventID string
}

// prFields is the decoded subset of schema.PR the classification reads.
type prFields struct {
	Repo          string `json:"repo"`
	State         string `json:"state"`
	Merged        bool   `json:"merged"`
	ClosedBy      string `json:"closed_by"`
	ClosedAt      string `json:"closed_at"`
	ClosedEventID string `json:"closed_event_id"`
}

// Of classifies how the PR in snapshot (pg-connector's pr show JSON) closed,
// from the configured auto_close_bot_rules. It returns the zero value for a PR
// that is open or whose state is unknown, and for an undecodable snapshot. A
// closer login matches a rule case-insensitively whatever its account type.
func Of(snapshot json.RawMessage, rules []config.AutoCloseBotRule) Info {
	var s prFields
	if len(snapshot) == 0 || json.Unmarshal(snapshot, &s) != nil {
		return Info{}
	}
	state := strings.ToLower(s.State)
	info := Info{By: s.ClosedBy, At: s.ClosedAt, EventID: s.ClosedEventID}
	switch {
	case s.Merged || state == "merged":
		info.Kind = KindMerged
	case state != "closed":
		return Info{}
	case s.ClosedBy == "":
		info.Kind = KindUnknown
	case matches(rules, s.ClosedBy, s.Repo):
		info.Kind = KindAutoTimeout
	default:
		info.Kind = KindOperator
	}
	return info
}

func matches(rules []config.AutoCloseBotRule, login, repo string) bool {
	for _, r := range rules {
		if !strings.EqualFold(strings.TrimSpace(r.Login), login) {
			continue
		}
		for _, rr := range r.Repos {
			if strings.EqualFold(strings.TrimSpace(rr), repo) {
				return true
			}
		}
	}
	return false
}
