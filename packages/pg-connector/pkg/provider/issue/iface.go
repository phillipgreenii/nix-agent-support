// Package issue declares the issue capability's provider interface — a
// small, capability-scoped Go interface that a Tier-2 issue backend's
// concrete provider implements. Its name and method set correspond to
// exactly the issue capability and name no backend/system (jira, beads,
// github issues, ...): the package is "issue", the interface is
// "Provider", and every method name below (Show/Create/Comment/Transition)
// is a capability-level verb, never a system-specific one. This matches
// pkg/provider/pr.Provider's identical convention.
//
// Unlike today's read-only the retired PR tool's pkg/provider/issues.Provider
// (GetIssue only), this Provider is widened to read+write: a Show-style
// read plus three write ops (Create/Comment/Transition), so Issue can be a
// full connector rather than a mirror. This package does not import or
// reuse the retired PR tool's issues package — packages/pg-connector's go.mod does not
// depend on the retired PR tool at all.
//
// This package sits alongside pkg/schema and pkg/scriptout as part of the
// module's shared surface importable across backend boundaries — see
// cmd/pg-connector's layout-convention check.
package issue

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// IssueInput is the caller-supplied field set for Create. It is
// deliberately narrower than schema.Issue: ID, URL, and State are
// backend-assigned outputs of a successful create, never inputs a caller
// supplies. Description was added by bead pg2-akfw5 (review finding A-33: Create previously
// had no way to set one at all); Assignee/Deps stay out of scope for
// that bead's fix — it names only "give Create a description parameter."
// Metadata and Parent were added by bead pg2-2j5ac.28.3 (this bead's own
// Contract: "IssueInput (Create's input) gains Metadata map[string]string
// and Parent string").
type IssueInput struct {
	Title       string            `json:"title"`
	Priority    string            `json:"priority,omitempty"`
	Labels      []string          `json:"labels,omitempty"`
	IssueType   string            `json:"issue_type,omitempty"`
	Description string            `json:"description,omitempty"`
	Metadata    map[string]string `json:"metadata,omitempty"`
	Parent      string            `json:"parent,omitempty"`
	// Deps are typed dependencies the new issue holds on existing issues (the
	// new issue depends on each id). A backend that does not implement
	// DependencyWriter refuses a create that carries any, before creating
	// anything.
	Deps []schema.IssueDependency `json:"deps,omitempty"`
}

// IssueUpdateFields is Update's caller-supplied field set — every field
// optional, applied together in ONE call (bead pg2-2j5ac.28.3's own
// Contract: "--metadata, --add-label, --remove-label, --priority, --title,
// --description, all optional, applied in ONE call"). Metadata here is a
// MERGE (set/overwrite the named keys), never a full replace — mirroring
// bd's own --set-metadata semantics, the backing this method's beads
// implementation uses.
type IssueUpdateFields struct {
	Metadata     map[string]string `json:"metadata,omitempty"`
	AddLabels    []string          `json:"add_labels,omitempty"`
	RemoveLabels []string          `json:"remove_labels,omitempty"`
	Priority     string            `json:"priority,omitempty"`
	Title        string            `json:"title,omitempty"`
	Description  string            `json:"description,omitempty"`
	// Status, when non-empty, moves the issue to that backend-native state
	// in the SAME call (pg2-1pt7r) — the only way to reopen an issue and
	// clear its assignee atomically, which a bare Transition cannot do.
	Status string `json:"status,omitempty"`
	// ClearAssignee, when true, clears the issue's assignee in the same
	// call (pg2-1pt7r). A distinct bool rather than an empty-string
	// Assignee field because "" already means "field not supplied" here.
	ClearAssignee bool `json:"clear_assignee,omitempty"`
	// ClearDefer, when true, clears the issue's deferral (its "hidden until"
	// time) in the same call (pg2-vhs3e). A reopen that should be workable
	// at once MUST set it: a plain status change keeps the old deferral, so
	// the reopened issue stays out of every ready query until it expires.
	ClearDefer bool `json:"clear_defer,omitempty"`
	// DeferUntil, when non-empty, sets the issue's deferral to that
	// backend-native time expression in the same call (INV-DEFER-1). The
	// beads backend passes it to `bd update --defer=<time>` verbatim.
	// Mutually exclusive with ClearDefer (invalid_argument).
	DeferUntil string `json:"defer_until,omitempty"`
	// ReleaseExpiredClaim, when true together with ClearAssignee, lets the
	// call take the issue back from a DEAD claimant (pg2-9rq3r). A beads
	// backend refuses to change the assignee of an in_progress issue held by
	// another actor even after the holder's lease has expired, so a reopen
	// that clears the assignee fails forever when the holder (a crashed
	// review session) never released. With this set the backend reads the
	// issue first; only when it is in_progress under a holder whose lease has
	// EXPIRED does it add a compare-and-swap guard on that holder and status
	// (so a holder that heartbeats or changes in between still wins), and the
	// write goes through. A live (or unreadable) lease is NEVER taken: the
	// write is attempted unguarded and the tracker's own refusal comes back
	// as the error. Ignored by a backend with no lease notion.
	ReleaseExpiredClaim bool `json:"release_expired_claim,omitempty"`
	// ReleaseClaimFrom, when non-empty together with ClearAssignee, names the
	// holder the caller observed and takes the issue back from that holder
	// whether or not its lease has expired, under a compare-and-swap guard on
	// that holder and the in_progress status: a holder that changed or
	// finished since the caller's read makes the tracker write nothing and
	// the call fail, so the release never clobbers a state change. Unlike
	// ReleaseExpiredClaim it takes a live holder's claim, so it is for a
	// caller that has ruled the claimed work moot. Ignored by a backend with
	// no claim notion.
	ReleaseClaimFrom string `json:"release_claim_from,omitempty"`
}

// Provider is the issue capability's provider interface. A concrete
// backend MAY additionally implement pkg/provider.AuthChecker, asserted via
// a type-check rather than folded into this interface — see
// NewDispatchTable in dispatch.go.
type Provider interface {
	// Show returns id's current state.
	Show(ctx context.Context, id string) (*schema.Issue, error)

	// Create creates a new issue from input and returns its assigned
	// identity/state.
	Create(ctx context.Context, input IssueInput) (*schema.Issue, error)

	// Comment adds a comment with the given body to issue id.
	Comment(ctx context.Context, id, body string) error

	// Transition moves issue id to targetState. targetState is a plain
	// string, not a shared Go enum: Jira/beads/GitHub Issues do not share
	// one state vocabulary, so each backend declares its own accepted
	// values in its own capabilities response (vocabulary.state) rather
	// than this interface pinning a fixed cross-backend set. A well-formed
	// rejection of an unrecognized targetState is this method's own error
	// to report — it is not validated here.
	Transition(ctx context.Context, id, targetState string) error

	// List runs query (already resolved from the request's own
	// config.queries block — dispatch.go's "list" handler does that
	// resolution centrally, reporting query_not_recognized itself before
	// ever calling List) and returns the matching issues. query MAY carry
	// more than one expression (design: "run each, union results
	// deduplicated by id, report truncated if any member truncated") —
	// List, not the dispatch table, does that fan-in. idsOnly, when true,
	// means the caller only wants IssueListResult.PresentIDs populated; a
	// Provider MAY still choose to populate Entities anyway (harmless,
	// just wasted work) but need not. Mirrors pkg/provider/pr.Provider's
	// identical List addition (bead pg2-2j5ac.28.1).
	//
	// cursor is the incoming page/incremental-fetch token, opaque to
	// everything except the Provider that produced it (design: section 4.2
	// — a per-backend-opaque JSON blob, e.g. a Jira cursor carrying an
	// "updated >= " bound, never a bare string) — nil on a first/full
	// fetch. dispatch.go's "list" handler decodes it off the wire and
	// passes it through UNVALIDATED, mirroring
	// pkg/provider/pr.Provider.List's own identical cursor parameter
	// (bead pg2-2j5ac.30.3/.6's precedent, which this widening — the
	// 2026-09-18 operator decision on this docket's Jira cursor packet —
	// mirrors exactly): a Provider that does not support incremental
	// listing MUST simply ignore whatever it is handed and MUST always
	// answer with IssueListResult.Cursor nil.
	List(ctx context.Context, query schema.QueryExpr, idsOnly bool, cursor json.RawMessage) (*schema.IssueListResult, error)

	// Update applies fields' optional members to issue id in ONE call and
	// returns its resulting state (bead pg2-2j5ac.28.3's own Contract). A
	// backend maps each populated field onto its own tracker-native write
	// (Jira maps to fields; beads maps to `bd update`) [freedom boundary:
	// which Jira fields --metadata maps to, and the exact bd update flag
	// combination, are the implementer's own call within each backend's
	// existing field-mapping conventions]. A backend that genuinely cannot
	// perform this write against its underlying tool (no update op exists
	// at all) reports that as its own well-formed error, per
	// pkg/scriptout's closed error taxonomy — it must not silently no-op —
	// but ONLY for an id it actually recognizes as its own (fixed by
	// pg2-rf8k2: issue-jira now verifies existence via Show before
	// answering its own capability-gap stub). For an id the backend does
	// NOT recognize at all, it MUST answer not_found like any other
	// targeted op, so DispatchTargeted's multi-instance try-each
	// resolution policy (design's section 4.13) can fall through to the
	// next registered backend — an unconditional capability-gap error for
	// every id, regardless of ownership, silently defeats that resolution
	// policy exactly as an unconditional empty success would for Deps.
	Update(ctx context.Context, id string, fields IssueUpdateFields) (*schema.Issue, error)

	// Close closes issue id, recording reason where its tracker has a
	// place to keep one. Jira maps this to a resolving transition; beads
	// maps it to `bd close --reason` (bead pg2-2j5ac.28.3's own Contract).
	// Reopening a closed issue is ONE Update with Status "open" (plus
	// ClearAssignee when the previous claimant must not survive the reopen,
	// pg2-1pt7r) — there is deliberately no dedicated reopen op (binding
	// decision), and this method exists ONLY as a resolving write: no
	// gate op of any kind is ever added through it (D13).
	Close(ctx context.Context, id, reason string) error

	// Deps returns id's recursive UPWARD (transitively blocked-by)
	// dependency set — this is what "waiting-on-me" tooling needs, and is
	// distinct from Show's own one-level, all-edge-type schema.Issue.Deps
	// field (bead pg2-2j5ac.28.3's own Contract and binding decision: "do
	// not conflate the two or repurpose Show's field for this"). With
	// full=false the result carries only ids; with full=true it also
	// carries the full schema.Issue entity for each. A backend with no
	// dependency concept of its own (e.g. issue-jira, which has no
	// dependency/link query available) answers an empty result, never an
	// error — but ONLY for an id it actually recognizes as its own
	// (fixed by pg2-ljk9k: issue-jira now verifies existence via Show
	// before answering empty). For an id the backend does NOT recognize
	// at all, it MUST answer not_found like any other targeted op, so
	// DispatchTargeted's multi-instance try-each resolution policy
	// (design's section 4.13) can fall through to the next registered
	// backend — an unconditional empty success for every id, regardless
	// of ownership, silently defeats that resolution policy.
	//
	// q carries the read's type filter, direction and depth. The dispatch
	// table hands the provider an already normalized and validated q (see
	// DepsQuery.Normalized); a provider called directly should normalize it
	// itself.
	Deps(ctx context.Context, id string, q DepsQuery) (*schema.IssueDepsResult, error)
}

// Deps read directions, depths and the default type (wire values of the deps
// op).
const (
	// DepsDirectionBlockedBy follows the edges the given issue depends on
	// (the default).
	DepsDirectionBlockedBy = "blocked-by"
	// DepsDirectionBlocking follows the edges of the issues that depend on
	// the given one.
	DepsDirectionBlocking = "blocking"
	// DepsDepthAll walks the edges transitively (the default).
	DepsDepthAll = "all"
	// DepsDepthOne returns only the direct edges.
	DepsDepthOne = "1"
	// DepsDefaultType is the one portable dependency type name and the
	// default type filter of the deps read.
	DepsDefaultType = "blocks"
)

// DepsQuery is the argument set of the deps read beyond the id. The zero
// value means: type blocks, direction blocked-by, depth all, ids only.
type DepsQuery struct {
	// Full also returns the full issue entity of every reached issue.
	Full bool
	// Types is the set of edge types to follow; empty means [blocks].
	Types []string
	// Direction is DepsDirectionBlockedBy (default) or DepsDirectionBlocking.
	Direction string
	// Depth is DepsDepthAll (default) or DepsDepthOne.
	Depth string
}

// Normalized returns q with its defaults filled in and duplicate types
// dropped, or an invalid_argument error for an unknown direction or depth.
// It is idempotent.
func (q DepsQuery) Normalized() (DepsQuery, error) {
	switch q.Direction {
	case "":
		q.Direction = DepsDirectionBlockedBy
	case DepsDirectionBlockedBy, DepsDirectionBlocking:
	default:
		return q, scriptout.WrapError(scriptout.ErrInvalidArgument,
			fmt.Sprintf("deps: direction %q is not one of %s, %s", q.Direction, DepsDirectionBlockedBy, DepsDirectionBlocking))
	}
	switch q.Depth {
	case "":
		q.Depth = DepsDepthAll
	case DepsDepthAll, DepsDepthOne:
	default:
		return q, scriptout.WrapError(scriptout.ErrInvalidArgument,
			fmt.Sprintf("deps: depth %q is not one of %s, %s", q.Depth, DepsDepthAll, DepsDepthOne))
	}
	var types []string
	seen := map[string]bool{}
	for _, t := range q.Types {
		t = strings.TrimSpace(t)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		types = append(types, t)
	}
	if len(types) == 0 {
		types = []string{DepsDefaultType}
	}
	q.Types = types
	return q, nil
}

// ChildrenLister is an OPTIONAL issue provider capability (bead pg2-nd60k,
// daily-focus design item (t)): a backend that can list an issue's direct
// children implements it, and NewDispatchTable then registers the read-only
// "children" op. It is asserted via a type-check rather than folded into
// Provider, as pkg/provider.AuthChecker is, so a backend that does not
// implement it (today issue-jira) has the op absent from its
// capabilities.ops and a call answers the wire-level unknown_op error — no
// new error code exists for it.
type ChildrenLister interface {
	// Children returns the NON-CLOSED direct children of issue id (the
	// beads backend: open, in_progress, blocked and deferred). A success
	// with an empty list means "no children"; any failure is an error, and
	// a caller MUST treat it as "unknown", never as "no children". For an
	// id the backend does NOT recognize at all it MUST answer not_found, so
	// DispatchTargeted's multi-instance try-each resolution policy can fall
	// through to the next registered backend.
	Children(ctx context.Context, id string) (*schema.IssueChildrenResult, error)
}

// DependencyWriter is an OPTIONAL issue provider capability: a backend whose
// tracker can store typed edges between its own issues implements it, and
// NewDispatchTable then registers the "dep_add" and "dep_remove" write ops. A
// provider that does not implement it has neither op in its table, so both are
// absent from capabilities.ops and a call answers the wire-level unknown_op
// error; no new error code exists for it, and a write is never answered with
// an empty success that dropped the edge.
//
// The dispatch table, not the provider, validates what is common to every
// backend before any method below runs: a missing type, a self-edge, the
// parent-child type (which belongs to issue create --parent) and a type absent
// from DependencyTypes are all invalid_argument. The provider then owns the
// tracker-specific half: both endpoints MUST exist in its tracker (an unknown
// one is not_found), the reserved portable type "blocks" maps to its own
// blocking type, and it runs no cycle check of its own (a cycle is refused only
// when the tracker refuses the write, and that refusal is the backend's
// ordinary error for a failed tracker call).
type DependencyWriter interface {
	// DependencyTypes returns the type names the backend accepts on a
	// dependency write and filters on a dependency read, never including
	// parent-child. Backends read the list from their tracker where it can
	// report one. The result is what capabilities.vocabulary.dependency_types
	// declares, except where a backend keeps a cached copy of the tracker's
	// list: with no copy yet, its capabilities answer MAY declare compiled-in
	// defaults (it never calls the tracker to answer capabilities), while a
	// write and a filter still read the tracker.
	DependencyTypes(ctx context.Context) ([]string, error)

	// AddDependency records that issue id depends on issue to with edge type
	// depType, and reports whether the tracker changed: false when the same
	// edge with the same type already existed.
	AddDependency(ctx context.Context, id, to, depType string) (changed bool, err error)

	// RemoveDependency drops the edge of type depType from id to to, and
	// reports whether the tracker changed: false when no such edge existed
	// (including an edge between the same pair with a different type, which is
	// left alone).
	RemoveDependency(ctx context.Context, id, to, depType string) (changed bool, err error)
}

// DependencyTypeResolver is an OPTIONAL refinement of DependencyWriter for a
// backend whose accepted list is a cached copy of its tracker's: told the types
// a request names, it MAY refresh its copy once before answering, so a type the
// tracker gained since the copy was taken is accepted. Wherever a request names
// types (dep_add, dep_remove, a create carrying dependencies, a deps type
// filter) the dispatch table calls DependencyTypesFor instead of
// DependencyTypes, and then refuses a type the answer does not contain exactly
// as before.
type DependencyTypeResolver interface {
	// DependencyTypesFor returns the accepted list, as DependencyTypes does,
	// for a request naming requested.
	DependencyTypesFor(ctx context.Context, requested []string) ([]string, error)
}

// ParentChildDependencyType is the dependency type that is outside the
// dependency write model: an issue's parent is its own field, set with issue
// create --parent.
const ParentChildDependencyType = "parent-child"

// ForceCloser is an OPTIONAL issue provider capability (bead pg2-jp5m8): a
// backend whose tracker can REFUSE a close (beads refuses to close an issue
// that still has an open blocker) implements it so a caller that owns the
// issue can close it regardless. The "close" op's wire args carry
// "force":true only when the caller passed --force, and the dispatch table
// routes that call to CloseForce. A provider that does not implement it has
// no refusal to override (issue-jira's resolving transition is never blocked
// by a dependency), so the flag is a documented no-op there and the call runs
// as an ordinary Close.
type ForceCloser interface {
	// CloseForce closes issue id like Close, but does not let an open
	// blocker stop it. Closing the issue does not touch its blockers.
	CloseForce(ctx context.Context, id, reason string) error
}

// QueryParamsSupporter is an OPTIONAL issue provider capability (bead
// pg2-eclw3j.3): a provider whose List substitutes {name} placeholders from
// schema.QueryParamsFromContext (after splitting an expression into tokens)
// reports true. The "list" dispatch entry refuses a parameterized query, or a
// request carrying params, for any other provider.
type QueryParamsSupporter interface {
	SupportsQueryParams() bool
}
