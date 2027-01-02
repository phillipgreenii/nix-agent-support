package session

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/ccpool/internal/store"
	"github.com/phillipgreenii/ccpool/internal/wait"
)

// feedTranscript is a Transcript that is also a FeedWaiter: the confirmation
// waits on the feed instead of polling the transcript.
type feedTranscript struct {
	fakeTranscript
	appeared bool
	markErr  error
	// markBlocks makes Mark wait for its context, like a recorder that never answers.
	markBlocks bool
	// markErrAfter, when set, fails every Mark after the first (the post-window probe).
	markErrAfter error
	waitErr      error
	marks        *int
	waited       *time.Duration
	marked       *bool
}

func (f feedTranscript) Mark(ctx context.Context) (string, error) {
	if f.markBlocks {
		<-ctx.Done()
		return "", ctx.Err()
	}
	if f.marked != nil {
		*f.marked = true
	}
	if f.marks != nil {
		*f.marks++
		if *f.marks > 1 && f.markErrAfter != nil {
			return "", f.markErrAfter
		}
	}
	return "1:5", f.markErr
}

func (f feedTranscript) WaitMessage(_ context.Context, _, mark string, window time.Duration) (bool, error) {
	if f.waited != nil {
		*f.waited = window
	}
	if mark != "1:5" {
		return false, errors.New("wait did not use the mark taken before delivery")
	}
	return f.appeared, f.waitErr
}

func feedService(t *testing.T, tr Transcript, tm *sendTmux) *Service {
	t.Helper()
	ctx := context.Background()
	st := newMemStore(t)
	_ = st.Insert(ctx, store.Session{ExternalID: "a", ClaudeSessionID: "u", Name: "a", State: store.Ready, TmuxSession: "cc-a", TranscriptPath: "/p/a.jsonl"})
	return newSendService(t, st, tm, tr, waitFunc(func(context.Context, string, int64) (wait.Outcome, error) { return wait.Outcome{}, nil }))
}

func TestSend_confirmIngest_waitsOnTheFeed(t *testing.T) {
	var waited time.Duration
	var marked bool
	tr := feedTranscript{appeared: true, waited: &waited, marked: &marked}
	s := feedService(t, tr, &sendTmux{live: true})
	if _, err := s.SendWithConfirm(context.Background(), "a", "do it", ModeNoWait, 5*time.Second); err != nil {
		t.Fatalf("SendWithConfirm: %v", err)
	}
	if !marked || waited != 5*time.Second {
		t.Errorf("marked=%v waited=%v; want a mark before delivery and one wait of the whole window", marked, waited)
	}
}

func TestSend_confirmIngest_feedNoMatchIsNotIngested(t *testing.T) {
	s := feedService(t, feedTranscript{appeared: false}, &sendTmux{live: true})
	_, err := s.SendWithConfirm(context.Background(), "a", "do it", ModeNoWait, 20*time.Millisecond)
	if !errors.Is(err, ErrPromptNotIngested) {
		t.Fatalf("err = %v; want ErrPromptNotIngested", err)
	}
}

// A feed that fails while waiting says nothing about the prompt: unknown, never
// "not ingested".
func TestSend_confirmIngest_feedErrorIsUnknown(t *testing.T) {
	s := feedService(t, feedTranscript{waitErr: errors.New("recorder unavailable")}, &sendTmux{live: true})
	_, err := s.SendWithConfirm(context.Background(), "a", "do it", ModeNoWait, 20*time.Millisecond)
	if !errors.Is(err, ErrIngestUnknown) || errors.Is(err, ErrPromptNotIngested) {
		t.Fatalf("err = %v; want ErrIngestUnknown only", err)
	}
}

// A window that passes with no record while the recorder no longer answers is a
// feed timeout, not a verdict: unknown.
func TestSend_confirmIngest_timeoutWithRecorderDownIsUnknown(t *testing.T) {
	var marks int
	tr := feedTranscript{appeared: false, marks: &marks, markErrAfter: errors.New("recorder unavailable")}
	s := feedService(t, tr, &sendTmux{live: true})
	_, err := s.SendWithConfirm(context.Background(), "a", "do it", ModeNoWait, 20*time.Millisecond)
	if !errors.Is(err, ErrIngestUnknown) || errors.Is(err, ErrPromptNotIngested) {
		t.Fatalf("err = %v; want ErrIngestUnknown only", err)
	}
}

// With the recorder down (or past its query deadline) the feed position cannot
// be taken, but the prompt MUST still be delivered: a recorder fault must not
// leave a launched session never prompted. The verdict is unknown, not dropped.
func TestSend_confirmIngest_markErrorStillDeliversAndReportsUnknown(t *testing.T) {
	offline := errors.New("daemon offline")
	tm := &sendTmux{live: true}
	s := feedService(t, feedTranscript{markErr: offline}, tm)
	_, err := s.SendWithConfirm(context.Background(), "a", "do it", ModeNoWait, time.Second)
	if !errors.Is(err, ErrIngestUnknown) || errors.Is(err, ErrPromptNotIngested) {
		t.Fatalf("err = %v; want ErrIngestUnknown only", err)
	}
	if len(tm.pasted) != 1 {
		t.Errorf("pasted = %q; want the prompt delivered once despite the failed mark", tm.pasted)
	}
}

type fakeControl struct {
	submits, interrupts, runs, stops []string
	err                              error
}

func (c *fakeControl) Submit(_ context.Context, id, text string) error {
	c.submits = append(c.submits, id+"|"+text)
	return c.err
}

func (c *fakeControl) Interrupt(_ context.Context, id string) error {
	c.interrupts = append(c.interrupts, id)
	return c.err
}

func (c *fakeControl) Run(_ context.Context, id, cmd string) error {
	c.runs = append(c.runs, id+"|"+cmd)
	return c.err
}

func (c *fakeControl) Stop(_ context.Context, id string) error {
	c.stops = append(c.stops, id)
	return c.err
}

func TestSend_deliversThroughControl(t *testing.T) {
	ctl := &fakeControl{}
	tm := &sendTmux{live: true}
	s := feedService(t, fakeTranscript{}, tm)
	s.d.Control = ctl
	if _, err := s.Send(context.Background(), "a", "/path please", ModeNoWait); err != nil {
		t.Fatal(err)
	}
	if len(ctl.submits) != 1 || ctl.submits[0] != "u| /path please" {
		t.Errorf("submits = %q; want one guarded submit to the Claude session", ctl.submits)
	}
	if len(tm.pasted) != 0 {
		t.Errorf("tmux paste used although control delivered: %q", tm.pasted)
	}
}

func TestSend_fallsBackToTmuxWhenNoControl(t *testing.T) {
	ctl := &fakeControl{err: ErrNoControl}
	tm := &sendTmux{live: true}
	s := feedService(t, fakeTranscript{}, tm)
	s.d.Control = ctl
	if _, err := s.Send(context.Background(), "a", "hello", ModeNoWait); err != nil {
		t.Fatal(err)
	}
	if len(tm.pasted) != 1 {
		t.Errorf("pasted = %q; want the tmux fallback when the Claude has no control mod", tm.pasted)
	}
}

func TestSend_controlFailureIsNotSwallowed(t *testing.T) {
	ctl := &fakeControl{err: errors.New("exit 2")}
	tm := &sendTmux{live: true}
	s := feedService(t, fakeTranscript{}, tm)
	s.d.Control = ctl
	if _, err := s.Send(context.Background(), "a", "hello", ModeNoWait); err == nil {
		t.Fatal("a real control failure must fail the send")
	}
	if len(tm.pasted) != 0 {
		t.Error("must not fall back to tmux on a real control failure")
	}
}

func TestClose_stopsThroughControl(t *testing.T) {
	ctl := &fakeControl{}
	tm := &sendTmux{live: true}
	s := feedService(t, fakeTranscript{}, tm)
	s.d.Control = ctl
	_ = s.Close(context.Background(), "a", false)
	if len(ctl.stops) != 1 || ctl.stops[0] != "u" {
		t.Errorf("stops = %q; want one stop of the Claude session", ctl.stops)
	}
}

// TestCapacity_succeedsWithRecorderDown: Capacity reads only the store and tmux,
// so a Transcript and Exister whose every read fails with the recorder offline
// (the production wiring with the daemon down) do not change its answer.
func TestCapacity_succeedsWithRecorderDown(t *testing.T) {
	s, _ := reapFixtureStates(t, time.Unix(10_000, 0),
		map[string]int64{"w": 1}, map[string]store.State{"w": store.Working})
	s.d.Exister = checkedExister{err: errors.New("the recorder is not available")}
	c, err := s.Capacity(context.Background(), 6)
	if err != nil {
		t.Fatalf("Capacity with the recorder down: %v", err)
	}
	if c.MaxSessions != 6 {
		t.Fatalf("capacity = %+v; want MaxSessions 6", c)
	}
}

type checkedExister struct {
	ok  bool
	err error
}

func (c checkedExister) Exists(string) bool                 { return c.ok }
func (c checkedExister) ExistsChecked(string) (bool, error) { return c.ok, c.err }

func TestResumable_probeErrorIsNotGone(t *testing.T) {
	s := feedService(t, fakeTranscript{}, &sendTmux{live: true})
	row := store.Session{TranscriptPath: "/p/a.jsonl"}
	s.d.Exister = checkedExister{err: errors.New("daemon offline")}
	if ok, err := s.resumable(row); ok || err == nil {
		t.Fatalf("resumable = %v, %v; want the probe error", ok, err)
	}
	s.d.Exister = checkedExister{ok: true}
	if ok, err := s.resumable(row); !ok || err != nil {
		t.Fatalf("resumable = %v, %v; want true", ok, err)
	}
}

// hookingTranscript is a feed whose window ends empty (the recorder has not
// indexed the transcript), while the session's Stop hook fires during the wait.
type hookingTranscript struct {
	feedTranscript
	onWait func()
}

func (h hookingTranscript) WaitMessage(ctx context.Context, p, mark string, w time.Duration) (bool, error) {
	h.onWait()
	return h.feedTranscript.WaitMessage(ctx, p, mark, w)
}

// A session that ran its turn (its Stop hook bumped the row) inside the confirm
// window is ingested even when the feed saw nothing, and so is one whose feed
// could not answer.
func TestSend_confirmIngest_hookActivityBeatsAnEmptyFeed(t *testing.T) {
	for name, tr := range map[string]feedTranscript{
		"feed empty":      {appeared: false},
		"feed unanswered": {waitErr: errors.New("recorder busy")},
	} {
		t.Run(name, func(t *testing.T) {
			var s *Service
			h := hookingTranscript{feedTranscript: tr}
			h.onWait = func() {
				if _, err := s.d.Store.Transition(context.Background(), "a", store.Idle, "", ""); err != nil {
					t.Fatal(err)
				}
			}
			s = feedService(t, h, &sendTmux{live: true})
			if _, err := s.SendWithConfirm(context.Background(), "a", "do it", ModeNoWait, 20*time.Millisecond); err != nil {
				t.Fatalf("SendWithConfirm = %v; want nil (a hook fired after delivery)", err)
			}
		})
	}
}

// A recorder that never answers the pre-delivery Mark must not hold delivery
// past the short Mark budget: the prompt is delivered and the verdict is unknown.
func TestSend_confirmIngest_blockedMarkDeliversWithinTheMarkBudget(t *testing.T) {
	old := markBudget
	markBudget = 50 * time.Millisecond
	t.Cleanup(func() { markBudget = old })
	tm := &sendTmux{live: true}
	s := feedService(t, feedTranscript{markBlocks: true}, tm)
	start := time.Now()
	_, err := s.SendWithConfirm(context.Background(), "a", "do it", ModeNoWait, time.Second)
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("SendWithConfirm took %s with the recorder down; the Mark budget is 50ms", took)
	}
	if !errors.Is(err, ErrIngestUnknown) {
		t.Fatalf("err = %v; want ErrIngestUnknown", err)
	}
	if len(tm.pasted) != 1 {
		t.Errorf("pasted = %q; want the prompt delivered once", tm.pasted)
	}
}

// TestEnsure_existingRowRecorderDownFailsClearlyAndKeepsRow: resuming an id that
// already has a row needs the recorder's answer; with it down, Ensure fails with
// a message naming the new-id and purge ways out, and the row is left untouched.
func TestEnsure_existingRowRecorderDownFailsClearlyAndKeepsRow(t *testing.T) {
	ctx := context.Background()
	st := newMemStore(t)
	cwd := t.TempDir()
	if err := st.Insert(ctx, store.Session{ExternalID: "old", ClaudeSessionID: "csid-1", CWD: cwd, TranscriptPath: "/p/old.jsonl", State: store.Idle, TmuxSession: "cc-old"}); err != nil {
		t.Fatal(err)
	}
	ft := &fakeTmux{live: map[string]bool{}}
	s := New(Deps{
		Tmux: ft, Trust: &fakeTrust{}, Store: st, Exister: checkedExister{err: errors.New("daemon_offline")},
		Socket: "ccpool", Prefix: "cc-", PluginDir: "/plugin", ClaudeBin: "claude",
		NewUUID: func() string { return "csid-new" },
		Now:     func() time.Time { return time.Unix(100, 0) },
	})
	_, err := s.Ensure(ctx, "old", cwd, "", EnsureOpts{})
	if err == nil {
		t.Fatal("Ensure succeeded with the recorder down on an existing row")
	}
	for _, want := range []string{"daemon_offline", "new id", "ccpool close old --purge"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
	if _, ok, _ := st.GetByExternalID(ctx, "old"); !ok {
		t.Error("the existing row was deleted by a recorder outage")
	}
	if len(ft.newCalls) != 0 {
		t.Errorf("a launch happened: %v", ft.newCalls)
	}
}

func TestSendCommand_deliversVerbatimOverTmuxNotControl(t *testing.T) {
	ctl := &fakeControl{}
	tm := &sendTmux{live: true}
	s := feedService(t, fakeTranscript{}, tm)
	s.d.Control = ctl
	if _, err := s.SendCommandWithConfirm(context.Background(), "a", "/plugin:skill item --flag", ModeNoWait, 0); err != nil {
		t.Fatal(err)
	}
	if len(ctl.submits) != 0 {
		t.Errorf("control submit used for a slash command (it refuses or drops a leading /): %q", ctl.submits)
	}
	if len(tm.pasted) != 1 || tm.pasted[0] != "/plugin:skill item --flag" {
		t.Errorf("pasted = %q; want the command verbatim with no leading space", tm.pasted)
	}
	if len(tm.keys) == 0 || tm.keys[len(tm.keys)-1][0] != "Enter" {
		t.Errorf("want a trailing Enter, keys=%v", tm.keys)
	}
}
