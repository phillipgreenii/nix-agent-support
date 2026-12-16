// issue.go: the issue entity/capability's shared JSON wire shape, built by
// the "generic issue entity/capability" packet on top of the Tier-1 core's
// pkg/schema placeholder (see doc.go) and the already-landed pr capability
// packet's own pr.go as its structural precedent.
//
// The field set is carried over from this repo's existing
// the retired PR tool's pkg/api.Issue struct (ID, Title, State, URL, Priority,
// Labels, IssueType), which today backs the retired PR tool's read-only
// issues.Provider.GetIssue. This packet's issue.Provider (see
// pkg/provider/issue) widens that shape from read-only to read+write
// (create/comment/transition) so Issue can be a full connector, not just a
// mirror — the field set itself does not change to do that.
package schema

import "encoding/json"

// IssueSchemaVersion is the issue capability's own schema version,
// populated into the wire envelope's schemaVersion field by each of the
// issue capability's dispatch-table entries
// (pkg/provider/issue.NewDispatchTable) — independent of pr's own
// PRSchemaVersion (each entity type/capability versions its own schema
// separately) and of pkg/scriptout.ProtocolVersion.
//
// Bumped 1 -> 2 by bead pg2-1q9c0 (design review finding A9), which added
// the Tracker field below — per INV-VER-1, schemaVersion "versions that
// capability's own field shape," and this is the first field-shape change
// since the capability's initial version. No existing consumer exists yet
// (the issue capability has one Tier-2 backend, pg-connector-issue-beads;
// Phase 2's issue-jira has not landed), so the bump has no live compat
// impact today — it is here so a future consumer's version_mismatch
// handling is exercised against a real precedent rather than a hypothetical
// one.
//
// Bumped 2 -> 3 by bead pg2-akfw5 (review finding A-33), which added
// Description/Assignee/Parent/Deps
// below — same "any field-shape change bumps the version" precedent as the
// 1 -> 2 bump.
//
// Bumped 3 -> 4 by bead pg2-2j5ac.28.1, which added the
// "list" op and its IssueListResult wire shape below — same "a capability
// gaining a whole new op's wire shape bumps its one schemaVersion integer"
// precedent pkg/schema/pr.go's own 2 -> 3 bump records for the sibling pr
// capability.
//
// Bumped 4 -> 5 by bead pg2-2j5ac.28.3, which added the AsOf/Stale pair
// (mirroring schema.PR's own pg2-681xo precedent exactly) plus
// UpdatedAt/DueDate/Metadata/ExternalRefs below, and widened
// pkg/provider/issue.Provider with the update/close/deps ops — same
// "any field-shape change, or a capability gaining a whole new op's wire
// shape, bumps its one schemaVersion integer" precedent as every earlier
// bump on this constant.
//
// NOTE on the numeral itself: this bead's own drafting text anticipated a
// "v3 -> v4" bump, written before bead pg2-2j5ac.28.1's List addition
// landed and consumed v4 first — the two beads' schema work was drafted
// against the same starting v3 but landed in the opposite order from what
// the drafting text assumed. This is v4 -> v5, the correct next integer
// given actual landing order; the invariant itself ("this bead bumps the
// version by exactly one, to cover its own new field shape") holds
// regardless of which specific numeral that lands on.
//
// Bumped 5 -> 6 by bead pg2-t9zzg (D-F8, named by pg2-2j5ac.27's design and
// confirmed a real correctness blocker by pg2-2j5ac.48's finding S6), which
// added the Owner field below — same "any field-shape change bumps the
// version" precedent as every earlier bump on this constant.
//
// Bumped 6 -> 7 by bead pg2-5l0x4.14, which added the StatusChangedAt and
// OperatorUpdatedAt facts below (time-based attention rules over the
// operator's own assigned issues) — same "any field-shape change bumps the
// version" precedent as every earlier bump on this constant.
//
// Bumped 7 -> 8 by bead pg2-mj0jv, which added the StatusCategory field
// below (the tracker's own status category, so a consumer can tell started
// and finished work apart without listing status names) — same "any
// field-shape change bumps the version" precedent as every earlier bump on
// this constant.
//
// Bumped 8 -> 9 by bead pg2-nd60k, which added the read-only "children" op
// and its IssueChildrenResult wire shape below (the focus decider's "no
// open children" hold read) — same "a capability gaining a whole new op's
// wire shape bumps its one schemaVersion integer" precedent as the 3 -> 4
// bump for the list op.
//
// Bumped 9 -> 10 by bead pg2-2j5ac.44.2 (daily-focus store-first design,
// spec section 6 "Age"), which added the CreatedAt field below (the
// tracker's own creation time, so the focus rank's age key is stable across
// edits) — same "any field-shape change bumps the version" precedent as
// every earlier bump on this constant.
//
// Bumped 10 -> 11 by bead pg2-2qyyh.2.1 (Jira daemon, comment summary and
// read annotations), which added Version, CommentCount, LatestCommentAt and
// the ServedFrom/AgeSeconds/Groups read annotations to Issue, and
// ServedFrom/Stale/AgeSeconds/Groups to IssueListResult (mirroring the pr
// capability's own 10 -> 11 and 11 -> 12 additions) - same "any field-shape
// change bumps the version" precedent as every earlier bump on this
// constant.
//
// Bumped 11 -> 12 by bead pg2-0o693, which added Issue.EntityMeta (the
// per-entity metadata the connector keeps BESIDE the normalised content; today
// the watched flag) - same "any field-shape change bumps the version"
// precedent as every earlier bump on this constant.
//
// Bumped 12 -> 13 by the dependency-write change, which added the optional
// "dep_add" and "dep_remove" ops and their IssueDepWriteResult wire shape, and
// the capabilities.vocabulary.dependency_types declaration - same "a
// capability gaining a whole new op's wire shape bumps its one schemaVersion
// integer" precedent as the 8 -> 9 bump for the children op.
//
// Bumped 13 -> 14 by the deferral read change, which added the optional
// DeferUntil field below (a deferred issue's own wake-up time) - same "any
// field-shape change bumps the version" precedent as every earlier bump on
// this constant.
const IssueSchemaVersion = 14

// Issue is the issue capability's shared JSON wire shape, returned by the
// issue capability's "show" and "create" ops and carried by
// pkg/provider/issue.Provider's Show/Create methods.
type Issue struct {
	// ID is the issue's identity, a string per the retired PR tool's existing
	// api.Issue.ID convention (backends may use anything from a numeric
	// GitHub Issue number to a Jira key to a beads id).
	ID    string `json:"id"`
	Title string `json:"title"`
	State string `json:"state"`
	URL   string `json:"url"`

	// StatusCategory is the tracker's own coarse grouping of State, with a
	// closed value set: "new" (not started), "indeterminate" (in progress)
	// or "done" (finished). It is what lets a consumer decide whether work
	// has started or finished without enumerating every status NAME a
	// workflow may use (an issue in a custom "Complete" status is still
	// category "done"). Empty when the backend has no such notion (the
	// beads backend always leaves it empty) or the tracker reports none
	// (Jira's legacy "No Category") — a consumer MUST then fall back to its
	// own state-name rules. Added by bead pg2-mj0jv (daily-focus design
	// item (r)); the Jira backend carries pjira's status_category through
	// unchanged.
	StatusCategory string `json:"status_category,omitempty"`

	// Priority is the issue's priority string exactly as ITS OWN tracker
	// represents it — e.g. bd's "P0".."P4", not a fixed cross-backend
	// "High"/"Medium"/"Low" scale (an earlier revision of this comment
	// advertised that scale as if it were universal; bd itself rejects
	// those values, per review finding A-33). Each backend renders its own tracker-native form and
	// declares the values it actually accepts via its capabilities
	// response's vocabulary.priority (see e.g. issue-beads'
	// PriorityVocabulary) — this field does not pin one scale for every
	// backend. Empty when the backend does not supply one — carried over
	// from api.Issue.Priority.
	Priority string `json:"priority,omitempty"`

	// Labels is the list of label strings attached to the issue. Empty
	// when the backend does not supply them or the issue has none —
	// carried over from api.Issue.Labels.
	Labels []string `json:"labels,omitempty"`

	// IssueType is the issue-type string as returned by the tracker (e.g.
	// "Bug", "Story", "Incident"). Empty when the backend does not supply
	// one — carried over from api.Issue.IssueType.
	IssueType string `json:"issue_type,omitempty"`

	// Tracker identifies which backend-specific tracker/workspace actually
	// answered this request (e.g. a bd workspace directory, a Jira base
	// URL, a GitHub host) — added by bead pg2-1q9c0 (design review finding
	// A9) so a caller can verify which tracker was hit rather than having
	// to assume it matches whatever it intended. Empty when a backend does
	// not (yet) supply one; a backend with only one possible tracker (no
	// ambient-selection hazard) MAY leave this empty.
	Tracker string `json:"tracker,omitempty"`

	// Description is the issue's free-text description/body. Empty when
	// the backend does not supply one, or the issue has none — added by
	// bead pg2-akfw5 (review finding A-33: Show previously dropped this entirely).
	Description string `json:"description,omitempty"`

	// Assignee is the issue's current assignee, in whatever identity form
	// its own tracker uses (a bd actor string, a Jira/GitHub login, ...).
	// Empty when unassigned or the backend does not supply one — added by
	// bead pg2-akfw5 (review finding A-33).
	Assignee string `json:"assignee,omitempty"`

	// Owner is the issue's owner, in whatever identity form its own
	// tracker uses (bd's own distinct `owner` field, separate from
	// Assignee) — added by bead pg2-t9zzg (D-F8: both pg2-2j5ac.27's
	// daily-focus design and pg2-2j5ac.46's generic-entity-pipeline design
	// assume this field exists, feeding it into ownership classification
	// alongside Assignee). Empty when the backend does not supply one.
	Owner string `json:"owner,omitempty"`

	// Parent is the id of this issue's parent in a hierarchical tracker
	// (e.g. one of bd's dot-suffixed child ids). Empty when the issue has
	// no parent or the backend does not supply one — added by bead
	// pg2-akfw5 (review finding A-33).
	Parent string `json:"parent,omitempty"`

	// Deps lists this issue's own dependency edges — both hierarchical
	// parent-child links and typed edges (e.g. bd's "blocks",
	// "discovered-from") — in whatever the tracker itself calls the
	// relationship. Empty when the backend does not supply this or the
	// issue has none — added by bead pg2-akfw5 (review finding A-33).
	//
	// This is a ONE-LEVEL, ALL-edge-type field (bd's own `dependencies`
	// array on a single `show` response) — distinct from
	// issue.Provider's own Deps method/IssueDepsResult below, which walks
	// the RECURSIVE, blocks-only chain. Do not conflate the two.
	Deps []IssueDependency `json:"deps,omitempty"`

	// AsOf is this read's own as-of time (RFC3339, UTC) — added by bead
	// pg2-2j5ac.28.3, mirroring the pr capability's own AsOf/Stale pair and
	// semantics exactly (bead pg2-681xo's INV-ASOF-1 contract: "every
	// acted-on read seam MUST carry its own as-of time ... an item or
	// payload with no usable as-of time MUST be reported stale"). Empty
	// only when a backend has no usable as-of time for this read, which
	// MUST pair with Stale true rather than a plausible-looking but
	// meaningless timestamp.
	//
	// This is a fact about a successful read's own payload, deliberately
	// kept separate from pg-connector's outcome/error taxonomy (the CLI
	// exit-code scheme and the wire Error.Code enum both classify whether
	// a CALL succeeded; AsOf/Stale classify whether a successful call's
	// DATA is current) — a targeted `show` that returns stale data is
	// still exit 0, never folded into a sixth error/exit code.
	AsOf string `json:"as_of"`
	// Stale is this backend's own as-of/stale determination for this read
	// (INV-ASOF-2: the backend that answers a read is the sole computer of
	// its own staleness; a consumer MUST NOT re-derive one from AsOf
	// itself). Always populated (not omitempty), matching Issue's other
	// plain boolean facts — false is itself informative.
	//
	// Both of this capability's current backends (issue-beads,
	// issue-jira) perform a live read on every call with no local cache of
	// tracker facts, so both always report Stale false with AsOf set to
	// that live call's own completion time — mirroring
	// schema.PR.Stale's own doc comment, which noted this was true of
	// every ci/issue/scm backend as of bead pg2-681xo.
	Stale bool `json:"stale"`

	// CreatedAt is the issue's creation time as its own tracker reports it,
	// passed through UNPARSED (bd's created_at is RFC3339; Jira's is the raw
	// text pjira returns, e.g. 2026-01-01T00:00:00.000+0000), so a consumer
	// MUST parse it itself. Unlike UpdatedAt it never moves when the issue is
	// touched, which is what makes it a stable age key. Empty when the
	// backend does not supply one — added by bead pg2-2j5ac.44.2.
	CreatedAt string `json:"created_at,omitempty"`

	// DeferUntil is the time until which the issue is deferred (RFC3339, as
	// its tracker reports it, passed through unparsed), so a consumer can see
	// a deferral that has not yet expired. Empty when the issue is not
	// deferred or the backend has no such notion (only the beads backend
	// fills it).
	DeferUntil string `json:"defer_until,omitempty"`

	// UpdatedAt is the issue's own last-modified time, in whatever
	// timestamp form its tracker returns (bd's own `updated_at` is
	// RFC3339). Empty when the backend does not supply one.
	UpdatedAt string `json:"updated_at,omitempty"`

	// DueDate is the issue's due date/time, in whatever form its tracker
	// returns (bd's own `--due`/`due_at`; the daily-focus v2 design depends
	// on Jira's native duedate field too, per this bead's own Contract).
	// Empty when unset or the backend does not supply one.
	DueDate string `json:"due_date,omitempty"`

	// StatusChangedAt is when the issue entered its CURRENT status (RFC3339,
	// UTC): the latest status transition into the current status, by anyone,
	// else the issue's creation time. It is what a rule over "how long has
	// this been In Progress" reads, and it is status-agnostic: the consumer,
	// not the backend, decides which statuses count as In Progress. Empty
	// when the backend does not supply one. The Jira backend fills it (with
	// OperatorUpdatedAt) only for an issue assigned to the operator, because
	// it costs one extra tracker call — added by bead pg2-5l0x4.14.
	StatusChangedAt string `json:"status_changed_at,omitempty"`

	// OperatorUpdatedAt is the latest time the OPERATOR (the identity the
	// backend authenticates as) updated the issue (RFC3339, UTC): the later
	// of the operator's most recent comment and most recent status
	// transition. Other users and bots are excluded. Empty when the operator
	// has not updated the issue, when the operator identity cannot be
	// established, or when the backend does not supply it — added by bead
	// pg2-5l0x4.14.
	OperatorUpdatedAt string `json:"operator_updated_at,omitempty"`

	// Metadata is a string-to-string map of backend-specific custom fields
	// — deliberately typed map[string]string on the wire (binding
	// decision: metadata is string-to-string on the wire), never a
	// typed/nested value: a backend whose own native field is typed (e.g.
	// bd's own metadata values, which may decode as a JSON number or
	// boolean rather than a string) coerces it to its decimal/canonical
	// string form on the way out. Empty/nil when the backend has no
	// metadata to report.
	Metadata map[string]string `json:"metadata,omitempty"`

	// ExternalRefs lists ids the tracker exposes pointing at other systems
	// (e.g. bd's own single `external_ref` field, a GitHub/Jira
	// cross-link). Empty when the backend has none to report — a plural
	// wire shape even though today's beads backend only ever supplies zero
	// or one (bd's own external_ref field is singular).
	ExternalRefs []string `json:"external_refs,omitempty"`

	// Version is the per-entity version the daemon counts for this issue (the
	// PR.Version precedent). On a change answer it is the delivered row's OWN
	// version. Omitted when zero, so the beads backend and the old Jira
	// backend, which never set it, emit byte-identical entities. Added with
	// IssueSchemaVersion 11.
	Version int64 `json:"version,omitempty"`

	// CommentCount and LatestCommentAt are the entity's comment summary
	// (INV-ICD-1: a count of comments and the time of the latest comment),
	// derived from the detail group so that a new comment is a visible field
	// difference. LatestCommentAt is the origin's own timestamp text carried
	// UNPARSED, the way CreatedAt is. Both omitted when zero/empty. Added with
	// IssueSchemaVersion 11.
	CommentCount    int    `json:"comment_count,omitempty"`
	LatestCommentAt string `json:"latest_comment_at,omitempty"`

	// ServedFrom, AgeSeconds and Groups are the daemon's read-answer
	// annotations (IssueSchemaVersion 11), mirroring PR.ServedFrom,
	// PR.AgeSeconds and PR.Groups. All omitted when empty/nil. Issue.Stale
	// above is the read's staleness flag.
	ServedFrom string      `json:"served_from,omitempty"`
	AgeSeconds *int64      `json:"age_seconds,omitempty"`
	Groups     []GroupInfo `json:"groups,omitempty"`

	// EntityMeta is what the daemon knows ABOUT the entity rather than what the
	// tracker says of it (IssueSchemaVersion 12; see EntityMeta). It is an
	// annotation like ServedFrom: never stored with the summary content, never
	// compared, and a change in it is no content change. Omitted when the answer
	// states nothing, which a reader MUST read as "not stated".
	EntityMeta *EntityMeta `json:"entity_meta,omitempty"`
}

// IssueDependency is one edge in Issue.Deps: another issue's id, plus this
// tracker's own name for the relationship (e.g. bd's "parent-child" or
// "blocks" `dependency_type`) — added by bead pg2-akfw5 (review finding A-33).
type IssueDependency struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

// IssueListResult is the "list" op's wire result payload for the issue
// capability — the same generic shape PRListResult (pr.go) documents in
// full; see its doc comment for Cursor/Entities/PresentIDs/ids_only
// semantics, which apply identically here with Issue in place of PR
// (bead pg2-2j5ac.28.1).
//
// Cursor is json.RawMessage, not *string — the 2026-09-18 operator
// decision on this docket's Jira cursor packet, mirroring
// PRListResult.Cursor's own identical bead-pg2-2j5ac.30.3/.6 widening
// exactly (see that field's doc comment for the double-encoding hazard
// this avoids: a *string field holding an encoded JSON-object blob would
// be double-JSON-encoded by encoding/json, silently breaking the cursor
// round trip). This field was still *string as of bead pg2-2j5ac.28.1
// (when cursor was pinned to always-null); mirroring PR's own precedent,
// this widening does not bump IssueSchemaVersion — nil still marshals to
// "cursor": null unchanged, so it is backward compatible with every
// backend that still always answers nil (pg-connector-issue-beads).
type IssueListResult struct {
	Entities   []Issue         `json:"entities"`
	PresentIDs []string        `json:"present_ids"`
	Cursor     json.RawMessage `json:"cursor"`
	Truncated  bool            `json:"truncated"`

	// FingerprintExcludes lists the entity fields this backend declares
	// volatile for the umbrella's list-fingerprint (pg-connector <type>
	// list --fingerprints): dotted JSON paths (e.g.
	// "metadata.last_checked_at") removed from each entity before it is
	// hashed, so a change confined to them does not change the fingerprint.
	// Omitted (nil) when the backend declares none; the umbrella already
	// drops as_of and stale from every hash. Additive: a backend that never
	// sets it, and a consumer that never reads it, are unaffected, so this
	// does not bump the schema version.
	FingerprintExcludes []string `json:"fingerprint_excludes,omitempty"`

	// The read-answer annotations (IssueSchemaVersion 11); see
	// Issue.ServedFrom. Each is omitted when empty/nil, so an old-shaped
	// result marshals unchanged.
	ServedFrom string      `json:"served_from,omitempty"`
	Stale      *bool       `json:"stale,omitempty"`
	AgeSeconds *int64      `json:"age_seconds,omitempty"`
	Groups     []GroupInfo `json:"groups,omitempty"`
}

// IssueDepsResult is the "deps" op's wire result payload for the issue
// capability (bead pg2-2j5ac.28.3): the recursive UPWARD (transitively
// blocked-by) dependency set — what "waiting-on-me" tooling needs, and
// distinct from Issue.Deps' own one-level, all-edge-type field above (see
// its doc comment).
//
// IDs is always populated with the full recursive id set (never omitted,
// even when full is false). Entities is populated only when the caller
// passed full=true, each entry the same Issue shape "show" returns
// (INV-VER-1 — no separate schema for this). A backend with no dependency
// concept of its own answers an empty IDs/Entities, never an error.
//
// Edges lists the edges the read walked, each {from, to, type} meaning from
// depends on to, whichever direction the walk took. It is always present (an
// empty list when nothing was walked or the backend has no dependencies).
type IssueDepsResult struct {
	IDs      []string        `json:"ids"`
	Entities []Issue         `json:"entities,omitempty"`
	Edges    []IssueDepsEdge `json:"edges"`
}

// IssueDepsEdge is one walked edge of an IssueDepsResult: From depends on To
// with the given Type.
type IssueDepsEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
	Type string `json:"type"`
}

// IssueDepWriteResult is the "dep_add" and "dep_remove" ops' wire result
// payload: the edge the call addressed (ID depends on To, with Type) and
// whether the call changed the tracker. Changed is false for an add of an
// edge that already exists with that type and for a remove of an absent edge,
// both of which succeed so a retried call is safe.
type IssueDepWriteResult struct {
	ID      string `json:"id"`
	To      string `json:"to"`
	Type    string `json:"type"`
	Changed bool   `json:"changed"`
}

// IssueChildrenResult is the "children" op's wire result payload for the
// issue capability (bead pg2-nd60k, daily-focus design item (t)): the
// NON-CLOSED direct children of one issue, each the same Issue shape "show"
// returns (INV-VER-1 — no separate schema for this).
//
// Children is always present on the wire, never null: a success with an
// empty list means "this issue has no non-closed children". Which states
// count as non-closed is the backend's own: the beads backend returns open,
// in_progress, blocked and deferred children (bd list --parent excludes
// closed ones), and a caller that wants to ignore deferred ones filters on
// the State it reads.
type IssueChildrenResult struct {
	Children []Issue `json:"children"`
}
