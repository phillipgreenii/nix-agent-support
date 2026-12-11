package settletest

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/settle"
)

var (
	ctxBG = context.Background()
	base  = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
)

func mustNoErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func requireStage(t *testing.T, b settle.StageBook, session, stage, reason, detail string, since time.Time) {
	t.Helper()
	got, ok, err := b.Stage(session)
	mustNoErr(t, err)
	if !ok {
		t.Fatalf("Stage(%q): no row, want %q", session, stage)
	}
	if got.Session != session || got.Stage != stage || got.Reason != reason || got.Detail != detail || !got.Since.Equal(since) {
		t.Fatalf("Stage(%q) = %+v, want stage %q reason %q detail %q since %v", session, got, stage, reason, detail, since)
	}
}

func requireNoStage(t *testing.T, b settle.StageBook, session string) {
	t.Helper()
	_, ok, err := b.Stage(session)
	mustNoErr(t, err)
	if ok {
		t.Fatalf("Stage(%q): a row exists, want none", session)
	}
}

func placeAndPut(seed Seeder, session string, f settle.FileRow, gens ...settle.GenRow) {
	seed.PlaceFile(session, f)
	for _, g := range gens {
		seed.PutGeneration(g)
	}
}

// RunStageBookContract runs the StageBook cases against the World the factory
// builds. It asserts no durability property: those stay in the store's own tests.
func RunStageBookContract(t *testing.T, factory Factory) {
	t.Run("commit then read round trip", func(t *testing.T) {
		w, _ := factory(t)
		b := w.Book
		failures := []settle.Failure{{File: 3, Path: "a/b.jsonl", Reason: "copy_mismatch", Detail: "x"}}
		detail, err := json.Marshal(failures)
		mustNoErr(t, err)
		mustNoErr(t, b.CommitHeld(ctxBG, "s-held", base, "check_failed", failures))
		requireStage(t, b, "s-held", "held", "check_failed", string(detail), base)

		at := base.Add(time.Hour)
		manifest := []byte(`{"files":[{"id":1,"size":10}]}`)
		mustNoErr(t, b.CommitSettled(ctxBG, settle.SettledCommit{
			Session: "s-set", At: at, Method: "bytes", Manifest: manifest,
			Ranges: []settle.RangeRec{{File: 1, Gen: 0, From: 0, To: 10, Seg: "seg1"}},
		}))
		requireStage(t, b, "s-set", "settled", "", "", at)
		sr, ok, err := b.SettledOf("s-set")
		mustNoErr(t, err)
		if !ok || sr.Session != "s-set" || sr.Seq != 1 || sr.Method != "bytes" || !sr.At.Equal(at) || string(sr.Manifest) != string(manifest) {
			t.Fatalf("SettledOf = %+v ok=%v", sr, ok)
		}
		if n, err := b.ArchivedTo(1, 0); err != nil || n != 10 {
			t.Fatalf("ArchivedTo = %d, %v; want 10", n, err)
		}
		// A second settle of the same session bumps the sequence.
		mustNoErr(t, b.CommitSettled(ctxBG, settle.SettledCommit{Session: "s-set", At: at.Add(time.Minute), Method: "clone", Manifest: manifest}))
		sr, _, err = b.SettledOf("s-set")
		mustNoErr(t, err)
		if sr.Seq != 2 || sr.Method != "clone" {
			t.Fatalf("second settle: %+v", sr)
		}

		rat := base.Add(2 * time.Hour)
		plan := []byte(`{"removed":[1]}`)
		mustNoErr(t, b.CommitRemoved(ctxBG, settle.RemovedCommit{Session: "s-rem", At: rat, Plan: plan}))
		requireStage(t, b, "s-rem", "removed", "removed", string(plan), rat)

		all, err := b.Stages()
		mustNoErr(t, err)
		var names []string
		for _, r := range all {
			names = append(names, r.Session)
		}
		if !reflect.DeepEqual(names, []string{"s-held", "s-rem", "s-set"}) {
			t.Fatalf("Stages() sessions = %v, want ordered by session", names)
		}
		only, err := b.Stages("held", "removed")
		mustNoErr(t, err)
		if len(only) != 2 || only[0].Session != "s-held" || only[1].Session != "s-rem" {
			t.Fatalf("Stages(held, removed) = %+v", only)
		}
	})

	t.Run("ClearStage is idempotent and the settled record survives it", func(t *testing.T) {
		w, _ := factory(t)
		b := w.Book
		mustNoErr(t, b.ClearStage(ctxBG, "none", "why", base, settle.Journal)) // no row: a no-op
		requireNoStage(t, b, "none")
		mustNoErr(t, b.CommitHeld(ctxBG, "s", base, "r", nil))
		mustNoErr(t, b.ClearStage(ctxBG, "s", "released", base.Add(time.Minute), settle.Journal))
		requireNoStage(t, b, "s")
		mustNoErr(t, b.ClearStage(ctxBG, "s", "released", base.Add(time.Minute), settle.Full))
		requireNoStage(t, b, "s")

		manifest := []byte(`{"files":[]}`)
		mustNoErr(t, b.CommitSettled(ctxBG, settle.SettledCommit{Session: "k", At: base, Method: "bytes", Manifest: manifest}))
		mustNoErr(t, b.ClearStage(ctxBG, "k", "cleared", base.Add(time.Minute), settle.Full))
		requireNoStage(t, b, "k")
		// The real store keeps the settled record when the stage row is cleared.
		sr, ok, err := b.SettledOf("k")
		mustNoErr(t, err)
		if !ok || string(sr.Manifest) != string(manifest) {
			t.Fatalf("settled record after ClearStage: %+v ok=%v, want kept", sr, ok)
		}
	})

	t.Run("a second CommitHeld overwrites since", func(t *testing.T) {
		w, _ := factory(t)
		b := w.Book
		mustNoErr(t, b.CommitHeld(ctxBG, "s", base, "first", nil))
		later := base.Add(3 * time.Hour)
		mustNoErr(t, b.CommitHeld(ctxBG, "s", later, "second", nil))
		got, ok, err := b.Stage("s")
		mustNoErr(t, err)
		if !ok || got.Reason != "second" || !got.Since.Equal(later) {
			t.Fatalf("Stage = %+v ok=%v, want reason second since %v", got, ok, later)
		}
		rows, err := b.Stages()
		mustNoErr(t, err)
		if len(rows) != 1 {
			t.Fatalf("Stages() = %+v, want one row", rows)
		}
	})

	t.Run("AllSettled and CopyOffsets agree with the per-session readers", func(t *testing.T) {
		w, seed := factory(t)
		b := w.Book
		placeAndPut(seed, "s1", settle.FileRow{ID: 1, Source: "claude-transcript", Mode: "append", LastSize: 500, Paths: []string{"p/1.jsonl"}},
			settle.GenRow{File: 1, Gen: 0, Method: "bytes", Reason: "first", Start: base, CopyOffset: 500, ParseOffset: 400, TailHash: 77, TailLen: 8},
			settle.GenRow{File: 1, Gen: 1, Method: "bytes", Reason: "reset", Start: base.Add(time.Minute), CopyOffset: 120})
		placeAndPut(seed, "s2", settle.FileRow{ID: 2, Source: "claude-transcript", Mode: "append", LastSize: 90, Paths: []string{"p/2.jsonl"}},
			settle.GenRow{File: 2, Gen: 0, Method: "bytes", Reason: "first", Start: base, CopyOffset: 90})
		for i, s := range []string{"s1", "s2"} {
			mustNoErr(t, b.CommitSettled(ctxBG, settle.SettledCommit{Session: s, At: base.Add(time.Duration(i) * time.Hour), Method: "bytes", Manifest: []byte(`{"n":` + string(rune('1'+i)) + `}`)}))
		}
		all, err := b.AllSettled()
		mustNoErr(t, err)
		if len(all) != 2 {
			t.Fatalf("AllSettled = %+v", all)
		}
		for s, row := range all {
			one, ok, err := b.SettledOf(s)
			mustNoErr(t, err)
			if !ok || !reflect.DeepEqual(one, row) {
				t.Fatalf("AllSettled[%s] = %+v, SettledOf = %+v ok=%v", s, row, one, ok)
			}
		}
		offs, err := b.CopyOffsets()
		mustNoErr(t, err)
		for _, k := range []settle.FileGen{{File: 1, Gen: 0}, {File: 1, Gen: 1}, {File: 2, Gen: 0}} {
			g, err := b.Generation(k.File, k.Gen)
			mustNoErr(t, err)
			if offs[k] != g.CopyOffset {
				t.Fatalf("CopyOffsets[%v] = %d, Generation.CopyOffset = %d", k, offs[k], g.CopyOffset)
			}
		}
		g, err := b.Generation(1, 0)
		mustNoErr(t, err)
		want := settle.GenRow{File: 1, Gen: 0, Method: "bytes", Reason: "first", CopyOffset: 500, ParseOffset: 400, TailHash: 77, TailLen: 8}
		g.Start = time.Time{}
		if g != want {
			t.Fatalf("Generation(1,0) = %+v, want %+v", g, want)
		}
	})

	t.Run("manifest bytes round trip unchanged", func(t *testing.T) {
		w, _ := factory(t)
		b := w.Book
		manifest := []byte(`{"files":[{"id":7,"path":"a b/é.jsonl","size":123456789012,"hash":"ff"}],"note":"x\ny"}`)
		mustNoErr(t, b.CommitSettled(ctxBG, settle.SettledCommit{Session: "m", At: base, Method: "bytes", Manifest: manifest}))
		sr, ok, err := b.SettledOf("m")
		mustNoErr(t, err)
		if !ok || string(sr.Manifest) != string(manifest) {
			t.Fatalf("manifest = %q ok=%v, want %q", sr.Manifest, ok, manifest)
		}
		all, err := b.AllSettled()
		mustNoErr(t, err)
		if string(all["m"].Manifest) != string(manifest) {
			t.Fatalf("AllSettled manifest = %q", all["m"].Manifest)
		}
	})

	t.Run("Generation is ErrNotFound without a row for the file and generation", func(t *testing.T) {
		w, seed := factory(t)
		b := w.Book
		if _, err := b.Generation(404, 0); !errors.Is(err, settle.ErrNotFound) {
			t.Fatalf("Generation of an absent file: err = %v, want ErrNotFound", err)
		}
		seed.PlaceFile("s", settle.FileRow{ID: 5, Source: "claude-transcript", Mode: "append", Paths: []string{"p/5.jsonl"}})
		if _, err := b.Generation(5, 0); !errors.Is(err, settle.ErrNotFound) {
			t.Fatalf("Generation of a placed file without the generation: err = %v, want ErrNotFound", err)
		}
		seed.PutGeneration(settle.GenRow{File: 5, Gen: 0, Method: "bytes", Reason: "first", Start: base})
		if _, err := b.Generation(5, 0); err != nil {
			t.Fatalf("Generation after it was put: %v", err)
		}
		if _, err := b.Generation(5, 1); !errors.Is(err, settle.ErrNotFound) {
			t.Fatalf("Generation 1 never put: err = %v, want ErrNotFound", err)
		}
		if _, ok, err := b.Stage("absent-session"); err != nil || ok {
			t.Fatalf("Stage of an absent session: ok=%v err=%v, want false and nil", ok, err)
		}
	})

	t.Run("extracting, removal pending and torn facts round trip", func(t *testing.T) {
		w, _ := factory(t)
		b := w.Book
		at := base.Add(time.Minute)
		plan := []byte(`{"plan":"p"}`)
		mustNoErr(t, b.CommitExtracting(ctxBG, "x", at, plan))
		requireStage(t, b, "x", "extracting", "", string(plan), at)
		pending := []byte(`{"pending":["a"]}`)
		mustNoErr(t, b.CommitRemovalPending(ctxBG, "y", at, pending, settle.Journal))
		requireStage(t, b, "y", "removal_pending", "", string(pending), at)
		mustNoErr(t, b.CommitRemovalPending(ctxBG, "z", at, pending, settle.Full))
		requireStage(t, b, "z", "removal_pending", "", string(pending), at)

		if _, ok, err := b.TornTailOf(1, 0); err != nil || ok {
			t.Fatalf("TornTailOf before any fact: ok=%v err=%v", ok, err)
		}
		tat := base.Add(time.Hour)
		mustNoErr(t, b.CommitTornFact(ctxBG, 1, 0, 100, 160, tat))
		tr, ok, err := b.TornTailOf(1, 0)
		mustNoErr(t, err)
		if !ok || tr.File != 1 || tr.Gen != 0 || tr.Off != 100 || tr.Len != 60 || !tr.At.Equal(tat) {
			t.Fatalf("TornTailOf = %+v ok=%v", tr, ok)
		}
		mustNoErr(t, b.CommitTornReset(ctxBG, 1, 0, tat.Add(time.Minute)))
		if _, ok, err := b.TornTailOf(1, 0); err != nil || ok {
			t.Fatalf("TornTailOf after reset: ok=%v err=%v", ok, err)
		}

		// ArchivedTo is the contiguous archived prefix of the ranges CommitSettled wrote.
		if n, err := b.ArchivedTo(9, 0); err != nil || n != 0 {
			t.Fatalf("ArchivedTo with no ranges = %d, %v", n, err)
		}
		mustNoErr(t, b.CommitSettled(ctxBG, settle.SettledCommit{Session: "r", At: base, Method: "bytes", Manifest: []byte(`{}`), Ranges: []settle.RangeRec{
			{File: 9, Gen: 0, From: 0, To: 100, Seg: "a"},
			{File: 9, Gen: 0, From: 100, To: 250, Seg: "b"},
			{File: 9, Gen: 0, From: 300, To: 400, Seg: "c"},
			{File: 9, Gen: 1, From: 0, To: 40, Seg: "d"},
		}}))
		if n, err := b.ArchivedTo(9, 0); err != nil || n != 250 {
			t.Fatalf("ArchivedTo(9,0) = %d, %v; want 250", n, err)
		}
		if n, err := b.ArchivedTo(9, 1); err != nil || n != 40 {
			t.Fatalf("ArchivedTo(9,1) = %d, %v; want 40", n, err)
		}
	})
}

// RunFileDirectoryContract runs the FileDirectory cases against the World the
// factory builds.
func RunFileDirectoryContract(t *testing.T, factory Factory) {
	t.Run("FilesOf returns the placed files with their fields", func(t *testing.T) {
		w, seed := factory(t)
		placeAndPut(seed, "s", settle.FileRow{ID: 2, Source: "claude-transcript", Mode: "append", LastSize: 300, Paths: []string{"proj/b.jsonl"}},
			settle.GenRow{File: 2, Gen: 0, Method: "bytes", Reason: "first", Start: base},
			settle.GenRow{File: 2, Gen: 1, Method: "bytes", Reason: "reset", Start: base.Add(time.Minute)})
		placeAndPut(seed, "s", settle.FileRow{ID: 1, Source: "claude-transcript", Mode: "append", LastSize: 42, Paths: []string{"proj/a.jsonl"}},
			settle.GenRow{File: 1, Gen: 0, Method: "bytes", Reason: "first", Start: base})
		placeAndPut(seed, "other", settle.FileRow{ID: 3, Source: "claude-transcript", Mode: "append", LastSize: 1, Paths: []string{"proj/c.jsonl"}},
			settle.GenRow{File: 3, Gen: 0, Method: "bytes", Reason: "first", Start: base})

		got, err := w.Files.FilesOf("s")
		mustNoErr(t, err)
		want := []settle.FileRow{
			{ID: 1, Source: "claude-transcript", Mode: "append", CurGen: 0, LastSize: 42, State: "ok", Paths: []string{"proj/a.jsonl"}},
			{ID: 2, Source: "claude-transcript", Mode: "append", CurGen: 1, LastSize: 300, State: "ok", Paths: []string{"proj/b.jsonl"}},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("FilesOf(s) = %+v\nwant %+v", got, want)
		}
	})

	t.Run("SessionsOfFile returns every session of a file", func(t *testing.T) {
		w, seed := factory(t)
		f := settle.FileRow{ID: 4, Source: "claude-transcript", Mode: "append", LastSize: 10, Paths: []string{"proj/d.jsonl"}}
		seed.PlaceFile("sess-b", f)
		seed.PlaceFile("sess-a", f)
		got, err := w.Files.SessionsOfFile(4)
		mustNoErr(t, err)
		if !reflect.DeepEqual(got, []string{"sess-a", "sess-b"}) {
			t.Fatalf("SessionsOfFile(4) = %v", got)
		}
		ofSess, err := w.Files.FilesOf("sess-a")
		mustNoErr(t, err)
		if len(ofSess) != 1 || ofSess[0].ID != 4 {
			t.Fatalf("FilesOf(sess-a) = %+v", ofSess)
		}
	})

	t.Run("CommitRemoved closes the named paths of a file", func(t *testing.T) {
		w, seed := factory(t)
		seed.PlaceFile("s", settle.FileRow{ID: 6, Source: "claude-transcript", Mode: "append", LastSize: 5, Paths: []string{"proj/x.jsonl", "proj/y.jsonl"}})
		mustNoErr(t, w.Book.CommitRemoved(ctxBG, settle.RemovedCommit{
			Session: "s", At: base, Plan: []byte(`{}`),
			PathCloses: []settle.PathClose{{File: 6, Path: "proj/x.jsonl"}},
		}))
		got, err := w.Files.FilesOf("s")
		mustNoErr(t, err)
		if len(got) != 1 || !reflect.DeepEqual(got[0].Paths, []string{"proj/y.jsonl"}) {
			t.Fatalf("FilesOf after a path close = %+v", got)
		}
	})

	t.Run("AllFiles returns every file in id order with its current paths", func(t *testing.T) {
		w, seed := factory(t)
		placeAndPut(seed, "s", settle.FileRow{ID: 2, Source: "claude-transcript", Mode: "append", LastSize: 300, Paths: []string{"proj/b.jsonl"}},
			settle.GenRow{File: 2, Gen: 0, Method: "bytes", Reason: "first", Start: base},
			settle.GenRow{File: 2, Gen: 1, Method: "bytes", Reason: "reset", Start: base.Add(time.Minute)})
		placeAndPut(seed, "other", settle.FileRow{ID: 1, Source: "claude-transcript", Mode: "append", LastSize: 42, Paths: []string{"proj/a.jsonl"}},
			settle.GenRow{File: 1, Gen: 0, Method: "bytes", Reason: "first", Start: base})

		got, err := w.Files.AllFiles()
		mustNoErr(t, err)
		want := []settle.FileRow{
			{ID: 1, Source: "claude-transcript", Mode: "append", CurGen: 0, LastSize: 42, State: "ok", Paths: []string{"proj/a.jsonl"}},
			{ID: 2, Source: "claude-transcript", Mode: "append", CurGen: 1, LastSize: 300, State: "ok", Paths: []string{"proj/b.jsonl"}},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("AllFiles = %+v\nwant %+v", got, want)
		}
	})

	t.Run("AllFiles drops a closed path and is empty on an empty world", func(t *testing.T) {
		w, seed := factory(t)
		files, err := w.Files.AllFiles()
		if err != nil || len(files) != 0 {
			t.Fatalf("AllFiles of an empty world = %+v, %v", files, err)
		}
		seed.PlaceFile("s", settle.FileRow{ID: 6, Source: "claude-transcript", Mode: "append", LastSize: 5, Paths: []string{"proj/x.jsonl", "proj/y.jsonl"}})
		mustNoErr(t, w.Book.CommitRemoved(ctxBG, settle.RemovedCommit{
			Session: "s", At: base, Plan: []byte(`{}`),
			PathCloses: []settle.PathClose{{File: 6, Path: "proj/x.jsonl"}},
		}))
		got, err := w.Files.AllFiles()
		mustNoErr(t, err)
		if len(got) != 1 || !reflect.DeepEqual(got[0].Paths, []string{"proj/y.jsonl"}) {
			t.Fatalf("AllFiles after a path close = %+v", got)
		}
	})

	t.Run("an unknown id or session returns an empty list, not an error", func(t *testing.T) {
		w, _ := factory(t)
		files, err := w.Files.FilesOf("no-such-session")
		if err != nil || len(files) != 0 {
			t.Fatalf("FilesOf unknown = %+v, %v", files, err)
		}
		sessions, err := w.Files.SessionsOfFile(999)
		if err != nil || len(sessions) != 0 {
			t.Fatalf("SessionsOfFile unknown = %v, %v", sessions, err)
		}
	})
}
