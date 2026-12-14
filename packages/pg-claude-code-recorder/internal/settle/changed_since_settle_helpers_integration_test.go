//go:build integration

package settle

// Helpers used only by the integration-tagged slow tests; kept here so the
// default (untagged) build does not compile them as unused.

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
)

// oldChangedSinceSettle is the previous implementation, kept as the oracle: it
// reads every generation row of the whole store through AllGenerations.
func oldChangedSinceSettle(st *store.Store, c *conv) bool {
	sr, ok, err := st.SettledOf(c.session)
	if err != nil || !ok {
		return false
	}
	var m store.Manifest
	if json.Unmarshal(sr.Manifest, &m) != nil {
		return true
	}
	byID := map[int64]store.ManifestFile{}
	for _, f := range m.Files {
		byID[f.File] = f
	}
	gens, err := st.AllGenerations()
	if err != nil {
		return false
	}
	cur := map[[2]int64]int64{}
	for _, g := range gens {
		cur[[2]int64{g.File, int64(g.Gen)}] = g.CopyOffset
	}
	for _, f := range c.files {
		mf, ok := byID[f.ID]
		if !ok {
			return true
		}
		if f.Mode == "snapshot" {
			if f.CurGen != mf.Gen || f.LastSize != mf.Size {
				return true
			}
			continue
		}
		if f.CurGen != mf.Gen || cur[[2]int64{f.ID, int64(f.CurGen)}] != mf.Size {
			return true
		}
	}
	return false
}

func (e *csEnv) settle(session string, files ...store.ManifestFile) {
	e.t.Helper()
	m, _ := json.Marshal(store.Manifest{Session: session, Method: "bytes", Files: files})
	e.settleRaw(session, m)
}

func (e *csEnv) settleRaw(session string, manifest []byte) {
	e.t.Helper()
	val, _ := json.Marshal(store.SettleRec{Manifest: manifest})
	if err := e.st.Commit(&store.Rec{T: store.TSettle, At: 20, Session: session, Method: "bytes", Val: string(val)}); err != nil {
		e.t.Fatal(err)
	}
}

func mf(f store.File, gen int, size int64) store.ManifestFile {
	return store.ManifestFile{File: f.ID, Mode: f.Mode, Gen: gen, Size: size}
}

func dropTable(t *testing.T, st *store.Store, table string) {
	t.Helper()
	raw, err := sql.Open("sqlite", filepath.Join(st.Dir(), store.DBName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	if _, err := raw.ExecContext(context.Background(), `DROP TABLE `+table); err != nil {
		t.Fatal(err)
	}
}
