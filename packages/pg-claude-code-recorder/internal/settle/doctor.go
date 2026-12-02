package settle

// Doctor compares every copy with its Claude file by full hash, checks the
// journal against the index and the settled archives against their manifests.
// A full-hash mismatch starts a new generation from byte 0 (a reset entry
// follows) and keeps the old one. Its result is written to doctor.json in the
// state directory, which the daemon exports as doctor_last_run_timestamp and
// doctor_mismatch_files.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/fsx"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/obs"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/scope"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
)

// DoctorFile is the name of the result file in the state directory.
const DoctorFile = "doctor.json"

// Mismatch kinds.
const (
	MismatchCopy     = "copy_differs_from_original"
	MismatchSnapshot = "snapshot_differs_from_original"
	MismatchJournal  = "journal_differs_from_index"
	MismatchManifest = "archive_differs_from_manifest"
)

// Non-critical kinds. They are reported in DoctorResult.Notices, never in
// Mismatches: they do not count in mismatch_files, do not raise the doctor
// mismatch alert and do not make the CLI exit with the mismatch status.
// They describe a settled snapshot file whose stored bytes are missing.
const (
	// NoticeRestored: the source file still existed and hashed to the
	// manifest value, so doctor stored its bytes again.
	NoticeRestored = "copy_restored_from_source"
	// NoticeOutOfScope: the current ingest allowlist rejects the file. The
	// stored copy was removed on purpose (a store cleanup), so doctor never
	// stores it again.
	NoticeOutOfScope = "out_of_scope_after_cleanup"
	// NoticeUnrecoverable: the stored bytes are missing and the source is gone
	// or no longer hashes to the manifest value, so nothing can restore them.
	NoticeUnrecoverable = "copy_unrecoverable"
	// NoticeJournalOrphans: the journal holds records the index never applied,
	// all of files older than the journal cut-back fix; nothing is lost.
	NoticeJournalOrphans = "journal_unapplied_records"
)

// IsNotice reports whether kind is a non-critical kind.
func IsNotice(kind string) bool {
	return kind == NoticeRestored || kind == NoticeOutOfScope || kind == NoticeUnrecoverable || kind == NoticeJournalOrphans
}

// DoctorMismatch is one thing doctor found wrong.
type DoctorMismatch struct {
	Kind    string `json:"kind"`
	File    int64  `json:"file,omitempty"`
	Session string `json:"session,omitempty"`
	Path    string `json:"path,omitempty"`
	Detail  string `json:"detail"`
	// Repaired is true when doctor started a new generation for the file.
	Repaired bool `json:"repaired,omitempty"`
}

// DoctorResult is the result file's content and the doctor answer.
type DoctorResult struct {
	AtNS          int64            `json:"at_ns"`
	FilesChecked  int              `json:"files_checked"`
	ArchivesCheck int              `json:"archives_checked"`
	MismatchFiles int              `json:"mismatch_files"`
	Mismatches    []DoctorMismatch `json:"mismatches"`
	// Notices are the non-critical findings (see the Notice kinds).
	Notices []DoctorMismatch `json:"notices"`
}

// splitNotices moves the non-critical findings out of ms: it returns the
// critical ones and the notices.
func splitNotices(ms []DoctorMismatch) (crit, notices []DoctorMismatch) {
	crit, notices = []DoctorMismatch{}, []DoctorMismatch{}
	for _, m := range ms {
		if IsNotice(m.Kind) {
			notices = append(notices, m)
		} else {
			crit = append(crit, m)
		}
	}
	return crit, notices
}

// doctorFull is the old synchronous comparison (doctor.bytes_per_slice = 0): it
// holds the copier lock across every file's full hash.
func (d *Doctor) doctorFull(ctx context.Context) (DoctorResult, error) {
	now := d.clock.Now()
	res := DoctorResult{AtNS: now.UnixNano(), Mismatches: []DoctorMismatch{}, Notices: []DoctorMismatch{}}
	bad := map[int64]bool{}
	add := func(m DoctorMismatch) {
		res.Mismatches = append(res.Mismatches, m)
		if m.File != 0 {
			bad[m.File] = true
		} else {
			bad[-int64(len(res.Mismatches))] = true
		}
	}
	files, err := d.st.AllFiles()
	if err != nil {
		return res, err
	}
	err = d.copier.WithLock(func() error {
		for _, f := range files {
			orig := d.copier.ReadOriginalPath(f)
			if orig == "" {
				continue
			}
			switch f.Mode {
			case "append":
				if f.CurGen == 0 {
					continue
				}
				g, err := d.st.Generation(f.ID, f.CurGen)
				if err != nil {
					return err
				}
				res.FilesChecked++
				ok, detail, err := d.prefixMatches(f, g, orig)
				if err != nil {
					return err
				}
				if ok {
					continue
				}
				m := DoctorMismatch{Kind: MismatchCopy, File: f.ID, Path: orig, Detail: detail}
				if err := d.copier.NewGenerationLocked(f, orig, "full_hash_mismatch"); err != nil {
					m.Detail += "; new generation failed: " + err.Error()
				} else {
					m.Repaired = true
				}
				add(m)
			case "snapshot":
				sn, err := d.st.LatestSnapshot(f.ID)
				if err != nil {
					continue
				}
				res.FilesChecked++
				h, size, err := hashFile(orig)
				if err != nil {
					continue
				}
				if (h != sn.Hash || size != sn.Size) && !d.lastSeen(ctx, f).Before(d.mtimeOf(orig)) {
					add(DoctorMismatch{Kind: MismatchSnapshot, File: f.ID, Path: orig, Detail: fmt.Sprintf("stored %d bytes, original %d", sn.Size, size)})
				}
			}
		}
		return nil
	})
	if err != nil {
		return res, err
	}
	d.doctorJournal(ctx, add)
	if err := d.doctorArchives(ctx, &res, add); err != nil {
		return res, err
	}
	res.Mismatches, res.Notices = splitNotices(res.Mismatches)
	res.MismatchFiles = countBad(res.Mismatches)
	sort.SliceStable(res.Mismatches, func(i, j int) bool { return res.Mismatches[i].File < res.Mismatches[j].File })
	if err := d.writeDoctor(res); err != nil {
		return res, err
	}
	d.obs.Reg.Set(obs.MDoctorLastRun, nil, float64(now.UnixNano())/1e9)
	d.obs.Reg.Set(obs.MDoctorMismatchFiles, nil, float64(res.MismatchFiles))
	d.onFullRun()
	d.obs.Event(obs.EvDoctorDone, "files", fmt.Sprint(res.FilesChecked), "mismatch_files", fmt.Sprint(res.MismatchFiles))
	return res, nil
}

func (d *Doctor) mtimeOf(p string) time.Time {
	t, err := d.mtime(p)
	if err != nil {
		return time.Time{}
	}
	return t
}

// prefixMatches compares the copy's committed bytes with the same-length prefix
// of the original (the original may be longer while the copier is behind).
func (d *Doctor) prefixMatches(f store.File, g store.Generation, orig string) (bool, string, error) {
	if g.CopyOffset == 0 {
		return true, "", nil
	}
	of, err := os.Open(orig)
	if err != nil {
		return true, "", nil
	}
	defer func() { _ = of.Close() }()
	fi, err := of.Stat()
	if err != nil {
		return true, "", nil
	}
	if fi.Size() < g.CopyOffset {
		return false, fmt.Sprintf("the original has %d bytes, the copy %d", fi.Size(), g.CopyOffset), nil
	}
	ptr, err := d.st.OpenPointer(f.ID, g.Gen)
	if err != nil {
		return false, "", err
	}
	defer func() { _ = ptr.Close() }()
	ch, err := hashReader(ptr, g.CopyOffset)
	if err != nil {
		return false, "", err
	}
	oh, err := hashReader(of, g.CopyOffset)
	if err != nil {
		return true, "", nil
	}
	if ch != oh {
		return false, fmt.Sprintf("the first %d bytes differ", g.CopyOffset), nil
	}
	return true, "", nil
}

// doctorJournal checks the journal against the index: the index never applied a
// record beyond the journal's last intact sequence, and a replay of the journal
// equals the index's observations.
func (d *Doctor) doctorJournal(ctx context.Context, add func(DoctorMismatch)) {
	// A frozen view: reading the journal and the index at different instants
	// races a commit in flight (journal first, index second).
	fz, err := d.st.FreezeJournal()
	if err != nil {
		add(DoctorMismatch{Kind: MismatchJournal, Detail: "reading the journal: " + err.Error()})
		return
	}
	delta := fz.Delta()
	if fz.LastSeq > delta.LastGoodSeq {
		add(DoctorMismatch{Kind: MismatchJournal, Detail: fmt.Sprintf("the index applied sequence %d, the journal's last intact sequence is %d", fz.LastSeq, delta.LastGoodSeq)})
		return
	}
	replay, rerr := fz.ReplayCtx(ctx)
	switch {
	case rerr != nil:
		add(DoctorMismatch{Kind: MismatchJournal, Detail: fmt.Sprintf("dump: replay=%v", rerr)})
	case replay != fz.Live:
		// A journal older than the undo fix can hold the records of commits
		// the index refused; when leaving those files out makes the replay
		// equal the index, that is all the difference is: a notice, not a
		// finding, and the journal check counts as done.
		if alt, orphans, aerr := fz.ReplayWithoutOrphans(ctx); aerr == nil && len(orphans) > 0 && alt == fz.Live {
			add(DoctorMismatch{Kind: NoticeJournalOrphans, Detail: fmt.Sprintf("the journal holds records of %d file ids the index never applied (a commit refused before the journal was cut back): %v", len(orphans), orphans)})
			return
		}
		add(DoctorMismatch{Kind: MismatchJournal, Detail: "a replay of the journal differs from the index: " + store.DumpDiff(replay, fz.Live)})
	}
}

// doctorArchives checks each settled Conversation's archive against its
// manifest: the manifest file on disk equals the committed one and every file's
// bytes, read through the archive, hash to the manifest's hash.
func (d *Doctor) doctorArchives(ctx context.Context, res *DoctorResult, add func(DoctorMismatch)) error {
	sessions, err := d.settledSessions(ctx)
	if err != nil {
		return err
	}
	for _, session := range sessions {
		checked, _ := d.doctorArchive(session, add)
		if checked {
			res.ArchivesCheck++
		}
	}
	return nil
}

// settledSessions lists the settled Conversations in session order.
func (d *Doctor) settledSessions(ctx context.Context) ([]string, error) {
	rows, err := d.st.Read().QueryContext(ctx, `SELECT session FROM settled ORDER BY session`)
	if err != nil {
		return nil, err
	}
	var sessions []string
	for rows.Next() {
		var x string
		if err := rows.Scan(&x); err != nil {
			_ = rows.Close()
			return nil, err
		}
		sessions = append(sessions, x)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	return sessions, nil
}

// doctorArchive checks one Conversation's archive; checked is false when the
// Conversation is not settled, and hashed is the bytes hashed.
func (d *Doctor) doctorArchive(session string, add func(DoctorMismatch)) (checked bool, hashed int64) {
	st, ok, err := d.st.SettledOf(session)
	if err != nil || !ok {
		return false, 0
	}
	disk, err := os.ReadFile(filepath.Join(d.st.SegDir(session), "manifest.json"))
	switch {
	case err != nil:
		add(DoctorMismatch{Kind: MismatchManifest, Session: session, Detail: "manifest.json: " + err.Error()})
	case !bytes.Equal(bytes.TrimSpace(disk), bytes.TrimSpace(st.Manifest)):
		add(DoctorMismatch{Kind: MismatchManifest, Session: session, Detail: "manifest.json differs from the committed manifest"})
	}
	var m store.Manifest
	if json.Unmarshal(st.Manifest, &m) != nil {
		add(DoctorMismatch{Kind: MismatchManifest, Session: session, Detail: "the committed manifest is not valid JSON"})
		return true, 0
	}
	for _, mf := range m.Files {
		if mf.Hash == "" {
			continue
		}
		ptr, err := d.st.OpenPointer(mf.File, mf.Gen)
		if err != nil {
			d.doctorMissingBytes(session, mf, err, add)
			continue
		}
		h, herr := hashReader(ptr, mf.StoredSize())
		_ = ptr.Close()
		hashed += mf.StoredSize()
		if herr != nil && !errors.Is(herr, io.EOF) {
			add(DoctorMismatch{Kind: MismatchManifest, File: mf.File, Session: session, Path: mf.Path, Detail: "reading the stored bytes: " + herr.Error()})
			continue
		}
		if hexHash(h) != mf.Hash {
			add(DoctorMismatch{Kind: MismatchManifest, File: mf.File, Session: session, Path: mf.Path, Detail: "the stored bytes hash to " + hexHash(h) + ", the manifest says " + mf.Hash})
		}
	}
	return true, hashed
}

// doctorMissingBytes handles a manifest file whose stored bytes cannot be
// opened. Only a snapshot file whose bytes are absent (store.ErrNotFound) has a
// repair or a non-critical state; every other failure stays a mismatch.
//
//   - the current ingest allowlist rejects the path: the copy was removed on
//     purpose by a store cleanup, so it is NOT stored again (out_of_scope_after_cleanup).
//   - the source exists and hashes to the manifest value: its bytes are stored
//     again at the manifest's version (copy_restored_from_source).
//   - the source is missing or differs: copy_unrecoverable.
func (d *Doctor) doctorMissingBytes(session string, mf store.ManifestFile, openErr error, add func(DoctorMismatch)) {
	m := DoctorMismatch{Kind: MismatchManifest, File: mf.File, Session: session, Path: mf.Path, Detail: "opening the stored bytes: " + openErr.Error()}
	if !missingBytesRepairable(errors.Is(openErr, store.ErrNotFound), mf.Mode) {
		add(m)
		return
	}
	abs := filepath.Join(d.claudeDir, filepath.FromSlash(mf.Path))
	if dec := scope.New(d.claudeDir, "").Match(abs); !dec.Ingest {
		m.Kind = NoticeOutOfScope
		m.Detail = "the ingest allowlist rejects this file (" + dec.Reason + "); its stored copy was removed on purpose and is not stored again"
		add(m)
		return
	}
	fi, err := os.Lstat(abs)
	if err != nil || !fi.Mode().IsRegular() {
		m.Kind = NoticeUnrecoverable
		m.Detail = "the stored bytes are missing and the source file is gone"
		add(m)
		return
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		m.Kind = NoticeUnrecoverable
		m.Detail = "the stored bytes are missing and the source cannot be read: " + err.Error()
		add(m)
		return
	}
	if !sourceMatchesManifest(data, mf.Size, mf.Hash) {
		m.Kind = NoticeUnrecoverable
		m.Detail = "the stored bytes are missing and the source no longer matches the manifest"
		add(m)
		return
	}
	if err := d.copier.RestoreSnapshot(mf.File, mf.Gen, data); err != nil {
		m.Detail += "; restoring from the source failed: " + err.Error()
		add(m)
		return
	}
	m.Kind = NoticeRestored
	m.Detail = "the stored bytes were missing; stored again from the source, which matches the manifest"
	m.Repaired = true
	add(m)
}

// writeDoctor writes the result file atomically.
func (d *Doctor) writeDoctor(res DoctorResult) error {
	b, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return err
	}
	final := filepath.Join(d.st.Dir(), DoctorFile)
	return fsx.WriteFileAtomic(d.st.FS(), final, b, 0o600)
}

// LoadDoctor reads the result file of dir (ok is false when none exists).
func LoadDoctor(dir string) (DoctorResult, bool) {
	var r DoctorResult
	b, err := os.ReadFile(filepath.Join(dir, DoctorFile))
	if err != nil || json.Unmarshal(b, &r) != nil {
		return r, false
	}
	return r, true
}
