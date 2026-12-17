package store

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// readJournal parses the journal at path. It returns the intact records, the
// byte length of the intact prefix, and the size of the torn tail (a final
// line without its newline, or a line that is not valid JSON, and everything
// after it).
func readJournal(path string) (recs []Rec, goodLen int64, tornBytes int64, err error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, 0, nil
	}
	if err != nil {
		return nil, 0, 0, err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return nil, 0, 0, err
	}
	// Stream the file instead of reading it whole: the journal can be gigabytes.
	recs, goodLen = decodeStream(bufio.NewReaderSize(f, 1<<20))
	return recs, goodLen, st.Size() - goodLen, nil
}

// decodeStream parses journal lines from r the way decodeJournal does and
// returns the intact records and the byte length of the intact prefix.
func decodeStream(r *bufio.Reader) (recs []Rec, good int64) {
	journalDecodes.Add(1)
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			// A final line without its newline is torn.
			return recs, good
		}
		var rec Rec
		if json.Unmarshal(line[:len(line)-1], &rec) != nil || rec.T == "" {
			return recs, good
		}
		recs = append(recs, rec)
		good += int64(len(line))
	}
}

// journalDecodes counts decodeJournal calls (a test reads it).
var journalDecodes atomic.Int64

// decodeJournal parses journal bytes the way readJournal describes.
func decodeJournal(data []byte) (recs []Rec, goodLen int64, tornBytes int64) {
	journalDecodes.Add(1)
	var off int64
	for off < int64(len(data)) {
		nl := bytes.IndexByte(data[off:], '\n')
		if nl < 0 {
			break
		}
		var r Rec
		if json.Unmarshal(data[off:off+int64(nl)], &r) != nil || r.T == "" {
			break
		}
		recs = append(recs, r)
		off += int64(nl) + 1
	}
	return recs, off, int64(len(data)) - off
}

// TornJournalDelta describes the torn tail of a journal: the last intact
// sequence number and the number of bytes after it. A torn record was fsynced
// partially, so its database commit never happened (the journal is written and
// fsynced first); the delta is what recovery drops.
type TornJournalDelta struct {
	LastGoodSeq int64
	TornBytes   int64
}

// JournalDelta reads the journal at path without repairing it.
func JournalDelta(path string) (TornJournalDelta, error) {
	recs, _, torn, err := readJournal(path)
	if err != nil {
		return TornJournalDelta{}, err
	}
	var last int64
	if len(recs) > 0 {
		last = recs[len(recs)-1].Seq
	}
	return TornJournalDelta{LastGoodSeq: last, TornBytes: torn}, nil
}

// JournalFreeze is a consistent view of the journal and the index, both taken
// at one instant: no commit was in flight between reading the two. It holds
// the journal's bytes in memory and decodes them once, for both the delta and
// the replay.
type JournalFreeze struct {
	// LastSeq is the last sequence the index had applied.
	LastSeq int64
	// Live is the index's Dump.
	Live string

	data []byte
	once sync.Once
	dec  decodedJournal
}

// decodedJournal is a journal parsed once.
type decodedJournal struct {
	recs []Rec
	good int64
	torn int64
}

func (j *JournalFreeze) decoded() *decodedJournal {
	j.once.Do(func() { j.dec.recs, j.dec.good, j.dec.torn = decodeJournal(j.data) })
	return &j.dec
}

// FreezeJournal reads the journal and the index's last sequence and Dump while
// holding the write lock. A commit writes the journal first and the index
// second, both under that lock, so reading either without it can see the
// journal ahead of the index (a false journal_differs_from_index on a live
// daemon). The bytes are then checked and replayed outside the lock.
func (s *Store) FreezeJournal() (*JournalFreeze, error) {
	j := &JournalFreeze{}
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := os.ReadFile(filepath.Join(s.dir, JournalName))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	j.data = data
	j.LastSeq = s.lastSeq
	if j.Live, err = s.Dump(); err != nil {
		return nil, err
	}
	return j, nil
}

// Delta describes the frozen journal's torn tail, like JournalDelta.
func (j *JournalFreeze) Delta() TornJournalDelta {
	d := j.decoded()
	var last int64
	if len(d.recs) > 0 {
		last = d.recs[len(d.recs)-1].Seq
	}
	return TornJournalDelta{LastGoodSeq: last, TornBytes: d.torn}
}

// Replay replays the frozen journal into a scratch state directory and returns
// its Dump, like ReplayDump, without reading or decoding the journal again.
func (j *JournalFreeze) Replay() (string, error) { return j.ReplayCtx(context.Background()) }

// ReplayCtx is Replay with the scratch store opened and closed under ctx.
func (j *JournalFreeze) ReplayCtx(ctx context.Context) (string, error) {
	return replayDump(ctx, j.data, j.decoded())
}

// UndoFixAt is when the store began cutting a journal back after the index
// refused a commit (undoJournaled): unix nanoseconds of 2026-11-11 18:52:23
// -05:00. Before it, a refused apply (a locked database) left its records in
// the journal for good, so an older journal can name files the index never had.
const UndoFixAt int64 = 1794441143 * 1_000_000_000

// ReplayWithoutOrphans replays the frozen journal with the records of orphan
// files left out and returns that Dump and the orphan ids. An orphan is a file
// id whose file record the journal holds, dated before UndoFixAt, and the index
// lacks: the leftover of a commit the index refused before the journal was cut
// back. With no orphan it returns "" and no ids. Records of other files are
// replayed unchanged, so a lost index write that is not an orphan still shows
// as a difference.
func (j *JournalFreeze) ReplayWithoutOrphans(ctx context.Context) (replay string, orphans []int64, err error) {
	live := liveFileIDs(j.Live)
	recs := j.decoded().recs
	skip := map[int64]bool{}
	for _, r := range recs {
		if r.T == TFile && r.At < UndoFixAt && !live[r.File] && !skip[r.File] {
			skip[r.File] = true
			orphans = append(orphans, r.File)
		}
	}
	if len(orphans) == 0 {
		return "", nil, nil
	}
	var buf []byte
	kept := make([]Rec, 0, len(recs))
	for _, r := range recs {
		if r.File != 0 && skip[r.File] {
			continue
		}
		b, merr := json.Marshal(r)
		if merr != nil {
			return "", nil, merr
		}
		buf = append(append(buf, b...), '\n')
		kept = append(kept, r)
	}
	replay, err = replayDump(ctx, buf, &decodedJournal{recs: kept, good: int64(len(buf))})
	return replay, orphans, err
}

// liveFileIDs reads the file ids out of a Dump's [files] section.
func liveFileIDs(dump string) map[int64]bool {
	ids := map[int64]bool{}
	in := false
	for _, l := range strings.Split(dump, "\n") {
		if strings.HasPrefix(l, "[") && strings.HasSuffix(l, "]") {
			in = l == "[files]"
			continue
		}
		if !in {
			continue
		}
		if i := strings.IndexByte(l, '|'); i > 0 {
			if id, err := strconv.ParseInt(l[:i], 10, 64); err == nil {
				ids[id] = true
			}
		}
	}
	return ids
}
