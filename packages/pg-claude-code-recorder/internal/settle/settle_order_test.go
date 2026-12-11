package settle_test

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/clock"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/copier"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/obs"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/parser"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/scope"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/settle"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/settle/settletest"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/sources"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/testkit/storetpl"
)

// The shell effect-log order tests. Each builds the Settler over a temporary
// real store and Copier only because settle.New needs a concrete *store.Store
// and *copier.Copier; every port the test asserts on is a settletest fake or
// recorder, and nothing is asserted against the real store. They are the two
// settle tests that keep a real store in the short term; they move to pure
// fakes once Config.Store is optional.

const orderSess = "0a1b2c3d-0000-4000-8000-000000000001"

var orderT0 = time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)

// orderClone is a copier.ClonePolicy that copies bytes; it makes the copier
// report clone mode.
type orderClone struct{ ok bool }

func (c orderClone) Probe(string, string) (bool, string) { return c.ok, "test" }
func (orderClone) Clone(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
func (orderClone) PrivateSize(string) (int64, error) { return 0, nil }

// orderEnv is a held session of one ingested, parsed transcript, ready for a
// forced re-check, with every port of the Settler a settletest recorder.
type orderEnv struct {
	sett    *settle.Settler
	log     *settletest.EffectLog
	file    int64
	offset  int64
	archive *settletest.ArchiveRecorder
}

// orderStoreOpts are the options of the temporary real store settle.New needs;
// each test opens it in its own body and hands it, with its directory, to
// newOrderEnv.
var orderStoreOpts = store.Options{NoCloseStats: true}

func newOrderEnv(t *testing.T, root string, st *store.Store, cloneMode bool) *orderEnv {
	t.Helper()
	claude := filepath.Join(root, "claude")
	rel := "projects/example-project/" + orderSess + ".jsonl"
	if err := os.MkdirAll(filepath.Dir(filepath.Join(claude, rel)), 0o755); err != nil {
		t.Fatal(err)
	}
	var body string
	for i := 1; i <= 3; i++ {
		body += fmt.Sprintf(`{"type":"user","uuid":"u%d","sessionId":%q,"timestamp":"2026-10-29T20:00:%02dZ","cwd":"/example/work","message":{"role":"user","content":"example message %d"}}`+"\n", i, orderSess, i, i)
	}
	orig := filepath.Join(claude, rel)
	if err := os.WriteFile(orig, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	old := orderT0.Add(-48 * time.Hour)
	if err := os.Chtimes(orig, old, old); err != nil {
		t.Fatal(err)
	}

	clk := clock.NewFake(orderT0)
	o := obs.New(nil)
	ccfg := copier.Config{Store: st, Scope: scope.New(claude, ""), Clock: clk, Clone: orderClone{ok: cloneMode}, Obs: o, JSONRetries: 1, JSONRetryDelay: time.Millisecond}
	cp, err := copier.New(ccfg)
	if err != nil {
		t.Fatal(err)
	}
	prs := parser.New(parser.Config{Store: st, Sources: sources.All(), ClaudeDir: claude, Obs: o, Clock: clk})
	res, err := cp.Ingest(orig)
	if err != nil {
		t.Fatal(err)
	}
	prs.Notify(res.File)
	if err := prs.Drain(); err != nil {
		t.Fatal(err)
	}
	if err := prs.ParseAll(); err != nil {
		t.Fatal(err)
	}

	// Mirror the ingested file and its generation into the fake world, so the
	// ledger reads of the shell come from the fake.
	sf, err := st.File(res.File)
	if err != nil {
		t.Fatal(err)
	}
	gens, err := st.Generations(res.File)
	if err != nil || len(gens) != 1 {
		t.Fatalf("generations = %v, %v", gens, err)
	}
	g := gens[0]
	world := settletest.NewFakeWorld()
	world.PlaceFile(orderSess, settle.FileRow{ID: sf.ID, Source: sf.Source, Mode: sf.Mode, LastSize: sf.LastSize, State: "ok", Paths: []string{orig}})
	world.PutGeneration(settle.GenRow{File: g.File, Gen: g.Gen, Method: g.Method, Reason: g.Reason, CopyOffset: g.CopyOffset, ParseOffset: g.ParseOffset, TailHash: g.TailHash, TailLen: g.TailLen})
	// The session is held since after the file's last write, so a forced
	// re-check settles it and clears the hold first. The seeding is not part of
	// the order under test.
	if err := world.CommitHeld(context.Background(), orderSess, orderT0.Add(-time.Hour), "example", nil); err != nil {
		t.Fatal(err)
	}
	world.Log.Calls = nil

	log := world.Log
	archive := &settletest.ArchiveRecorder{Log: log, Commit: settle.SettledCommit{
		Session: orderSess, At: orderT0, Method: "bytes", Manifest: []byte("{}"),
		Ranges: []settle.RangeRec{{File: g.File, Gen: g.Gen, From: 0, To: g.CopyOffset, Seg: "000001.seg"}},
	}}
	if cloneMode {
		archive.Commit.Method = "clone"
		archive.Commit.Ranges = nil
		archive.Commit.Clones = map[settle.FileGen]string{{File: g.File, Gen: g.Gen}: "clone.tmp"}
	}
	sett := settle.New(settle.Config{
		Store: st, Copier: cp, Parser: prs, Clock: clk, Obs: o, ClaudeDir: claude,
		After: 24 * time.Hour, Recheck: time.Hour, MinFreeBytes: 1 << 30, MaxLineBytes: 1 << 20,
		Live:          func() (map[string]bool, error) { return map[string]bool{}, nil },
		Book:          world,
		Files:         world,
		Quiet:         &settletest.QuietRecorder{Log: log, NewestAt: old, Size: g.CopyOffset, SizeOK: true, Tail: true},
		ArchiveWriter: archive,
		CopyRemover:   &settletest.RemoverRecorder{Log: log},
	})
	return &orderEnv{sett: sett, log: log, file: g.File, offset: g.CopyOffset, archive: archive}
}

func (e *orderEnv) settle(t *testing.T) settle.Outcome {
	t.Helper()
	out, err := e.sett.Recheck(orderSess)
	if err != nil {
		t.Fatal(err)
	}
	if out.Stage != settle.StageSettled || out.Skipped != "" {
		t.Fatalf("outcome = %+v, want settled", out)
	}
	return out
}

func orderAt(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func TestSettleShellOrder_Bytes(t *testing.T) {
	root := t.TempDir()
	storetpl.Prepare(t, filepath.Join(root, "state"), orderStoreOpts)
	st, err := store.Open(filepath.Join(root, "state"), orderStoreOpts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	e := newOrderEnv(t, root, st, false)
	e.settle(t)
	f := fmt.Sprint(e.file)
	want := []settletest.Call{
		{Port: "QuietFacts", Method: "Newest", Detail: "files=1"},
		{Port: "QuietFacts", Method: "Newest", Detail: "files=1"},
		{Port: "QuietFacts", Method: "OriginalSize", Detail: "file=" + f},
		{Port: "QuietFacts", Method: "TailMatches", Detail: fmt.Sprintf("file=%s offset=%d", f, e.offset)},
		{Port: "StageBook", Method: "ClearStage", Session: orderSess, Detail: "reason=check_passed durability=journal"},
		{Port: "ArchiveWriter", Method: "WriteArchive", Session: orderSess, Detail: "mode=bytes files=1"},
		{Port: "StageBook", Method: "CommitSettled", Session: orderSess, Detail: "at=" + orderAt(orderT0) + " method=bytes ranges=1 clones=0"},
		{Port: "CopyRemover", Method: "RemoveCopies", Detail: "covered=" + f + ":1"},
	}
	if got := e.log.Snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("effect log\n got: %v\nwant: %v", got, want)
	}
}

func TestSettleShellOrder_Clone(t *testing.T) {
	root := t.TempDir()
	storetpl.Prepare(t, filepath.Join(root, "state"), orderStoreOpts)
	st, err := store.Open(filepath.Join(root, "state"), orderStoreOpts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	e := newOrderEnv(t, root, st, true)
	e.settle(t)
	f := fmt.Sprint(e.file)
	want := []settletest.Call{
		{Port: "QuietFacts", Method: "Newest", Detail: "files=1"},
		{Port: "QuietFacts", Method: "Newest", Detail: "files=1"},
		{Port: "QuietFacts", Method: "OriginalSize", Detail: "file=" + f},
		{Port: "QuietFacts", Method: "TailMatches", Detail: fmt.Sprintf("file=%s offset=%d", f, e.offset)},
		{Port: "StageBook", Method: "ClearStage", Session: orderSess, Detail: "reason=check_passed durability=journal"},
		{Port: "ArchiveWriter", Method: "WriteArchive", Session: orderSess, Detail: "mode=clone files=1"},
		{Port: "ArchiveWriter", Method: "ReplaceCopy", Detail: "file=" + f + " gen=1 tmp=clone.tmp"},
		{Port: "ArchiveWriter", Method: "WriteCloneManifest", Session: orderSess, Detail: "manifest_bytes=2"},
		{Port: "StageBook", Method: "CommitSettled", Session: orderSess, Detail: "at=" + orderAt(orderT0) + " method=clone ranges=0 clones=1"},
	}
	if got := e.log.Snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("effect log\n got: %v\nwant: %v", got, want)
	}

	// A clone settle that the archive writer discards returns (false, nil) and
	// calls no port after WriteArchive.
	droot := t.TempDir()
	storetpl.Prepare(t, filepath.Join(droot, "state"), orderStoreOpts)
	dst, err := store.Open(filepath.Join(droot, "state"), orderStoreOpts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dst.Close() })
	d := newOrderEnv(t, droot, dst, true)
	d.archive.Commit = settle.SettledCommit{Discarded: true}
	out, err := d.sett.Recheck(orderSess)
	if err != nil {
		t.Fatal(err)
	}
	if out.Skipped != "settle discarded" {
		t.Fatalf("outcome = %+v, want settle discarded", out)
	}
	calls := d.log.Snapshot()
	if last := calls[len(calls)-1]; last.Port != "ArchiveWriter" || last.Method != "WriteArchive" {
		t.Fatalf("last call = %v, want WriteArchive", last)
	}
}
