package corpus

import (
	"path/filepath"
	"sort"
	"time"

	ct "github.com/phillipgreenii/claude-transcript"

	"github.com/phillipgreenii/pa-monitor/internal/core/session"
	"github.com/phillipgreenii/pa-monitor/internal/core/transcript"
)

// subKey identifies the subagent files of one main session.
type subKey struct{ project, session string }

// fileIndex groups the held files once per Scan so that resolving a session
// touches only that session's own project and session files, not the whole
// held-file map (which made the per-session loop O(sessions x held files)).
// It is a snapshot: rebuild it when the held-file map changes.
type fileIndex struct {
	transcriptsByProject map[string][]*fileState
	transcriptsBySession map[string][]*fileState
	subagentsByKey       map[subKey][]*fileState
}

func newFileIndex(files map[string]*fileState) *fileIndex {
	ix := &fileIndex{
		transcriptsByProject: map[string][]*fileState{},
		transcriptsBySession: map[string][]*fileState{},
		subagentsByKey:       map[subKey][]*fileState{},
	}
	for _, fs := range files {
		switch fs.kind {
		case kindTranscript:
			ix.transcriptsByProject[fs.project] = append(ix.transcriptsByProject[fs.project], fs)
			ix.transcriptsBySession[fs.session] = append(ix.transcriptsBySession[fs.session], fs)
		case kindSubagent:
			k := subKey{fs.project, fs.session}
			ix.subagentsByKey[k] = append(ix.subagentsByKey[k], fs)
		}
	}
	// Sort each candidate list once (newest first, ref breaks ties) so a session
	// resolves without copying or sorting its project's files.
	for _, l := range ix.transcriptsByProject {
		sortNewestFirst(l)
	}
	for _, l := range ix.transcriptsBySession {
		sortNewestFirst(l)
	}
	return ix
}

func sortNewestFirst(l []*fileState) {
	sort.Slice(l, func(i, j int) bool {
		if !l[i].last.Equal(l[j].last) {
			return l[i].last.After(l[j].last)
		}
		return l[i].ref < l[j].ref
	})
}

// resolve picks the transcript file of s: the one whose custom title is the
// session's name, else the file named for the session id, else the newest in
// its project; nil when the recorder holds none.
func (ix *fileIndex) resolve(s *session.Session) *fileState {
	slug := filepath.Base(filepath.Dir(s.TranscriptPath("")))
	src := ix.transcriptsByProject[slug]
	if len(src) == 0 {
		src = ix.transcriptsBySession[s.SessionID]
	}
	if len(src) == 0 {
		return nil
	}
	cands := src // already sorted newest first; read-only here
	if s.Name != "" {
		for _, fs := range cands {
			if fs.title == s.Name {
				return fs
			}
		}
	}
	for _, fs := range cands {
		if fs.session == s.SessionID {
			return fs
		}
	}
	return cands[0]
}

// subagents returns the latest terminal api error among the subagent files of
// main's session (tagged FromSubagent) and the newest record time over them,
// and marks those files as wanted.
func (ix *fileIndex) subagents(main *fileState, keep map[string]bool) (*transcript.ErrorRecord, time.Time) {
	var best *transcript.ErrorRecord
	var maxLast time.Time
	for _, fs := range ix.subagentsByKey[subKey{main.project, main.session}] {
		keep[fs.ref] = true
		maxLast = laterOf(maxLast, fs.last)
		e := fs.snap.LastError
		if e == nil || e.Kind == "" || !e.IsTerminal {
			continue
		}
		if best == nil || e.At.After(best.At) {
			cp := *e
			best = &cp
		}
	}
	if best == nil {
		return nil, maxLast
	}
	best.IsContextLimit = ct.IsContextLimit(best.Kind, best.Text)
	best.FromSubagent = true
	return best, maxLast
}
