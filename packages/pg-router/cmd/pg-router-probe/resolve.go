// resolve.go: the resolved pass. When the alert behind an open probe bead is
// no longer in a successful alert read, the probe comments once and records
// pg_router_escalation_resolved_at. It never closes a bead: closing needs a
// verdict the probe cannot give. The burst summary bead is resolved like any
// other, keyed on the alerts absorbed into it.
package main

import (
	"fmt"
	"strings"
	"time"
)

const groupPrefix = "group:"

// quietBeads returns the open Grafana-kind beads (those carrying an episode
// count) that no alert in the read matches and that are not already in the
// resolved state. The burst summary bead is quiet when none of the alerts
// absorbed into it (the snapshot states marked Burst) is in the read; a
// suppressed alert is in the read, so it keeps the bead unresolved.
func quietBeads(existing []connectorIssue, present []finding, states map[string]alertState) []*connectorIssue {
	var out []*connectorIssue
	for i := range existing {
		b := &existing[i]
		if _, ok := b.Metadata[metaEpisodeCount]; !ok {
			continue
		}
		if beadResolved(b) {
			continue
		}
		if b.Metadata[metaFingerprint] == burstFingerprint {
			if burstQuiet(present, states) {
				out = append(out, b)
			}
			continue
		}
		if beadPresent(b, present) {
			continue
		}
		out = append(out, b)
	}
	return out
}

// burstQuiet reports whether the burst bead's absorbed alerts are known and
// none is in the read. With no absorbed alert recorded (a lost snapshot) the
// bead's state is unknown, so it is not resolved.
func burstQuiet(present []finding, states map[string]alertState) bool {
	absorbed := 0
	for fp, st := range states {
		if !st.Burst {
			continue
		}
		absorbed++
		for _, f := range present {
			if f.Fingerprint == fp {
				return false
			}
		}
	}
	return absorbed > 0
}

// beadPresent reports whether any alert in present matches b: by fingerprint
// or alias, and for a group bead by rule uid.
func beadPresent(b *connectorIssue, present []finding) bool {
	if uid, ok := strings.CutPrefix(b.Metadata[metaFingerprint], groupPrefix); ok {
		for _, f := range present {
			if f.RuleUID == uid {
				return true
			}
		}
	}
	for _, f := range present {
		if matchFingerprint(matchKey(f.Fingerprint), []connectorIssue{*b}) != nil {
			return true
		}
	}
	return false
}

// lastFiringOf is the later of the bead's own last-firing marker and the
// snapshot's LastSeen for every fingerprint the bead stands for (for the
// burst bead, every alert absorbed into it).
func lastFiringOf(b *connectorIssue, states map[string]alertState) (time.Time, bool) {
	var last time.Time
	if t, err := time.Parse(time.RFC3339, b.Metadata[metaLastFiringAt]); err == nil {
		last = t
	}
	groupUID, isGroup := strings.CutPrefix(b.Metadata[metaFingerprint], groupPrefix)
	for fp, st := range states {
		match := matchFingerprint(matchKey(fp), []connectorIssue{*b}) != nil
		if isGroup && strings.HasPrefix(fp, groupUID+"|") {
			match = true
		}
		if b.Metadata[metaFingerprint] == burstFingerprint && st.Burst {
			match = true
		}
		if match && st.LastSeen.After(last) {
			last = st.LastSeen
		}
	}
	return last, !last.IsZero()
}

// resolvedComment is the one comment per quiet spell.
func resolvedComment(now, last time.Time, known bool) string {
	lf := "unknown"
	if known {
		lf = formatMetaTime(last)
	}
	return fmt.Sprintf("Resolved: alert no longer firing as of %s; last observed firing: %s. The bead stays open; closing needs an alert_close_verdict.",
		formatMetaTime(now), lf)
}
