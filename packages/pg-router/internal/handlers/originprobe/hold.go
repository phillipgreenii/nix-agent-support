package originprobe

import (
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/phillipgreenii/pg-router/internal/handlers/config"
	"github.com/phillipgreenii/pg-router/internal/handlers/roles"
)

// The session-reported hold (INV-CCH-10). The probe above runs in the
// handler's own environment, and a session runs in another (its tmux server's),
// so a login that works for the probe can be unusable inside a session. When a
// dispatched session itself reports git-auth (its hand-back or its death names
// it), that is the authoritative signal: the origin is held, and the next ok
// probe does NOT lift it.
const (
	// HoldBase is the first hold: 30 minutes.
	HoldBase = 30 * time.Minute
	// HoldCap is the longest hold, reached by doubling: 4 hours.
	HoldCap = 4 * time.Hour
)

// Hold is one origin's persisted session-reported hold.
type Hold struct {
	Key string `json:"key"`
	// Level counts the consecutive git-auth reports: 1 is the first (HoldBase),
	// each further one doubles the hold up to HoldCap. It survives the hold's
	// expiry and is reset only by a dispatch that ends without git-auth
	// (ReportNotGitAuth) or by ClearHold.
	Level int       `json:"level"`
	Since time.Time `json:"since"`
	Until time.Time `json:"until"`
	// Evidence is a redacted, bounded line from the report.
	Evidence string `json:"evidence"`
}

// HoldDuration is the hold a report at level lvl (1-based) sets: HoldBase
// doubled lvl-1 times, never more than HoldCap.
func HoldDuration(lvl int) time.Duration {
	d := HoldBase
	for i := 1; i < lvl; i++ {
		d *= 2
		if d >= HoldCap {
			return HoldCap
		}
	}
	return min(d, HoldCap)
}

func (p *Prober) holdPath(key string) string {
	return filepath.Join(p.dir, SanitizeKey(key)+".hold.json")
}

// LoadHold reads key's hold record (active or expired). A missing or corrupt
// file is no record: a hold is a cache of reports, rebuilt by the next one.
func (p *Prober) LoadHold(key string) (Hold, bool) {
	data, err := os.ReadFile(p.holdPath(key))
	if err != nil {
		return Hold{}, false
	}
	var h Hold
	if json.Unmarshal(data, &h) != nil || h.Key == "" {
		return Hold{}, false
	}
	return h, true
}

// ActiveHold returns key's hold when it is still in force at the prober's
// clock.
func (p *Prober) ActiveHold(key string) (Hold, bool) {
	h, ok := p.LoadHold(key)
	if !ok || !p.Now().Before(h.Until) {
		return Hold{}, false
	}
	return h, true
}

func (p *Prober) saveHold(h Hold) error {
	if err := os.MkdirAll(p.dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(h, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(p.dir, ".tmp-hold-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(append(data, '\n'))
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(tmp.Name())
		return errors.Join(werr, cerr)
	}
	if err := os.Rename(tmp.Name(), p.holdPath(h.Key)); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}

// ClearHold removes key's hold and its level. Absent is not an error. It is the
// manual override (`origin clear-hold`) and what a clean dispatch end does.
func (p *Prober) ClearHold(key string) error {
	if err := os.Remove(p.holdPath(key)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// ReportGitAuth sets or extends the hold on the origin whose repo root is
// repoRoot: a dispatch there ended with a git-auth signature. The hold is
// HoldDuration(level) from now, the level being one more than the previous
// record's (an expired hold's level still counts: git-auth repeated). A repo
// root that is no watched origin has nothing to hold and the call does nothing.
// The evidence is already redacted and bounded by failsig.
func (p *Prober) ReportGitAuth(repoRoot, evidence string) {
	w, ok := p.Resolve(repoRoot)
	if !ok || p.Disabled(w.Key) {
		return
	}
	prev, _ := p.LoadHold(w.Key)
	now := p.Now()
	h := Hold{Key: w.Key, Level: prev.Level + 1, Since: now, Until: now.Add(HoldDuration(prev.Level + 1)), Evidence: tailOf(evidence)}
	if err := p.saveHold(h); err != nil {
		slog.Warn("origin hold: could not persist", "origin", w.Key, "err", err)
		return
	}
	slog.Warn("origin held: a dispatched session reported git-auth", "origin", w.Key,
		"level", h.Level, "until", h.Until, "evidence", h.Evidence)
	if p.Emit != nil {
		_ = p.Emit("warn", "origin_held", "origin held: a dispatched session reported git-auth", map[string]any{
			"origin": w.Key, "level": h.Level, "hold_seconds": int64(HoldDuration(h.Level).Seconds()),
			"until": h.Until.UTC().Format(time.RFC3339), "evidence": h.Evidence,
		})
	}
}

// ReportNotGitAuth records that a dispatch on repoRoot's origin ended without a
// git-auth signature: the sessions can authenticate, so the hold and its level
// are cleared.
func (p *Prober) ReportNotGitAuth(repoRoot string) {
	w, ok := p.Resolve(repoRoot)
	if !ok {
		return
	}
	if _, had := p.LoadHold(w.Key); !had {
		return
	}
	if err := p.ClearHold(w.Key); err != nil {
		slog.Warn("origin hold: could not clear", "origin", w.Key, "err", err)
		return
	}
	if p.Emit != nil {
		_ = p.Emit("info", "origin_hold_reset", "origin hold reset: a dispatch ended without git-auth", map[string]any{"origin": w.Key})
	}
}

// DispatchRepoRoot is the repo root a dispatch of role runs in, or "" when it
// has none the origin gate can resolve. A command role runs no session in a
// repo, and a workforest spans several, so neither has one and neither is ever
// gated. A "path" role runs in its fixed directory.
func DispatchRepoRoot(role roles.Role, cfg config.Config) string {
	if role.CCPool == nil {
		return ""
	}
	switch role.CCPool.Isolation.Type {
	case "", "worktree", "none":
		return cfg.RepoRoot
	case "path":
		return role.CCPool.Isolation.Path
	default:
		return ""
	}
}
