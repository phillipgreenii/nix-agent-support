// issue.go: the "pg-connector issue" CLI verb group, built by the "generic
// issue entity/capability" packet on top of the Tier-1 core's
// registry/dispatcher and outcome-reporting helper, mirroring pr.go's
// identical structure. pg-connector remains the only user-facing CLI
// surface — issue is one of its verb groups, never a separate binary.
//
// Each of these four verbs is a targeted op and uses the Tier-1
// targeted-op exit-code scheme (0/4/8/3/2/1) via outcome.go's TargetedExitCode —
// this file calls the dispatcher and hands TargetedExitCode the raw
// per-call result/error it got back; it never decides the exit code
// itself. comment/transition are id-keyed and dispatch via dispatch.go's
// DispatchTargeted, which implements this docket's multi-instance
// resolution policy across every backend registered under connector.issue
// (try each in registration order, stopping at the first non-not_found
// answer). show instead dispatches via cache_dispatch.go's
// dispatchShowWithCache (phase 14, bead pg2-2j5ac.42.2), which mirrors
// that same try-each policy but additionally falls back to this docket's
// umbrella entity cache on a per-backend "unavailable" answer. create is the one id-less write in this
// docket's scope and stays on Dispatch itself, which keeps hard-failing
// at N > 1 registered backends with no --backend pin exactly as before —
// the multi-instance resolution policy is scoped to id-keyed ops only, by
// this phase's own operator ruling.
//
// Every one of these four verbs, PLUS the new "list" verb below, carries
// its own --backend flag (bead pg2-2j5ac.28.1, design's "id-less op
// rule"): on show/create/comment/transition it PINS dispatch straight to
// that one backend (on create, this is also what design's rule means by
// "an id-less op ... MUST require it when the op cannot fan out
// meaningfully" — create's own N>1-with-no-pin hard-fail in Dispatch is
// unaffected, but a caller CAN now resolve that ambiguity by supplying
// --backend); on list it either pins the fan-out to that one backend or
// is left empty to fan out across every registered issue backend (see
// newIssueListCmd).
//
// transition's --state value is a plain string, never validated here
// against a fixed set: valid target-state values are declared per-backend
// in that backend's own capabilities response (vocabulary.state), since
// Jira/beads/GitHub Issues do not share one state vocabulary.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/dispatch"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/registry"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/client"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
	"github.com/spf13/cobra"
)

func newIssueCmd() *cobra.Command {
	issueCmd := &cobra.Command{
		Use:   "issue",
		Short: "Issue capability commands",
	}
	issueCmd.AddCommand(newIssueShowCmd())
	issueCmd.AddCommand(newIssueCreateCmd())
	issueCmd.AddCommand(newIssueCommentCmd())
	issueCmd.AddCommand(newIssueTransitionCmd())
	issueCmd.AddCommand(newIssueListCmd())
	issueCmd.AddCommand(newIssueUpdateCmd())
	issueCmd.AddCommand(newIssueCloseCmd())
	issueCmd.AddCommand(newIssueDepsCmd())
	issueCmd.AddCommand(newIssueChildrenCmd())
	issueCmd.AddCommand(newIssueDepCmd())
	issueCmd.AddCommand(newIssueChangesCmd())
	issueCmd.AddCommand(newChangesAckCmd("issue"))
	issueCmd.AddCommand(newCapabilitiesCmd("issue"))
	issueCmd.AddCommand(newHealthCmd("issue"))
	return issueCmd
}

func newIssueShowCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "show <id>",
		Short: "Show an issue's current state",
		Args:  cobra.ExactArgs(1),
	}
	backendFlag := addBackendFlag(cmd, "pin to exactly this backend, skipping the multi-instance try-each resolution policy")
	freshFlag := cmd.Flags().Bool("fresh", false, "skip the cache read-through and ask the origin (the unavailable stale fallback still applies)")
	watchFlag := cmd.Flags().Bool("watch", false, "also ask the backend that serves the issue to watch it (forwarded as watch: true; "+
		"a backend that keeps no store ignores it; the answer is the ordinary show and is never served from the umbrella cache alone)")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		reg, err := registry.LoadRegistry()
		if err != nil {
			return reportIssueTargetedOutcome(cmd, nil, err, humanizeIssueShow)
		}
		// dispatchShowWatch is the read-through entry point: a detail cache
		// entry within read_ttl answers with no backend call unless --fresh or
		// --watch, a live success keeps the cache current, and the result
		// carries served_from and age_seconds (INV-CACHE-4, INV-CACHE-5). A
		// show with --watch always reaches the backend (INTF-WIRE-WATCH-1).
		resp, dispatchErr := dispatchShowWatch(cmd.Context(), reg, "issue", args[0], *backendFlag, *freshFlag, *watchFlag)
		return reportIssueTargetedOutcome(cmd, resp, dispatchErr, humanizeIssueShow)
	}
	return cmd
}

func newIssueCreateCmd() *cobra.Command {
	var title, priority, issueType, description, parent string
	var labels, deps []string
	var metadata map[string]string
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a new issue",
		Args:  cobra.NoArgs,
	}
	backendFlag := addBackendFlag(cmd, "pin to exactly this backend (required when more than one is registered under connector.issue, since create cannot fan out meaningfully)")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		depEdges, depErr := parseCreateDeps(deps)
		if depErr != nil {
			return reportIssueTargetedOutcome(cmd, nil, depErr, humanizeIssueCreate)
		}
		reg, err := registry.LoadRegistry()
		if err != nil {
			return reportIssueTargetedOutcome(cmd, nil, err, humanizeIssueCreate)
		}
		// create is the id-less write in this docket's scope [bead
		// pg2-2j5ac.17.2]: it stays on Dispatch, not
		// DispatchTargeted, so it keeps hard-failing at N > 1
		// registered backends with no --backend pin exactly as before
		// the multi-instance resolution policy was introduced.
		resp, dispatchErr := dispatch.Dispatch(cmd.Context(), reg, "issue", "create", map[string]any{
			"title":       title,
			"priority":    priority,
			"labels":      labels,
			"issue_type":  issueType,
			"description": description,
			"metadata":    metadata,
			"parent":      parent,
			"deps":        depEdges,
		}, *backendFlag)
		return reportIssueTargetedOutcome(cmd, resp, dispatchErr, humanizeIssueCreate)
	}
	cmd.Flags().StringVar(&title, "title", "", "issue title (required)")
	cmd.Flags().StringVar(&priority, "priority", "", "issue priority")
	cmd.Flags().StringSliceVar(&labels, "labels", nil, "comma-separated labels")
	cmd.Flags().StringVar(&issueType, "issue-type", "", "issue type")
	// --description was added by bead pg2-akfw5 (review finding A-33: Create
	// previously had no way to set one at all).
	cmd.Flags().StringVar(&description, "description", "", "issue description")
	// --metadata/--parent were added by bead pg2-2j5ac.28.3 (this bead's
	// own Contract widening IssueInput).
	cmd.Flags().Var(newMetadataFlag(&metadata), "metadata", "custom metadata key=value (repeatable, or comma-separated within one flag)")
	cmd.Flags().StringVar(&parent, "parent", "", "parent issue id")
	cmd.Flags().StringArrayVar(&deps, "dep", nil, "typed dependency TYPE:ID: the new issue depends on ID (repeatable); the backend declares its accepted types, and one that declares none refuses the create")
	_ = cmd.MarkFlagRequired("title")
	return cmd
}

// parseCreateDeps turns the repeatable --dep TYPE:ID values into the wire
// edges of IssueInput.Deps. The split is at the LAST colon, so a type name may
// itself contain one (a tracker's own link type names are taken verbatim; no
// issue id of a backend contains a colon); an empty type or id is
// invalid_argument.
func parseCreateDeps(values []string) ([]schema.IssueDependency, error) {
	var edges []schema.IssueDependency
	for _, v := range values {
		i := strings.LastIndex(v, ":")
		ok := i >= 0
		var depType, id string
		if ok {
			depType, id = strings.TrimSpace(v[:i]), strings.TrimSpace(v[i+1:])
		}
		if !ok || depType == "" || id == "" {
			return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, fmt.Sprintf("--dep %q: want TYPE:ID", v))
		}
		edges = append(edges, schema.IssueDependency{ID: id, Type: depType})
	}
	return edges, nil
}

func newIssueCommentCmd() *cobra.Command {
	var body string
	cmd := &cobra.Command{
		Use:   "comment <id>",
		Short: "Add a comment to an issue",
		Args:  cobra.ExactArgs(1),
	}
	backendFlag := addBackendFlag(cmd, "pin to exactly this backend, skipping the multi-instance try-each resolution policy")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		humanize := func(json.RawMessage) (string, error) {
			return fmt.Sprintf("Comment added to issue %s", args[0]), nil
		}
		reg, err := registry.LoadRegistry()
		if err != nil {
			return reportIssueTargetedOutcome(cmd, nil, err, humanize)
		}
		resp, dispatchErr := dispatchWrite(cmd.Context(), reg, "issue", "comment", args[0], map[string]string{
			"id":   args[0],
			"body": body,
		}, *backendFlag)
		return reportIssueTargetedOutcome(cmd, resp, dispatchErr, humanize)
	}
	cmd.Flags().StringVar(&body, "body", "", "comment body (required)")
	_ = cmd.MarkFlagRequired("body")
	return cmd
}

func newIssueTransitionCmd() *cobra.Command {
	var state string
	cmd := &cobra.Command{
		Use:   "transition <id>",
		Short: "Transition an issue to a backend-declared target state",
		Args:  cobra.ExactArgs(1),
	}
	backendFlag := addBackendFlag(cmd, "pin to exactly this backend, skipping the multi-instance try-each resolution policy")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		humanize := func(json.RawMessage) (string, error) {
			return fmt.Sprintf("Issue %s transitioned to %s", args[0], state), nil
		}
		reg, err := registry.LoadRegistry()
		if err != nil {
			return reportIssueTargetedOutcome(cmd, nil, err, humanize)
		}
		resp, dispatchErr := dispatchWrite(cmd.Context(), reg, "issue", "transition", args[0], map[string]string{
			"id":           args[0],
			"target_state": state,
		}, *backendFlag)
		return reportIssueTargetedOutcome(cmd, resp, dispatchErr, humanize)
	}
	cmd.Flags().StringVar(&state, "state", "", "target state (required); a backend's own capabilities response declares its accepted vocabulary")
	_ = cmd.MarkFlagRequired("state")
	return cmd
}

// newIssueUpdateCmd is bead pg2-2j5ac.28.3's own capability widening:
// every flag is optional and applied together in ONE call (the wire
// "update" op's own fields.* shape, pkg/provider/issue.IssueUpdateFields).
// args is built as a plain map (matching IssueUpdateFields' json tags)
// rather than importing pkg/provider/issue, the same "no cross-package
// struct dependency needed at this thin CLI layer" precedent
// newIssueCreateCmd's own args map already sets for IssueInput.
func newIssueUpdateCmd() *cobra.Command {
	var priority, title, description, status, releaseClaimFrom, deferUntil string
	var clearAssignee, clearDefer, releaseExpiredClaim bool
	var addLabels, removeLabels []string
	var metadata map[string]string
	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Update an issue's fields in one call",
		Args:  cobra.ExactArgs(1),
	}
	backendFlag := addBackendFlag(cmd, "pin to exactly this backend, skipping the multi-instance try-each resolution policy")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		reg, err := registry.LoadRegistry()
		if err != nil {
			return reportIssueTargetedOutcome(cmd, nil, err, humanizeIssueUpdate)
		}
		resp, dispatchErr := dispatchWrite(cmd.Context(), reg, "issue", "update", args[0], map[string]any{
			"id": args[0],
			"fields": map[string]any{
				"metadata":       metadata,
				"add_labels":     addLabels,
				"remove_labels":  removeLabels,
				"priority":       priority,
				"title":          title,
				"description":    description,
				"status":         status,
				"clear_assignee": clearAssignee,
				"clear_defer":    clearDefer,
				"defer_until":    deferUntil,

				"release_expired_claim": releaseExpiredClaim,
				"release_claim_from":    releaseClaimFrom,
			},
		}, *backendFlag)
		return reportIssueTargetedOutcome(cmd, resp, dispatchErr, humanizeIssueUpdate)
	}
	cmd.Flags().Var(newMetadataFlag(&metadata), "metadata", "custom metadata key=value to merge/set (repeatable, or comma-separated within one flag)")
	cmd.Flags().StringSliceVar(&addLabels, "add-label", nil, "label to add (repeatable)")
	cmd.Flags().StringSliceVar(&removeLabels, "remove-label", nil, "label to remove (repeatable)")
	cmd.Flags().StringVar(&priority, "priority", "", "new priority")
	cmd.Flags().StringVar(&title, "title", "", "new title")
	cmd.Flags().StringVar(&description, "description", "", "new description")
	cmd.Flags().StringVar(&status, "status", "", "move the issue to this backend-native state in the same call (e.g. open, to reopen)")
	cmd.Flags().BoolVar(&clearAssignee, "clear-assignee", false, "clear the issue's assignee in the same call (use with --status open when reopening)")
	cmd.Flags().BoolVar(&clearDefer, "clear-defer", false, "clear the issue's deferral in the same call (use with --status open when reopening, or the reopened issue stays hidden until the old deferral expires)")
	cmd.Flags().StringVar(&deferUntil, "defer-until", "", "set the issue's deferral (hidden until) to this time in the same call, in the backend's own time syntax (beads: RFC3339, +2h, tomorrow); exclusive with --clear-defer")
	cmd.Flags().BoolVar(&releaseExpiredClaim, "release-expired-claim", false, "with --clear-assignee: also take the issue from a holder whose claim lease has EXPIRED (a live lease is never taken; the tracker's own refusal is the error)")
	cmd.Flags().StringVar(&releaseClaimFrom, "release-claim-from", "", "with --clear-assignee: take the issue from this holder even if its lease is live, guarded on the holder and in_progress status (a holder that changed since the caller's read makes the call fail without writing)")
	return cmd
}

// newIssueCloseCmd is bead pg2-2j5ac.28.3's own capability widening:
// Jira maps this to a resolving transition; beads maps it to `bd close
// --reason`.
func newIssueCloseCmd() *cobra.Command {
	var reason string
	var force bool
	cmd := &cobra.Command{
		Use:   "close <id>",
		Short: "Close an issue",
		Args:  cobra.ExactArgs(1),
	}
	backendFlag := addBackendFlag(cmd, "pin to exactly this backend, skipping the multi-instance try-each resolution policy")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		humanize := func(json.RawMessage) (string, error) {
			return fmt.Sprintf("Issue %s closed", args[0]), nil
		}
		reg, err := registry.LoadRegistry()
		if err != nil {
			return reportIssueTargetedOutcome(cmd, nil, err, humanize)
		}
		closeArgs := map[string]any{
			"id":     args[0],
			"reason": reason,
		}
		if force {
			closeArgs["force"] = true
		}
		resp, dispatchErr := dispatchWrite(cmd.Context(), reg, "issue", "close", args[0], closeArgs, *backendFlag)
		return reportIssueTargetedOutcome(cmd, resp, dispatchErr, humanize)
	}
	cmd.Flags().StringVar(&reason, "reason", "", "reason for closing (required)")
	_ = cmd.MarkFlagRequired("reason")
	cmd.Flags().BoolVar(&force, "force", false, "close even when the tracker would refuse because the issue has open blockers (beads); a no-op for backends with no such refusal. Closing does not touch the blockers")
	return cmd
}

// newIssueDepsCmd is bead pg2-2j5ac.28.3's own capability widening: the
// recursive UPWARD (transitively blocked-by) dependency set — distinct
// from `issue show`'s own one-level Deps field.
func newIssueDepsCmd() *cobra.Command {
	var full bool
	var depTypes []string
	var direction, depth string
	cmd := &cobra.Command{
		Use:   "deps <id>",
		Short: "Show an issue's dependency set (recursive blocked-by of type blocks by default)",
		Args:  cobra.ExactArgs(1),
	}
	backendFlag := addBackendFlag(cmd, "pin to exactly this backend, skipping the multi-instance try-each resolution policy")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		reg, err := registry.LoadRegistry()
		if err != nil {
			return reportIssueTargetedOutcome(cmd, nil, err, humanizeIssueDeps)
		}
		wireArgs := map[string]any{
			"id":   args[0],
			"full": full,
		}
		if len(depTypes) > 0 {
			wireArgs["type"] = depTypes
		}
		if direction != "" {
			wireArgs["direction"] = direction
		}
		if depth != "" {
			wireArgs["depth"] = depth
		}
		resp, dispatchErr := dispatch.DispatchTargeted(cmd.Context(), reg, "issue", "deps", wireArgs, *backendFlag)
		return reportIssueTargetedOutcome(cmd, resp, dispatchErr, humanizeIssueDeps)
	}
	cmd.Flags().BoolVar(&full, "full", false, "return full issue entities for each dependency, not just ids")
	cmd.Flags().StringArrayVar(&depTypes, "type", nil, "dependency type to follow (repeatable; default blocks); must be one the backend declares")
	cmd.Flags().StringVar(&direction, "direction", "", "blocked-by (default: what the issue depends on) or blocking (the issues that depend on it)")
	cmd.Flags().StringVar(&depth, "depth", "", "all (default: recursive) or 1 (direct edges only)")
	return cmd
}

// newIssueChildrenCmd is bead pg2-nd60k's read-only "issue children <id>":
// the non-closed direct children of one issue (daily-focus design item
// (t); the focus decider's "no open children" hold read). It is a LIVE
// read: it dispatches straight to the backend and never reads or writes the
// umbrella entity cache, so a stale cache can never make an issue look
// childless. An error (any, including an unknown_op from a backend without
// the op) means "unknown", never "no children": a caller MUST fail closed.
//
// The op is optional per backend (issue.ChildrenLister), so it dispatches
// through DispatchTargetedOptional: a backend answering unknown_op is
// skipped and the next registered backend is tried.
func newIssueChildrenCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "children <id>",
		Short: "List an issue's non-closed direct children (live read)",
		Args:  cobra.ExactArgs(1),
	}
	backendFlag := addBackendFlag(cmd, "pin to exactly this backend, skipping the multi-instance try-each resolution policy")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		reg, err := registry.LoadRegistry()
		if err != nil {
			return reportIssueTargetedOutcome(cmd, nil, err, humanizeIssueChildren)
		}
		resp, dispatchErr := dispatch.DispatchTargetedOptional(cmd.Context(), reg, "issue", "children", map[string]string{
			"id": args[0],
		}, *backendFlag)
		return reportIssueTargetedOutcome(cmd, resp, dispatchErr, humanizeIssueChildren)
	}
	return cmd
}

// issueListOutcome is "issue list"'s wire response — schema.Issue's own
// pkg/provider/issue/dispatch.go's identical shape, mirroring
// prListOutcome (pr.go) exactly; see fanOutIssueList's doc comment for
// what differs.
//
// PresentIDs is the concatenation of every queried backend's own
// IssueListResult.PresentIDs (schema/issue.go), which a backend populates
// regardless of whether the caller passed ids_only — added by bug
// pg2-v6vhk, the sibling of pg2-nc3iy (pr.go's identical bug): with
// ids_only true, a backend correctly leaves its own Entities empty per
// IssueListResult's documented ids_only contract, so
// out.Entities = append(out.Entities, result.Entities...) below appends
// nothing and the umbrella response carried the ids nowhere. Surfacing
// PresentIDs here (mirroring the per-backend field's own "always
// populated regardless of ids_only" invariant) is additive to the
// existing {entities, sources} CLI wire shape, so no existing consumer
// decoding only Entities/Sources is affected.
type issueListOutcome = client.ListOutcome[schema.Issue]

// fanOutIssueList mirrors pr.go's fanOutPRList exactly, decoding into
// schema.IssueListResult instead of schema.PRListResult — including its
// cache-fallback/cache-write behavior on scriptout.ErrUnavailable/live
// success respectively (see fanOutPRList's own doc comment for the full
// description; this docket's design of record section 5.6).
//
// params are the --param values of a parameterized query (nil for none). They
// ride the list request as "params" ONLY when non-empty, so a call without
// them is byte-identical to before. The cache fallback is skipped for a
// parameterized call: a fallback is keyed by the query's ledger membership,
// which exists only for a watched query, and a parameterized query is never
// watched. The live listing is still written to the shared entity cache (one
// entry per returned entity, so about 22 for a per-PR query, not 3,740).
func fanOutIssueList(ctx context.Context, reg *registry.Registry, backends []string, query string, idsOnly bool, bounds scriptout.TimeRange, fingerprints bool, params map[string]string) issueListOutcome {
	out := issueListOutcome{
		Entities:   make([]schema.Issue, 0),
		PresentIDs: make([]string, 0),
		Sources:    make([]SourceResult, 0, len(backends)),
	}
	if fingerprints {
		out.Fingerprints = make(map[string]string)
	}
	listArgs := map[string]any{"query": query, "cursor": nil, "ids_only": idsOnly}
	if len(params) > 0 {
		listArgs["params"] = params
	}
	calls := invokeAll(ctx, reg, backends, "list", listArgs,
		func(b string) (json.RawMessage, error) { return listBackendConfig(reg, b, bounds) })
	for i, b := range backends {
		call := calls[i]
		if call.cfgErr != nil {
			out.Sources = append(out.Sources, SourceResult{Source: b, Status: SourceDegraded, Reason: call.cfgErr.Error()})
			continue
		}
		resp, err := call.resp, call.err
		if err != nil {
			// A bounded call never serves the cache fallback (see
			// fanOutPRList): cached entries are not window-filtered. Neither
			// does a parameterized call (see this function's doc comment).
			if errors.Is(err, scriptout.ErrUnavailable) && bounds.IsZero() && len(params) == 0 {
				if entries, ids, ok := cacheFallbackEntities(ctx, reg, "issue", b, query); ok {
					for _, raw := range entries {
						var issue schema.Issue
						if decErr := scriptout.Decode(raw, &issue); decErr == nil {
							out.Entities = append(out.Entities, issue)
							if fingerprints {
								// The cache holds no backend-declared excludes,
								// so a fallback fingerprint hashes the full summary.
								addListFingerprint(out.Fingerprints, issue.ID, issue, nil)
							}
						}
					}
					out.PresentIDs = append(out.PresentIDs, ids...)
					out.Sources = append(out.Sources, SourceResult{Source: b, Status: SourceDegraded, Count: len(entries), Reason: cacheFallbackReason})
					continue
				}
			}
			out.Sources = append(out.Sources, classifyListSource(b, err))
			continue
		}
		var result schema.IssueListResult
		if err := scriptout.Decode(resp.Result, &result); err != nil {
			out.Sources = append(out.Sources, SourceResult{Source: b, Status: SourceDegraded, Reason: err.Error()})
			continue
		}
		out.Entities = append(out.Entities, result.Entities...)
		out.PresentIDs = append(out.PresentIDs, result.PresentIDs...)
		out.Truncated = out.Truncated || result.Truncated
		if fingerprints {
			for _, entity := range result.Entities {
				addListFingerprint(out.Fingerprints, entity.ID, entity, result.FingerprintExcludes)
			}
		}
		out.Sources = append(out.Sources, SourceResult{Source: b, Status: SourceSucceeded, Count: len(result.PresentIDs)})
		// One load/evict/save for the whole listing, not one per entity: the
		// per-entity write re-read and re-wrote the entire cache file for each
		// of the n entities (bead pg2-z0qfu: ~3 CPU-s for a 150-issue poll,
		// against ~0.2 CPU-s for bd plus the backend).
		raws := make([]json.RawMessage, 0, len(result.Entities))
		for _, entity := range result.Entities {
			raw, err := json.Marshal(entity)
			if err != nil {
				continue
			}
			raws = append(raws, raw)
		}
		putLiveEntities(ctx, reg, "issue", b, raws)
	}
	return out
}

func newIssueListCmd() *cobra.Command {
	var query string
	var idsOnly bool
	var fingerprints bool
	var rawParams []string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List issues matching a named query, fanned out across every registered issue backend unless --backend pins one",
		Long: "List issues matching a named query, fanned out across every registered issue backend unless --backend pins one.\n\n" +
			"A query MAY declare parameters in the backend's config (queries.<name>.params: parameter name to regular expression).\n" +
			"Supply each value with a repeatable --param name=value; a value MUST fully match its declared regex, and a missing,\n" +
			"unknown or non-matching param is invalid_argument before any tracker call. Names, expressions and patterns come only\n" +
			"from the backend's config; a request supplies values only. A parameterized query MUST NOT be watched.\n\n" +
			"--param needs a backend that declares vocabulary.query_params (the call is refused otherwise), so pin --backend when a\n" +
			"caller depends on it. The backend binary and its config MUST ship in the same apply: a new config with an old backend\n" +
			"binary makes every named query on that backend answer query_not_recognized.\n\n" +
			"The calling tool is recorded in the backend's event log from the PG_CONNECTOR_CALLER environment variable (decider,\n" +
			"poller, pg-desk or probe; unset records unknown). There is no --caller flag.\n\n" +
			"Example:\n  pg-connector issue list --backend <backend> --query work-items-for-pr --param repo=<owner/name> --param pr_number=<n>",
		Args: cobra.NoArgs,
	}
	backendFlag := addBackendFlag(cmd, "pin the fan-out to exactly this backend instead of every registered issue backend")
	cmd.Flags().StringVar(&query, "query", "", "named query to run, resolved against each backend's own config.queries (required)")
	cmd.Flags().BoolVar(&idsOnly, "ids-only", false, "return only each matched issue's id, omitting full entity detail")
	cmd.Flags().BoolVar(&fingerprints, "fingerprints", false, "also return a fingerprints map (entity id to fingerprint string) so a caller can diff one listing against another without a cursor")
	cmd.Flags().StringArrayVar(&rawParams, "param", nil, "value of a declared query parameter, name=value (repeatable); names, patterns and expressions come only from the backend's config, and the call is refused when a backend does not declare vocabulary.query_params")
	bounds := addTimeBoundFlags(cmd, "issues last updated", listTimeBoundAsymmetryHelp)
	_ = cmd.MarkFlagRequired("query")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		noOutcome := func(json.RawMessage) (string, error) { return "", nil }
		rng, err := bounds.resolveInvalidArgument(time.Now())
		if err != nil {
			return reportIssueTargetedOutcome(cmd, nil, err, noOutcome)
		}
		params, err := parseParamFlags(rawParams)
		if err != nil {
			return reportIssueTargetedOutcome(cmd, nil, err, noOutcome)
		}
		reg, err := registry.LoadRegistry()
		if err != nil {
			return err
		}
		backends, err := resolveListBackends(reg, "issue", *backendFlag)
		if err != nil {
			return err
		}
		if len(params) > 0 {
			if err := requireQueryParamsCapability(cmd.Context(), reg, backends); err != nil {
				return reportIssueTargetedOutcome(cmd, nil, err, noOutcome)
			}
		}
		outcome := fanOutIssueList(cmd.Context(), reg, backends, query, idsOnly, rng, fingerprints, params)
		if allQueryNotRecognized(outcome.Sources) {
			return reportIssueTargetedOutcome(cmd, nil, listQueryNotRecognizedErr("issue", query), func(json.RawMessage) (string, error) { return "", nil })
		}
		return writeFanOutResult(cmd, outcome, listExitCode(outcome.Sources), func() string {
			return humanizeIssueListOutcome(outcome)
		})
	}
	return cmd
}

// humanizeIssueListOutcome formats "issue list"'s fan-out outcome for
// human display, mirroring humanizePRListOutcome's own shape. When the
// caller passed --ids-only, Entities is empty by design (see
// issueListOutcome's doc comment) and PresentIDs carries the matched ids
// instead — rendered as a plain id list rather than falling through to
// the empty-Entities "(none)" branch, which would misreport a non-zero
// match count as zero (bug pg2-v6vhk).
func humanizeIssueListOutcome(o issueListOutcome) string {
	var b strings.Builder
	switch {
	case len(o.Entities) > 0:
		fmt.Fprintf(&b, "issues (%d):\n", len(o.Entities))
		for _, issue := range o.Entities {
			fmt.Fprintf(&b, "  [%s] %q [%s]\n", issue.ID, issue.Title, issue.State)
		}
	case len(o.PresentIDs) > 0:
		fmt.Fprintf(&b, "issues (%d, ids only):\n", len(o.PresentIDs))
		for _, id := range o.PresentIDs {
			fmt.Fprintf(&b, "  %s\n", id)
		}
	default:
		b.WriteString("issues: (none)\n")
	}
	b.WriteString("sources:\n")
	b.WriteString(formatSourcesTable(o.Sources))
	return strings.TrimRight(b.String(), "\n")
}

// reportIssueTargetedOutcome writes resp's outcome to stdout — in the
// default OutputJSON mode, its wire envelope ("result" on success, or
// "error" per the taxonomy on failure) verbatim, matching the wire
// protocol's own "only stdout JSON is the contract" convention; in
// OutputHuman mode, humanize's formatted rendering instead
// [bead pg2-ox1k6] — see output.go's writeTargetedResult, which this
// delegates to. It translates err into pg-connector's own targeted-op
// exit code via outcome.go's TargetedExitCode, never deciding the exit
// code itself (INV-EXIT-1). A nil resp is a Tier-1 CLI-level failure
// before any well-formed wire response was produced (e.g. no backend
// registered, or an ambiguous multi-backend registration) — rather than
// returning a plain error, writeTargetedResult now builds a synthetic
// error envelope for it via scriptout.ErrorResponse and reports it
// through stdout exactly like a backend-reported failure
// [bug pg2-njx27].
func reportIssueTargetedOutcome(cmd *cobra.Command, resp *scriptout.Response, err error, humanize humanizeResult) error {
	return writeTargetedResult(cmd, resp, err, humanize)
}

// formatIssue renders issue's identity/state (prefixed to distinguish a
// freshly created issue from one merely shown) as human-readable text.
// description/assignee/parent/deps rendering was added by bead pg2-akfw5
// (review finding A-33) alongside
// the schema.Issue fields it displays.
func formatIssue(prefix string, issue schema.Issue) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s: %q [%s]\n", prefix, issue.ID, issue.Title, issue.State)
	if issue.Priority != "" {
		fmt.Fprintf(&b, "  priority: %s\n", issue.Priority)
	}
	if issue.IssueType != "" {
		fmt.Fprintf(&b, "  type: %s\n", issue.IssueType)
	}
	if issue.URL != "" {
		fmt.Fprintf(&b, "  url: %s\n", issue.URL)
	}
	if len(issue.Labels) > 0 {
		fmt.Fprintf(&b, "  labels: %s\n", strings.Join(issue.Labels, ", "))
	}
	if issue.Assignee != "" {
		fmt.Fprintf(&b, "  assignee: %s\n", issue.Assignee)
	}
	if issue.Parent != "" {
		fmt.Fprintf(&b, "  parent: %s\n", issue.Parent)
	}
	if len(issue.Deps) > 0 {
		deps := make([]string, len(issue.Deps))
		for i, d := range issue.Deps {
			deps[i] = fmt.Sprintf("%s (%s)", d.ID, d.Type)
		}
		fmt.Fprintf(&b, "  deps: %s\n", strings.Join(deps, ", "))
	}
	if issue.Description != "" {
		fmt.Fprintf(&b, "  description: %s\n", issue.Description)
	}
	return strings.TrimRight(b.String(), "\n")
}

// humanizeIssueShow formats an `issue show` result (schema.Issue) for
// human display.
func humanizeIssueShow(raw json.RawMessage) (string, error) {
	var issue schema.Issue
	if err := scriptout.Decode(raw, &issue); err != nil {
		return "", err
	}
	return formatIssue("issue", issue), nil
}

// humanizeIssueCreate formats an `issue create` result (schema.Issue,
// the backend-assigned identity/state of the newly created issue) for
// human display.
func humanizeIssueCreate(raw json.RawMessage) (string, error) {
	var issue schema.Issue
	if err := scriptout.Decode(raw, &issue); err != nil {
		return "", err
	}
	return formatIssue("created issue", issue), nil
}

// humanizeIssueUpdate formats an `issue update` result (schema.Issue, the
// resulting state after applying fields) for human display (bead
// pg2-2j5ac.28.3).
func humanizeIssueUpdate(raw json.RawMessage) (string, error) {
	var issue schema.Issue
	if err := scriptout.Decode(raw, &issue); err != nil {
		return "", err
	}
	return formatIssue("updated issue", issue), nil
}

// humanizeIssueDeps formats an `issue deps` result (schema.IssueDepsResult)
// for human display (bead pg2-2j5ac.28.3): the recursive blocked-by id
// set, plus each entity's own summary line when --full populated them.
func humanizeIssueDeps(raw json.RawMessage) (string, error) {
	var result schema.IssueDepsResult
	if err := scriptout.Decode(raw, &result); err != nil {
		return "", err
	}
	var b strings.Builder
	if len(result.IDs) == 0 {
		b.WriteString("deps: (none)\n")
	} else {
		fmt.Fprintf(&b, "deps (%d): %s\n", len(result.IDs), strings.Join(result.IDs, ", "))
	}
	for _, issue := range result.Entities {
		fmt.Fprintf(&b, "  [%s] %q [%s]\n", issue.ID, issue.Title, issue.State)
	}
	for _, e := range result.Edges {
		fmt.Fprintf(&b, "  %s -[%s]-> %s\n", e.From, e.Type, e.To)
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

// humanizeIssueChildren formats an `issue children` result
// (schema.IssueChildrenResult) for human display (bead pg2-nd60k): one
// summary line per non-closed direct child.
func humanizeIssueChildren(raw json.RawMessage) (string, error) {
	var result schema.IssueChildrenResult
	if err := scriptout.Decode(raw, &result); err != nil {
		return "", err
	}
	if len(result.Children) == 0 {
		return "children: (none)", nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "children (%d):\n", len(result.Children))
	for _, issue := range result.Children {
		fmt.Fprintf(&b, "  [%s] %q [%s]\n", issue.ID, issue.Title, issue.State)
	}
	return strings.TrimRight(b.String(), "\n"), nil
}
