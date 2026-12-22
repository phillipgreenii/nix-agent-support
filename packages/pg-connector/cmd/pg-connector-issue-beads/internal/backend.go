// backend.go: Backend implements pkg/provider/issue.Provider against this
// workspace's own bd tracker — the first Tier-2 Issue backend (interfaces.md's op catalog). Show's read side and Create's write side follow the concrete
// bd-CLI-wrapper precedent the retired PR tool's pkg/beads/mergerequest.go and
// action.go already establish (exec bd, parse `--json`/parse the returned
// id); Comment and Transition are new code with no existing wrapper in the retired PR tool
// to port, using that same exec-and-parse STYLE as their only precedent
// [bead: Carry-over basis].
//
// AuthChecker (pkg/provider.AuthChecker, INV-AUTH-1) is deliberately NOT
// implemented: this workspace's bd/dolt setup is a local embedded or
// shared-launchd-agent Dolt server with no remote, per-caller credential
// concept — there is no token/session for CheckAuth to validate, the same
// reasoning INV-AUTH-1 gives for pg-connector-scm-git's local git backend.
// pg-connector's own auth_status fan-out (cmd/pg-connector/auth.go)
// already recognizes a provider with no auth_status dispatch-table entry
// generically (via the wire-level unknown_op sentinel) and reports it as
// disabled/"not applicable" — no forced or meaningless answer is needed
// here.
package internal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-issue-beads/internal/budget"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider/issue"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// Backend is pg-connector-issue-beads' concrete issue.Provider
// implementation.
type Backend struct {
	runner Runner

	// depTypes caches the dependency types bd reported (deps.go), guarded by
	// depTypesMu; nil until the first successful read.
	depTypesMu sync.Mutex
	depTypes   []string
}

// New returns a Backend wrapping the given Runner. Production wiring passes
// NewCLIRunner(); tests inject a fake Runner.
func New(r Runner) *Backend {
	return &Backend{runner: r}
}

// Compile-time check that Backend satisfies the issue capability's
// Provider interface.
var _ issue.Provider = (*Backend)(nil)

// Compile-time check that Backend also implements the optional children
// capability (bead pg2-nd60k).
var _ issue.ChildrenLister = (*Backend)(nil)

// Workspace reports the bd workspace directory this Backend's Runner is
// (or would be) pinned to, without invoking bd — main.go's capabilities
// handler uses this to advertise which tracker this backend instance
// targets [bead: pg2-1q9c0, AC2], alongside schema.Issue.Tracker on actual
// Show/Create responses.
func (b *Backend) Workspace() (string, error) {
	return b.runner.Workspace()
}

// Vocabulary is this backend's declared, non-empty state vocabulary — the
// concrete backing for the sibling "generic issue entity/capability"
// packet's vocabulary.state check (INV-VER-1). These are bd's own
// BUILT-IN statuses, read directly from `bd statuses --json` (bd v1.2.2) —
// open/in_progress/blocked/deferred/closed/pinned/hooked — rather than
// guessed from memory of how bd is used elsewhere [bead: Produces]. A
// workspace MAY additionally configure custom statuses via
// `bd config set status.custom ...`; those are not reflected here since
// they are per-workspace configuration, not a fixed part of bd itself, and
// discovering them would require this backend to shell out to
// `bd statuses` on every capabilities call for no benefit any known
// consumer needs today.
var Vocabulary = []string{
	"open",
	"in_progress",
	"blocked",
	"deferred",
	"closed",
	"pinned",
	"hooked",
}

// PriorityVocabulary is this backend's declared, non-empty priority
// vocabulary — bd's own real accepted `-p`/`--priority` values ("Priority
// (0-4 or P0-P4, 0=highest)", read directly from `bd create --help`, bd
// v1.2.2), rendered in the "P<n>" form formatPriority itself emits: a
// faithful, round-trippable rendering of bd's actual model, not the
// invented "High"/"Medium"/"Low" scale schema.Issue.Priority's doc comment
// used to (wrongly) advertise as if it were universal [review finding A-33]. Wired into this
// backend's capabilities response as vocabulary.priority by
// cmd/pg-connector-issue-beads/main.go's capabilitiesBase.
var PriorityVocabulary = []string{"P0", "P1", "P2", "P3", "P4"}

// BudgetDeniedMessage is the wire error message when the bd budget denied a
// call after its bounded wait; the call took no slot and started no bd, so
// the caller may retry it.
const BudgetDeniedMessage = "bd budget denied (retryable): no bd slot or per-minute window entry was free within the wait bound; retry the call"

// run execs `bd args... --json` and returns the decoded payload, or a
// scriptout-taxonomy error. It handles bd's three observed shapes uniformly
// (see bd.go's doc comment): a well-formed {"data":{"error":...}} envelope
// still written on a non-zero exit, a stderr-only failure with empty
// stdout (falls back to classifying the wrapped exec error's own message,
// which still carries bd's stderr tail), and a genuinely successful exit 0
// with empty stdout.
//
// That third case is deliberately NOT folded into "empty stdout means
// failure": write-success is decided from bd's own exit code (runErr),
// never from whether stdout happened to be non-empty [fix direction,
// review finding A-24]. Every op
// this backend calls with `--json` today always echoes a JSON envelope on
// success, so this path is not reachable against the real bd v1.2.2 this
// backend was verified against — but Comment and Transition already
// discard whatever payload b.run returns (see their callers below), so a
// future bd version that stops echoing JSON on those ops would otherwise
// turn an actually-landed write into a reported scriptout.ErrUnavailable
// with no way to tell the two cases apart from this backend's own output.
// Show and Create still fail distinctly under that same hypothetical
// future change: they pass the (nil) data on to bdIssueFromArray /
// bdIssueFromObject, which reject nil input as a decode failure rather than
// silently succeeding with a zero-value issue.
func (b *Backend) run(ctx context.Context, args ...string) (jsonData []byte, err error) {
	out, runErr := b.runner.Run(ctx, args...)
	if errors.Is(runErr, budget.ErrDenied) {
		return nil, scriptout.WrapError(scriptout.ErrUnavailable, BudgetDeniedMessage)
	}
	if strings.TrimSpace(out) == "" {
		if runErr != nil {
			return nil, classifyBDErrorMessage(runErr.Error())
		}
		return nil, nil
	}
	data, bdErrMsg, parseErr := decodeBDEnvelope(out)
	if parseErr != nil {
		if runErr != nil {
			return nil, classifyBDErrorMessage(runErr.Error())
		}
		return nil, scriptout.WrapError(scriptout.ErrUnavailable, parseErr.Error())
	}
	if bdErrMsg != "" {
		return nil, classifyBDErrorMessage(bdErrMsg)
	}
	return data, nil
}

// formatPriority renders bd's integer priority (0-4, 0=highest) as the
// "P<n>" form bd's own `-p`/`--priority` flag documents as an accepted
// alias ("Priority (0-4 or P0-P4, 0=highest)") — a faithful round-trippable
// rendering of bd's actual model rather than an invented High/Medium/Low
// scale (the retired PR tool's carried-over api.Issue.Priority convention has no fixed
// scale of its own; each backend's Show renders whatever its tracker
// returns as a string).
func formatPriority(p int) string {
	return fmt.Sprintf("P%d", p)
}

// toSchemaIssue maps a decoded bdIssue onto the issue capability's shared
// wire shape. URL is left empty: bd is a local CLI tool with no bd-native
// hosted web URL convention in this workspace (unlike a GitHub/Jira issue),
// and schema.Issue's own doc already treats an empty URL as: "empty when
// the backend does not supply one." Tracker carries the resolved bd
// workspace directory this particular call actually hit [bead: pg2-1q9c0,
// AC2] — populated by the caller (Show/Create) from Backend.tracker, not
// derived from iss itself. Description/Assignee/Parent/Deps are carried
// straight through from bdIssue's own fields, added by bead pg2-akfw5
// (review finding A-33: this
// mapping previously dropped all four).
//
// Owner is carried straight through from bdIssue's own owner field, added
// by bead pg2-t9zzg (D-F8) — distinct from Assignee.
//
// asOf is this call's own completion time (bead pg2-2j5ac.28.3, mirroring
// pkg/schema/pr.go's toSchemaPR/asOf precedent exactly): every call site
// below execs `bd` fresh with no local cache of bd's own facts, so Stale
// is always false. CreatedAt/UpdatedAt/DueDate/ExternalRefs/Metadata are carried
// straight through from bdIssue's own created_at/updated_at/due_at/external_ref/
// metadata fields (the last coerced to string-to-string via
// bdMetadataToStrings — see its own doc comment).
func toSchemaIssue(iss *bdIssue, tracker string, asOf time.Time) *schema.Issue {
	var deps []schema.IssueDependency
	for _, d := range iss.Dependencies {
		deps = append(deps, schema.IssueDependency{ID: d.ID, Type: d.DependencyType})
	}
	var externalRefs []string
	if iss.ExternalRef != "" {
		externalRefs = []string{iss.ExternalRef}
	}
	return &schema.Issue{
		ID:           iss.ID,
		Title:        iss.Title,
		State:        iss.Status,
		Priority:     formatPriority(iss.Priority),
		Labels:       iss.Labels,
		IssueType:    iss.IssueType,
		Tracker:      tracker,
		Description:  iss.Description,
		Assignee:     iss.Assignee,
		Owner:        iss.Owner,
		Parent:       iss.Parent,
		Deps:         deps,
		CommentCount: iss.CommentCount,
		AsOf:         asOf.Format(time.RFC3339),
		Stale:        false,
		CreatedAt:    iss.CreatedAt,
		UpdatedAt:    iss.UpdatedAt,
		DueDate:      iss.DueAt,
		DeferUntil:   iss.DeferUntil,
		Metadata:     bdMetadataToStrings(iss.Metadata),
		ExternalRefs: externalRefs,
	}
}

// tracker returns the resolved bd workspace directory the Runner is
// pinned to, for toSchemaIssue's Tracker field. Empty on resolution
// failure rather than propagating the error: by construction this is only
// called after a b.run call has already succeeded, which itself requires
// the same resolution to have succeeded first — so an error here would
// indicate a Runner implementation that answers Run and Workspace
// inconsistently, not a real failure mode of CLIRunner. A defensive empty
// string keeps that inconsistency from taking down an otherwise-successful
// response.
func (b *Backend) tracker() string {
	dir, err := b.runner.Workspace()
	if err != nil {
		return ""
	}
	return dir
}

// Show implements issue.Provider.Show via `bd show <id> --json`. --readonly
// is passed explicitly [bead: pg2-1q9c0, AC3]: Show never writes, so this
// costs nothing on the happy path and blocks any write bd itself is willing
// to perform under this op (defense in depth, not a behavior change for a
// correctly-behaving `bd show`).
//
// id is placed AFTER a literal "--" terminator, ahead of every one of this
// call's own flags [bead: pg2-usu5b; review finding A-8]. Without it, a
// caller-supplied id equal to a real
// bd flag (e.g. "--current") is parsed by bd's own cobra/pflag layer as
// that flag rather than as a positional id — verified live against bd
// v1.2.2: `bd show --current --readonly --json` (the old unescaped shape,
// with id="--current") returns bd's workspace-wide "last touched" issue
// instead of erroring, silently substituting an unrelated bead for the one
// the caller named. `--` forces everything after it to be treated as a
// literal positional, so the same id now correctly resolves to "no issue
// found" instead of hijacking the call.
func (b *Backend) Show(ctx context.Context, id string) (*schema.Issue, error) {
	if strings.TrimSpace(id) == "" {
		return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "issue: id required")
	}
	data, err := b.run(ctx, "show", "--readonly", "--json", "--", id)
	if err != nil {
		return nil, err
	}
	iss, err := bdIssueFromArray(data)
	if err != nil {
		return nil, err
	}
	return toSchemaIssue(iss, b.tracker(), time.Now().UTC()), nil
}

// Create implements issue.Provider.Create via `bd create ... --json`. It
// carries over action.go's CreateAction "exec bd create ..., parse the
// returned id" plumbing [bead: Carry-over basis], adapted to a plain bd
// issue with none of CreateAction's parent-child/discovered-from wiring —
// that wiring is specific to the retired PR tool's review workflow and does not carry
// over. --description was added by bead pg2-akfw5 (review finding A-33: Create previously
// had no way to set one at all). --metadata/--parent were added by bead
// pg2-2j5ac.28.3 (this bead's own Contract widening IssueInput). Metadata
// uses bd create's own `--metadata` flag — a single JSON-blob value, the
// ONLY metadata-setting flag `bd create` has (unlike `bd update`, which
// additionally offers the per-key-merge `--set-metadata` Update uses
// below) — so a fresh create's metadata is always a full, first-write
// REPLACE, never a merge concern.
func (b *Backend) Create(ctx context.Context, input issue.IssueInput) (*schema.Issue, error) {
	if strings.TrimSpace(input.Title) == "" {
		return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "issue: title required")
	}
	args := []string{"create", "--title", input.Title, "--json"}
	if input.Priority != "" {
		args = append(args, "-p", input.Priority)
	}
	if input.IssueType != "" {
		args = append(args, "--type", input.IssueType)
	}
	if input.Description != "" {
		args = append(args, "--description", input.Description)
	}
	if input.Parent != "" {
		args = append(args, "--parent", input.Parent)
	}
	if len(input.Labels) > 0 {
		// CSV-quoted, not a bare "," join: bd's own `--labels` flag is a
		// pflag StringSlice, which decodes its value via encoding/csv —
		// see joinBDLabels's doc comment [review finding A-33].
		joined, joinErr := joinBDLabels(input.Labels)
		if joinErr != nil {
			return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "issue: encode labels: "+joinErr.Error())
		}
		args = append(args, "--labels", joined)
	}
	if len(input.Metadata) > 0 {
		encoded, encodeErr := json.Marshal(input.Metadata)
		if encodeErr != nil {
			return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "issue: encode metadata: "+encodeErr.Error())
		}
		args = append(args, "--metadata", string(encoded))
	}
	if len(input.Deps) > 0 {
		// The new issue depends on each id, created in bd's own atomic create.
		// Types are validated against bd's declared list first, so an
		// undeclared type fails before bd creates anything.
		types, typesErr := b.DependencyTypes(ctx)
		if typesErr != nil {
			return nil, typesErr
		}
		specs := make([]string, 0, len(input.Deps))
		for _, d := range input.Deps {
			if !slices.Contains(types, d.Type) {
				return nil, scriptout.WrapError(scriptout.ErrInvalidArgument,
					fmt.Sprintf("issue: dependency type %q is not accepted (accepted types: %s)", d.Type, strings.Join(types, ", ")))
			}
			specs = append(specs, bdCreateDepSpec(d))
		}
		args = append(args, "--deps", strings.Join(specs, ","))
	}
	data, err := b.run(ctx, args...)
	if err != nil {
		return nil, err
	}
	iss, err := bdIssueFromObject(data)
	if err != nil {
		return nil, err
	}
	return toSchemaIssue(iss, b.tracker(), time.Now().UTC()), nil
}

// bdCreateDepSpec spells one dependency for `bd create --deps`: the new issue
// depends on d.ID. bd reads the type "blocks" there as the reverse direction
// (d.ID would depend on the new issue), so the portable "blocks" is spelled
// blocked-by, which bd maps to its blocking type in the right direction; every
// other type is passed verbatim.
func bdCreateDepSpec(d schema.IssueDependency) string {
	if d.Type == "blocks" {
		return "blocked-by:" + d.ID
	}
	return d.Type + ":" + d.ID
}

// Comment implements issue.Provider.Comment via `bd comment <id> <body>
// --json`. New code (no existing wrapper in the retired PR tool to port), using
// action.go/mergerequest.go's exec-and-parse pattern as its style precedent
// only.
//
// Both id and body are caller-supplied and are placed AFTER a literal "--"
// terminator, ahead of this call's own --json flag [bead: pg2-usu5b;
// review finding A-8] — see
// Show's doc comment for why: an unescaped id/body equal to a real bd flag
// (e.g. "--claim") would otherwise be parsed as that flag by bd's own
// cobra/pflag layer instead of as a literal comment argument.
func (b *Backend) Comment(ctx context.Context, id, body string) error {
	if strings.TrimSpace(id) == "" {
		return scriptout.WrapError(scriptout.ErrInvalidArgument, "issue: id required")
	}
	if strings.TrimSpace(body) == "" {
		return scriptout.WrapError(scriptout.ErrInvalidArgument, "issue: comment body required")
	}
	_, err := b.run(ctx, "comment", "--json", "--", id, body)
	return err
}

// Transition implements issue.Provider.Transition via `bd update <id>
// --status <targetState> --json`. New code (no existing wrapper in the retired PR tool to
// port). Freedom-boundary choice: this method does NOT validate
// targetState against Vocabulary client-side — it defers entirely to bd
// update's own rejection (bd's `invalid status "..."` message, classified
// generically as ErrUnavailable by classifyBDErrorMessage — a well-formed
// rejection of an unrecognized target state per issue.Provider.Transition's
// own doc comment, not this method's job to pre-validate).
//
// id is caller-supplied and is placed AFTER a literal "--" terminator,
// ahead of this call's own --status/--json flags [bead: pg2-usu5b; review finding A-8]. targetState is
// passed as --status's flag VALUE (space-separated, not positional) —
// pflag consumes the very next token unconditionally as that flag's value
// regardless of its shape, so it needs no escaping. Without the "--"
// before id, a caller-supplied id equal to a real bd flag (e.g. "--claim")
// is parsed as that flag instead of a positional id — verified live
// against bd v1.2.2: `bd update --claim --status closed --json` (the old
// unescaped shape, with id="--claim" and targetState="closed") claims AND
// closes bd's workspace-wide "last touched" issue — an unrelated bead the
// caller never named, not the one it asked to transition. `--` forces
// everything after it to be treated as a literal positional, so the same
// id now correctly resolves to "no issue found" instead of hijacking the
// call.
func (b *Backend) Transition(ctx context.Context, id, targetState string) error {
	if strings.TrimSpace(id) == "" {
		return scriptout.WrapError(scriptout.ErrInvalidArgument, "issue: id required")
	}
	if strings.TrimSpace(targetState) == "" {
		return scriptout.WrapError(scriptout.ErrInvalidArgument, "issue: target_state required")
	}
	_, err := b.run(ctx, "update", "--status", targetState, "--json", "--", id)
	return err
}

// listFingerprintExcludes is the volatile-field list this backend declares
// on every list result (IssueListResult.FingerprintExcludes): bd's
// `metadata.last_checked_at` is stamped by a periodic checker on issues whose
// content did not change, so it MUST NOT change an issue's list fingerprint
// (a status or other content change still does).
var listFingerprintExcludes = []string{"metadata.last_checked_at"}

// List implements issue.Provider.List against bd (bead pg2-2j5ac.28.1,
// design's own binding decision): query has ALREADY been resolved
// from the request's own config.queries block by
// pkg/provider/issue/dispatch.go's "list" handler — query_not_recognized
// is never this method's concern. Each element of query is a FULL bd
// argument vector (parseBDListExpr splits + validates it, permitting only
// "ready"/"list" as the first token); this method appends --json --limit
// 0 itself, NEVER trusted from the config value, so a config author
// cannot smuggle in a different --limit/--json flag. Every expression's
// matches are unioned, deduplicated by id (design's "run each, union
// results deduplicated by id" rule) — Truncated false: bd's own
// --limit 0 means unlimited, so this backend never truncates its own
// result set (except a ranged call that met an issue whose updated_at it
// could not judge, which sets it true).
//
// cursor is accepted-and-ignored (the 2026-09-18 operator decision
// widening issue.Provider.List to a 4th cursor param, mirroring PR's own
// pg2-2j5ac.30.3/.6 precedent, added this parameter to keep this backend
// satisfying the interface): this backend has never returned a non-nil
// cursor, and bd's own `bd list`/`bd ready` have no incremental/paging
// concept this method could apply a cursor to — no behavior change from
// this addition.
func (b *Backend) List(ctx context.Context, query schema.QueryExpr, idsOnly bool, cursor json.RawMessage) (*schema.IssueListResult, error) {
	// Ranged list (bead pg2-ttk9t, WT-D18): list_since/list_before are applied
	// client-side to each issue's updated_at (listrange.go). A malformed
	// bound is invalid_argument, before any bd call.
	rng, rngErr := scriptout.ListRangeFromContext(ctx)
	if rngErr != nil {
		return nil, rngErr
	}
	imprecise := false
	tracker := b.tracker()
	qp := schema.QueryParamsFromContext(ctx)
	seen := make(map[string]bool)
	entities := make([]schema.Issue, 0)
	for _, expr := range query {
		argv, parseErr := parseBDListExpr(expr)
		if parseErr != nil {
			// A malformed/disallowed query expression is a config-
			// authoring problem, not the caller's fault (the caller only
			// ever supplies a query NAME, already resolved by the
			// dispatch table before this method is ever reached) —
			// ErrUnavailable is this taxonomy's closest fit for "this
			// backend's own configuration is broken" (INV-ERR-2).
			return nil, scriptout.WrapError(scriptout.ErrUnavailable, parseErr.Error())
		}
		// Parameter values are substituted AFTER the split, so each value is
		// part of one argv element and cannot add a flag; a placeholder that
		// names no declared param is left unreplaced and refused, so bd never
		// sees a literal brace (bead pg2-eclw3j.3). The first failing
		// expression fails the whole source: the umbrella reports it as a
		// non-succeeded source and a decider fails closed.
		argv, subErr := qp.Def.SubstituteParams(argv, qp.Values)
		if subErr != nil {
			return nil, scriptout.WrapError(scriptout.ErrUnavailable, "bd: query expression "+subErr.Error())
		}
		data, err := b.run(ctx, append(argv, "--json", "--limit", "0")...)
		if err != nil {
			return nil, err
		}
		issues, err := bdIssuesFromArray(data)
		if err != nil {
			return nil, err
		}
		asOf := time.Now().UTC()
		for _, iss := range issues {
			if seen[iss.ID] {
				continue
			}
			keep, imp := issueInRange(iss.UpdatedAt, rng)
			imprecise = imprecise || imp
			if !keep {
				continue
			}
			seen[iss.ID] = true
			entities = append(entities, *toSchemaIssue(&iss, tracker, asOf))
		}
	}
	ids := make([]string, 0, len(entities))
	for _, e := range entities {
		ids = append(ids, e.ID)
	}
	result := &schema.IssueListResult{
		Entities:            entities,
		PresentIDs:          ids,
		Cursor:              nil,
		Truncated:           imprecise,
		FingerprintExcludes: listFingerprintExcludes,
	}
	if idsOnly {
		result.Entities = nil
	}
	return result, nil
}

// SupportsQueryParams implements issue.QueryParamsSupporter: List substitutes
// {name} placeholders from the context's schema.QueryParams.
func (b *Backend) SupportsQueryParams() bool { return true }

// Update implements issue.Provider.Update via `bd update <id> ... --json`
// (bead pg2-2j5ac.28.3): every populated field of fields is applied in ONE
// bd invocation, per the Contract's own "applied in ONE call" requirement.
// Metadata uses bd's own `--set-metadata` (repeatable key=value, a per-key
// MERGE into existing metadata) rather than Create's `--metadata` (a
// full-blob REPLACE) — IssueUpdateFields' own doc comment names this
// choice explicitly. fields.ReleaseExpiredClaim (with ClearAssignee) lets the
// write take the issue back from a holder whose lease has expired, under a
// bd compare-and-swap guard (expiredClaimGuard, pg2-9rq3r). id is placed after a literal "--" terminator, ahead
// of every flag [bead: pg2-usu5b; review finding A-8], mirroring
// Show/Comment/Transition's identical defense-in-depth.
func (b *Backend) Update(ctx context.Context, id string, fields issue.IssueUpdateFields) (*schema.Issue, error) {
	if strings.TrimSpace(id) == "" {
		return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "issue: id required")
	}
	args := []string{"update"}
	args = append(args, joinBDSetMetadataArgs(fields.Metadata)...)
	for _, l := range fields.AddLabels {
		args = append(args, "--add-label", l)
	}
	for _, l := range fields.RemoveLabels {
		args = append(args, "--remove-label", l)
	}
	if fields.Priority != "" {
		args = append(args, "--priority", fields.Priority)
	}
	if fields.Title != "" {
		args = append(args, "--title", fields.Title)
	}
	if fields.Description != "" {
		args = append(args, "--description", fields.Description)
	}
	if fields.Status != "" {
		args = append(args, "--status", fields.Status)
	}
	if fields.ClearAssignee {
		// "--assignee=" (single token) is bd's clear-the-assignee spelling;
		// with --status it is one atomic reopen-and-unclaim (pg2-1pt7r).
		args = append(args, "--assignee=")
	}
	if fields.ClearDefer {
		// "--defer=" (single token) is bd's clear-the-deferral spelling
		// ("empty to clear"); a reopen otherwise keeps the old defer_until and
		// the issue stays out of `bd ready` (pg2-vhs3e, verified on bd 1.2.2).
		args = append(args, "--defer=")
	}
	if strings.TrimSpace(fields.DeferUntil) != "" {
		if fields.ClearDefer {
			return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "issue: defer_until and clear_defer are mutually exclusive")
		}
		// Single token so a value starting with "-" or "+" is never parsed as a flag.
		args = append(args, "--defer="+strings.TrimSpace(fields.DeferUntil))
	}
	if fields.ReleaseExpiredClaim {
		if !fields.ClearAssignee {
			return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "issue: release_expired_claim requires clear_assignee")
		}
		if fields.ReleaseClaimFrom != "" {
			return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "issue: release_claim_from and release_expired_claim are mutually exclusive")
		}
		guard, gerr := b.expiredClaimGuard(ctx, id, time.Now().UTC())
		if gerr != nil {
			return nil, gerr
		}
		args = append(args, guard...)
	}
	if fields.ReleaseClaimFrom != "" {
		if !fields.ClearAssignee {
			return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "issue: release_claim_from requires clear_assignee")
		}
		args = append(args, "--if-assignee", fields.ReleaseClaimFrom, "--if-status", "in_progress")
	}
	args = append(args, "--json", "--", id)
	data, err := b.run(ctx, args...)
	if err != nil {
		return nil, err
	}
	iss, err := bdIssueFromArray(data)
	if err != nil {
		return nil, err
	}
	return toSchemaIssue(iss, b.tracker(), time.Now().UTC()), nil
}

// expiredClaimGuard reads id and, ONLY when it is in_progress under a holder
// whose claim lease expired before now, returns the bd compare-and-swap flags
// `--if-assignee <holder> --if-status in_progress` that make a clearing
// update of that dead claim go through (pg2-9rq3r). bd 1.3.1 refuses to
// change the assignee of an in_progress bead held by another actor even after
// the lease expires, but a guarded write naming the observed holder passes,
// and a holder that heartbeated, changed or released since the read makes bd
// write nothing and exit 13 instead of being overwritten. Any other state (a
// live lease, no lease, an unparseable lease, not in_progress, no assignee)
// returns no flags: the update is then attempted as-is, so a live holder is
// never stolen and bd's own refusal is the caller's error.
func (b *Backend) expiredClaimGuard(ctx context.Context, id string, now time.Time) ([]string, error) {
	data, err := b.run(ctx, "show", "--readonly", "--json", "--", id)
	if err != nil {
		return nil, err
	}
	iss, err := bdIssueFromArray(data)
	if err != nil {
		return nil, err
	}
	if iss.Status != "in_progress" || iss.Assignee == "" {
		return nil, nil
	}
	expires, perr := time.Parse(time.RFC3339, iss.LeaseExpiresAt)
	if perr != nil || !expires.Before(now) {
		return nil, nil
	}
	return []string{"--if-assignee", iss.Assignee, "--if-status", "in_progress"}, nil
}

// Close implements issue.Provider.Close via `bd close <id> --reason
// <reason> --json` (bead pg2-2j5ac.28.3). New code, using bd's own
// documented `--reason` flag; an empty reason simply omits the flag
// rather than passing an empty string bd would otherwise have to reject
// or accept as a no-op value. id is placed after a literal "--"
// terminator [bead: pg2-usu5b; review finding A-8], mirroring
// Comment/Transition's identical defense-in-depth. This method reports
// only error, mirroring Comment/Transition's own thin return — a caller
// wanting the resulting state re-fetches via Show, exactly as this
// bead's own manual validation test does.
func (b *Backend) Close(ctx context.Context, id, reason string) error {
	return b.closeIssue(ctx, id, reason, false)
}

// CloseForce implements issue.ForceCloser (bead pg2-jp5m8) via `bd close
// --force`: bd refuses a plain close of an issue that has open blockers
// ("cannot close blocked issue"), and --force closes it anyway. The blockers
// themselves are left untouched.
func (b *Backend) CloseForce(ctx context.Context, id, reason string) error {
	return b.closeIssue(ctx, id, reason, true)
}

func (b *Backend) closeIssue(ctx context.Context, id, reason string, force bool) error {
	if strings.TrimSpace(id) == "" {
		return scriptout.WrapError(scriptout.ErrInvalidArgument, "issue: id required")
	}
	args := []string{"close"}
	if reason != "" {
		args = append(args, "--reason", reason)
	}
	if force {
		args = append(args, "--force")
	}
	args = append(args, "--json", "--", id)
	_, err := b.run(ctx, args...)
	return err
}

// Deps implements issue.Provider.Deps (bead pg2-2j5ac.28.3) via recursive
// `bd dep list <id> --direction down --type blocks --json` calls: "down"
// is bd's own "what THIS issue depends on" direction — the blocked-by set
// the Contract names — filtered to the "blocks" dependency type only,
// deliberately narrower than Show's own one-level Deps field (which
// surfaces EVERY edge type: bd's own dependency vocabulary also includes
// parent-child/related/discovered-from/supersedes/tracks/until/caused-by/
// validates, none of which mean "blocks completion" the way a "blocks"
// edge does — verified live: an unfiltered `bd dep tree` pulls in
// unrelated parent/related/discovered-from edges reaching well beyond
// this issue's own blocking chain, which "waiting-on-me" tooling does not
// want). Traversal is breadth-first with cycle protection (a bead
// dependency graph is not guaranteed acyclic in every workspace); each id
// is visited at most once, and the root id itself is never included in
// the result.
//
// The query's type filter picks the edge types followed (one `bd dep list`
// call per type per visited issue), direction blocking walks `--direction up`
// (the issues that depend on the given one), and depth 1 stops after the
// root's own edges. Every walked edge is reported as {from, to, type} with
// from depending on to, in either direction.
func (b *Backend) Deps(ctx context.Context, id string, q issue.DepsQuery) (*schema.IssueDepsResult, error) {
	if strings.TrimSpace(id) == "" {
		return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "issue: id required")
	}
	q, qerr := q.Normalized()
	if qerr != nil {
		return nil, qerr
	}
	bdDirection := "down"
	if q.Direction == issue.DepsDirectionBlocking {
		bdDirection = "up"
	}
	tracker := b.tracker()
	visited := map[string]bool{id: true}
	queue := []string{id}
	ids := make([]string, 0)
	edges := make([]schema.IssueDepsEdge, 0)
	seenEdges := map[schema.IssueDepsEdge]bool{}
	var entities []schema.Issue
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, depType := range q.Types {
			data, err := b.run(ctx, "dep", "list", "--direction", bdDirection, "--type", depType, "--json", "--", cur)
			if err != nil {
				return nil, err
			}
			recs, recErr := bdDepRecordsFromArray(data)
			if recErr != nil {
				return nil, recErr
			}
			asOf := time.Now().UTC()
			for i := range recs {
				rec := recs[i]
				edge := schema.IssueDepsEdge{From: cur, To: rec.ID, Type: depType}
				if q.Direction == issue.DepsDirectionBlocking {
					edge.From, edge.To = rec.ID, cur
				}
				if rec.DependencyType != "" {
					edge.Type = rec.DependencyType
				}
				if !seenEdges[edge] {
					seenEdges[edge] = true
					edges = append(edges, edge)
				}
				if visited[rec.ID] {
					continue
				}
				visited[rec.ID] = true
				ids = append(ids, rec.ID)
				if q.Full {
					entities = append(entities, *toSchemaIssue(&rec.bdIssue, tracker, asOf))
				}
				if q.Depth != issue.DepsDepthOne {
					queue = append(queue, rec.ID)
				}
			}
		}
		if q.Depth == issue.DepsDepthOne {
			break
		}
	}
	return &schema.IssueDepsResult{IDs: ids, Entities: entities, Edges: edges}, nil
}

// Children implements issue.ChildrenLister via `bd list --parent=<id>
// --json --limit 0 --readonly` (bead pg2-nd60k, daily-focus design item
// (t)): the NON-CLOSED direct children of id (bd list excludes closed ones
// unless --all is passed, which this op deliberately does not).
//
// The argv is built here, not taken from a configured query: a query
// expression is a static argv (parseBDListExpr) and cannot carry a per-call
// parent id. The id is joined to --parent with "=" so pflag cannot read an
// id that looks like a flag as one (verified against bd v1.2.2: the "="
// form takes the value literally), the same defence Show gets from its "--"
// terminator.
//
// bd list --parent answers an EMPTY list for a parent that does not exist,
// which would be indistinguishable from "no children" and would defeat
// DispatchTargeted's try-each resolution policy (a non-bead key reaching
// this backend first would "succeed" with no children). So the parent is
// resolved with Show first, and an unknown id answers not_found. Both reads
// are read-only, and any failure of either is returned as an error rather
// than an empty list, so a caller can fail closed.
func (b *Backend) Children(ctx context.Context, id string) (*schema.IssueChildrenResult, error) {
	if strings.TrimSpace(id) == "" {
		return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "issue: id required")
	}
	if _, err := b.Show(ctx, id); err != nil {
		return nil, err
	}
	data, err := b.run(ctx, "list", "--parent="+id, "--readonly", "--json", "--limit", "0")
	if err != nil {
		return nil, err
	}
	issues, err := bdIssuesFromArray(data)
	if err != nil {
		return nil, err
	}
	tracker := b.tracker()
	asOf := time.Now().UTC()
	children := make([]schema.Issue, 0, len(issues))
	for i := range issues {
		children = append(children, *toSchemaIssue(&issues[i], tracker, asOf))
	}
	return &schema.IssueChildrenResult{Children: children}, nil
}
