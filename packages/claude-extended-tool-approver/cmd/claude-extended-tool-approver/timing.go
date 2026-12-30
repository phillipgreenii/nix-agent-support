package main

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

// Phase names of the PreToolUse hook process, in the order they complete. Each
// key marks the instant its phase completes, as milliseconds since entry to
// main ("start" is that entry, so always 0); "exit" marks the instant just
// before the process ends.
const (
	phaseStart          = "start"
	phaseVerdictWritten = "verdict_written"
	phaseEvents         = "events"
	phaseRow            = "row"
	phaseDrain          = "drain"
	phaseExit           = "exit"

	// timingEventDataKey is the key in the ceta.verdict event's data that
	// holds the phase times known when that event is written.
	timingEventDataKey = "timing_ms"
	timingStderrPrefix = "claude-extended-tool-approver: timing_ms"
)

var phaseOrder = []string{phaseStart, phaseVerdictWritten, phaseEvents, phaseRow, phaseDrain, phaseExit}

// phaseTimes records when each phase of one hook process completed. It only
// observes: nothing in it can change a verdict, a budget or an exit.
type phaseTimes struct {
	mu  sync.Mutex
	t0  time.Time
	got map[string]float64
}

func newPhaseTimes() *phaseTimes {
	p := &phaseTimes{t0: time.Now(), got: map[string]float64{}}
	p.got[phaseStart] = 0
	return p
}

// hookTimes is the process-wide recorder (one process serves one hook call).
var hookTimes = newPhaseTimes()

// mark records that the named phase completed now. The first mark of a name wins.
func (p *phaseTimes) mark(name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.got[name]; ok {
		return
	}
	p.got[name] = float64(time.Since(p.t0).Microseconds()) / 1000
}

// snapshot returns every phase time known so far, in milliseconds.
func (p *phaseTimes) snapshot() map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make(map[string]any, len(p.got))
	for k, v := range p.got {
		out[k] = v
	}
	return out
}

// line renders the known phase times as one stderr line.
func (p *phaseTimes) line() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var b strings.Builder
	b.WriteString(timingStderrPrefix)
	for _, k := range phaseOrder {
		if v, ok := p.got[k]; ok {
			fmt.Fprintf(&b, " %s=%.3f", k, v)
		}
	}
	return b.String()
}

// finish marks exit and writes the timing line to stderr.
func (p *phaseTimes) finish() {
	p.mark(phaseExit)
	fmt.Fprintln(os.Stderr, p.line())
}
