package corpus

import (
	"fmt"
	"math/rand"
	"reflect"
	"sort"
	"testing"
	"time"

	ct "github.com/phillipgreenii/claude-transcript"

	"github.com/phillipgreenii/pa-monitor/internal/core/session"
	"github.com/phillipgreenii/pa-monitor/internal/core/transcript"
)

// scanResolve is the previous implementation: it walks the whole held-file map.
func scanResolve(files map[string]*fileState, s *session.Session) *fileState {
	slug := slugOf(s)
	var cands []*fileState
	for _, fs := range files {
		if fs.kind == kindTranscript && fs.project == slug {
			cands = append(cands, fs)
		}
	}
	if len(cands) == 0 {
		for _, fs := range files {
			if fs.kind == kindTranscript && fs.session == s.SessionID {
				cands = append(cands, fs)
			}
		}
	}
	if len(cands) == 0 {
		return nil
	}
	sort.Slice(cands, func(i, j int) bool {
		if !cands[i].last.Equal(cands[j].last) {
			return cands[i].last.After(cands[j].last)
		}
		return cands[i].ref < cands[j].ref
	})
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

// scanSubagents is the previous implementation of subagents.
func scanSubagents(files map[string]*fileState, main *fileState, keep map[string]bool) (*transcript.ErrorRecord, time.Time) {
	var best *transcript.ErrorRecord
	var maxLast time.Time
	for ref, fs := range files {
		if fs.kind != kindSubagent || fs.session != main.session || fs.project != main.project {
			continue
		}
		keep[ref] = true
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

func slugOf(s *session.Session) string {
	p := s.TranscriptPath("")
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '/' {
			p = p[:i]
			break
		}
	}
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '/' {
			return p[i+1:]
		}
	}
	return p
}

// synthCorpus builds nSess sessions over nProj projects and about nFiles held
// files (main transcripts, subagent files, and status files).
func synthCorpus(nSess, nProj, nFiles int, seed int64) (map[string]*fileState, []*session.Session) {
	rng := rand.New(rand.NewSource(seed))
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	files := map[string]*fileState{}
	var sessions []*session.Session
	var projCwd []string
	for p := 0; p < nProj; p++ {
		projCwd = append(projCwd, fmt.Sprintf("/work/proj%d", p))
	}
	id := int64(0)
	add := func(kind fileKind, project, sess string) *fileState {
		id++
		fs := newFileState(id, kind, project, sess, "a")
		fs.last = base.Add(time.Duration(rng.Intn(100000)) * time.Second)
		files[fs.ref] = fs
		return fs
	}
	for i := 0; i < nSess; i++ {
		s := &session.Session{SessionID: fmt.Sprintf("s%d", i), Cwd: projCwd[rng.Intn(nProj)]}
		if rng.Intn(4) == 0 {
			s.Name = fmt.Sprintf("name%d", i)
		}
		sessions = append(sessions, s)
		slug := slugOf(s)
		fs := add(kindTranscript, slug, s.SessionID)
		if s.Name != "" && rng.Intn(2) == 0 {
			fs.title = s.Name
		}
	}
	for len(files) < nFiles {
		s := sessions[rng.Intn(nSess)]
		slug := slugOf(s)
		switch rng.Intn(10) {
		case 0:
			add(kindStatus, "", "")
		case 1:
			// transcript of a session that is not active
			add(kindTranscript, slug, fmt.Sprintf("old%d", id))
		default:
			fs := add(kindSubagent, slug, s.SessionID)
			if rng.Intn(5) == 0 {
				fs.snap.LastError = &transcript.ErrorRecord{
					Kind: "overloaded", IsTerminal: rng.Intn(2) == 0,
					At: base.Add(time.Duration(id) * time.Second),
				}
			}
		}
	}
	// A session with no project transcripts but a session-id match elsewhere.
	orphan := &session.Session{SessionID: "orphan", Cwd: "/work/lonely"}
	add(kindTranscript, "-other-project", "orphan")
	sessions = append(sessions, orphan)
	// A session with nothing at all.
	sessions = append(sessions, &session.Session{SessionID: "none", Cwd: "/work/none"})
	return files, sessions
}

func TestFileIndexMatchesWholeMapScan(t *testing.T) {
	files, sessions := synthCorpus(60, 6, 900, 1)
	ix := newFileIndex(files)
	var resolved int
	for _, s := range sessions {
		want := scanResolve(files, s)
		got := ix.resolve(s)
		if want != got {
			t.Fatalf("resolve(%s): index %v, scan %v", s.SessionID, got, want)
		}
		if want == nil {
			continue
		}
		resolved++
		keepWant, keepGot := map[string]bool{}, map[string]bool{}
		eWant, mWant := scanSubagents(files, want, keepWant)
		eGot, mGot := ix.subagents(got, keepGot)
		if !reflect.DeepEqual(eWant, eGot) || !mWant.Equal(mGot) || !reflect.DeepEqual(keepWant, keepGot) {
			t.Fatalf("subagents(%s): index (%v,%v,%v) scan (%v,%v,%v)", s.SessionID, eGot, mGot, keepGot, eWant, mWant, keepWant)
		}
	}
	if resolved < 50 {
		t.Fatalf("corpus too sparse: %d resolved", resolved)
	}
}

func TestFileIndexSessionIDFallbackAndMissing(t *testing.T) {
	files, sessions := synthCorpus(5, 2, 40, 2)
	ix := newFileIndex(files)
	orphan, none := sessions[len(sessions)-2], sessions[len(sessions)-1]
	if got := ix.resolve(orphan); got == nil || got.session != "orphan" {
		t.Fatalf("orphan should resolve by session id, got %v", got)
	}
	if got := ix.resolve(none); got != nil {
		t.Fatalf("session without files should not resolve, got %v", got)
	}
}

func benchLoop(b *testing.B, indexed bool) {
	files, sessions := synthCorpus(537, 40, 13914, 3)
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		keep := map[string]bool{}
		if indexed {
			ix := newFileIndex(files)
			for _, s := range sessions {
				if fs := ix.resolve(s); fs != nil {
					ix.subagents(fs, keep)
				}
			}
		} else {
			for _, s := range sessions {
				if fs := scanResolve(files, s); fs != nil {
					scanSubagents(files, fs, keep)
				}
			}
		}
	}
}

func BenchmarkResolveLoopWholeMapScan(b *testing.B) { benchLoop(b, false) }
func BenchmarkResolveLoopIndexed(b *testing.B)      { benchLoop(b, true) }
