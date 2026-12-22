// deps.go: the Jira backend's issue dependencies (INV-DEP-1 to INV-DEP-7). An
// edge {from, to, type} reads "from depends on to" and is stored as one Jira
// issue link, written and read through pjira's link verbs (link-create,
// link-delete, the links of `pjira issue`, create --link).
//
// The accepted types are the instance's own issue link types, read through
// `pjira link-types` (linktypes.go): the portable type "blocks" is Jira's
// "Blocks" type, and every other type is accepted under its Jira link type
// name, verbatim. A link of any type reads back under the same name on show.
//
// Direction convention (pjira's: a link's direction names which side the OTHER
// issue is on). "from is blocked by to" is the Blocks link read from from's
// inward side, so a blocks edge is written with direction inward. Every other
// type is written with direction outward ("from clones to", "from duplicates to",
// "from relates to"). A link read back from the opposite side is the same edge
// seen from the other end: it is an edge of the other issue, and shows in this
// issue's deps only with direction blocking.
package internal

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider/issue"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// Compile-time check that Backend implements the optional dependency-write
// capability.
var _ issue.DependencyWriter = (*Backend)(nil)

const (
	// blocksDependencyType is the portable type name the backend maps to Jira's
	// blocking link type.
	blocksDependencyType = "blocks"
	// blocksLinkType is Jira's own name of its blocking link type.
	blocksLinkType   = "Blocks"
	directionInward  = "inward"
	directionOutward = "outward"
)

// DependencyTypeVocabulary is the compiled-in default of
// capabilities.vocabulary.dependency_types: the portable "blocks" plus Jira's
// default link types under their own names. It is declared only where no cache
// of the instance's link types exists (the stateless path, or a configured
// process before any live read); writes and the deps filter never use it, they
// read the instance's list (DependencyTypesFor).
var DependencyTypeVocabulary = []string{blocksDependencyType, "Cloners", "Duplicate", "Relates"}

// pjiraLink is one entry of `pjira issue`'s links array (pjira model.go
// IssueLink): the raw Jira link type name, which side of the link the other
// issue (Key) is on, and the link id link-delete takes.
type pjiraLink struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	Direction string `json:"direction"`
	Key       string `json:"key"`
}

// linkFor is the Jira link type and direction (of the other issue, as pjira
// names it) that stores the edge "from depends on to" of depType.
func linkFor(depType string) (linkType, direction string) {
	if depType == blocksDependencyType {
		return blocksLinkType, directionInward
	}
	return depType, directionOutward
}

// depTypeOfLink is the dependency type name of a Jira link type, and the
// direction of the other issue that makes the link an edge FROM this issue.
func depTypeOfLink(linkType string) (depType, dependsDirection string) {
	if strings.EqualFold(linkType, blocksLinkType) {
		return blocksDependencyType, directionInward
	}
	return linkType, directionOutward
}

// edgesOf is every edge the links of issue self describe, as {from, to, type}
// meaning from depends on to, in link order.
func edgesOf(self string, links []pjiraLink) []schema.IssueDepsEdge {
	var edges []schema.IssueDepsEdge
	for _, l := range links {
		if l.Key == "" || l.Type == "" {
			continue
		}
		depType, dependsDir := depTypeOfLink(l.Type)
		e := schema.IssueDepsEdge{From: self, To: l.Key, Type: depType}
		if l.Direction != dependsDir {
			e.From, e.To = l.Key, self
		}
		edges = append(edges, e)
	}
	return edges
}

// ownDependencies is the direct edges the issue depends on (every type), the
// one-level deps of show: a sorted set without duplicates. The issue's parent
// (Jira's parent field, kept apart from the issue links) is listed as a
// parent-child edge so the parent stays visible on read (INV-DEP-5); the type
// is never writable and never in the declared vocabulary, and the deps walk
// does not follow it.
func ownDependencies(iss *pjiraIssue) []schema.IssueDependency {
	var deps []schema.IssueDependency
	for _, e := range edgesOf(iss.Key, iss.Links) {
		if e.From == iss.Key {
			deps = append(deps, schema.IssueDependency{ID: e.To, Type: e.Type})
		}
	}
	if iss.Parent != "" {
		deps = append(deps, schema.IssueDependency{ID: iss.Parent, Type: issue.ParentChildDependencyType})
	}
	slices.SortFunc(deps, func(a, b schema.IssueDependency) int {
		if c := strings.Compare(a.ID, b.ID); c != 0 {
			return c
		}
		return strings.Compare(a.Type, b.Type)
	})
	return slices.Compact(deps)
}

// OwnDependencies is ownDependencies for the daemon's detail group.
func OwnDependencies(iss *PjiraIssue) []schema.IssueDependency { return ownDependencies(iss) }

// DependencyTypes implements issue.DependencyWriter: the types the instance's
// link types make accepted (linktypes.go), from the cache file at any age, or a
// live `pjira link-types` read when there is none. A pjira failure fails closed
// with its classified error.
func (b *Backend) DependencyTypes(ctx context.Context) ([]string, error) {
	return b.DependencyTypesFor(ctx, nil)
}

// fetchIssue reads one issue through pjira, classifying a failure.
func (b *Backend) fetchIssue(ctx context.Context, key string) (*pjiraIssue, error) {
	out, err := b.runner.Run(ctx, "issue", "--", key)
	if err != nil {
		return nil, classifyPJIRAErrorMessage(err.Error())
	}
	iss, decodeErr := decodePJIRAIssue(out)
	if decodeErr != nil {
		return nil, scriptout.WrapError(scriptout.ErrUnavailable, "pjira: decode issue: "+decodeErr.Error())
	}
	return iss, nil
}

func requireDependencyArgs(id, to, depType string) error {
	if strings.TrimSpace(id) == "" || strings.TrimSpace(to) == "" {
		return scriptout.WrapError(scriptout.ErrInvalidArgument, "issue: id and to required")
	}
	if strings.TrimSpace(depType) == "" {
		return scriptout.WrapError(scriptout.ErrInvalidArgument, "issue: dependency type required")
	}
	return nil
}

// checkEndpoints validates the two keys of an edge before any pjira call. An id
// that is not a Jira key belongs to another backend: not_found, so the
// umbrella's try-each resolution falls through. A target that is not a Jira key
// is an edge across backends: invalid_argument.
func checkEndpoints(id, to string) error {
	if !jiraKeyRE.MatchString(id) {
		return scriptout.WrapError(scriptout.ErrNotFound, "issue "+id+" not found: not a Jira issue key")
	}
	if !jiraKeyRE.MatchString(to) {
		return scriptout.WrapError(scriptout.ErrInvalidArgument,
			"issue: dependency target "+to+" is not a Jira issue key; an edge must join two issues of this backend")
	}
	return nil
}

// edgeLinks reads both endpoints (an unknown one is not_found) and returns
// from's issue and its links that are exactly the edge of depType to to.
func (b *Backend) edgeLinks(ctx context.Context, id, to, depType string) (*pjiraIssue, *pjiraIssue, []pjiraLink, error) {
	from, err := b.fetchIssue(ctx, id)
	if err != nil {
		return nil, nil, nil, err
	}
	other, err := b.fetchIssue(ctx, to)
	if err != nil {
		return nil, nil, nil, err
	}
	linkType, dir := linkFor(depType)
	var found []pjiraLink
	for _, l := range from.Links {
		if strings.EqualFold(l.Type, linkType) && l.Direction == dir && strings.EqualFold(l.Key, other.Key) {
			found = append(found, l)
		}
	}
	return from, other, found, nil
}

// AddDependency implements issue.DependencyWriter via `pjira link-create`.
// Both ends are read first (an unknown end is not_found); an edge that already
// exists with the same type is answered changed=false without a write. No cycle
// check is made here: a refusal by Jira comes back as the call's error.
func (b *Backend) AddDependency(ctx context.Context, id, to, depType string) (bool, error) {
	id, to = strings.TrimSpace(id), strings.TrimSpace(to)
	if err := requireDependencyArgs(id, to, depType); err != nil {
		return false, err
	}
	if err := checkEndpoints(id, to); err != nil {
		return false, err
	}
	from, other, found, err := b.edgeLinks(ctx, id, to, depType)
	if err != nil {
		return false, err
	}
	if len(found) > 0 {
		return false, nil
	}
	linkType, dir := linkFor(depType)
	if _, err := b.runner.Run(ctx, "link-create", from.Key, linkType, dir, other.Key); err != nil {
		return false, classifyPJIRAErrorMessage(err.Error())
	}
	return true, nil
}

// RemoveDependency implements issue.DependencyWriter via `pjira link-delete`:
// every link that is exactly the edge of depType is deleted by id. An absent
// edge, or one of a different type between the same pair, is answered
// changed=false and left alone.
func (b *Backend) RemoveDependency(ctx context.Context, id, to, depType string) (bool, error) {
	id, to = strings.TrimSpace(id), strings.TrimSpace(to)
	if err := requireDependencyArgs(id, to, depType); err != nil {
		return false, err
	}
	if err := checkEndpoints(id, to); err != nil {
		return false, err
	}
	_, _, found, err := b.edgeLinks(ctx, id, to, depType)
	if err != nil {
		return false, err
	}
	for _, l := range found {
		if strings.TrimSpace(l.ID) == "" {
			return false, scriptout.WrapError(scriptout.ErrUnavailable, "pjira: link of "+id+" to "+to+" has no id")
		}
		if _, err := b.runner.Run(ctx, "link-delete", l.ID); err != nil {
			return false, classifyPJIRAErrorMessage(err.Error())
		}
	}
	return len(found) > 0, nil
}

// Deps implements issue.Provider.Deps over the links of the issues it reaches
// (one `pjira issue` read per issue visited): breadth-first, each issue once,
// following the edges of the query's types. Direction blocked-by follows the
// edges the visited issue depends on, blocking the edges of the issues that
// depend on it; depth 1 stops after the root's own edges. The root is never in
// ids. Every read failure is returned, so a caller never gets a short walk.
func (b *Backend) Deps(ctx context.Context, id string, q issue.DepsQuery) (*schema.IssueDepsResult, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "issue: id required")
	}
	q, qerr := q.Normalized()
	if qerr != nil {
		return nil, qerr
	}
	if !jiraKeyRE.MatchString(id) {
		// Another backend's id (a bead id): answer not_found without the
		// pjira round trip a read would spend.
		return nil, scriptout.WrapError(scriptout.ErrNotFound, "issue "+id+" not found: not a Jira issue key")
	}
	root, err := b.fetchIssue(ctx, id)
	if err != nil {
		return nil, err
	}
	visited := map[string]bool{strings.ToUpper(root.Key): true}
	queue := []*pjiraIssue{root}
	ids := make([]string, 0)
	edges := make([]schema.IssueDepsEdge, 0)
	seenEdges := map[schema.IssueDepsEdge]bool{}
	var entities []schema.Issue
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, e := range edgesOf(cur.Key, cur.Links) {
			if !slices.Contains(q.Types, e.Type) {
				continue
			}
			near, far := e.From, e.To
			if q.Direction == issue.DepsDirectionBlocking {
				near, far = e.To, e.From
			}
			if near != cur.Key {
				continue
			}
			if !seenEdges[e] {
				seenEdges[e] = true
				edges = append(edges, e)
			}
			if visited[strings.ToUpper(far)] {
				continue
			}
			visited[strings.ToUpper(far)] = true
			ids = append(ids, far)
			if q.Full || q.Depth != issue.DepsDepthOne {
				next, err := b.fetchIssue(ctx, far)
				if err != nil {
					return nil, err
				}
				if q.Full {
					entities = append(entities, *toSchemaIssue(next, time.Now().UTC()))
				}
				if q.Depth != issue.DepsDepthOne {
					queue = append(queue, next)
				}
			}
		}
		if q.Depth == issue.DepsDepthOne {
			break
		}
	}
	return &schema.IssueDepsResult{IDs: ids, Entities: entities, Edges: edges}, nil
}

// createLinkArgs validates the dependencies of a create and returns the
// `--link TYPE:DIRECTION:KEY` arguments for them, before anything is created.
// The shape of every edge is checked first, without a pjira call; the types are
// then checked against the instance's list (DependencyTypesFor), which is read
// only when the create carries a dependency.
func (b *Backend) createLinkArgs(ctx context.Context, deps []schema.IssueDependency) ([]string, error) {
	if len(deps) == 0 {
		return nil, nil
	}
	requested := make([]string, 0, len(deps))
	for _, d := range deps {
		id, depType := strings.TrimSpace(d.ID), strings.TrimSpace(d.Type)
		if id == "" || depType == "" {
			return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "issue: each dependency needs an id and a type")
		}
		if !jiraKeyRE.MatchString(id) {
			return nil, scriptout.WrapError(scriptout.ErrInvalidArgument,
				"issue: dependency target "+id+" is not a Jira issue key; an edge must join two issues of this backend; nothing was created")
		}
		requested = append(requested, depType)
	}
	accepted, err := b.DependencyTypesFor(ctx, requested)
	if err != nil {
		return nil, err
	}
	var args []string
	for _, d := range deps {
		id, depType := strings.TrimSpace(d.ID), strings.TrimSpace(d.Type)
		if !slices.Contains(accepted, depType) {
			return nil, scriptout.WrapError(scriptout.ErrInvalidArgument,
				fmt.Sprintf("issue: dependency type %q is not accepted by this backend (accepted types: %s)", depType, strings.Join(accepted, ", ")))
		}
		linkType, dir := linkFor(depType)
		args = append(args, "--link", linkType+":"+dir+":"+id)
	}
	return args, nil
}

// createFailure is the error of a create whose issue exists but whose link step
// failed: it names the created key and the edges that were not written (the
// requested edges after the ones pjira reports as made), so the caller can
// finish them, and never reports success.
func createFailure(deps []schema.IssueDependency, stdout string, runErr error) error {
	var res struct {
		Key   string            `json:"key"`
		Links []json.RawMessage `json:"links"`
	}
	if err := json.Unmarshal([]byte(stdout), &res); err != nil || res.Key == "" {
		return classifyPJIRAErrorMessage(runErr.Error())
	}
	var failed []string
	for i := len(res.Links); i < len(deps); i++ {
		failed = append(failed, deps[i].Type+" "+deps[i].ID)
	}
	cause := classifyPJIRAErrorMessage(runErr.Error())
	return scriptout.WrapError(scriptout.ErrUnavailable,
		fmt.Sprintf("issue %s was created but its dependencies were not all written (not written: %s): %v", res.Key, strings.Join(failed, ", "), cause))
}
