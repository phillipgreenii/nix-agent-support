package store

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
)

// JournalCheckpointName is the file in the state directory that records where
// the journal's intact prefix ends, so Open decodes only the records past it
// instead of the whole journal. It is a cache: a missing, unreadable or
// disagreeing checkpoint makes Open read the whole journal, as it always did.
const JournalCheckpointName = "journal.checkpoint"

// journalCheckpoint describes an intact journal prefix: Offset bytes holding
// records up to sequence LastSeq and file id MaxFile.
type journalCheckpoint struct {
	Version int   `json:"v"`
	LastSeq int64 `json:"lastSeq"`
	MaxFile int64 `json:"maxFile"`
	Offset  int64 `json:"offset"`
}

// journalTailOpens counts Opens that decoded only the tail past a checkpoint
// (a test reads it).
var journalTailOpens atomic.Int64

// lastLineWindow bounds how far back lastRecordIs looks for the start of the
// checkpoint's last record.
const lastLineWindow = 4 << 20

// readJournalFast tries the checkpoint: it decodes only the journal bytes past
// the checkpoint's offset. ok is false when there is no usable checkpoint (it is
// missing, malformed, past the journal's end, or its last record is not the one
// it names); the caller then reads the whole journal. On success recs is the
// tail, good is the intact length of the whole journal and torn the dropped
// bytes after it.
func readJournalFast(dir, jpath string) (recs []Rec, good, torn int64, cp journalCheckpoint, ok bool) {
	b, err := os.ReadFile(filepath.Join(dir, JournalCheckpointName))
	if err != nil || json.Unmarshal(b, &cp) != nil || cp.Version != 1 || cp.Offset <= 0 || cp.LastSeq <= 0 {
		return nil, 0, 0, cp, false
	}
	f, err := os.Open(jpath)
	if err != nil {
		return nil, 0, 0, cp, false
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil || st.Size() < cp.Offset || !lastRecordIs(f, cp) {
		return nil, 0, 0, cp, false
	}
	tail, err := io.ReadAll(io.NewSectionReader(f, cp.Offset, st.Size()-cp.Offset))
	if err != nil {
		return nil, 0, 0, cp, false
	}
	recs, g, t := decodeJournal(tail)
	journalTailOpens.Add(1)
	return recs, cp.Offset + g, t, cp, true
}

// lastRecordIs reports whether the journal bytes before cp.Offset end in a
// complete line whose record has sequence cp.LastSeq.
func lastRecordIs(f *os.File, cp journalCheckpoint) bool {
	start := max(cp.Offset-lastLineWindow, 0)
	buf := make([]byte, cp.Offset-start)
	if _, err := f.ReadAt(buf, start); err != nil {
		return false
	}
	if len(buf) == 0 || buf[len(buf)-1] != '\n' {
		return false
	}
	buf = buf[:len(buf)-1]
	if i := bytes.LastIndexByte(buf, '\n'); i >= 0 {
		buf = buf[i+1:]
	} else if start > 0 {
		return false // the last line is longer than the window
	}
	var r Rec
	return json.Unmarshal(buf, &r) == nil && r.T != "" && r.Seq == cp.LastSeq
}

// writeJournalCheckpoint records the intact journal prefix. It is best effort:
// a failure only means the next Open reads the whole journal.
func writeJournalCheckpoint(dir string, cp journalCheckpoint) {
	cp.Version = 1
	b, err := json.Marshal(cp)
	if err != nil {
		return
	}
	tmp := filepath.Join(dir, JournalCheckpointName+".tmp")
	if os.WriteFile(tmp, b, 0o600) != nil {
		return
	}
	if os.Rename(tmp, filepath.Join(dir, JournalCheckpointName)) != nil {
		_ = os.Remove(tmp)
	}
}

// checkpointNow writes the checkpoint for the journal as it stands, when every
// record in it is applied to the index (so a later Open can trust the prefix).
func (s *Store) checkpointNow() {
	if s.replayOnly || s.jf == nil || s.nextSeq <= 1 || s.lastSeq != s.nextSeq-1 {
		return
	}
	st, err := s.jf.Stat()
	if err != nil {
		return
	}
	writeJournalCheckpoint(s.dir, journalCheckpoint{LastSeq: s.lastSeq, MaxFile: s.nextFile - 1, Offset: st.Size()})
}
