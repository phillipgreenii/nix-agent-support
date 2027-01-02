//go:build contract || integration

package dtest

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

// Each call opens its own lock file description, so goroutines contend for the
// lock the way separate test processes do.
func TestTerminal_RealBD_TemplateInitialisedOnceAcrossCallers(t *testing.T) {
	root := filepath.Join(t.TempDir(), "shared")
	var inits atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			store, err := ensureTemplate(root, func(dir string) error {
				inits.Add(1)
				return os.WriteFile(filepath.Join(dir, "db"), []byte("x"), 0o600)
			})
			if err != nil {
				t.Errorf("ensureTemplate: %v", err)
				return
			}
			if _, err := os.Stat(filepath.Join(store, "db")); err != nil {
				t.Errorf("returned before the store was ready: %v", err)
			}
		})
	}
	wg.Wait()
	if n := inits.Load(); n != 1 {
		t.Errorf("init ran %d times, want 1", n)
	}
}

func TestTerminal_RealBD_TemplateFailedInitIsRetriedClean(t *testing.T) {
	root := t.TempDir()
	boom := errors.New("boom")
	if _, err := ensureTemplate(root, func(dir string) error {
		_ = os.WriteFile(filepath.Join(dir, "partial"), nil, 0o600)
		return boom
	}); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	store, err := ensureTemplate(root, func(string) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(store, "partial")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a failed init's leftovers were kept: %v", err)
	}
}
