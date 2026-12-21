package hygiene

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Keep cache of the janitor's closed-bead reconcile (INV-CCH-41). A closed-bead
// session of a role pool whose worktree holds uncommitted entries or commits
// beyond its upstream is kept, and nothing about it changes until someone
// touches the worktree. Without a record, every walk of the pool re-ran the git
// status and ahead checks of every kept candidate at full cost, so a pool of
// 40 to 48 kept sessions could not be walked inside one role share and the pass
// was cut on a quarter to a third of runs.
//
// The record is one small JSON file per pool and prefix in the handler lock
// directory (<lock dir>/closedbead-keep--<hash>.json), mapping a session id to
// a fingerprint of the worktree's git state and the time the keep was seen. A
// candidate whose fingerprint is unchanged and whose record is younger than
// keepCacheTTL is skipped and counted as cached, before its bead is looked up.
// Only a definitive keep (worktreeSafeToCloseVerdict) is recorded; a keep that
// came from something unreadable, and every close, never is.
//
// The fingerprint is cheap: file stats only, no git process. It covers what a
// change of the guard's answer touches: the worktree's HEAD, its index, the
// branch ref and packed refs, each remote's tracking refs, the repository
// config, and the worktree's top directory. An edit that none of those see (a
// file deleted deep in the tree) is caught by the TTL instead.
const (
	keepFilePrefix = "closedbead-keep--"
	keepFileSuffix = ".json"
	// keepCacheTTL bounds how long a keep verdict is trusted without a fresh
	// look, whatever the fingerprint says.
	keepCacheTTL = 6 * time.Hour
)

type keepEntry struct {
	Fingerprint string    `json:"fingerprint"`
	SeenAt      time.Time `json:"seen_at"`
}

type keepCache struct {
	path string
	ttl  time.Duration
	now  func() time.Time

	mu      sync.Mutex
	entries map[string]keepEntry
	dirty   bool
}

type keepCacheKey struct{}

// withKeepCache returns ctx carrying the keep cache of the pool and prefix the
// resume cursor already names. Without a resume spec (a dispatch, the inline
// sweeps, the default pool) there is no cache.
func withKeepCache(ctx context.Context, prefix string) context.Context {
	spec, ok := ctx.Value(resumeKey{}).(resumeSpec)
	if !ok {
		return ctx
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(spec.pool + "|" + prefix))
	kc := &keepCache{
		path: keepLikeFile(spec.dir, keepFilePrefix, keepFileSuffix, fmt.Sprintf("%016x", h.Sum64())),
		ttl:  keepCacheTTL,
		now:  time.Now,
	}
	kc.load()
	return context.WithValue(ctx, keepCacheKey{}, kc)
}

func keepCacheFrom(ctx context.Context) *keepCache {
	kc, _ := ctx.Value(keepCacheKey{}).(*keepCache)
	return kc
}

func (k *keepCache) load() {
	k.entries = map[string]keepEntry{}
	b, err := os.ReadFile(k.path)
	if err != nil {
		return
	}
	if json.Unmarshal(b, &k.entries) != nil || k.entries == nil {
		k.entries = map[string]keepEntry{} // unreadable: start over, it is only a cache
	}
}

// hit reports whether s is a kept candidate whose worktree is unchanged since
// its keep was recorded.
func (k *keepCache) hit(s sessionRef) bool {
	k.mu.Lock()
	e, ok := k.entries[s.id]
	k.mu.Unlock()
	if !ok || k.now().Sub(e.SeenAt) >= k.ttl {
		return false
	}
	fp, ok := worktreeFingerprint(s.cwd)
	return ok && fp == e.Fingerprint
}

// put records a definitive keep seen with fingerprint fp.
func (k *keepCache) put(id, fp string) {
	k.mu.Lock()
	k.entries[id] = keepEntry{Fingerprint: fp, SeenAt: k.now()}
	k.dirty = true
	k.mu.Unlock()
}

// forget drops id's record, if any.
func (k *keepCache) forget(id string) {
	k.mu.Lock()
	if _, ok := k.entries[id]; ok {
		delete(k.entries, id)
		k.dirty = true
	}
	k.mu.Unlock()
}

// retain drops every record whose session is not in ids (it was closed or
// gone), so the file never outgrows the pool.
func (k *keepCache) retain(ids map[string]bool) {
	k.mu.Lock()
	for id := range k.entries {
		if !ids[id] {
			delete(k.entries, id)
			k.dirty = true
		}
	}
	k.mu.Unlock()
}

// flush writes the record when it changed. Best effort: a failure only means
// the next walk examines the kept candidates again.
func (k *keepCache) flush() {
	k.mu.Lock()
	defer k.mu.Unlock()
	if !k.dirty {
		return
	}
	k.dirty = false
	if len(k.entries) == 0 {
		_ = os.Remove(k.path)
		return
	}
	raw, err := json.Marshal(k.entries)
	if err == nil {
		err = writeFileAtomic(k.path, raw)
	}
	if err != nil {
		slog.Warn("reconcile: cannot write the keep cache", "err", err)
	}
}

// sessionRef is the part of a session the cache keys on.
type sessionRef struct{ id, cwd string }

// worktreeFingerprint summarizes the git state of the worktree at dir from file
// stats alone. ok is false when dir is not a readable git worktree, in which
// case nothing is cached for it.
func worktreeFingerprint(dir string) (string, bool) {
	if dir == "" {
		return "", false
	}
	top, err := os.Stat(dir)
	if err != nil || !top.IsDir() {
		return "", false
	}
	admin, ok := gitAdminDir(dir)
	if !ok {
		return "", false
	}
	common := admin
	if b, err := os.ReadFile(filepath.Join(admin, "commondir")); err == nil {
		common = strings.TrimSpace(string(b))
		if !filepath.IsAbs(common) {
			common = filepath.Join(admin, common)
		}
		common = filepath.Clean(common)
	}
	head, err := os.ReadFile(filepath.Join(admin, "HEAD"))
	if err != nil {
		return "", false
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "head=%s\n", strings.TrimSpace(string(head)))
	stamp := func(label, p string) {
		if fi, err := os.Stat(p); err == nil {
			fmt.Fprintf(&sb, "%s=%d/%d\n", label, fi.ModTime().UnixNano(), fi.Size())
		} else {
			fmt.Fprintf(&sb, "%s=-\n", label)
		}
	}
	stamp("top", dir)
	stamp("index", filepath.Join(admin, "index"))
	stamp("packed-refs", filepath.Join(common, "packed-refs"))
	stamp("config", filepath.Join(common, "config"))
	branch := strings.TrimPrefix(strings.TrimSpace(string(head)), "ref: ")
	if strings.HasPrefix(branch, "refs/") {
		stamp("branch", filepath.Join(common, filepath.FromSlash(branch)))
		name := strings.TrimPrefix(branch, "refs/heads/")
		if remotes, err := os.ReadDir(filepath.Join(common, "refs", "remotes")); err == nil {
			for _, r := range remotes {
				if r.IsDir() {
					stamp("remote-dir/"+r.Name(), filepath.Join(common, "refs", "remotes", r.Name()))
					stamp("remote/"+r.Name(), filepath.Join(common, "refs", "remotes", r.Name(), filepath.FromSlash(name)))
				}
			}
		}
	}
	return sb.String(), true
}

// gitAdminDir resolves the git directory holding dir's HEAD and index: the
// .git directory of a main worktree, or the directory a linked worktree's .git
// file points at.
func gitAdminDir(dir string) (string, bool) {
	dotGit := filepath.Join(dir, ".git")
	fi, err := os.Stat(dotGit)
	if err != nil {
		return "", false
	}
	if fi.IsDir() {
		return dotGit, true
	}
	raw, err := os.ReadFile(dotGit)
	if err != nil {
		return "", false
	}
	line := strings.TrimSpace(string(raw))
	const prefix = "gitdir:"
	if !strings.HasPrefix(line, prefix) {
		return "", false
	}
	admin := strings.TrimSpace(strings.TrimPrefix(line, prefix))
	if !filepath.IsAbs(admin) {
		admin = filepath.Join(dir, admin)
	}
	return filepath.Clean(admin), true
}
