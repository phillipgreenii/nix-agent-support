package beads

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/phillipgreenii/pg-router/internal/handlers/parknote"
)

// Bounds on copied evidence (INV-CCH-46): each copied text part is cut at
// MaxTextBytes and ends with TruncatedMarker when cut; at most
// parknote.MaxSubjects commit subjects and parknote.MaxFiles changed file names
// are copied, and a list that was cut ends with one line saying how many more.
const (
	MaxTextBytes    = 2000
	TruncatedMarker = "[truncated]"
)

// Bound cuts s at MaxTextBytes (on a rune boundary) and ends it with
// TruncatedMarker when it was cut.
func Bound(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= MaxTextBytes {
		return s
	}
	cut := MaxTextBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + " " + TruncatedMarker
}

// notAvailable is the one line a part that could not be read becomes.
func notAvailable(part string) string { return part + ": not available" }

// SessionFacts are the facts about one stopped session that the session
// evidence names. A zero or empty field is a part that could not be read and
// renders as one line saying so; nothing here ever fails the filing.
type SessionFacts struct {
	ID, Role string
	// Started and LastTranscript are the session's start and the time its
	// transcript was last written (zero when unknown).
	Started, LastTranscript time.Time
	CloseReason             string
	ExitFacts               string
	Signature               string
	SignatureEvidence       string
	LastAssistant           string
	LastToolName            string
	LastToolInput           string
	// LastToolReturned is whether the last tool call had returned (nil when
	// not known).
	LastToolReturned *bool
}

func fmtTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// SessionEvidence renders the shared session evidence of one stopped session:
// id and role, when it started and when its transcript was last written, the
// close reason and exit facts, the failure signature with its evidence text,
// the last assistant message, and the last tool call with whether it had
// returned. Every text part is bounded and every part that cannot be read is
// one line saying so.
func SessionEvidence(f SessionFacts) string {
	var b strings.Builder
	line := func(label, val string) {
		if strings.TrimSpace(val) == "" {
			b.WriteString("- " + notAvailable(label) + "\n")
			return
		}
		b.WriteString("- " + label + ": " + Bound(val) + "\n")
	}
	line("session", strings.TrimSpace(f.ID+" role "+f.Role))
	line("started", fmtTime(f.Started))
	line("transcript last written", fmtTime(f.LastTranscript))
	line("close reason", f.CloseReason)
	line("exit facts", f.ExitFacts)
	sig := f.Signature
	if sig != "" && strings.TrimSpace(f.SignatureEvidence) != "" {
		sig += " (" + Bound(f.SignatureEvidence) + ")"
	}
	line("failure signature", sig)
	line("last assistant message", f.LastAssistant)
	switch f.LastToolName {
	case "":
		b.WriteString("- " + notAvailable("last tool call") + "\n")
	default:
		ret := "not known whether it returned"
		if f.LastToolReturned != nil {
			ret = "it had not returned"
			if *f.LastToolReturned {
				ret = "it had returned"
			}
		}
		in := ""
		if strings.TrimSpace(f.LastToolInput) != "" {
			in = " with input " + Bound(f.LastToolInput)
		}
		b.WriteString("- last tool call: " + f.LastToolName + in + "; " + ret + "\n")
	}
	return b.String()
}

// WorkEvidence renders the work facts a responder with no checkout needs: for
// each worktree or branch the stopped session left, its location, commits
// ahead and dirty state, plus the commit subjects and changed files, bounded.
func WorkEvidence(e parknote.Evidence) string {
	var b strings.Builder
	if len(e.Works) == 0 {
		fmt.Fprintf(&b, "- none found (searched: %s)\n", orNoneDir(e.Searched))
	}
	for _, w := range e.Works {
		b.WriteString("- " + parknote.Describe(w, e.Primary) + "\n")
		if w.CommitsNote != "" {
			b.WriteString("  - " + notAvailable("commit subjects") + "\n")
		}
		for _, s := range w.Commits {
			b.WriteString("  - commit: " + Bound(s) + "\n")
		}
		if more := w.Ahead - len(w.Commits); w.AheadKnown && more > 0 && len(w.Commits) > 0 {
			fmt.Fprintf(&b, "  - and %d more\n", more)
		}
		if w.FilesNote != "" {
			b.WriteString("  - " + notAvailable("changed files") + "\n")
		}
		for _, f := range w.Files {
			b.WriteString("  - file: " + Bound(f) + "\n")
		}
		if more := w.FilesTotal - len(w.Files); more > 0 {
			fmt.Fprintf(&b, "  - and %d more\n", more)
		}
	}
	for _, p := range e.Problems {
		fmt.Fprintf(&b, "- (not determined: %s)\n", p)
	}
	return b.String()
}

func orNoneDir(dirs []string) string {
	if len(dirs) == 0 {
		return "no directory known"
	}
	return strings.Join(dirs, ", ")
}

// StopContent is what a stop case contributes to the request's body. The
// primitive adds the freshness line, the stopped bead's reference, the closing
// sentence and, on a repeat, the recount of the earlier request.
type StopContent struct {
	// Ask is the one-line ask; it is the request's title and the body's first
	// section. Empty means DefaultAsk(cause).
	Ask string
	// Evidence is the cause's evidence: the session evidence of each stopped
	// session and what is particular to the cause (the limit hit, the wait
	// bound, the pending tool call, ...). Required for a fault.
	Evidence string
	// Work is the work evidence (WorkEvidence). Required for a fault.
	Work string
	// Options holds a question's options with a pro and a con each, with no
	// recommendation. Required for a question.
	Options string
}

// Freshness is the mechanical freshness line of a fault: code runs no probe,
// so the line says so and gives the bead's status, assignee and labels as read
// at filing.
func Freshness(iss Issue) string {
	assignee := iss.Assignee
	if assignee == "" {
		assignee = "none"
	}
	labels := strings.Join(iss.Labels, ", ")
	if labels == "" {
		labels = "none"
	}
	return fmt.Sprintf("Freshness: not probed; filed by router code; the bead's status was %s, assignee %s, labels %s, as read at filing.",
		orDash(iss.Status), assignee, labels)
}

func orDash(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

// earlierResponse is the earlier same-cause request a repeat recounts.
type earlierResponse struct {
	ID, Ask, Response string
}

// section headings of the helper's layout, in its order, per kind. The Go
// renderer MUST reproduce the helper's layout (packages/support-request,
// internal/body); the equivalence test of the integration packet holds it.
type bodyParts struct {
	Ask, Options, Evidence, Preserved, Context string
	Blocks                                     []string
}

func renderBody(kind string, p bodyParts) (string, error) {
	type sec struct {
		heading, text string
		required      bool
		accepted      bool
	}
	fault, question := kind == KindFault, kind == KindQuestion
	if !fault && !question {
		return "", fmt.Errorf("unknown kind %q", kind)
	}
	secs := []sec{
		{"Ask", p.Ask, true, true},
		{"Options", p.Options, false, question},
		{"Evidence", p.Evidence, true, fault},
		{"Work preserved at", p.Preserved, true, fault},
		{"Context", p.Context, true, true},
	}
	var parts []string
	for _, s := range secs {
		if !s.accepted {
			continue
		}
		text := strings.TrimSpace(s.text)
		if text == "" {
			if s.required {
				return "", fmt.Errorf("required part %q is missing for kind %s", strings.ToLower(s.heading), kind)
			}
			continue
		}
		parts = append(parts, "## "+s.heading+"\n\n"+text)
	}
	if len(p.Blocks) > 0 {
		lines := make([]string, 0, len(p.Blocks))
		for _, id := range p.Blocks {
			lines = append(lines, "Blocks "+id+"; this request stands alone.")
		}
		parts = append(parts, "## Reference\n\n"+strings.Join(lines, "\n"))
	}
	return strings.Join(parts, "\n\n") + "\n", nil
}

// renderStopBody renders the body of a request for the stop in the helper's
// layout: the ask first; a fault's evidence (with the freshness line), the work
// preserved and the context; the stopped bead named by id and title only; the
// closing sentence; and, on a repeat, the earlier ask and response recounted.
func renderStopBody(cause StopCause, bead Issue, c StopContent, earlier *earlierResponse) (string, error) {
	closing, err := closingSentence(cause)
	if err != nil {
		return "", err
	}
	kind := KindFor(cause)
	ask := strings.TrimSpace(c.Ask)
	if ask == "" {
		ask = DefaultAsk(cause)
	}
	ctx := []string{fmt.Sprintf("Stopped bead: %s (%s).", bead.ID, oneLine(bead.Title))}
	if earlier != nil {
		ctx = append(ctx,
			fmt.Sprintf("This is a repeat: an earlier request for the same cause (%s) asked: %s", earlier.ID, Bound(earlier.Ask)),
			"The response was: "+Bound(earlier.Response),
			"What changed: the same stop happened again; the evidence above is the new stop's.")
	}
	ctx = append(ctx, closing)
	p := bodyParts{Ask: ask, Options: c.Options, Context: strings.Join(ctx, "\n\n"), Blocks: []string{bead.ID}}
	if kind == KindFault {
		p.Evidence = Freshness(bead) + "\n\n" + strings.TrimSpace(c.Evidence)
		if strings.TrimSpace(c.Evidence) == "" {
			p.Evidence = ""
		}
		p.Preserved = c.Work
	}
	return renderBody(kind, p)
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
