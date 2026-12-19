// attention.go: the attention entity/capability's shared JSON wire shape,
// built by the "generic attention entity/capability" packet on top of the
// Tier-1 core's pkg/schema placeholder (see doc.go).
//
// Attention is one of the two generic, cross-cutting Tier-1 capabilities
// (the other is search) — not tied to any one entity type, and
// deliberately stateless: it MUST NOT carry any acknowledge/hide/unhide
// field or method anywhere in this file or in pkg/provider/attention.
// Resolving the signal means doing the underlying thing; how a source
// clears itself is source-specific and happens out-of-band.
package schema

import (
	"encoding/json"
	"fmt"
)

// AttentionSchemaVersion is the attention capability's own schema version,
// populated into the wire envelope's schemaVersion field by each of the
// attention capability's dispatch-table entries
// (pkg/provider/attention.NewDispatchTable) — independent of both
// pkg/scriptout.ProtocolVersion and every other capability's own
// <Entity>SchemaVersion, matching the PRSchemaVersion/CISchemaVersion/
// ScmSchemaVersion/IssueSchemaVersion convention already established
// (INV-VER-1). It is also registered into CurrentSchemaVersions in
// versions.go, so a future attention-capability schema-version mismatch is
// detectable rather than silently skipped by
// cmd/pg-connector/config_validate.go's checkSchemaVersions (an
// unknown-to-this-build capability key is otherwise treated as "no
// opinion," never a mismatch).
//
// Version history: 1 = {type, id, summary, severity?}; 2 = adds the optional
// url (additive: a v1 consumer ignores it, a v2 consumer tolerates its
// absence); 3 = adds the optional group {key, label} (additive: a v2
// consumer ignores it, a v3 consumer tolerates its absence); 4 = adds
// match_key and action_ids per source and actions on the aggregated item
// (additive: a v3 consumer ignores them, a v4 consumer tolerates their
// absence). Unlike the earlier bumps, v4 adds three fields at once because
// they ship and are tested together.
const AttentionSchemaVersion = 4

// AttentionItem is the attention capability's shared JSON wire shape: a
// single source's own list_attention response item is exactly this shape —
// {type, id, summary} plus optional severity, url and group — carried by
// pkg/provider/attention.Provider.ListAttention. Tier 1's aggregated
// pg-connector attention list output (built by the sibling aggregation
// packet) is a strict superset that adds via/truncated/total_before_cap at
// the merge/envelope layer; it is never a violation of this per-source
// shape, and this type MUST NOT itself gain those fields. That
// no-via/no-truncated/no-total_before_cap rule concerns AGGREGATION fields
// only: it does not forbid per-item descriptive fields such as URL and Group, which
// a source fills and the umbrella passes through unread.
type AttentionItem struct {
	// Type identifies the kind of thing this item is about (e.g. a PR, a
	// CI run, an issue) — a source-defined, generic string, not a closed
	// enum owned by this package.
	Type string `json:"type"`
	// ID is this item's identity, source-defined.
	ID string `json:"id"`
	// Summary is a short, human-readable description of why this item
	// currently qualifies for attention.
	Summary string `json:"summary"`

	// Severity is this item's severity, drawn from ValidSeverities. A
	// source with no opinion on an item's severity omits the field
	// entirely (omitempty) — it MUST NOT be defaulted to any value by any
	// caller of this package.
	Severity Severity `json:"severity,omitempty"`

	// URL names this item's own page (INV-ATTN-URL-1): the alert in its
	// source system, the PR, the issue; for a calendar event, its meeting
	// join link (the event's conferenceUrl) when it has one. A source with
	// no such page or link omits the field entirely (omitempty, never an
	// empty string). It names the item itself and nothing else — never a
	// related entity (cross-entity links are not an attention concern) —
	// and it MUST NOT be defaulted or synthesized by any caller of this
	// package, including the umbrella's merge layer, which passes it
	// through unread. A join link MAY carry a secret (a Zoom ?pwd=): it is
	// passed through unmodified and MUST NOT be logged.
	URL string `json:"url,omitempty"`

	// Group is this item's work-context group (INV-ATTN-GROUP-1), added in
	// attention schema version 3: a source that clusters its items (today
	// only pg-desk's attention evaluator) fills it, and a source with no
	// grouping omits the field entirely (omitempty; a nil pointer, never an
	// empty object). It is DESCRIPTIVE ONLY: it MUST NOT be defaulted or
	// synthesized by any caller of this package, including the umbrella's
	// merge layer, which passes it through unread and keeps the winning
	// contributor's own value, never merging groups across contributors.
	Group *AttentionGroup `json:"group,omitempty"`

	// MatchKey is the exact key an operator-owned match rule may attach
	// actions by (attention schema version 4). A source with none omits it
	// (omitempty). It is descriptive only and passes through the merge
	// layer with the winning contributor.
	MatchKey string `json:"match_key,omitempty"`

	// ActionIDs names the actions a producer offers for this item (attention
	// schema version 4). The aggregator resolves ids to offers and clears
	// this field in its output; a producer never supplies argv or offers.
	ActionIDs []string `json:"action_ids,omitempty"`
}

// AttentionAgent is an action offer's two-state agent flag.
type AttentionAgent string

const (
	// AttentionAgentAllowed means an agent MAY run the action.
	AttentionAgentAllowed AttentionAgent = "allowed"
	// AttentionAgentHumanOnly means only a person may run the action.
	AttentionAgentHumanOnly AttentionAgent = "human_only"
)

// AttentionActionOffer is the descriptive offer the aggregator attaches to a
// merged item (attention schema version 4). It carries no argv: the wire
// stays descriptive and stateless, and running an action never changes
// attention state. It is deliberately not a field of AttentionItem, so a
// producer-emitted "actions" key is ignored on decode.
type AttentionActionOffer struct {
	ID                  string         `json:"id"`
	Label               string         `json:"label"`
	Agent               AttentionAgent `json:"agent"`
	Confirm             bool           `json:"confirm,omitempty"`
	Destructive         bool           `json:"destructive,omitempty"`
	RequiresInteractive bool           `json:"requires_interactive,omitempty"`
}

// attentionItemAux mirrors AttentionItem but reads the two v4 fields raw, so
// a type error in either is tolerated rather than failing the whole item.
// AttentionItem itself MUST NOT get an UnmarshalJSON method: Go would
// promote it into every struct embedding AttentionItem (MergedAttentionItem
// and consumer decoders), silently dropping their own fields.
type attentionItemAux struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Summary   string          `json:"summary"`
	Severity  Severity        `json:"severity"`
	URL       string          `json:"url"`
	Group     *AttentionGroup `json:"group"`
	MatchKey  json.RawMessage `json:"match_key"`
	ActionIDs json.RawMessage `json:"action_ids"`
}

// DecodeAttentionItem decodes one source item. A non-string match_key, a
// non-list action_ids, or a non-string entry of action_ids is dropped and
// described in defects (the item is still returned, err nil). Any other
// decode error is returned as err, as plain decoding would.
func DecodeAttentionItem(raw json.RawMessage) (item AttentionItem, defects []string, err error) {
	var aux attentionItemAux
	if err := json.Unmarshal(raw, &aux); err != nil {
		return AttentionItem{}, nil, err
	}
	item = AttentionItem{Type: aux.Type, ID: aux.ID, Summary: aux.Summary, Severity: aux.Severity, URL: aux.URL, Group: aux.Group}
	if len(aux.MatchKey) > 0 && string(aux.MatchKey) != "null" {
		if err := json.Unmarshal(aux.MatchKey, &item.MatchKey); err != nil {
			item.MatchKey = ""
			defects = append(defects, fmt.Sprintf("item %s/%s: match_key is not a string; dropped", aux.Type, aux.ID))
		}
	}
	if len(aux.ActionIDs) > 0 && string(aux.ActionIDs) != "null" {
		var entries []json.RawMessage
		if err := json.Unmarshal(aux.ActionIDs, &entries); err != nil {
			defects = append(defects, fmt.Sprintf("item %s/%s: action_ids is not a list; dropped", aux.Type, aux.ID))
		} else {
			for _, e := range entries {
				var id string
				if err := json.Unmarshal(e, &id); err != nil {
					defects = append(defects, fmt.Sprintf("item %s/%s: action_ids entry %s is not a string; dropped", aux.Type, aux.ID, string(e)))
					continue
				}
				item.ActionIDs = append(item.ActionIDs, id)
			}
		}
	}
	return item, defects, nil
}

// AttentionGroup is the optional work-context group of an AttentionItem
// (attention schema version 3). Key identifies the group and is the
// consumer's grouping key; when the group is anchored on an entity it is
// itself a "<type>:<id>" ref (e.g. "issue:ABC-1", "pr:<owner>/<repo>#<n>"),
// so a consumer MAY resolve the group's related links with the same
// "pg-desk links" call it already makes for the items. Label is the
// human-readable display name. Neither field is validated by this package:
// the group's meaning belongs to the source that fills it.
type AttentionGroup struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// Severity is the attention capability's closed string enum, with a
// canonical rank ordering (low < medium < high < critical) defined exactly
// once here so a consuming aggregation algorithm (the sibling "attention
// aggregation + CLI verb" packet's merge/sort) never re-derives it. It
// follows the same closed-enum + "ValidX"/"IsValid" convention Disposition
// already establishes in pr.go.
type Severity string

const (
	SeverityLow      Severity = "low"
	SeverityMedium   Severity = "medium"
	SeverityHigh     Severity = "high"
	SeverityCritical Severity = "critical"
)

// ValidSeverities is the closed set above, in ascending rank order — used
// for validation, CLI help/error text, and as Rank's own lookup table.
var ValidSeverities = []Severity{SeverityLow, SeverityMedium, SeverityHigh, SeverityCritical}

// IsValid reports whether s is one of ValidSeverities.
func (s Severity) IsValid() bool {
	for _, v := range ValidSeverities {
		if s == v {
			return true
		}
	}
	return false
}

// severityRank maps each valid Severity to its canonical rank — the sole
// place this ordering is defined (the "defined once, never
// re-derived" convention INV-VER-1 sets for the schema version, applied here
// to severity instead).
var severityRank = map[Severity]int{
	SeverityLow:      0,
	SeverityMedium:   1,
	SeverityHigh:     2,
	SeverityCritical: 3,
}

// Rank returns s's canonical rank (low < medium < high < critical), or -1
// for an invalid/empty Severity — a caller comparing ranks MUST check
// IsValid first if it needs to distinguish "no opinion" from "lowest
// severity."
func (s Severity) Rank() int {
	if r, ok := severityRank[s]; ok {
		return r
	}
	return -1
}
