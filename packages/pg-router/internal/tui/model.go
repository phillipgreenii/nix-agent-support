// Package tui implements pg-router's operator-facing terminal UI: the
// Model/Update/View skeleton (the tea.Model interface) and Run, the
// exported entry point cmd/pg-router/tui_cmd.go hands off to (Task 4.5). This
// file carries the Model/Options types and the screen transitions driven
// purely by the poll cycle -- loading/no-core/main/quiescing. Everything
// keyboard-driven beyond the bare screen enum -- drill-down, modals, the
// gate toggle, flash, the error log -- is out of scope here; it lands in
// the sibling packets covering Tasks 4.6-4.8.
package tui

import (
	"errors"
	"io"
	"os"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/phillipgreenii/pg-router/internal/config"
	"github.com/phillipgreenii/pg-router/internal/core"
	"github.com/phillipgreenii/pg-router/internal/tui/render"
)

// coreStateStarted is the wire value of StatusReply.Core.State
// (participant.Started.String(), internal/core/core.go's composeStatusReply)
// that keeps the TUI on screenMain. Any other value -- draining, stopping,
// crashing, ... -- means the core is not fully serving, and the TUI shows
// screenQuiescing instead: a normal lifecycle phase (INV-LIFE-2), never a
// poll error [design: Task 4.5 Step 1].
const coreStateStarted = "started"

// ModalKind selects which full-screen modal is currently open while
// m.screen == screenModal (Task 4.5's screen enum names the coarse
// "a modal is open" state; ModalKind, Task 4.8's own addition, says WHICH
// one). Mirrors pa-monitor's own ModalKind (packages/pa-monitor/internal/
// tui/model.go), with ModalGates added for this package's gates modal.
//
// ModalProblems (bead pg2-5l2he) is the aggregated problems/diagnostics
// view: a superset/detail modal, additive to every mechanism above --
// nothing here replaces the banner (banner.go), the Gates modal, the
// Legend modal, or per-row drilldown.
//
// ModalActivityHistory (bead pg2-gb21e) is the Activity pane's own full
// history screen, opened by the dedicated "a" key (activityhistory.go) --
// additive the same way ModalProblems is: it does not touch the Activity
// zone's own pane rendering (panes.go's renderActivityPane), only adds a
// second, wider view onto the same underlying data.
type ModalKind int

const (
	ModalNone ModalKind = iota
	ModalHelp
	ModalLegend
	ModalGates
	ModalProblems
	ModalActivityHistory
	// ModalLogCompact is the queue-log compaction modal (bead pg2-maxn1,
	// logcompact.go): a dry run first, then a confirmed compaction.
	ModalLogCompact
)

// Options configures Run, the exported entry point cmd/pg-router/tui_cmd.go
// hands off to [design: Task 4.5 Interfaces].
type Options struct {
	// Poller is the TUI's one channel to a running core (Task 4.4). A nil
	// Poller disables polling entirely -- Init returns no command -- which
	// only matters to a test that drives Update by hand.
	Poller Poller
	// PollInterval schedules the recurring pollTickMsg tick (Task 4.2's
	// PG_ROUTER_TUI_INTERVAL, resolved by cmd/pg-router before calling Run).
	// Zero or negative disables polling, same as a nil Poller.
	PollInterval time.Duration
	// CacheDir is where Task 4.8's ErrorLogger will persist; unused before
	// then.
	CacheDir string
	// Out is the bubbletea program's output. Production leaves it nil,
	// which Run defaults to os.Stdout; a test supplies its own writer --
	// render.Detect still requires that writer to be a real terminal, so a
	// plain *bytes.Buffer makes Run fail fast on theme detection rather
	// than starting a program nothing could ever drive to completion.
	Out io.Writer
	// Version is this TUI binary's own build identifier (cmd/pg-router's
	// `version` var, main.go), named alongside the core's own reported
	// CoreInfo.Version in the [?] help modal's version pair (Task 4.8,
	// help.go). Empty falls back to "dev" -- mirrors pa-monitor's own
	// Options.Version precedent (packages/pa-monitor/internal/tui/model.go).
	Version string
}

// Model implements tea.Model: pg-router's own health grammar rendered over
// the screen enum screen.go defines. Every field here is populated
// exclusively by the poll cycle (poll.go) or a bubbletea framework message
// (tea.WindowSizeMsg) -- nothing reacts to a keypress yet.
type Model struct {
	poller       Poller
	pollInterval time.Duration
	cacheDir     string
	theme        render.Theme

	// discoveryPath is where the no-core screen says it looked for a
	// running core: the same convention core.Discover itself resolves
	// against (config.LogDir's discovery record), computed independently
	// of whichever Poller the caller wired up -- the frozen Poller
	// interface (Task 4.4) exposes no accessor for it.
	discoveryPath string

	screen        screen
	width, height int

	// polling guards against a pollTickMsg firing a second, overlapping
	// pollNow while one is still in flight (mirrors pa-monitor's own
	// update.go pollTickMsg handling).
	polling bool

	reply StatusReply
	// sinceCursor is the activity-ring cursor threaded into the next
	// Snapshot call: the previous successful reply's highest Activity Seq,
	// so a subsequent poll asks the ring for only what's new (Task 4.4
	// Interfaces).
	sinceCursor uint64

	// activityBuffer is the Activity pane's own rolling history (bead
	// pg2-gafbd): updateActivityBuffer APPENDS each successful poll's new
	// reply.Activity entries onto this slice -- deduped by Seq, trimmed to
	// activityBufferCap (panes.go) -- instead of the pane reading
	// m.reply.Activity directly, which is what let an entry flash for
	// exactly one poll cycle before m.reply got wholesale-replaced out
	// from under it. Oldest-first, matching reply.Activity's own
	// convention.
	activityBuffer []ActivityEntry
	// activityFreshFloor is the lowest Seq the MOST RECENT successful poll
	// itself contributed (updateActivityBuffer's own doc) --
	// renderActivityPane dims any buffered entry whose Seq is below it.
	// activityNoFreshEntries when that poll brought nothing new, so every
	// buffered entry -- even one added just one cycle ago -- dims.
	activityFreshFloor uint64

	// activityHistory is the Activity History modal's own content (bead
	// pg2-gb21e, activityhistory.go): the "a" key's dedicated
	// Snapshot(ctx, activityHistoryReadSince) call's Activity slice.
	// Deliberately never routed through applyPollResult/
	// updateActivityBuffer -- doing so would advance m.sinceCursor from
	// THIS reply's own Activity slice and corrupt the regular polling
	// loop's own since-cursor bookkeeping (poll.go's pollNow always
	// carries forward m.sinceCursor, never this field). nil until that
	// dedicated fetch's first result lands; renderActivityHistoryModal
	// falls back to m.activityBuffer/m.reply.Activity until then, the same
	// fallback order renderActivityZoneContent (below) already uses.
	activityHistory []ActivityEntry
	// activityHistoryDropped mirrors that SAME dedicated fetch's own
	// reply.ActivityDropped -- always false for a since=0 request per
	// activity.Ring.Read's own doc, kept here anyway so a future non-zero
	// since request from this same screen needs no new field.
	activityHistoryDropped bool

	lastErr error
	// pollErrFlagged is set by a poll failure that does NOT wrap
	// core.ErrNoRunningCore -- the poll-error zone the sibling packet
	// covering Task 4.6 renders. It never changes which screen is showing
	// [design: Task 4.5 Step 3].
	pollErrFlagged bool

	// -- Task 4.8: keybindings, gate toggle, modals, flash, error log --

	activeModal       ModalKind
	modalScrollOffset int
	// logCompact is the Compact modal's state (logcompact.go).
	logCompact logCompactState
	// preModalScreen is the screen active before a g/?/l keypress opened a
	// modal (openModal, keybindings.go), restored by esc. Modal is a peer
	// screen (screen.go's table), not nested under main -- esc must return
	// to wherever the operator actually was.
	preModalScreen screen

	// gateTogglePending is true from the moment P/R fires a ToggleGate RPC
	// until its gateToggleResultMsg (success or failure) arrives -- the
	// pending indicator, and the reason no rendered gate state changes
	// before then (no optimistic flip, ever) [design: Task 4.8 Step 1].
	gateTogglePending bool
	// gateToggleStartedAt stamps when the in-flight (or most recently
	// settled) toggle began. It is the asOf race guard's own threshold: a
	// pollResultMsg whose reply.AsOf predates it is discarded outright
	// rather than overwriting the pending/just-toggled gate state [design:
	// Task 4.8 Step 5]. Zero (its initial value) disables the guard.
	gateToggleStartedAt time.Time

	// flash / flashLevel / flashUntil back setFlash's TTL flash line
	// (flash.go): flashUntil is always armed to `now + flashTTL`, so a
	// later setFlash call can only ever push it further out, never earlier
	// [design: Task 4.8 Step 4].
	flash      string
	flashLevel FlashLevel
	flashUntil time.Time

	// errorLogger is Task 4.8's ErrorLogger (errorlog.go), lazily
	// constructed from m.cacheDir the same way pa-monitor's NewModel does.
	// nil when Options.CacheDir was empty; LogString is nil-safe either
	// way.
	errorLogger *ErrorLogger

	// clientVersion is this TUI binary's own build identifier (from
	// Options.Version, defaulting to "dev"), shown in the [?] modal's
	// version pair alongside the core's own reported CoreInfo.Version.
	clientVersion string

	// -- Task 4.7: drill-down screens + sibling stepping --

	// drillKind / drillIndex select which row screenDrillDown is currently
	// showing: drillKind picks the Listeners, Sources, or Queues slice
	// (pg2-yza6s widened this from Listeners/Sources only), drillIndex
	// is the position within it. Set by enterDrillDown (drilldown.go),
	// moved by stepSibling ([ / ]); survives a poll refresh the same way
	// the screen itself does (applyPollResult's own screenDrillDown guard,
	// below) -- only the underlying reply data changes out from under it.
	//
	// Task 4.6 delivered only PANE-level focus (focusedPane, below), never
	// a row-level cursor within a pane -- there is no keybinding anywhere
	// in this package that moves a cursor up/down inside a pane's rows.
	// Absent that, enterDrillDown always targets index 0 of the focused
	// pane's kind: the freedom-boundary call this packet makes for an
	// otherwise-undecided point [design: Task 4.7 (Binding decisions)].
	drillKind  focusableRowKind
	drillIndex int

	// focusedPane selects which of the Listeners/Sources/Queues panes is
	// the zone ladder's one FILL zone (zones.go's drop-order table: "Fill
	// (the focused pane)") -- the other two are non-fill, non-pinned
	// "unfocused panes" zones. Its zero value (paneListeners) is
	// screenMain's own starting focus. keybindings.go's tab/shift+tab
	// handlers (Model.stepFocus, pg2-ctqpj) cycle this field through the
	// three panes in Listeners -> Sources -> Queues order -- matching
	// renderMain's own visual top-to-bottom order (pg2-ygtwl) -- wrapping
	// at either end; Enter then targets whichever pane is currently
	// focused (enterDrillDown, drilldown.go); Queues is reachable and
	// focusable via tab exactly like Listeners/Sources, and (pg2-yza6s)
	// Enter on it now opens a drill-down the same way.
	focusedPane int

	// listenerCursor and sourceCursor are the selected rows of the Listeners and
	// Sources tabs (up/down, j/k). enter drills into the row under the cursor of
	// the table being shown; a poll that shrinks the table is handled where the
	// cursor is read, never by rewriting it here.
	listenerCursor int
	sourceCursor   int
}

// Pane identifies one of the three zone-ladder panes this packet renders --
// see Model.focusedPane's doc. paneCount is a sentinel (never a real pane
// id) naming how many of them stepFocus (keybindings.go) cycles through --
// declared here, beside the enum it counts, rather than as a magic 3 at the
// call site.
//
// Declared in this order -- Listeners, Sources, Queues -- to MATCH
// renderMain's own actual visual top-to-bottom order (the static tier's
// []int{paneListeners, paneSources} loop, then the dynamic tier's Queues,
// below). stepFocus (keybindings.go) cycles through these values by plain
// arithmetic (delta on the int, mod paneCount) with no separate ordering
// table of its own, so this declaration order IS the tab/shift+tab cycle
// order -- keeping the two in sync is a MUST, not a coincidence (pg2-ygtwl:
// they had drifted apart after the Task 4 two-tier redesign moved Queues
// below Sources here without this enum being reordered to match, so tab
// visited Queues before Sources even though Sources renders first).
const (
	paneListeners int = iota
	paneSources
	paneQueues
	paneCount
)

// paneActivity is not a real config-derived pane -- Activity is its own
// always-present zone in renderMain, never part of the tab/shift+tab
// pane-focus cycle and never the zone ladder's fill zone (paneCount above
// stays 3) -- but giving it a value lets unfocusedPaneDropOrder rank
// Activity's drop priority uniformly alongside the three real panes rather
// than via a hardcoded dropOrder literal at the activity zone's own call
// site (this task's two-tier redesign).
//
// Bead pg2-gb21e makes Activity focusable/openable WITHOUT folding it into
// this cycle: the dedicated "a" key (keybindings.go/activityhistory.go)
// opens its own full history screen directly, never touching m.focusedPane
// or paneCount -- the design's own freedom boundary between "fold into the
// tab cycle" and "a dedicated keybinding," resolved here in favor of the
// latter since Activity has no per-row cursor to step between the way
// Listeners/Sources/Queues do.
const paneActivity = -1

// NewModel constructs a Model in its pre-first-poll state (screenLoading).
// theme is resolved by the caller: Run detects it against the real output;
// a test may hand in any render.Theme directly.
func NewModel(opts Options, theme render.Theme) *Model {
	m := &Model{
		poller:        opts.Poller,
		pollInterval:  opts.PollInterval,
		cacheDir:      opts.CacheDir,
		theme:         theme,
		discoveryPath: core.RecordPath(config.LogDir()),
		screen:        screenLoading,
		clientVersion: opts.Version,
		// The Overview tab is showing at start (its focusable pane is Queues).
		focusedPane: paneOverview,
	}
	if m.clientVersion == "" {
		m.clientVersion = "dev"
	}
	if opts.CacheDir != "" {
		m.errorLogger = &ErrorLogger{CacheDir: opts.CacheDir, FileName: "tui-errors.log"}
	}
	return m
}

// Run is internal/tui's exported entry point: cmd/pg-router/tui_cmd.go's
// runTUI constructs Options (a real SocketPoller, the resolved poll
// interval) and hands off here rather than driving bubbletea itself
// [design: Task 4.5 Interfaces].
//
// It resolves the render theme against the actual output (opts.Out, or
// os.Stdout in production) BEFORE constructing the program: render.Detect
// refuses a non-terminal writer (colorprofile.NoTTY), which is also this
// function's only way to fail before the program ever starts.
func Run(opts Options) error {
	out := opts.Out
	if out == nil {
		out = os.Stdout
	}
	theme, err := render.Detect(out)
	if err != nil {
		return err
	}
	m := NewModel(opts, theme)
	// tea.WithAltScreen() is required (bead pg2-x9w25): without it bubbletea
	// renders inline at whatever row the cursor happened to be on, instead
	// of a fixed full-screen region starting at row 0. If the initial frame
	// is taller than the terminal's remaining visible rows below the
	// cursor, the terminal scrolls and the TOP of the frame -- the pinned
	// header/PAUSED-banner zone and its P/R keybinding hints -- is what
	// scrolls off, even when zones.go sized the frame correctly for
	// m.height. Matches pa-monitor's own precedent (packages/pa-monitor/
	// cmd/pa-monitor/tui_remote.go's tea.NewProgram(model,
	// tea.WithAltScreen())). Regression-guarded by altscreen_test.go.
	p := tea.NewProgram(m, tea.WithOutput(out), tea.WithAltScreen())
	_, err = p.Run()
	return err
}

// Init implements tea.Model. With no Poller or no positive PollInterval it
// schedules nothing -- pollNow would otherwise dereference a nil Poller.
func (m *Model) Init() tea.Cmd {
	if m.poller == nil || m.pollInterval <= 0 {
		return nil
	}
	m.polling = true
	return tea.Batch(m.pollNow(), tickCmd(m.pollInterval))
}

// Update implements tea.Model. Task 4.5 reacted only to the poll cycle
// (pollTickMsg/pollResultMsg/pollErrMsg) and tea.WindowSizeMsg; Task 4.8
// (this packet) adds the keypress dispatch (via keybindings.go's Bindings
// table) plus the gate-toggle and flash-clear messages its own handlers
// produce.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		s := msg.String()
		for _, b := range Bindings {
			for _, k := range b.Keys {
				if k == s {
					if cmd := b.Handle(m); cmd != nil {
						return m, cmd
					}
					return m, nil
				}
			}
		}
		// No matching binding -- no-op fall-through.
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
	case pollTickMsg:
		if m.polling {
			return m, tickCmd(m.pollInterval)
		}
		m.polling = true
		return m, tea.Batch(m.pollNow(), tickCmd(m.pollInterval))
	case pollResultMsg:
		m.polling = false
		m.applyPollResult(msg.reply)
	case pollErrMsg:
		m.polling = false
		m.applyPollErr(msg.err)
	case gateToggleResultMsg:
		return m, m.applyGateToggleResult(msg)
	case logCompactResultMsg:
		return m, m.applyLogCompactResult(msg)
	case activityHistoryResultMsg:
		m.applyActivityHistoryResult(msg)
	case activityHistoryErrMsg:
		m.applyActivityHistoryErr(msg)
	case flashClearMsg:
		m.applyFlashClear()
	}
	return m, nil
}

// applyPollResult advances the screen per the lifecycle table's loading/
// no-core/main/quiescing rows: any successful poll -- including the very
// first one, and including one that exits screenNoCore -- lands on
// screenMain when the core reports "started", screenQuiescing otherwise
// [design: Task 4.5 (Screen transition table); Task 4.5 Step 1].
//
// Task 4.8 adds two refinements on top of that Task 4.5 contract:
//
//   - The asOf race guard [design: Task 4.8 Step 5]: while
//     m.gateToggleStartedAt is armed (a gate toggle is in flight, or has
//     just settled), a reply whose AsOf predates it is stale relative to
//     that toggle and is discarded OUTRIGHT -- applying it would silently
//     overwrite the pending/just-toggled gate state with pre-toggle data.
//     The next poll will have caught up.
//   - A keyboard-driven screen (modal or drill-down) survives the poll
//     cycle: only the underlying reply data refreshes; the screen itself
//     is left exactly where the operator put it, never yanked back to
//     main/quiescing by the NEXT tick landing mid-interaction.
func (m *Model) applyPollResult(reply StatusReply) {
	if !m.gateToggleStartedAt.IsZero() && reply.AsOf.Before(m.gateToggleStartedAt) {
		return
	}
	m.reply = reply
	m.lastErr = nil
	m.pollErrFlagged = false
	m.advanceSinceCursor(reply)
	m.updateActivityBuffer(reply)
	if m.screen == screenModal || m.screen == screenDrillDown {
		return
	}
	if reply.Core.State == coreStateStarted {
		m.screen = screenMain
		return
	}
	m.screen = screenQuiescing
}

// advanceSinceCursor adopts the highest Activity Seq in reply as the
// cursor for the NEXT Snapshot call. reply.Activity is oldest-first (the
// ring's own Read order, internal/activity/ring.go), so the last entry (if
// any) carries the highest Seq.
func (m *Model) advanceSinceCursor(reply StatusReply) {
	if n := len(reply.Activity); n > 0 {
		m.sinceCursor = reply.Activity[n-1].Seq
	}
}

// activityNoFreshEntries is m.activityFreshFloor's sentinel meaning "this
// poll contributed nothing new" (bead pg2-gafbd): every buffered entry,
// including one added by the immediately preceding poll, is stale as of
// this render. The zero value cannot serve as that sentinel -- it instead
// means "everything is fresh" (see renderActivityPane's own doc), since no
// real Seq is ever < 1 (activity.Ring.Append starts at 1).
const activityNoFreshEntries = ^uint64(0)

// updateActivityBuffer is this bead's (pg2-gafbd) fix for the Activity
// pane's flash-then-disappear bug: it APPENDS reply.Activity's new entries
// onto m.activityBuffer rather than the pane reading m.reply.Activity
// (wholesale-replaced every poll by applyPollResult) directly.
//
// reply.Activity and m.activityBuffer are both oldest-first with Seq
// strictly increasing (activity.Ring's own invariant, unaffected by this
// bead), so comparing an incoming entry's Seq against the buffer's own
// highest already-held Seq is sufficient dedup -- no set/map needed. The
// buffer is then trimmed to activityBufferCap (panes.go) so it never grows
// unbounded.
//
// It also records activityFreshFloor: the lowest Seq THIS poll itself
// contributed, or activityNoFreshEntries when this poll brought nothing
// new. renderActivityPane dims every buffered entry below that floor --
// i.e. every entry NOT part of the immediately preceding poll -- which is
// this bead's "still fresh" threshold of one poll interval [design: bead
// pg2-gafbd fix, "dim ... once it passes a still fresh threshold"].
func (m *Model) updateActivityBuffer(reply StatusReply) {
	highest := uint64(0)
	if n := len(m.activityBuffer); n > 0 {
		highest = m.activityBuffer[n-1].Seq
	}
	freshFloor := activityNoFreshEntries
	for _, e := range reply.Activity {
		if e.Seq <= highest {
			continue // already buffered (or a replayed/out-of-order reply) -- skip rather than duplicate
		}
		m.activityBuffer = append(m.activityBuffer, e)
		highest = e.Seq
		if freshFloor == activityNoFreshEntries {
			freshFloor = e.Seq
		}
	}
	if over := len(m.activityBuffer) - activityBufferCap; over > 0 {
		m.activityBuffer = m.activityBuffer[over:]
	}
	m.activityFreshFloor = freshFloor
}

// applyPollErr implements the no-core transition and the poll-error flag
// [design: Task 4.5 Step 3]: a pollErrMsg wrapping core.ErrNoRunningCore (a
// Dial failure, per the lifecycle table's no-core row) moves to
// screenNoCore; any other failure leaves the screen exactly where it was
// and only flags the poll-error zone (rendered by the sibling packet
// covering Task 4.6).
func (m *Model) applyPollErr(err error) {
	m.lastErr = err
	if errors.Is(err, core.ErrNoRunningCore) {
		m.screen = screenNoCore
		m.pollErrFlagged = false
		return
	}
	m.pollErrFlagged = true
}

// View implements tea.Model. The width==0 guard reuses pa-monitor's own
// pre-first-WindowSizeMsg contract (packages/pa-monitor/internal/tui/
// view.go); screenLoading renders the same literal regardless of width
// [design: Task 4.5 Step 4]. screenMain renders the real pinned zone
// ladder/banner/dashboard panes (Task 4.6) via renderMain; screenDrillDown
// renders the full-screen detail view + breadcrumb (Task 4.7's own
// renderDrillDown). screenModal routes to real content (help.go's
// renderModal): Task 4.8's own modals.
func (m *Model) View() string {
	if m.width == 0 || m.screen == screenLoading {
		return "loading…"
	}
	switch m.screen {
	case screenNoCore:
		return noCoreMessage(m.discoveryPath, m.lastErr, m.theme, m.width, m.height)
	case screenQuiescing:
		return "pg-router: quiescing (core.state != \"started\")"
	case screenModal:
		return m.renderModal()
	case screenMain:
		return m.renderMain()
	case screenDrillDown:
		return m.renderDrillDown()
	default:
		return "loading…"
	}
}

// renderMain composes screenMain for the current tab (tabs.go): the pinned top
// zone and tab bar, the droppable attention/poll-error/log-limit lines, then the
// tab's content, then the pinned footer, all through layoutZones, so the SAME
// drop and shrink rules zones_test.go exercises also govern the real screen.
//
//   - Overview: the Gates summary (shrinkable), Queues (the fill zone) and
//     Activity (shrinkable).
//   - Listeners and Sources: that one table is the fill zone and takes the whole
//     body.
//
// The focused pane is always the fill zone and the other zones shrink or drop
// before it does (layoutZones), so the focused pane is never the one collapsed.
func (m *Model) renderMain() string {
	now := time.Now()
	// Queues and Activity say dispatch is halted only when every dispatching role is
	// held; the per-row gated markers say which ones are held.
	gated := allRolesHeld(m.reply)
	gates := buildGateIndex(m.reply)

	top := renderTopZone(topZoneData{
		clientVersion: m.clientVersion,
		reply:         m.reply,
		quiescing:     m.screen == screenQuiescing,
		width:         m.width,
		theme:         m.theme,
	})
	footer := m.renderFooter(now)

	zones := []zoneSpec{
		{name: "top", content: top, pinned: true},
		{name: "tabs", content: renderTabBar(gates, m.focusedPane, m.theme), pinned: true},
	}
	if a := attentionLine(m.reply, m.clientVersion, m.theme); a != "" {
		zones = append(zones, zoneSpec{name: "attention", content: a, dropOrder: 1})
	}
	if p := pollErrorZone(m.pollErrFlagged, m.lastErr, m.theme); p != "" {
		zones = append(zones, zoneSpec{name: "poll-error", content: p, dropOrder: 2})
	}
	if z := logLimitZone(m.reply.QueueLog, m.width, m.theme); z != "" {
		zones = append(zones, zoneSpec{name: "log-limit", content: z, dropOrder: logLimitDropOrder})
	}

	// The fill zone is rendered by renderPaneContent with the REAL height
	// layoutZones hands it (bug fix pg2-zxf3d: a precomputed, height-oblivious
	// string is never the fill zone's content). renderFill(0) is the unbounded
	// natural height layoutZones asks for.
	fillPane := m.focusedPane
	fill := zoneSpec{
		name: paneName(fillPane),
		fill: true,
		renderFill: func(height int) string {
			return m.renderPaneContent(fillPane, gated, now, height)
		},
	}
	switch tabOf(m.focusedPane) {
	case tabListeners, tabSources:
		zones = append(zones, fill)
	default: // Overview
		gatesBlock := renderGatesBlock(gates, render.EffectiveWidth(m.width), m.theme)
		zones = append(
			zones,
			zoneSpec{
				name: "gates", content: gatesBlock, dropOrder: 3, minLines: 4,
				renderClamped: func(n int) string { return clampBlock(gatesBlock, n) },
			},
			fill,
		)
		activity := m.renderActivityZoneContent(gated)
		zones = append(zones, zoneSpec{
			name: "activity", content: activity, dropOrder: unfocusedPaneDropOrder(paneActivity), minLines: 4,
			renderClamped: func(n int) string { return clampBlock(activity, n) },
		})
	}

	zones = append(zones, zoneSpec{name: "footer", content: footer, pinned: true})

	return layoutZones(zones, render.EffectiveWidth(m.width), m.height)
}

// renderActivityZoneContent applies the three-way empty-state precedence to
// the Activity pane: suppressed while gated (dispatch halted), "No activity
// yet." otherwise when empty [design: Task 4.6 Step 6].
//
// Renders from m.activityBuffer -- the rolling history updateActivityBuffer
// maintains (bead pg2-gafbd) -- rather than m.reply.Activity directly, so
// an entry keeps showing (dimmed once stale) across poll cycles that bring
// no new activity instead of flashing for a single cycle. A nil buffer (no
// poll has yet gone through the real Update/applyPollResult path -- true
// only for pre-existing tests that set m.reply directly to exercise
// unrelated rendering concerns, never for a real Run) falls back to
// m.reply.Activity itself, rendered fully fresh (m.activityFreshFloor is
// also still its zero value in that case): with no prior poll to compare
// against, nothing is yet "stale".
func (m *Model) renderActivityZoneContent(gated bool) string {
	activity := m.activityBuffer
	if activity == nil {
		activity = m.reply.Activity
	}
	es := resolveEmptyState(false, gated, len(activity) == 0)
	return renderActivityPane(activity, m.reply.ActivityDropped, emptyStateText(es, "No activity yet."), m.activityFreshFloor, m.theme)
}

// renderPaneContent renders one of the three Listeners/Queues/Sources
// panes' content. Listeners/Sources are config-derived: never suppressed,
// only dimmed while gated (dimIfPaused). Queues is activity-adjacent (a
// depth is meaningless while dispatch is halted) and IS suppressed while
// gated, per resolveEmptyState's own doc [design: Task 4.6 Step 6; §5
// Derived health].
//
// maxLines is the total rendered line budget when p is the zone ladder's
// fill zone (m.focusedPane) -- renderMain's caller passes the REAL height
// concatZones (zones.go) handed the renderFill closure, threaded straight
// through to renderListenersPane/renderQueuesPane/renderSourcesPane (see
// their own docs for how they honor it). 0 means unbounded -- every
// UNFOCUSED pane render (its content is a fixed zoneSpec.content, never a
// height-bounded fill zone) [design: bead pg2-zxf3d fix; pg2-x9w25
// regression].
func (m *Model) renderPaneContent(p int, gated bool, now time.Time, maxLines int) string {
	tier := render.Tier(m.width)
	// width is the pane box's own available budget: panes are stacked
	// vertically (zones.go), never side-by-side, so each one may use the
	// full terminal width for itself -- threaded into the renderers so
	// their columns can widen past the tier's declared minimums instead
	// of always truncating to them [pg2-hlpuv].
	width := render.EffectiveWidth(m.width)
	title := paneTitle(p)
	if p == m.focusedPane {
		title += " (focused)"
	}
	switch p {
	case paneListeners:
		es := resolveEmptyState(false, false, len(m.reply.Listeners) == 0)
		// Not dimmed while gated: each held role carries its own "gated" marker,
		// and dimming the whole pane hid exactly that signal.
		return renderListenersPaneGated(m.reply.Listeners, tier, width, m.theme, emptyStateText(es, "(no listeners configured)"), title, m.reply.UnmatchedBindings, maxLines, buildGateIndex(m.reply), m.cursorFor(len(m.reply.Listeners), m.listenerCursor))
	case paneQueues:
		es := resolveEmptyState(false, gated, len(m.reply.Queues) == 0)
		return renderQueuesPane(m.reply.Queues, width, emptyStateText(es, "No events queued."), title, maxLines)
	case paneSources:
		es := resolveEmptyState(false, false, len(m.reply.Sources) == 0)
		return renderSourcesPaneGated(m.reply.Sources, now, width, m.theme, emptyStateText(es, "(no sources configured)"), title, maxLines, buildGateIndex(m.reply), m.cursorFor(len(m.reply.Sources), m.sourceCursor))
	default:
		return ""
	}
}

// paneName/paneTitle name a pane zone for the zone ladder / its rendered
// box title respectively.
func paneName(p int) string {
	switch p {
	case paneListeners:
		return "listeners"
	case paneQueues:
		return "queues"
	case paneSources:
		return "sources"
	default:
		return "pane"
	}
}

func paneTitle(p int) string {
	switch p {
	case paneListeners:
		return "Listeners"
	case paneQueues:
		return "Queues"
	case paneSources:
		return "Sources"
	default:
		return ""
	}
}

// unfocusedPaneDropOrder ranks every non-focused pane's drop priority under
// height pressure (this task's two-tier redesign): Activity drops first
// (1), then Queues (2); Listeners/Sources -- the static tier -- never drop
// before both dynamic-tier panes are already gone (3) [design: Task 4:
// Two-tier layout (static above dynamic), Step 3].
func unfocusedPaneDropOrder(p int) int {
	switch p {
	case paneActivity:
		return 1
	case paneQueues:
		return 2
	default:
		return 3
	}
}

// renderFooter composes the pinned footer's keybinding hints (left) and
// the liveness readout -- last-poll clock + connection dot (right),
// matching the design's own mockups. An active flash (flash.go) replaces
// the keybinding hints on the left, same as the hint/flash precedence
// model.go's sibling files already establish for the footer's left column.
func (m *Model) renderFooter(now time.Time) string {
	w := render.EffectiveWidth(m.width)
	left := " [1-3/tab] tabs  [↑↓] row  [enter] details  [g] gates  [l] legend  [!] problems  [?] help  [q] quit"
	if flash := m.flashText(w); flash != "" {
		left = " " + flash
	}
	right := lastPollClock(m.reply.AsOf, now) + " " + connectionDot(m.reply.AsOf, now, m.pollInterval, m.theme) + " "
	return justifyFooter(left, right, w)
}
