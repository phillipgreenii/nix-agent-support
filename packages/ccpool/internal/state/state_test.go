package state

import (
	"errors"
	"testing"
	"time"

	"github.com/phillipgreenii/ccpool/internal/store"
	ct "github.com/phillipgreenii/claude-transcript"
)

// --- pure Classify: the six precedence branches ---------------------------

func TestClassify(t *testing.T) {
	const counter = "✽ Envisioning… (5s · ↓ 13 tokens · thinking with xhigh effort)"
	const proseA = "Here is the first chunk of a long essay about Unix pipes."
	const proseB = "Here is the first chunk of a long essay about Unix pipes and more."
	const staticPane = "❯ ready for input\n  -- INSERT --"

	cases := []struct {
		name    string
		in      Inputs
		want    State
		wantSub SubState
		wantLK  store.State // LastKnown
		wantQ   string      // expected Result.Question
	}{
		{
			// precedence 1: not live -> not-live, carry row state
			name:   "not_live_reports_last_known",
			in:     Inputs{Name: "a", Live: false, Row: store.Session{State: store.Idle}},
			want:   NotLive,
			wantLK: store.Idle,
		},
		{
			// precedence 2: in-flight thinking (counter in frame1, fast path)
			name:    "inflight_thinking_fast_path",
			in:      Inputs{Name: "a", Live: true, Frame1: counter, NumFrames: 1, Row: store.Session{State: store.Working}},
			want:    Working,
			wantSub: SubThinking,
			wantLK:  store.Working,
		},
		{
			// precedence 2: in-flight streaming (counter-less frames differ)
			name:    "inflight_streaming_via_diff",
			in:      Inputs{Name: "a", Live: true, Frame1: proseA, Frame2: proseB, Frame3: proseB, NumFrames: 3, Row: store.Session{State: store.Working}},
			want:    Working,
			wantSub: SubStreaming,
			wantLK:  store.Working,
		},
		{
			// precedence 2: counter appears only in frame3 -> thinking
			name:    "inflight_thinking_counter_in_f3",
			in:      Inputs{Name: "a", Live: true, Frame1: staticPane, Frame2: staticPane, Frame3: counter, NumFrames: 3, Row: store.Session{State: store.Working}},
			want:    Working,
			wantSub: SubThinking,
			wantLK:  store.Working,
		},
		{
			// settled + row NeedsInput (the hook-set signal) -> waiting-for-human,
			// carrying the row's pending question text. This is the PRIMARY path.
			name:   "settled_needs_input_row_waiting_with_question",
			in:     Inputs{Name: "a", Live: true, Frame1: staticPane, Frame2: staticPane, Frame3: staticPane, NumFrames: 3, Row: store.Session{State: store.NeedsInput, PendingQuestion: "Which path? Alpha or Bravo"}},
			want:   WaitingForHuman,
			wantLK: store.NeedsInput,
			wantQ:  "Which path? Alpha or Bravo",
		},
		{
			// FALLBACK: the transcript Awaiting branch still classifies waiting-for-human
			// even when the row is NOT NeedsInput (defense-in-depth). No row question, so
			// Question is empty.
			name:   "settled_awaiting_fallback_waiting_for_human",
			in:     Inputs{Name: "a", Live: true, Frame1: staticPane, Frame2: staticPane, Frame3: staticPane, NumFrames: 3, Awaiting: true, Row: store.Session{State: store.Working}},
			want:   WaitingForHuman,
			wantLK: store.Working,
		},
		{
			// precedence 3 before 4: waiting wins over a Failed row
			name:   "waiting_precedes_error",
			in:     Inputs{Name: "a", Live: true, Frame1: staticPane, Frame2: staticPane, Frame3: staticPane, NumFrames: 3, Awaiting: true, Row: store.Session{State: store.Errored}},
			want:   WaitingForHuman,
			wantLK: store.Errored,
		},
		{
			// precedence 4: settled + Failed row -> error
			name:   "settled_error_from_failed_row",
			in:     Inputs{Name: "a", Live: true, Frame1: staticPane, Frame2: staticPane, Frame3: staticPane, NumFrames: 3, Row: store.Session{State: store.Errored}},
			want:   Error,
			wantLK: store.Errored,
		},
		{
			// precedence 5: settled + Starting row (launching) -> working/thinking
			name:    "settled_starting_launching",
			in:      Inputs{Name: "a", Live: true, Frame1: staticPane, Frame2: staticPane, Frame3: staticPane, NumFrames: 3, Row: store.Session{State: store.Starting}},
			want:    Working,
			wantSub: SubThinking,
			wantLK:  store.Starting,
		},
		{
			// precedence 6: settled, completed turn -> idle
			name:   "settled_idle_completed_turn",
			in:     Inputs{Name: "a", Live: true, Frame1: staticPane, Frame2: staticPane, Frame3: staticPane, NumFrames: 3, Row: store.Session{State: store.Idle}},
			want:   Idle,
			wantLK: store.Idle,
		},
		{
			// precedence 6: settled, discarded/rewound (static pane, Ready row) -> idle
			name:   "settled_idle_discarded_thinking",
			in:     Inputs{Name: "a", Live: true, Frame1: staticPane, Frame2: staticPane, Frame3: staticPane, NumFrames: 3, Row: store.Session{State: store.Ready}},
			want:   Idle,
			wantLK: store.Ready,
		},
		{
			// GATE: counter-less animation on a NON-working row is NOT a streaming
			// turn — a freshly-launched session still DRAWING its TUI churns the pane
			// at startup, which the pane-diff cannot distinguish from prose streaming.
			// So the streaming-via-diff branch is gated on the row corroborating a
			// turn (Working/Starting); a Ready row settles to idle.
			name:    "animating_but_ready_row_is_idle_not_streaming",
			in:      Inputs{Name: "a", Live: true, Frame1: proseA, Frame2: proseB, Frame3: proseB, NumFrames: 3, Row: store.Session{State: store.Ready}},
			want:    Idle,
			wantSub: SubNone,
			wantLK:  store.Ready,
		},
		{
			// The thinking COUNTER is a reliable turn signal (startup draw never
			// renders it), so the counter path is NOT gated: a counter on a Ready row
			// still classifies working/thinking.
			name:    "counter_on_ready_row_still_working",
			in:      Inputs{Name: "a", Live: true, Frame1: counter, NumFrames: 1, Row: store.Session{State: store.Ready}},
			want:    Working,
			wantSub: SubThinking,
			wantLK:  store.Ready,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Classify(tc.in)
			if got.State != tc.want {
				t.Errorf("State = %q, want %q", got.State, tc.want)
			}
			if got.SubState != tc.wantSub {
				t.Errorf("SubState = %q, want %q", got.SubState, tc.wantSub)
			}
			if got.LastKnown != tc.wantLK {
				t.Errorf("LastKnown = %q, want %q", got.LastKnown, tc.wantLK)
			}
			if got.Question != tc.wantQ {
				t.Errorf("Question = %q, want %q", got.Question, tc.wantQ)
			}
			if got.Live != tc.in.Live {
				t.Errorf("Live = %v, want %v", got.Live, tc.in.Live)
			}
			if got.Name != tc.in.Name {
				t.Errorf("Name = %q, want %q", got.Name, tc.in.Name)
			}
		})
	}
}

// --- pure ClassifyFrame: the R2 3-frame logic -----------------------------

func TestClassifyFrame(t *testing.T) {
	const counter = "✽ Working… (8s · ↓ 42 tokens · thinking with xhigh effort)"
	const a = "frame-A"
	const b = "frame-B"

	cases := []struct {
		name       string
		f1         string
		f2         string
		f3         string
		nFrames    int
		wantFlight bool
		wantSub    SubState
	}{
		{"counter_in_f1_fast_path", counter, "", "", 1, true, SubThinking},
		{"counter_in_f3", a, a, counter, 3, true, SubThinking},
		{"counter_in_f2", a, counter, counter, 3, true, SubThinking},
		{"diff_without_counter_streaming", a, b, b, 3, true, SubStreaming},
		{"diff_only_f2_f3_streaming", a, a, b, 3, true, SubStreaming},
		{"identical_without_counter_settled", a, a, a, 3, false, SubNone},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := ClassifyFrame(tc.f1, tc.f2, tc.f3, tc.nFrames)
			if v.InFlight != tc.wantFlight {
				t.Errorf("InFlight = %v, want %v", v.InFlight, tc.wantFlight)
			}
			if v.Sub != tc.wantSub {
				t.Errorf("Sub = %q, want %q", v.Sub, tc.wantSub)
			}
		})
	}
}

// --- Gather: scripted Paner fake (sticky-last, mirrors closeTmux.panes) ----

// fakePaner scripts a CapturePane sequence and a fixed HasSession answer.
type fakePaner struct {
	live     bool
	panes    []string // scripted CapturePane sequence; last element is sticky
	capCalls int
	hasCalls int
}

func (p *fakePaner) HasSession(string) bool { p.hasCalls++; return p.live }
func (p *fakePaner) CapturePane(string) (string, error) {
	if len(p.panes) == 0 {
		return "", nil
	}
	i := p.capCalls
	if i >= len(p.panes) {
		i = len(p.panes) - 1
	}
	p.capCalls++
	return p.panes[i], nil
}

// recordingSleep counts sleep calls so the fast path (no sleep) is assertable.
type recordingSleep struct{ calls int }

func (s *recordingSleep) Sleep(time.Duration) { s.calls++ }

func staticAwaiting(b bool) func() (bool, error) {
	return func() (bool, error) { return b, nil }
}

// staticLastText returns a lastText resolver yielding a fixed string, no error.
func staticLastText(s string) func() (string, error) {
	return func() (string, error) { return s, nil }
}

// noText is a lastText resolver that must never be consulted for its value
// (used for states where LastText should stay empty). It returns a sentinel so a
// leaked population would be visibly wrong.
func noText() (string, error) { return "SHOULD-NOT-APPEAR", nil }

func TestGather_fastPathSkipsSecondCapture(t *testing.T) {
	const counter = "✽ Envisioning… (5s · ↓ 13 tokens · thinking with xhigh effort)"
	p := &fakePaner{live: true, panes: []string{counter}}
	sl := &recordingSleep{}
	row := store.Session{Name: "a", State: store.Working}

	res, err := Gather(p, sl.Sleep, staticAwaiting(false), noText, noRegistry, "cc-a", "a", row)
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if res.State != Working || res.SubState != SubThinking {
		t.Errorf("got %s/%s, want working/thinking", res.State, res.SubState)
	}
	if res.LastText != "" {
		t.Errorf("LastText = %q, want empty (working is not idle/error)", res.LastText)
	}
	if p.capCalls != 1 {
		t.Errorf("capCalls = %d, want 1 (fast path: no second capture)", p.capCalls)
	}
	if sl.calls != 0 {
		t.Errorf("sleep calls = %d, want 0 (fast path: no sleep)", sl.calls)
	}
}

func TestGather_streamingViaThreeFrames(t *testing.T) {
	// Three distinct counter-less frames -> animating prose -> streaming.
	p := &fakePaner{live: true, panes: []string{"prose 1", "prose 1 2", "prose 1 2 3"}}
	sl := &recordingSleep{}
	row := store.Session{Name: "s", State: store.Working}

	res, err := Gather(p, sl.Sleep, staticAwaiting(false), noText, noRegistry, "cc-s", "s", row)
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if res.State != Working || res.SubState != SubStreaming {
		t.Errorf("got %s/%s, want working/streaming", res.State, res.SubState)
	}
	if res.LastText != "" {
		t.Errorf("LastText = %q, want empty (working is not idle/error)", res.LastText)
	}
	if p.capCalls != 3 {
		t.Errorf("capCalls = %d, want 3 (counter-less needs 3 frames)", p.capCalls)
	}
	if sl.calls != 2 {
		t.Errorf("sleep calls = %d, want 2 (between f1-f2 and f2-f3)", sl.calls)
	}
}

func TestGather_settledIdle(t *testing.T) {
	// Identical counter-less frames + not awaiting + non-failed row -> idle.
	const staticPane = "❯ ready\n  -- INSERT --"
	p := &fakePaner{live: true, panes: []string{staticPane}} // sticky -> all identical
	sl := &recordingSleep{}
	row := store.Session{Name: "i", State: store.Ready}

	res, err := Gather(p, sl.Sleep, staticAwaiting(false), staticLastText("the last reply"), noRegistry, "cc-i", "i", row)
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if res.State != Idle {
		t.Errorf("State = %s, want idle", res.State)
	}
	if res.SubState != SubNone {
		t.Errorf("SubState = %q, want empty", res.SubState)
	}
	if res.LastText != "the last reply" {
		t.Errorf("LastText = %q, want %q (idle exposes the last reply)", res.LastText, "the last reply")
	}
}

func TestGather_awaitingWaitsForHuman(t *testing.T) {
	const staticPane = "[picker] Alpha / Bravo"
	p := &fakePaner{live: true, panes: []string{staticPane}}
	sl := &recordingSleep{}
	row := store.Session{Name: "q", State: store.Working}

	res, err := Gather(p, sl.Sleep, staticAwaiting(true), noText, noRegistry, "cc-q", "q", row)
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if res.State != WaitingForHuman {
		t.Errorf("State = %s, want waiting-for-human", res.State)
	}
	if res.LastText != "" {
		t.Errorf("LastText = %q, want empty (waiting-for-human is not idle/error)", res.LastText)
	}
}

func TestGather_needsInputRowWaitsForHumanWithQuestion(t *testing.T) {
	// The hook-set signal: a settled live session whose row is NeedsInput reads
	// waiting-for-human and surfaces the row's pending question — no transcript read
	// needed (awaiting stays false). This is the PRIMARY detection path (pg2-7a5b).
	const staticPane = "[picker] Alpha / Bravo"
	p := &fakePaner{live: true, panes: []string{staticPane}}
	sl := &recordingSleep{}
	row := store.Session{Name: "q", State: store.NeedsInput, PendingQuestion: "Which path? Alpha or Bravo"}

	res, err := Gather(p, sl.Sleep, staticAwaiting(false), noText, noRegistry, "cc-q", "q", row)
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if res.State != WaitingForHuman {
		t.Errorf("State = %s, want waiting-for-human (hook-set NeedsInput row)", res.State)
	}
	if res.Question != "Which path? Alpha or Bravo" {
		t.Errorf("Question = %q, want the row's pending question", res.Question)
	}
	if res.LastText != "" {
		t.Errorf("LastText = %q, want empty (waiting-for-human is not idle/error)", res.LastText)
	}
}

func TestGather_awaitingReadDespiteStreamingDiffOnNonWorkingRow(t *testing.T) {
	// Gating contract: 3 distinct counter-less frames give an in-flight STREAMING
	// verdict, but a Ready row demotes it (the startup-draw gate) to the settled
	// branch — which consults Awaiting. Gather must compute awaiting() on this path
	// (not skip it just because ClassifyFrame said in-flight), else a genuinely
	// awaiting session would misreport idle.
	p := &fakePaner{live: true, panes: []string{"a", "b", "c"}}
	sl := &recordingSleep{}
	row := store.Session{Name: "q", State: store.Ready} // not Working/Starting

	res, err := Gather(p, sl.Sleep, staticAwaiting(true), noText, noRegistry, "cc-q", "q", row)
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if res.State != WaitingForHuman {
		t.Errorf("State = %s, want waiting-for-human (awaiting must be read even when a streaming verdict is gated off)", res.State)
	}
}

func TestGather_notLiveSkipsCapture(t *testing.T) {
	p := &fakePaner{live: false, panes: []string{"unused"}}
	sl := &recordingSleep{}
	row := store.Session{Name: "d", State: store.Idle}

	res, err := Gather(p, sl.Sleep, staticAwaiting(false), noText, noRegistry, "cc-d", "d", row)
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if res.State != NotLive {
		t.Errorf("State = %s, want not-live", res.State)
	}
	if res.LastKnown != store.Idle {
		t.Errorf("LastKnown = %s, want done", res.LastKnown)
	}
	if res.LastText != "" {
		t.Errorf("LastText = %q, want empty (not-live is not idle/error)", res.LastText)
	}
	if res.Live {
		t.Error("Live = true, want false")
	}
	if p.capCalls != 0 {
		t.Errorf("capCalls = %d, want 0 (no pane reads when not live)", p.capCalls)
	}
}

func TestGather_awaitingErrorTolerated(t *testing.T) {
	// A transcript read error in the settled branch must not crash; it falls
	// through to the Failed/idle checks (awaiting treated as false).
	const staticPane = "❯ ready"
	p := &fakePaner{live: true, panes: []string{staticPane}}
	sl := &recordingSleep{}
	row := store.Session{Name: "u", State: store.Ready}
	boom := func() (bool, error) { return false, errors.New("transcript unreadable") }

	res, err := Gather(p, sl.Sleep, boom, staticLastText("a reply"), noRegistry, "cc-u", "u", row)
	if err != nil {
		t.Fatalf("Gather should tolerate a transcript read error, got: %v", err)
	}
	if res.State != Idle {
		t.Errorf("State = %s, want idle (read error tolerated)", res.State)
	}
}

// --- Gather: LastText population (idle/error only) -------------------------

func TestGather_lastTextPopulatedForIdleAndError(t *testing.T) {
	const staticPane = "❯ ready\n  -- INSERT --"
	cases := []struct {
		name      string
		rowState  store.State
		awaiting  bool
		text      string
		wantState State
		wantText  string
	}{
		{
			// settled, non-failed row, not awaiting -> idle exposes the last reply.
			name:      "idle_exposes_reply",
			rowState:  store.Idle,
			text:      "all done, here is the summary",
			wantState: Idle,
			wantText:  "all done, here is the summary",
		},
		{
			// settled, Failed row -> error exposes the best-available last text.
			name:      "error_exposes_last_text",
			rowState:  store.Errored,
			text:      "panic: boom",
			wantState: Error,
			wantText:  "panic: boom",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := &fakePaner{live: true, panes: []string{staticPane}}
			sl := &recordingSleep{}
			row := store.Session{Name: tc.name, State: tc.rowState}

			res, err := Gather(p, sl.Sleep, staticAwaiting(tc.awaiting), staticLastText(tc.text), noRegistry, "cc-"+tc.name, tc.name, row)
			if err != nil {
				t.Fatalf("Gather: %v", err)
			}
			if res.State != tc.wantState {
				t.Fatalf("State = %s, want %s", res.State, tc.wantState)
			}
			if res.LastText != tc.wantText {
				t.Errorf("LastText = %q, want %q", res.LastText, tc.wantText)
			}
		})
	}
}

// TestGather_lastTextErrorTolerated proves a lastText resolver error never
// crashes the query and leaves LastText empty (mirrors the awaiting tolerance).
func TestGather_lastTextErrorTolerated(t *testing.T) {
	const staticPane = "❯ ready"
	p := &fakePaner{live: true, panes: []string{staticPane}}
	sl := &recordingSleep{}
	row := store.Session{Name: "e", State: store.Errored} // -> error, lastText consulted
	boom := func() (string, error) { return "", errors.New("transcript unreadable") }

	res, err := Gather(p, sl.Sleep, staticAwaiting(false), boom, noRegistry, "cc-e", "e", row)
	if err != nil {
		t.Fatalf("Gather should tolerate a lastText read error, got: %v", err)
	}
	if res.State != Error {
		t.Fatalf("State = %s, want error", res.State)
	}
	if res.LastText != "" {
		t.Errorf("LastText = %q, want empty (read error tolerated)", res.LastText)
	}
}

// staticRegistry returns a registry resolver yielding a fixed verdict+found.
func staticRegistry(a ct.Activity, found bool) func() (ct.ActivityVerdict, bool) {
	return func() (ct.ActivityVerdict, bool) {
		return ct.ActivityVerdict{Activity: a}, found
	}
}

// noRegistry is a resolver that reports no live row (the common fallback path).
func noRegistry() (ct.ActivityVerdict, bool) { return ct.ActivityVerdict{}, false }

func TestGather_registryActiveOverSettledPane(t *testing.T) {
	// Pane is settled (sticky single frame), row is Ready, but the registry
	// reports a live busy row -> working. Verdict mirrored onto Result.
	const staticPane = "❯ ready\n  -- INSERT --"
	p := &fakePaner{live: true, panes: []string{staticPane}}
	sl := &recordingSleep{}
	row := store.Session{Name: "w", State: store.Ready}

	res, err := Gather(p, sl.Sleep, staticAwaiting(false), noText, staticRegistry(ct.Active, true), "cc-w", "w", row)
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if res.State != Working || res.SubState != SubNone {
		t.Errorf("got %s/%s, want working/<none>", res.State, res.SubState)
	}
	if !res.RegistryFound || res.Registry.Activity != ct.Active {
		t.Errorf("Result registry = %v/%v, want found/Active", res.RegistryFound, res.Registry.Activity)
	}
}

func TestGather_noRegistryRowFallsBack(t *testing.T) {
	// No live registry row -> classifier uses the pane+row precedence (idle).
	const staticPane = "❯ ready\n  -- INSERT --"
	p := &fakePaner{live: true, panes: []string{staticPane}}
	sl := &recordingSleep{}
	row := store.Session{Name: "i", State: store.Ready}

	res, err := Gather(p, sl.Sleep, staticAwaiting(false), staticLastText("a reply"), noRegistry, "cc-i", "i", row)
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if res.State != Idle {
		t.Errorf("State = %s, want idle (no registry row -> fallback)", res.State)
	}
	if res.RegistryFound {
		t.Error("RegistryFound = true, want false (no live row)")
	}
}

func TestClassify_registrySignal(t *testing.T) {
	const staticPane = "❯ ready for input\n  -- INSERT --"
	const counter = "✽ Envisioning… (5s · ↓ 13 tokens · thinking with xhigh effort)"
	settled := func(rowState store.State) Inputs {
		return Inputs{
			Name: "a", Live: true,
			Frame1: staticPane, Frame2: staticPane, Frame3: staticPane, NumFrames: 3,
			Row: store.Session{State: rowState},
		}
	}
	withReg := func(in Inputs, a ct.Activity) Inputs {
		in.RegistryFound = true
		in.Registry = ct.ActivityVerdict{Activity: a}
		return in
	}

	cases := []struct {
		name    string
		in      Inputs
		want    State
		wantSub SubState
	}{
		{
			// NEW: settled pane + registry says Active -> working (no substate; pane was settled).
			name:    "settled_pane_registry_active_is_working",
			in:      withReg(settled(store.Ready), ct.Active),
			want:    Working,
			wantSub: SubNone,
		},
		{
			// NEW: settled pane + registry says WaitingForHuman -> waiting-for-human.
			name: "settled_pane_registry_waiting_is_waiting_for_human",
			in:   withReg(settled(store.Ready), ct.WaitingForHuman),
			want: WaitingForHuman,
		},
		{
			// NEW: settled pane + registry says Idle -> idle.
			name: "settled_pane_registry_idle_is_idle",
			in:   withReg(settled(store.Ready), ct.Idle),
			want: Idle,
		},
		{
			// REGRESSION GUARD: the hook-set NeedsInput row stays PRIMARY even when
			// the registry says Active — waiting-for-human wins, question preserved.
			name: "needs_input_row_beats_registry_active",
			in: func() Inputs {
				in := withReg(settled(store.NeedsInput), ct.Active)
				in.Row.PendingQuestion = "Alpha or Bravo?"
				return in
			}(),
			want: WaitingForHuman,
		},
		{
			// SUBSTATE GUARD: a live pane counter still yields working/THINKING even
			// when the registry only says Active (no substate) — the pane owns substate.
			name: "pane_counter_keeps_thinking_substate_over_registry",
			in: func() Inputs {
				in := Inputs{Name: "a", Live: true, Frame1: counter, NumFrames: 1, Row: store.Session{State: store.Working}}
				return withReg(in, ct.Active)
			}(),
			want:    Working,
			wantSub: SubThinking,
		},
		{
			// FALLBACK GUARD: when no live registry row was found, behavior is the
			// pre-change pane+row precedence (settled Ready row -> idle).
			name: "no_registry_row_falls_back_to_idle",
			in:   settled(store.Ready),
			want: Idle,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Classify(tc.in)
			if got.State != tc.want {
				t.Errorf("State = %q, want %q", got.State, tc.want)
			}
			if got.SubState != tc.wantSub {
				t.Errorf("SubState = %q, want %q", got.SubState, tc.wantSub)
			}
		})
	}
}

// TestClassify_needsInputUnregressedByRegistry pins AC(3): a hook-set NeedsInput
// row (PRIMARY signal) plus its pending question survives the registry signal in
// EVERY registry activity (Active/WaitingForHuman/Idle) and when no row is found.
func TestClassify_needsInputUnregressedByRegistry(t *testing.T) {
	const staticPane = "❯ ready\n  -- INSERT --"
	base := Inputs{
		Name: "a", Live: true,
		Frame1: staticPane, Frame2: staticPane, Frame3: staticPane, NumFrames: 3,
		Row: store.Session{State: store.NeedsInput, PendingQuestion: "Alpha or Bravo?"},
	}
	regCases := []struct {
		name  string
		found bool
		act   ct.Activity
	}{
		{"no_row", false, ct.Idle},
		{"registry_active", true, ct.Active},
		{"registry_waiting", true, ct.WaitingForHuman},
		{"registry_idle", true, ct.Idle},
	}
	for _, rc := range regCases {
		t.Run(rc.name, func(t *testing.T) {
			in := base
			in.RegistryFound = rc.found
			in.Registry = ct.ActivityVerdict{Activity: rc.act}
			got := Classify(in)
			if got.State != WaitingForHuman {
				t.Errorf("State = %q, want waiting-for-human (hook-set NeedsInput is PRIMARY)", got.State)
			}
			if got.Question != "Alpha or Bravo?" {
				t.Errorf("Question = %q, want the row's pending question (pg2-7a5b)", got.Question)
			}
		})
	}
}

func TestInputsAndResult_carryRegistryVerdict(t *testing.T) {
	in := Inputs{
		Name: "a", Live: true, Row: store.Session{State: store.Working},
		RegistryFound: true,
		Registry:      ct.ActivityVerdict{Activity: ct.Active},
	}
	res := Classify(in)
	// The verdict is mirrored onto Result for downstream reuse (pg2-yukh).
	if !res.RegistryFound {
		t.Error("RegistryFound = false, want true (mirrored from Inputs)")
	}
	if res.Registry.Activity != ct.Active {
		t.Errorf("Registry.Activity = %v, want Active (mirrored from Inputs)", res.Registry.Activity)
	}
}

// A settled errored row carries its recorded reason onto the Result; no other
// state does.
func TestClassify_errorReasonFromRow(t *testing.T) {
	const staticPane = "❯ ready for input\n  -- INSERT --"
	row := store.Session{State: store.Errored, ErrorReason: "authentication_failed: expired"}
	in := Inputs{Name: "a", Live: true, Frame1: staticPane, Frame2: staticPane, Frame3: staticPane, NumFrames: 3, Row: row}
	if got := Classify(in); got.State != Error || got.ErrorReason != row.ErrorReason {
		t.Errorf("got %+v, want error with reason %q", got, row.ErrorReason)
	}
	row.State = store.Idle
	in.Row = row
	if got := Classify(in); got.ErrorReason != "" {
		t.Errorf("idle result carried reason %q", got.ErrorReason)
	}
}
