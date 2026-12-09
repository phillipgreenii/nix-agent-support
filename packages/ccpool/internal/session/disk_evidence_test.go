package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/phillipgreenii/ccpool/internal/store"
	"github.com/phillipgreenii/ccpool/internal/wait"
)

// diskService is a feed-backed service whose session row points at a real
// transcript file holding lines. The test clock is Unix(1, 0).
func diskService(t *testing.T, tr Transcript, lines string) *Service {
	t.Helper()
	path := filepath.Join(t.TempDir(), "a.jsonl")
	if err := os.WriteFile(path, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	st := newMemStore(t)
	if err := st.Insert(context.Background(), store.Session{ExternalID: "a", ClaudeSessionID: "u", Name: "a", State: store.Ready, TmuxSession: "cc-a", TranscriptPath: path}); err != nil {
		t.Fatal(err)
	}
	return newSendService(t, st, &sendTmux{live: true}, tr, waitFunc(func(context.Context, string, int64) (wait.Outcome, error) { return wait.Outcome{}, nil }))
}

// A session whose turn started (records on disk since the delivery) but whose
// Stop hook has not fired and whose feed returned nothing within the window is
// ingested: the lagging recorder has not caught up to the transcript file.
func TestSend_confirmIngest_transcriptOnDiskBeatsAnEmptyFeed(t *testing.T) {
	lines := `{"type":"assistant","timestamp":"1969-01-01T00:00:00Z"}` + "\n" +
		`{"type":"user","timestamp":"1970-01-01T00:00:05Z"}` + "\n"
	for name, tr := range map[string]feedTranscript{
		"feed empty":      {appeared: false},
		"feed unanswered": {waitErr: errors.New("recorder busy")},
	} {
		t.Run(name, func(t *testing.T) {
			s := diskService(t, tr, lines)
			if _, err := s.SendWithConfirm(context.Background(), "a", "do it", ModeNoWait, 20*time.Millisecond); err != nil {
				t.Fatalf("SendWithConfirm = %v; want nil (the transcript shows a turn since delivery)", err)
			}
		})
	}
}

// Records older than the delivery, sidechain records and unparsable lines are not
// evidence: the verdict stands.
func TestSend_confirmIngest_staleTranscriptIsNoEvidence(t *testing.T) {
	lines := `{"type":"assistant","timestamp":"1969-01-01T00:00:00Z"}` + "\n" +
		`{"type":"assistant","isSidechain":true,"timestamp":"1970-01-01T00:00:05Z"}` + "\n" +
		`{"type":"summary","timestamp":"1970-01-01T00:00:05Z"}` + "\n" +
		"not json\n"
	s := diskService(t, feedTranscript{appeared: false}, lines)
	_, err := s.SendWithConfirm(context.Background(), "a", "do it", ModeNoWait, 20*time.Millisecond)
	if !errors.Is(err, ErrPromptNotIngested) {
		t.Fatalf("err = %v; want ErrPromptNotIngested", err)
	}
}
