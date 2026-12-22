//go:build !contract

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/ccpool/internal/clock"
	"github.com/phillipgreenii/ccpool/internal/config"
	"github.com/phillipgreenii/ccpool/internal/store"
)

// seedPool opens the pool's real store (sqlite) and inserts rows.
func seedPool(t *testing.T, root string, rows []store.Session) {
	t.Helper()
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadForPool(root)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(cfg.DBPath, clock.Real{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	for _, r := range rows {
		if err := st.Insert(context.Background(), r); err != nil {
			t.Fatal(err)
		}
	}
}

func TestZombieRows_onlyDeadWorking(t *testing.T) {
	rows := []store.Session{
		{ExternalID: "dead", State: store.Working, TmuxSession: "cc-dead", CWD: "/w/dead"},
		{ExternalID: "alive", State: store.Working, TmuxSession: "cc-alive"},
		{ExternalID: "idle-dead", State: store.Idle, TmuxSession: "cc-idle"},
	}
	got := zombieRows("p", "/pools/p", rows, func(target string) bool { return target == "cc-alive" })
	if len(got) != 1 || got[0].ExternalID != "dead" || got[0].Pool != "p" || got[0].Live || got[0].LaunchDir != "/w/dead" {
		t.Fatalf("zombieRows = %+v", got)
	}
}

func TestRunZombies_spansRegisteredPools(t *testing.T) {
	base := t.TempDir()
	reg := filepath.Join(base, "reg")
	if err := os.MkdirAll(reg, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CCPOOL_REGISTRY_DIR", reg)
	t.Setenv("XDG_DATA_HOME", filepath.Join(base, "data"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "cfg"))

	poolA := filepath.Join(base, "pool-a")
	poolB := filepath.Join(base, "pool-b")
	poolEmpty := filepath.Join(base, "pool-empty") // registered, no store file
	seedPool(t, poolA, []store.Session{
		{ExternalID: "a-dead", State: store.Working, TmuxSession: "cc-a-dead"},
		{ExternalID: "a-idle", State: store.Idle, TmuxSession: "cc-a-idle"},
	})
	seedPool(t, poolB, []store.Session{
		{ExternalID: "b-dead", State: store.Working, TmuxSession: "cc-b-dead"},
		{ExternalID: "b-live", State: store.Working, TmuxSession: "cc-b-live"},
	})
	if err := os.MkdirAll(poolEmpty, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"cc-a": poolA, "cc-b": poolB, "cc-e": poolEmpty, "cc-gone": filepath.Join(base, "gone")} {
		if err := os.Symlink(target, filepath.Join(reg, name)); err != nil {
			t.Fatal(err)
		}
	}

	refs, err := poolRefs()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, r := range refs {
		names = append(names, r.Name)
	}
	if strings.Join(names, ",") != "default,pool-a,pool-b,pool-empty" {
		t.Fatalf("pool refs = %v (dangling entry must be skipped)", names)
	}

	rows, failed := collectZombies(refs, func(string) func(string) bool {
		return func(target string) bool { return target == "cc-b-live" }
	})
	if failed {
		t.Fatal("no pool should fail")
	}
	b, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	var back []zombieJSON
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if len(back) != 2 || back[0].Pool != "pool-a" || back[0].ExternalID != "a-dead" ||
		back[1].Pool != "pool-b" || back[1].ExternalID != "b-dead" {
		t.Fatalf("zombies = %+v", back)
	}
}

func TestCollectZombies_emptyIsArray(t *testing.T) {
	rows, _ := collectZombies(nil, nil)
	b, _ := json.Marshal(rows)
	if string(b) != "[]" {
		t.Fatalf("empty result = %s, want []", b)
	}
}

func TestEmptyDefaultPoolHint(t *testing.T) {
	if got := emptyDefaultPoolHint(nil); got != "" {
		t.Errorf("no pools: hint = %q, want empty", got)
	}
	got := emptyDefaultPoolHint([]string{"pg-router-ccpool", "pg-router-ccpool-review"})
	for _, want := range []string{"pg-router-ccpool", "pg-router-ccpool-review", "ccpool zombies", "--pool"} {
		if !strings.Contains(got, want) {
			t.Errorf("hint %q missing %q", got, want)
		}
	}
}
