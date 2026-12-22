// resolve.go: the zombie-count sweep over the open escalated beads. Two jobs,
// both on a run that counted every pool:
//
//   - stamp pg_router_escalation_rule_uid=zombie-count on an open zombie-count
//     bead that lacks it (a bead filed before the key existed is otherwise
//     never re-read, and the alert close guard needs the uid for a
//     superseded close);
//   - when the aggregate zombie count is at or below the persisted baseline,
//     comment "Resolved" once and record pg_router_escalation_resolved_at,
//     which the alert close guard reads as the quiet-window marker.
//
// It never closes a bead: closing needs a verdict the probe cannot give.
package main

import (
	"fmt"
	"strings"
	"time"
)

// metaResolvedAt is when the probe saw the zombie count back at baseline.
const metaResolvedAt = "pg_router_escalation_resolved_at"

// zombieFingerprintPrefix prefixes every zombie-drift fingerprint
// (fingerprint.go's zombieDriftFingerprint).
const zombieFingerprintPrefix = "zombie-count:"

// sweepWrite is one bead's pending writes: an optional comment, then a
// metadata merge.
type sweepWrite struct {
	id       string
	comment  string
	metadata map[string]string
}

// sweepZombieBeads returns the writes for the open zombie-count beads in
// existing. atBaseline is true when the count is at or below the baseline.
// A bead already carrying a resolved marker is not resolved again.
func sweepZombieBeads(existing []connectorIssue, atBaseline bool, now time.Time) []sweepWrite {
	var out []sweepWrite
	for i := range existing {
		b := &existing[i]
		if !strings.HasPrefix(b.Metadata[metaFingerprint], zombieFingerprintPrefix) {
			continue
		}
		meta := map[string]string{}
		if b.Metadata[metaRuleUID] == "" {
			meta[metaRuleUID] = selfCheckRuleUID(kindZombieDrift)
		}
		w := sweepWrite{id: b.ID}
		if atBaseline && b.Metadata[metaResolvedAt] == "" {
			meta[metaResolvedAt] = now.UTC().Format(time.RFC3339)
			w.comment = fmt.Sprintf("Resolved: the working-and-dead zombie session count is back at or below its baseline as of %s. The bead stays open; closing needs an alert_close_verdict.",
				now.UTC().Format(time.RFC3339))
		}
		if len(meta) == 0 {
			continue
		}
		w.metadata = meta
		out = append(out, w)
	}
	return out
}
