// tokencache.go: a short-TTL file cache for the Keychain-sourced API key.
// The backend is one process per request, so an in-memory cache cannot help
// and every request would otherwise launch /usr/bin/security. The cache file
// holds a secret: it is written 0600 in a 0700 directory under the user's XDG
// state dir, replaced atomically, and a file with looser permissions, a wrong
// owner or an expired mtime is treated as a miss. The value is never logged.
package internal

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// DefaultTokenCacheTTL is how long a Keychain read is reused across processes.
const DefaultTokenCacheTTL = 5 * time.Minute

// tokenCache stores one key per Keychain item. A nil *tokenCache is disabled.
type tokenCache struct {
	dir string
	ttl time.Duration
	now func() time.Time
}

// newTokenCache returns the production cache, or nil when no state directory
// can be determined.
func newTokenCache(getenv func(string) string) *tokenCache {
	base := getenv("XDG_STATE_HOME")
	if base == "" {
		home := getenv("HOME")
		if home == "" {
			return nil
		}
		base = filepath.Join(home, ".local", "state")
	}
	return &tokenCache{dir: filepath.Join(base, "pg-connector-alert-pagerduty"), ttl: DefaultTokenCacheTTL, now: time.Now}
}

func (c *tokenCache) file(service, account string) string {
	sum := sha256.Sum256([]byte(service + "\x00" + account))
	return filepath.Join(c.dir, "token-"+hex.EncodeToString(sum[:8]))
}

// get returns a fresh, safely-permissioned cached key, or "".
func (c *tokenCache) get(service, account string) string {
	if c == nil {
		return ""
	}
	if di, err := os.Lstat(c.dir); err != nil || !di.IsDir() || di.Mode().Perm()&0o077 != 0 || !ownedByMe(di) {
		return ""
	}
	p := c.file(service, account)
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o077 != 0 || !ownedByMe(fi) {
		return ""
	}
	if age := c.now().Sub(fi.ModTime()); age <= -c.ttl || age >= c.ttl {
		return ""
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// put stores tok atomically; failures are ignored (the cache is best effort).
func (c *tokenCache) put(service, account, tok string) {
	if c == nil || tok == "" {
		return
	}
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		return
	}
	if err := os.Chmod(c.dir, 0o700); err != nil {
		return
	}
	f, err := os.CreateTemp(c.dir, ".tmp-token-")
	if err != nil {
		return
	}
	tmp := f.Name()
	ok := f.Chmod(0o600) == nil
	if _, err := f.WriteString(tok); err != nil {
		ok = false
	}
	if err := f.Close(); err != nil {
		ok = false
	}
	if ok {
		ok = os.Rename(tmp, c.file(service, account)) == nil
	}
	if !ok {
		_ = os.Remove(tmp)
	}
}

func ownedByMe(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}
