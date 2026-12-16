package beads

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// HandbackLabelPrefix prefixes the per-session label that records one worker
// hand-back with no progress on a bead. The full label is HandbackLabelPrefix +
// <session id>. Like the budget-stop labels, the count is the SET of such
// labels, so re-writing one session id is an idempotent no-op and two racing
// writers cannot lose an increment; the handler keeps no database.
const HandbackLabelPrefix = "handback:"

// The bead metadata keys a hand-back writes. Head is the work branch head the
// last hand-back stamped (a later hand-back at the same head made no progress);
// Sigs is the comma-joined failure signatures of the hand-backs since the last
// progress or close.
const (
	MetaHandbackHead = "handback_head"
	MetaHandbackSigs = "handback_sigs"
)

// maxHandbackSigs bounds how many signatures MetaHandbackSigs keeps (the most
// recent ones).
const maxHandbackSigs = 8

// RecordHandback records one no-progress hand-back by session on bead id as the
// label `handback:<session>`.
func RecordHandback(ctx context.Context, r Runner, id, session string) error {
	if session == "" {
		return fmt.Errorf("record handback %s: empty session id", id)
	}
	return AddLabel(ctx, r, id, HandbackLabelPrefix+session)
}

func handbackLabels(iss Issue) []string {
	seen := map[string]bool{}
	var out []string
	for _, l := range iss.Labels {
		if strings.HasPrefix(l, HandbackLabelPrefix) && !seen[l] {
			seen[l] = true
			out = append(out, l)
		}
	}
	return out
}

// HandbackCount is the number of distinct handback labels already read into iss.
func HandbackCount(iss Issue) int { return len(handbackLabels(iss)) }

// HandbackSessions lists the session ids of iss's handback labels, sorted.
func HandbackSessions(iss Issue) []string {
	var out []string
	for _, l := range handbackLabels(iss) {
		out = append(out, strings.TrimPrefix(l, HandbackLabelPrefix))
	}
	sort.Strings(out)
	return out
}

// MetaString returns the string value of a metadata key, "" when absent or not
// a string.
func (i Issue) MetaString(key string) string {
	s, _ := i.Metadata[key].(string)
	return s
}

// AppendHandbackSig returns the signature list after adding sig to the
// comma-joined list prev, keeping the most recent maxHandbackSigs entries.
func AppendHandbackSig(prev, sig string) string {
	var all []string
	if prev != "" {
		all = strings.Split(prev, ",")
	}
	all = append(all, sig)
	if len(all) > maxHandbackSigs {
		all = all[len(all)-maxHandbackSigs:]
	}
	return strings.Join(all, ",")
}

// StampHandback writes the work-branch head and signature list of a hand-back
// into the bead's metadata in one update: `bd update <id> --set-metadata
// handback_head=<head> --set-metadata handback_sigs=<sigs>`. --set-metadata is a
// per-key merge.
func StampHandback(ctx context.Context, r Runner, id, head, sigs string) error {
	_, err := r.Run(ctx, "update", id,
		"--set-metadata", MetaHandbackHead+"="+head,
		"--set-metadata", MetaHandbackSigs+"="+sigs)
	if err != nil {
		return fmt.Errorf("stamp handback %s: %w", id, err)
	}
	return nil
}

// ResetHandbacks clears the no-progress record of bead id in one update: every
// handback label is removed and the signature list is emptied. When head is not
// empty it is re-stamped as the new handback_head (a hand-back that advanced the
// branch); an empty head leaves the stamp alone (a close). Nothing is written
// when there is nothing to clear and no head to stamp.
func ResetHandbacks(ctx context.Context, r Runner, id string, iss Issue, head string) error {
	labels := handbackLabels(iss)
	if len(labels) == 0 && head == "" && iss.MetaString(MetaHandbackSigs) == "" {
		return nil
	}
	args := []string{"update", id}
	for _, l := range labels {
		args = append(args, "--remove-label", l)
	}
	args = append(args, "--set-metadata", MetaHandbackSigs+"=")
	if head != "" {
		args = append(args, "--set-metadata", MetaHandbackHead+"="+head)
	}
	if _, err := r.Run(ctx, args...); err != nil {
		return fmt.Errorf("reset handbacks %s: %w", id, err)
	}
	return nil
}

// LatestComment returns the text of the newest comment on bead id (`bd comments
// <id> --json`), "" when it has none.
func LatestComment(ctx context.Context, r Runner, id string) (string, error) {
	out, err := r.Run(ctx, "comments", id, "--json")
	if err != nil {
		return "", fmt.Errorf("comments %s: %w", id, err)
	}
	b := unwrapData([]byte(out))
	if len(strings.TrimSpace(string(b))) == 0 {
		return "", nil
	}
	var cs []struct {
		Text      string `json:"text"`
		CreatedAt string `json:"created_at"`
	}
	if err := json.Unmarshal(b, &cs); err != nil {
		return "", fmt.Errorf("decode comments %s: %w", id, err)
	}
	if len(cs) == 0 {
		return "", nil
	}
	// bd lists oldest first; RFC3339 timestamps sort lexically, so pick the
	// newest by time and fall back to the last entry on a tie.
	best := 0
	for i, c := range cs {
		if c.CreatedAt >= cs[best].CreatedAt {
			best = i
		}
	}
	return cs[best].Text, nil
}
