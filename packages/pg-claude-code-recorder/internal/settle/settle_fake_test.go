package settle_test

import (
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/clock"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/obs"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/settle"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/settle/settletest"
)

// Tests moved from the real harness to the fake world: the Settler is built
// from the Config port overrides with no Store, no Copier and no Parser, so the
// test reads and writes no real store, copier, parser or archive.

// fakeEnv is one quiet session of one transcript over the fake world, with
// every port a settletest fake or recorder.
type fakeEnv struct {
	sett  *settle.Settler
	world *settletest.FakeWorld
	log   *settletest.EffectLog
	clk   *clock.Fake
	obs   *obs.Obs
	quiet *settletest.QuietRecorder
}

// newFakeEnv places the session with a copy offset of orderOffset, quiet for
// the given age. origSize is the size the original file reports now.
func newFakeEnv(t *testing.T, age time.Duration, origSize int64, extra func(*settle.Config)) *fakeEnv {
	t.Helper()
	clk := clock.NewFake(orderT0)
	world := settletest.NewFakeWorld()
	world.PlaceFile(orderSess, settle.FileRow{
		ID: orderFile, Source: "claude-transcript", Mode: "append", LastSize: orderOffset, State: "ok",
		Paths: []string{"/example/claude/projects/example-project/" + orderSess + ".jsonl"},
	})
	world.PutGeneration(settle.GenRow{File: orderFile, Gen: orderGen, Method: "bytes", Reason: "first", CopyOffset: orderOffset, ParseOffset: orderOffset, TailHash: 1, TailLen: 8})
	log := world.Log
	o := obs.New(nil)
	quiet := &settletest.QuietRecorder{Log: log, NewestAt: orderT0.Add(-age), Size: origSize, SizeOK: true, Tail: true}
	cfg := settle.Config{
		Clock: clk, Obs: o, ClaudeDir: "/example/claude",
		After: 24 * time.Hour, Recheck: time.Hour, MaxLineBytes: 1 << 20,
		Live: func() (map[string]bool, error) { return map[string]bool{}, nil },
		Book: world, Files: world, Quiet: quiet,
		ArchiveWriter: &settletest.ArchiveRecorder{Log: log, Commit: settle.SettledCommit{
			Session: orderSess, At: orderT0, Method: "bytes", Manifest: []byte("{}"),
			Ranges: []settle.RangeRec{{File: orderFile, Gen: orderGen, From: 0, To: orderOffset, Seg: "000001.seg"}},
		}},
		CopyRemover: &settletest.RemoverRecorder{Log: log},
	}
	if extra != nil {
		extra(&cfg)
	}
	return &fakeEnv{sett: settle.New(cfg), world: world, log: log, clk: clk, obs: o, quiet: quiet}
}

func (e *fakeEnv) tick(t *testing.T) settle.TickStats {
	t.Helper()
	st, err := e.sett.Tick()
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestGauges(t *testing.T) {
	// The original grew past the copy offset: the session is held for it.
	e := newFakeEnv(t, 48*time.Hour, orderOffset+10, nil)
	e.tick(t)
	reg := e.obs.Reg
	if v, _ := reg.Gauge(obs.MConversationsByStage, map[string]string{"stage": "held"}); v != 1 {
		t.Fatalf("held stage gauge %v", v)
	}
	if v, _ := reg.Gauge(obs.MHeldConversations, map[string]string{"reason": settle.ReasonCopyOffset}); v != 1 {
		t.Fatalf("held reason gauge %v", v)
	}
	if v, _ := reg.Gauge(obs.MBytesPendingSettle, nil); v <= 0 {
		t.Fatalf("pending %v", v)
	}
	e.clk.Advance(2 * time.Hour)
	e.tick(t)
	if v, _ := reg.Gauge(obs.MOldestHeldAge, nil); v < 3600 {
		t.Fatalf("oldest held age %v", v)
	}
	if len(e.obs.EventsNamed(obs.EvSessionHeld)) == 0 || len(e.obs.EventsNamed(obs.EvArchiveWritten)) != 0 {
		t.Fatal("events")
	}
}

// A tick reports how long each of its parts took: a slow live-process read
// (the injected Live advances the fake clock) lands in the reads phase and
// nowhere else.
func TestTickRecordsPhaseDurations(t *testing.T) {
	var clk *clock.Fake
	e := newFakeEnv(t, time.Hour, orderOffset, func(c *settle.Config) {
		clk = c.Clock.(*clock.Fake)
		c.Live = func() (map[string]bool, error) {
			clk.Advance(7 * time.Second)
			return map[string]bool{}, nil
		}
	})
	if got := e.sett.LastPhases(); got != (settle.TickPhases{}) {
		t.Fatalf("phases before any tick: %+v", got)
	}
	e.tick(t)
	got := e.sett.LastPhases()
	got.LockWait = 0 // real time, not the fake clock
	if want := (settle.TickPhases{Reads: 7 * time.Second}); got != want {
		t.Fatalf("phases = %+v, want %+v", got, want)
	}
}

func TestTickWithRemovalOffNeverCallsTheTimer(t *testing.T) {
	calls := 0
	e := newFakeEnv(t, time.Hour, orderOffset, func(c *settle.Config) {
		c.Timer = func(step func() error) error { calls++; return step() }
	})
	e.tick(t)
	if calls != 0 {
		t.Fatalf("Timer calls = %d, want 0", calls)
	}
}
