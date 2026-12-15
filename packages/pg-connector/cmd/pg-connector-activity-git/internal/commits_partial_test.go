//go:build integration

package internal

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// cancelOnBatch cancels the op context the moment the batched line-count read
// of repo `at` starts, then lets the real git call run (and fail on the dead
// context), standing in for the op deadline firing mid-enrichment.
func cancelOnBatch(cancel context.CancelFunc, at string) *countingRunner {
	r := newCountingRunner()
	r.hook = func(args []string) error {
		if len(args) > 1 && args[0] == "log" && args[1] == "--no-walk=unsorted" && strings.Contains(strings.Join(args, " "), at) {
			cancel()
		}
		return nil
	}
	return r
}

// twoRepos builds two repos with one in-range commit each. Because the batch
// call names its shas, the hook keys on the second repo's sha.
func twoRepos(t *testing.T) (repoA, repoB, shaB string) {
	t.Helper()
	f := newGitFixture(t)
	const day = "2026-09-05T10:00:00+00:00"
	repoA, repoB = f.newRepo(), f.newRepo()
	f.commit(repoA, meEmail, day, day, "in-a")
	shaB = f.commit(repoB, meEmail, day, day, "in-b")
	return repoA, repoB, shaB
}

func TestCollect_DeadlineMidwayKeepsFinishedReposAsTruncated(t *testing.T) {
	repoA, repoB, shaB := twoRepos(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stderr bytes.Buffer
	b := New(Options{Stderr: &stderr, Runner: cancelOnBatch(cancel, shaB)})
	b.now = func() time.Time { return pinnedNow }

	items, truncated, err := b.collectCommits(ctx, Config{RepoPaths: []string{repoA, repoB}},
		[]string{meEmail}, time.Time{}, rangeBefore)
	if err != nil {
		t.Fatalf("a deadline after one repo was read must not discard it: %v", err)
	}
	if !truncated {
		t.Error("truncated = false, want true: the range is incompletely covered")
	}
	if got := subjects(items); strings.Join(got, "|") != "in-a" {
		t.Errorf("subjects = %v, want only the finished repo's commit", got)
	}
	if !strings.Contains(stderr.String(), repoB) || strings.Count(stderr.String(), "\n") != 1 {
		t.Errorf("stderr = %q, want one line naming the unfinished repo", stderr.String())
	}
}

func TestCollect_DeadlineBeforeAnyRepoFinishedIsStillAnError(t *testing.T) {
	_, repoB, shaB := twoRepos(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b := New(Options{Stderr: &bytes.Buffer{}, Runner: cancelOnBatch(cancel, shaB)})
	b.now = func() time.Time { return pinnedNow }

	items, truncated, err := b.collectCommits(ctx, Config{RepoPaths: []string{repoB}},
		[]string{meEmail}, time.Time{}, rangeBefore)
	if err == nil || truncated || items != nil {
		t.Errorf("items=%v truncated=%v err=%v, want the error and nothing else", items, truncated, err)
	}
}

func TestCollect_NonDeadlineFailureStillFailsTheWholeRead(t *testing.T) {
	repoA, repoB, _ := twoRepos(t)
	r := newCountingRunner()
	// Every branch read fails (batch and per-commit fallback alike) while the
	// op context stays live.
	r.hook = func(args []string) error {
		if args[0] == "for-each-ref" {
			return errors.New("simulated git failure")
		}
		return nil
	}
	b := New(Options{Stderr: &bytes.Buffer{}, Runner: r})
	b.now = func() time.Time { return pinnedNow }
	items, truncated, err := b.collectCommits(context.Background(), Config{RepoPaths: []string{repoA, repoB}},
		[]string{meEmail}, time.Time{}, rangeBefore)
	if err == nil || truncated || items != nil {
		t.Errorf("items=%v truncated=%v err=%v, want a plain error with a live context", items, truncated, err)
	}
}

// Under a forced short budget the repo holding the OLDEST commit is enriched
// first even though it is configured last: the op deadline fires the moment
// the newer repo's batch starts, so only the older repo's commit comes back
// and the newer one is left for the next pull.
func TestCollect_OldestRepoEnrichedFirstUnderShortBudget(t *testing.T) {
	f := newGitFixture(t)
	const older = "2026-09-04T10:00:00+00:00"
	const newer = "2026-09-05T10:00:00+00:00"
	repoNew, repoOld := f.newRepo(), f.newRepo()
	shaNew := f.commit(repoNew, meEmail, newer, newer, "newer-commit")
	f.commit(repoOld, meEmail, older, older, "older-commit")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b := New(Options{Stderr: &bytes.Buffer{}, Runner: cancelOnBatch(cancel, shaNew)})
	b.now = func() time.Time { return pinnedNow }

	// Config order is newest-repo first; enrichment order must not follow it.
	items, truncated, err := b.collectCommits(ctx, Config{RepoPaths: []string{repoNew, repoOld}},
		[]string{meEmail}, time.Time{}, rangeBefore)
	if err != nil {
		t.Fatalf("collectCommits: %v", err)
	}
	if !truncated {
		t.Error("truncated = false, want true: the newer repo was left unenriched")
	}
	if got := subjects(items); strings.Join(got, "|") != "older-commit" {
		t.Errorf("subjects = %v, want only the oldest commit enriched", got)
	}
}
