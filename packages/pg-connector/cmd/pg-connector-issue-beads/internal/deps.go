// deps.go: the beads backend's dependency writes (issue.DependencyWriter): the
// dep_add and dep_remove ops over `bd dep add` and `bd dep remove`, and the
// declared dependency type vocabulary read live from bd.
package internal

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider/issue"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// Compile-time check that Backend implements the optional dependency-write
// capability.
var _ issue.DependencyWriter = (*Backend)(nil)

// bdDepTypeHelpPattern picks the accepted type list out of `bd dep add
// --help`, from the line that documents its -t/--type flag, for example
//
//	-t, --type string   Dependency type (blocks|tracks|related|...); 'blocked-by' ... (default "blocks")
//
// bd has no machine-readable query for its dependency types; the flag's own
// usage text is the one place bd states the list it accepts on a write, so the
// list is read from there at run time rather than copied into this package.
var bdDepTypeHelpPattern = regexp.MustCompile(`--type\s+\w+\s+[^(\n]*\(([a-z][a-z0-9_|-]*)\)`)

// parseBDDependencyTypes extracts the dependency types from `bd dep add
// --help` output, without parent-child (an issue's parent is its own field,
// set with create --parent). It fails when the usage text carries no list or
// the list lacks "blocks", the one type every caller relies on.
func parseBDDependencyTypes(help string) ([]string, error) {
	m := bdDepTypeHelpPattern.FindStringSubmatch(help)
	if m == nil {
		return nil, fmt.Errorf("bd: dep add --help does not list the dependency types")
	}
	var types []string
	hasBlocks := false
	for _, t := range strings.Split(m[1], "|") {
		t = strings.TrimSpace(t)
		if t == "" || t == issue.ParentChildDependencyType {
			continue
		}
		if t == "blocks" {
			hasBlocks = true
		}
		types = append(types, t)
	}
	if !hasBlocks {
		return nil, fmt.Errorf("bd: dep add --help lists dependency types %q without \"blocks\"", m[1])
	}
	return types, nil
}

// DependencyTypes implements issue.DependencyWriter: the dependency types bd
// accepts on a write, read live from `bd dep add --help` and cached for the
// life of this Backend after the first successful read (a failed read is not
// cached, so a later call retries). parent-child is never in the list. A bd
// that cannot report the list is an unavailable error, never a guessed one.
func (b *Backend) DependencyTypes(ctx context.Context) ([]string, error) {
	b.depTypesMu.Lock()
	defer b.depTypesMu.Unlock()
	if b.depTypes != nil {
		return append([]string(nil), b.depTypes...), nil
	}
	out, err := b.runner.Run(ctx, "dep", "add", "--help")
	if err != nil {
		return nil, classifyBDErrorMessage(err.Error())
	}
	types, perr := parseBDDependencyTypes(out)
	if perr != nil {
		return nil, scriptout.WrapError(scriptout.ErrUnavailable, perr.Error())
	}
	b.depTypes = types
	return append([]string(nil), types...), nil
}

// dependencyEdge reads from and to (an unknown id of either is not_found, which
// is also what keeps an id of another tracker from being written) and reports
// whether from already depends on to, and with which type. bd keeps one edge
// per ordered pair, so the type found is the pair's only edge.
func (b *Backend) dependencyEdge(ctx context.Context, from, to string) (existingType string, exists bool, err error) {
	fromIssue, err := b.Show(ctx, from)
	if err != nil {
		return "", false, err
	}
	if _, err := b.Show(ctx, to); err != nil {
		return "", false, err
	}
	for _, d := range fromIssue.Deps {
		if d.ID == to {
			return d.Type, true, nil
		}
	}
	return "", false, nil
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

// AddDependency implements issue.DependencyWriter via `bd dep add --type
// <type> --json -- <id> <to>`. Both ends are read first: an unknown end is
// not_found, and an edge that already exists with the same type is answered
// changed=false without a write. The connector runs no cycle check; bd's own
// refusal of a cyclic blocking edge comes back as its ordinary failed-call
// error. Both ids ride after the "--" terminator, like every other call here.
func (b *Backend) AddDependency(ctx context.Context, id, to, depType string) (bool, error) {
	if err := requireDependencyArgs(id, to, depType); err != nil {
		return false, err
	}
	existing, exists, err := b.dependencyEdge(ctx, id, to)
	if err != nil {
		return false, err
	}
	if exists && existing == depType {
		return false, nil
	}
	if _, err := b.run(ctx, "dep", "add", "--type", depType, "--json", "--", id, to); err != nil {
		return false, err
	}
	return true, nil
}

// RemoveDependency implements issue.DependencyWriter via `bd dep remove
// --json -- <id> <to>`. bd's remove takes no type, so the edge is read first
// and removed only when it carries exactly depType: an absent edge, or one of
// a different type between the same pair, is answered changed=false and left
// alone, so a removal never drops a different relation.
func (b *Backend) RemoveDependency(ctx context.Context, id, to, depType string) (bool, error) {
	if err := requireDependencyArgs(id, to, depType); err != nil {
		return false, err
	}
	existing, exists, err := b.dependencyEdge(ctx, id, to)
	if err != nil {
		return false, err
	}
	if !exists || existing != depType {
		return false, nil
	}
	if _, err := b.run(ctx, "dep", "remove", "--json", "--", id, to); err != nil {
		return false, err
	}
	return true, nil
}

// DependencyVocabulary is the capabilities.vocabulary value of
// dependency_types: the live list, or nil (the key is then omitted, which
// means "no dependency write") when bd cannot report it.
func (b *Backend) DependencyVocabulary(ctx context.Context) []string {
	types, err := b.DependencyTypes(ctx)
	if err != nil {
		return nil
	}
	return types
}
