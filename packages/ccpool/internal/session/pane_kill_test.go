package session

import (
	"context"
	"syscall"
	"testing"
	"time"

	"github.com/phillipgreenii/ccpool/internal/store"
)

// fakeGroups models process groups: ignores lists the signals a group survives.
type fakeGroups struct {
	alive   map[int]bool
	ignores map[int][]syscall.Signal
	sent    []syscall.Signal
}

func (g *fakeGroups) signal(pgid int, sig syscall.Signal) error {
	if !g.alive[pgid] {
		return syscall.ESRCH
	}
	if sig == 0 {
		return nil
	}
	g.sent = append(g.sent, sig)
	for _, ig := range g.ignores[pgid] {
		if ig == sig {
			return nil
		}
	}
	g.alive[pgid] = false
	return nil
}

// pidTmux adds a pane pid to closeTmux and goes dead once killed.
type pidTmux struct {
	closeTmux
	pid int
}

func (p *pidTmux) PanePID(string) (int, error) { return p.pid, nil }

func newPaneKillService(t *testing.T, tm Tmux, g *fakeGroups, st Store) *Service {
	t.Helper()
	return New(Deps{
		Tmux: tm, Trust: &fakeTrust{}, Store: st, Prefix: "cc-", Signal: g.signal,
		KillGrace: time.Second, Now: func() time.Time { return time.Unix(1, 0) },
	})
}

func TestClose_endsPaneGroupAndRecordsSignal(t *testing.T) {
	for _, tc := range []struct {
		name    string
		ignores []syscall.Signal
		want    string
		sent    []syscall.Signal
	}{
		{"already gone after teardown", nil, closeEndExit, nil},
		{"ends on SIGTERM", nil, closeEndSIGTERM, []syscall.Signal{syscall.SIGTERM}},
		{"SIGKILL after grace", []syscall.Signal{syscall.SIGTERM}, closeEndSIGKILL, []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			st := newMemStore(t)
			_ = st.Insert(ctx, store.Session{ExternalID: "a", ClaudeSessionID: "u", State: store.Working, TmuxSession: "cc-a"})
			g := &fakeGroups{alive: map[int]bool{4242: tc.want != closeEndExit}, ignores: map[int][]syscall.Signal{4242: tc.ignores}}
			tm := &pidTmux{closeTmux: closeTmux{live: true, goneAfter: 1}, pid: 4242}
			if err := newPaneKillService(t, tm, g, st).Close(ctx, "a", false); err != nil {
				t.Fatalf("Close: %v", err)
			}
			if g.alive[4242] {
				t.Fatal("process group survived the close")
			}
			if len(g.sent) != len(tc.sent) || (len(tc.sent) == 2 && g.sent[1] != tc.sent[1]) {
				t.Errorf("signals = %v, want %v", g.sent, tc.sent)
			}
			got, _, _ := st.GetMeta(ctx, "a", MetaCloseEnd)
			if got != tc.want {
				t.Errorf("%s = %q, want %q", MetaCloseEnd, got, tc.want)
			}
		})
	}
}

func TestClose_survivorOfSIGKILLFailsTheClose(t *testing.T) {
	ctx := context.Background()
	st := newMemStore(t)
	_ = st.Insert(ctx, store.Session{ExternalID: "a", ClaudeSessionID: "u", State: store.Working, TmuxSession: "cc-a"})
	g := &fakeGroups{alive: map[int]bool{4242: true}, ignores: map[int][]syscall.Signal{4242: {syscall.SIGTERM, syscall.SIGKILL}}}
	tm := &pidTmux{closeTmux: closeTmux{live: true, goneAfter: 1}, pid: 4242}
	if err := newPaneKillService(t, tm, g, st).Close(ctx, "a", false); err == nil {
		t.Fatal("want an error when the group survives SIGKILL")
	}
}

func TestSweepOrphans_endsClosedSessionsOnly(t *testing.T) {
	ctx := context.Background()
	st := newMemStore(t)
	_ = st.Insert(ctx, store.Session{ExternalID: "closed", ClaudeSessionID: "u1", State: store.Working, TmuxSession: "cc-closed"})
	_ = st.SetCloseReason(ctx, "closed", "operator")
	_ = st.Insert(ctx, store.Session{ExternalID: "open", ClaudeSessionID: "u2", State: store.Working, TmuxSession: "cc-open"})
	_ = st.Insert(ctx, store.Session{ExternalID: "unclosed-dead", ClaudeSessionID: "u3", State: store.Working, TmuxSession: "cc-unclosed-dead"})
	g := &fakeGroups{alive: map[int]bool{100: true, 200: true, 300: true, 400: true, 500: true}, ignores: map[int][]syscall.Signal{}}
	tm := &liveSet{live: map[string]bool{"cc-open": true}}
	s := New(Deps{
		Tmux: tm, Store: st, Prefix: "cc-", Signal: g.signal, KillGrace: time.Second,
		Procs: func(context.Context) ([]ProcInfo, error) {
			return []ProcInfo{
				{PID: 101, PGID: 100, ExternalID: "closed"},
				{PID: 102, PGID: 100, ExternalID: "closed"}, // same group: ended once
				{PID: 201, PGID: 200, ExternalID: "open"},
				{PID: 301, PGID: 300, ExternalID: "unclosed-dead"},
				{PID: 401, PGID: 400, ExternalID: "gone-row"},
				{PID: 501, PGID: 500, ExternalID: "closed", Pool: "/other-pool"},
			}, nil
		},
		Now: func() time.Time { return time.Unix(1, 0) },
	})
	if n := s.sweepOrphans(ctx); n != 2 {
		t.Fatalf("ended %d groups, want 2", n)
	}
	for pg, wantAlive := range map[int]bool{100: false, 200: true, 300: true, 400: false, 500: true} {
		if g.alive[pg] != wantAlive {
			t.Errorf("group %d alive = %v, want %v", pg, g.alive[pg], wantAlive)
		}
	}
}

func TestSweepOrphans_neverEndsThePoolTmuxServerGroup(t *testing.T) {
	ctx := context.Background()
	st := newMemStore(t)
	// The first session closed; a second still runs on the same tmux server,
	// whose argv carries the first session's id.
	_ = st.Insert(ctx, store.Session{ExternalID: "first", ClaudeSessionID: "u1", State: store.Working, TmuxSession: "cc-first"})
	_ = st.SetCloseReason(ctx, "first", "operator")
	_ = st.Insert(ctx, store.Session{ExternalID: "second", ClaudeSessionID: "u2", State: store.Working, TmuxSession: "cc-second"})
	g := &fakeGroups{alive: map[int]bool{8054: true, 9000: true, 9100: true}, ignores: map[int][]syscall.Signal{}}
	tm := &liveSet{live: map[string]bool{"cc-second": true}}
	s := New(Deps{
		Tmux: tm, Store: st, Prefix: "cc-", Signal: g.signal, KillGrace: time.Second,
		Procs: func(context.Context) ([]ProcInfo, error) {
			return []ProcInfo{
				{PID: 8054, PGID: 8054, ExternalID: "first", Exe: "tmux"},
				{PID: 9001, PGID: 9000, ExternalID: "second", Exe: "claude"},
				{PID: 9101, PGID: 9100, ExternalID: "first", Exe: "claude"}, // genuine orphan
			}, nil
		},
		Now: func() time.Time { return time.Unix(1, 0) },
	})
	if n := s.sweepOrphans(ctx); n != 1 {
		t.Fatalf("ended %d groups, want 1 (the orphaned claude only)", n)
	}
	for pg, wantAlive := range map[int]bool{8054: true, 9000: true, 9100: false} {
		if g.alive[pg] != wantAlive {
			t.Errorf("group %d alive = %v, want %v", pg, g.alive[pg], wantAlive)
		}
	}
}

// liveSet is a Tmux whose HasSession reads a set.
type liveSet struct {
	closeTmux
	live map[string]bool
}

func (l *liveSet) HasSession(n string) bool { return l.live[n] }

func TestParsePSLine(t *testing.T) {
	p, ok := ParsePSLine("  123   120 claude --x HOME=/h CCPOOL_EXTERNAL_ID=ext-1 CCPOOL_POOL=/pools/a PATH=/bin")
	if !ok || p.PID != 123 || p.PGID != 120 || p.ExternalID != "ext-1" || p.Pool != "/pools/a" || p.Exe != "claude" {
		t.Fatalf("got %+v ok=%v", p, ok)
	}
	if _, ok := ParsePSLine("  5 5 vim notes.txt HOME=/h"); ok {
		t.Fatal("a process without the marker must not parse")
	}
}
