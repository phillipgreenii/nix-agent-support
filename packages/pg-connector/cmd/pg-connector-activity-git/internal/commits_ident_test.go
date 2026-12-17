package internal

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"
)

// The op deadline fires while the second repo's identity is being read: the
// first repo's items must carry the origin-URL identity resolved while the
// context was alive, never the path-hash fallback.
func TestCollect_ReadPhaseTruncationKeepsOriginIdentity(t *testing.T) {
	repoA, repoB := t.TempDir(), t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	const sha = "1111111111111111111111111111111111111111"
	logOut := "\x1e" + sha + "\x1f2026-09-05T10:00:00+00:00\x1f" + "me@example.test" + "\x1f\x1fsubj\x1f"
	r := &fakeRunner{run: func(dir string, args ...string) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		switch args[0] {
		case "rev-parse":
			return ".git", nil
		case "config":
			if dir == repoB {
				cancel() // deadline fires during the second repo's read
				return "", context.Canceled
			}
			return "git@github.example.test:owner/name.git", nil
		case "log":
			return logOut, nil
		}
		return "", nil
	}}
	b := New(Options{Stderr: &bytes.Buffer{}, Runner: r})
	b.now = func() time.Time { return pinnedNow }

	items, truncated, err := b.collectCommits(ctx, Config{RepoPaths: []string{repoA, repoB}},
		[]string{"me@example.test"}, time.Time{}, rangeBefore)
	if err != nil {
		t.Fatalf("collectCommits: %v", err)
	}
	if !truncated || len(items) != 1 {
		t.Fatalf("truncated=%v items=%d, want truncated with the first repo's one item", truncated, len(items))
	}
	want := "github.example.test/owner/name@" + sha
	if items[0].ID != want || !strings.Contains(strings.Join(items[0].Labels, ","), "repo:github.example.test/owner/name") {
		t.Errorf("id=%q labels=%v, want origin identity %q", items[0].ID, items[0].Labels, want)
	}
}
