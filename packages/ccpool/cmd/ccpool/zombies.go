package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/phillipgreenii/ccpool/internal/clock"
	"github.com/phillipgreenii/ccpool/internal/config"
	"github.com/phillipgreenii/ccpool/internal/registry"
	"github.com/phillipgreenii/ccpool/internal/store"
	"github.com/phillipgreenii/ccpool/internal/tmux"
)

// defaultPoolName is the pool name reported for the default (XDG) pool, which
// has no directory and never self-registers.
const defaultPoolName = "default"

// zombieJSON is one dead working row: the store says the session is working
// but its tmux session is gone (state=working, live=false). Pool names the
// pool it was found in (the pool directory's base name, or "default").
type zombieJSON struct {
	Pool           string `json:"pool"`
	PoolDir        string `json:"pool_dir,omitempty"`
	ExternalID     string `json:"external_id"`
	Name           string `json:"name"`
	State          string `json:"state"`
	Live           bool   `json:"live"`
	LaunchDir      string `json:"launch_dir"`
	LastActivityAt int64  `json:"last_activity_at,omitempty"`
}

// poolRef names one pool to scan; Root "" is the default pool.
type poolRef struct {
	Name string
	Root string
}

// poolRefs returns the default pool plus every registered pool whose target
// still validates as a pool dir, sorted by name after the default. Dangling or
// foreign registry entries are skipped (reap-all owns GC; this verb is
// read-only).
func poolRefs() ([]poolRef, error) {
	entries, err := registry.List()
	if err != nil {
		return nil, err
	}
	var reg []poolRef
	for _, e := range entries {
		if config.ValidatePoolDir(e.Target) != nil {
			continue
		}
		reg = append(reg, poolRef{Name: filepath.Base(e.Target), Root: e.Target})
	}
	sort.Slice(reg, func(i, j int) bool { return reg[i].Name < reg[j].Name })
	return append([]poolRef{{Name: defaultPoolName}}, reg...), nil
}

// zombieRows keeps the working rows whose tmux session is not live, tagged
// with pool. Pure.
func zombieRows(pool, poolDir string, rows []store.Session, liveFn func(target string) bool) []zombieJSON {
	out := []zombieJSON{}
	for _, r := range rows {
		if r.State != store.Working || liveFn(r.TmuxSession) {
			continue
		}
		out = append(out, zombieJSON{
			Pool: pool, PoolDir: poolDir, ExternalID: r.ExternalID, Name: r.Name,
			State: string(r.State), Live: false, LaunchDir: r.CWD, LastActivityAt: r.LastActivityAt,
		})
	}
	return out
}

// scanPool reads one pool's store and returns its dead working rows. It never
// creates a missing store: a pool with no store file has no sessions. liveFor
// builds the liveness lookup for the pool's tmux socket.
func scanPool(ref poolRef, liveFor func(socket string) func(target string) bool) ([]zombieJSON, error) {
	cfg, err := config.LoadForPool(ref.Root)
	if err != nil {
		return nil, err
	}
	if _, serr := os.Stat(cfg.DBPath); serr != nil {
		if os.IsNotExist(serr) {
			return nil, nil
		}
		return nil, serr
	}
	st, err := store.Open(cfg.DBPath, clock.Real{})
	if err != nil {
		return nil, err
	}
	defer func() { _ = st.Close() }()
	rows, err := st.List(context.Background())
	if err != nil {
		return nil, err
	}
	return zombieRows(ref.Name, ref.Root, rows, liveFor(cfg.Tmux.Socket)), nil
}

// collectZombies scans every pool and concatenates the dead working rows. A
// pool that fails is logged and skipped so one bad pool never hides the rest;
// failed reports whether any did.
func collectZombies(refs []poolRef, liveFor func(socket string) func(target string) bool) (rows []zombieJSON, failed bool) {
	rows = []zombieJSON{}
	for _, ref := range refs {
		z, err := scanPool(ref, liveFor)
		if err != nil {
			slog.Error("zombies: pool scan failed", "pool", ref.Name, "err", err)
			failed = true
			continue
		}
		rows = append(rows, z...)
	}
	return rows, failed
}

// realLiveFor reads liveness for a socket with one tmux launch, degrading to
// the per-row call when the batch read fails (as list does).
func realLiveFor(socket string) func(target string) bool {
	panes, err := tmux.NewClient(socket).ListPanes()
	if err != nil {
		return func(target string) bool { return tmux.HasSession(socket, target) }
	}
	return func(target string) bool { return panes[target].Live }
}

// runZombies prints, as one JSON array, every dead working row (state=working,
// live=false) across the default pool and every registered pool, each tagged
// with its pool name. Read-only: one command answers "how many dead working
// sessions exist, per pool" with no per-pool loop.
func runZombies(args []string) int {
	fs := flag.NewFlagSet("zombies", flag.ExitOnError)
	_ = fs.Parse(args)
	refs, err := poolRefs()
	if err != nil {
		slog.Error("zombies: list registry failed", "err", err)
		return 1
	}
	rows, failed := collectZombies(refs, realLiveFor)
	b, err := json.Marshal(rows)
	if err != nil {
		slog.Error("zombies: json render failed", "err", err)
		return 1
	}
	fmt.Println(string(b))
	if failed {
		return 1
	}
	return 0
}

// emptyDefaultPoolHint is the stderr note `ccpool list` prints when the
// default pool has no sessions but other pools are registered, so a bare
// result is not mistaken for "no sessions anywhere". "" when there is nothing
// to say.
func emptyDefaultPoolHint(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return fmt.Sprintf("ccpool: the default pool has no sessions; other pools exist: %s. "+
		"Use `ccpool --pool <dir> list` for one, or `ccpool zombies` for dead working sessions in every pool.\n",
		strings.Join(names, ", "))
}

// registeredPoolNames lists the registered pools' names, best effort.
func registeredPoolNames() []string {
	refs, err := poolRefs()
	if err != nil {
		return nil
	}
	var names []string
	for _, r := range refs {
		if r.Root != "" {
			names = append(names, r.Name)
		}
	}
	return names
}
