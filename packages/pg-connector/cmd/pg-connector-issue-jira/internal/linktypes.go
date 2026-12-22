// linktypes.go: the dependency types this backend accepts, discovered from the
// Jira instance's own issue link types (`pjira link-types`) rather than
// compiled in (INV-DEP-1: a backend declares every type it accepts under its
// native name, and the tracker is the authority on what those are).
//
// The list is built from the instance's link types: the portable "blocks" first
// (only when the instance has a type named Blocks, matched case-insensitively),
// then every other instance type name verbatim, sorted. Empty names, duplicates
// and the reserved "parent-child" are dropped. The read side keeps mapping
// Blocks to "blocks" and every other link type to its own name (deps.go), so
// what is accepted on a write is exactly what reads back.
//
// # The cache file
//
// A configured process keeps the instance's answer in <state_dir>/link-types.json
// (LinkTypesFileName), the single source of truth across processes: the daemon
// refreshes it in the background (serve), every process that makes a live read
// rewrites it, and capabilities reads it at any age (CapabilityDependencyTypes).
// Writing it is best effort: a write failure (no state directory, a read-only
// one) is logged and never fails the dependency write or read that made the
// live read. The file is neither the daemon's store nor an origin call, so
// answering capabilities from it keeps INV-JIRA-PROC-2.
//
// # Lookup
//
// A lookup (LinkTypes.lookup) uses the file at any age, and makes a live read
// only when there is no usable file. When a type a request names is missing
// from the held list, and that list is older than LinkTypesRefetchFloor, it
// makes ONE live read, rewrites the file, then decides. The held list's age is
// the time it was last confirmed: the live read that produced it (this
// process's clock) or the modification time of the file it was taken from. A
// miss against a list younger than the floor is final, which covers a list
// this process just read live (so a short-lived client never reads twice) and
// a file another process just rewrote. A long-lived process (the daemon) is
// held to the same floor, never to "already read once", so a type added in
// Jira is accepted within the floor everywhere, a removal of an edge whose
// type still exists in Jira is not refused by a stale list, and a repeated
// unknown type costs at most one origin call per floor per process (and,
// because each refetch rewrites the file, about one per floor across
// processes). A type that no longer exists in Jira stays refused.
package internal

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider/issue"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// LinkTypesFileName is the cache file of the instance's link types, under the
// configured state directory.
const LinkTypesFileName = "link-types.json"

// LinkTypesRefetchFloor is the youngest a cache file may be for a missing type
// to trigger a live refetch: a file written more recently than this is the
// instance's current answer, so a type missing from it stays refused.
const LinkTypesRefetchFloor = 60 * time.Second

// LinkTypesPath is the cache file under stateDir; "" (no cache) when stateDir
// is empty, as on the stateless path.
func LinkTypesPath(stateDir string) string {
	if strings.TrimSpace(stateDir) == "" {
		return ""
	}
	return filepath.Join(stateDir, LinkTypesFileName)
}

// LinkType is one entry of `pjira link-types`: Jira's id, name and the two
// phrases of an issue link type.
type LinkType struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Inward  string `json:"inward"`
	Outward string `json:"outward"`
}

// linkTypesDoc is the shape of both `pjira link-types`' stdout and the cache
// file.
type linkTypesDoc struct {
	Items []LinkType `json:"items"`
}

// decodeLinkTypes decodes a `pjira link-types` answer (or the cache file). A
// document without an items array is an error, so an older pjira's stray
// output or a truncated file is never taken for an instance with no types.
func decodeLinkTypes(raw []byte) ([]LinkType, error) {
	var doc struct {
		Items *[]LinkType `json:"items"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	if doc.Items == nil {
		return nil, errors.New(`no "items" array`)
	}
	return *doc.Items, nil
}

// DependencyTypesOf is the dependency types the instance's link types make
// accepted: "blocks" first when a type named Blocks exists (case-insensitive),
// then every other name verbatim, sorted, without empty names, duplicates or
// the reserved parent-child.
func DependencyTypesOf(items []LinkType) []string {
	hasBlocks := false
	seen := map[string]bool{}
	var others []string
	for _, it := range items {
		name := it.Name
		switch {
		case strings.TrimSpace(name) == "", name == issue.ParentChildDependencyType:
			continue
		case strings.EqualFold(name, blocksLinkType):
			hasBlocks = true
			continue
		case seen[name]:
			continue
		}
		seen[name] = true
		others = append(others, name)
	}
	slices.Sort(others)
	out := make([]string, 0, len(others)+1)
	if hasBlocks {
		out = append(out, blocksDependencyType)
	}
	return append(out, others...)
}

// readLinkTypesFile reads and decodes the cache file.
func readLinkTypesFile(path string) ([]LinkType, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return decodeLinkTypes(raw)
}

// writeLinkTypesFile replaces the cache file atomically: a temp file in the
// same directory (0600), then a rename.
func writeLinkTypesFile(path string, items []LinkType) error {
	if items == nil {
		items = []LinkType{}
	}
	raw, err := json.Marshal(linkTypesDoc{Items: items})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+LinkTypesFileName+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }() // a no-op once renamed
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// CapabilityDependencyTypes is the dependency_types capabilities declares: the
// list the cache file at path makes accepted, whatever its age; the compiled
// defaults (DependencyTypeVocabulary) only when there is no path or the file
// is absent or unreadable. It never calls the origin.
func CapabilityDependencyTypes(path string) []string {
	if path != "" {
		if items, err := readLinkTypesFile(path); err == nil {
			return DependencyTypesOf(items)
		}
	}
	return slices.Clone(DependencyTypeVocabulary)
}

// LinkTypes is one process's view of the instance's link types: a memo of the
// accepted list, kept in step with the cache file (re-read when the file's
// modification time changes), plus when the list was last confirmed. It is
// safe for concurrent use; a live read is made under its lock, so concurrent
// lookups share it.
type LinkTypes struct {
	path string
	now  func() time.Time
	logf func(change string, kv ...any)

	mu       sync.Mutex
	have     bool
	types    []string
	heldAt   time.Time // when the memo's list was last confirmed (live read or file mtime)
	fromFile bool      // modTime is the mtime of the file the memo matches
	modTime  time.Time // that mtime
}

// NewLinkTypes returns the view over the cache file at path ("" keeps no file:
// every process reads live once).
func NewLinkTypes(path string) *LinkTypes {
	return &LinkTypes{path: path, now: time.Now}
}

// WithClock sets the clock the file's age is measured with (the file's mtime is
// persisted time, so it is compared with an injected clock); nil keeps
// time.Now.
func (c *LinkTypes) WithClock(now func() time.Time) *LinkTypes {
	if now != nil {
		c.now = now
	}
	return c
}

// WithLogger sets where a failed cache write or an unreadable file is logged;
// nil logs nothing.
func (c *LinkTypes) WithLogger(logf func(change string, kv ...any)) *LinkTypes {
	c.logf = logf
	return c
}

// Path is the cache file ("" when none).
func (c *LinkTypes) Path() string { return c.path }

func (c *LinkTypes) log(change string, kv ...any) {
	if c.logf != nil {
		c.logf(change, kv...)
	}
}

// lookup returns the accepted list for a request naming requested (none for a
// plain listing), following the rules in this file's header.
func (c *LinkTypes) lookup(ctx context.Context, fetch func(context.Context) ([]LinkType, error), requested []string) ([]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.syncFromFileLocked()
	if !c.have {
		if err := c.fetchLocked(ctx, fetch); err != nil {
			return nil, err
		}
		return slices.Clone(c.types), nil
	}
	if c.acceptsAllLocked(requested) || c.youngLocked() {
		return slices.Clone(c.types), nil
	}
	if err := c.fetchLocked(ctx, fetch); err != nil {
		return nil, err
	}
	return slices.Clone(c.types), nil
}

// refresh makes a live read and rewrites the file. A failure changes nothing:
// the file and the memo keep the last good list.
func (c *LinkTypes) refresh(ctx context.Context, fetch func(context.Context) ([]LinkType, error)) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.fetchLocked(ctx, fetch)
}

func (c *LinkTypes) acceptsAllLocked(requested []string) bool {
	for _, t := range requested {
		if !slices.Contains(c.types, t) {
			return false
		}
	}
	return true
}

// youngLocked reports whether the memo's list was confirmed within the floor.
func (c *LinkTypes) youngLocked() bool {
	return c.now().Sub(c.heldAt) < LinkTypesRefetchFloor
}

// syncFromFileLocked replaces the memo with the file's list when the file
// changed since the memo was taken (another process, or the daemon's refresh,
// rewrote it). An absent file keeps the memo; an unreadable one is logged and
// keeps the memo too (with none, the caller reads live, which rewrites it).
func (c *LinkTypes) syncFromFileLocked() {
	if c.path == "" {
		return
	}
	fi, err := os.Stat(c.path)
	if err != nil {
		return
	}
	if c.have && c.fromFile && fi.ModTime().Equal(c.modTime) {
		return
	}
	items, err := readLinkTypesFile(c.path)
	if err != nil {
		c.log("link_types_cache_unreadable", "path", c.path, "error", err.Error())
		return
	}
	c.types = DependencyTypesOf(items)
	c.have, c.heldAt = true, fi.ModTime()
	c.fromFile, c.modTime = true, fi.ModTime()
}

// fetchLocked makes the live read and, on success, takes its list and rewrites
// the file (best effort). On failure nothing changes.
func (c *LinkTypes) fetchLocked(ctx context.Context, fetch func(context.Context) ([]LinkType, error)) error {
	items, err := fetch(ctx)
	if err != nil {
		return err
	}
	c.types = DependencyTypesOf(items)
	c.have, c.heldAt = true, c.now()
	c.fromFile, c.modTime = false, time.Time{}
	if c.path == "" {
		return nil
	}
	if werr := writeLinkTypesFile(c.path, items); werr != nil {
		c.log("link_types_cache_write_failed", "path", c.path, "error", werr.Error())
	}
	// The memo matches whatever file is there now (ours, or the older one a
	// failed write left), so the next lookup does not mistake it for a change.
	if fi, serr := os.Stat(c.path); serr == nil {
		c.fromFile, c.modTime = true, fi.ModTime()
	}
	return nil
}

// UseLinkTypes makes b look its dependency types up through c (the configured
// processes pass the view over their cache file). It MUST be called before b
// serves a call. It returns b.
func (b *Backend) UseLinkTypes(c *LinkTypes) *Backend {
	b.linkTypes = c
	return b
}

// linkTypeView is b's view. A Backend not built by New (a test's literal) gets
// a fresh view without a file on every call, so it keeps no memo.
func (b *Backend) linkTypeView() *LinkTypes {
	if b.linkTypes == nil {
		return NewLinkTypes("")
	}
	return b.linkTypes
}

// fetchLinkTypes runs `pjira link-types` and decodes it. The error is the
// runner's own (unclassified), so a caller can tell a degraded credential
// guard's refusal apart.
func (b *Backend) fetchLinkTypes(ctx context.Context) ([]LinkType, error) {
	out, err := b.runner.Run(ctx, "link-types")
	if err != nil {
		return nil, err
	}
	items, derr := decodeLinkTypes([]byte(out))
	if derr != nil {
		return nil, scriptout.WrapError(scriptout.ErrUnavailable, "pjira: decode link-types: "+derr.Error())
	}
	return items, nil
}

// classifyLinkTypesError classifies a failed lookup the way every pjira
// failure is (auth and unavailable keep their codes); an error that already
// carries a taxonomy code passes through.
func classifyLinkTypesError(err error) error {
	for _, sentinel := range []error{
		scriptout.ErrNotFound, scriptout.ErrUnauthenticated, scriptout.ErrUnavailable, scriptout.ErrUnknownOp,
		scriptout.ErrVersionMismatch, scriptout.ErrInvalidArgument, scriptout.ErrQueryNotRecognized,
	} {
		if errors.Is(err, sentinel) {
			return err
		}
	}
	return classifyPJIRAErrorMessage(err.Error())
}

// DependencyTypesFor implements issue.DependencyTypeResolver: the accepted list
// for a request naming requested, refetched once from the instance when a
// requested type is missing from a stale cached copy. A pjira failure fails
// closed with its classified error; there is no fallback to the compiled list.
func (b *Backend) DependencyTypesFor(ctx context.Context, requested []string) ([]string, error) {
	types, err := b.linkTypeView().lookup(ctx, b.fetchLinkTypes, requested)
	if err != nil {
		return nil, classifyLinkTypesError(err)
	}
	return types, nil
}

// RefreshLinkTypes makes a live `pjira link-types` read and rewrites the cache
// file; a failure leaves the file and the memo as they were. The daemon calls
// it in the background. The error is the runner's own.
func (b *Backend) RefreshLinkTypes(ctx context.Context) error {
	return b.linkTypeView().refresh(ctx, b.fetchLinkTypes)
}
