// Package body owns the layout of a support-request's description: the
// sections, their order, the Reference lines and the appended sections.
package body

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// The three request kinds.
const (
	KindQuestion = "question"
	KindAction   = "action"
	KindFault    = "fault"
)

// Input holds the text of each section. Which parts a kind needs is checked by
// Render; a part the kind does not use is ignored by it.
type Input struct {
	Kind           string
	Ask            string
	Options        string
	Recommendation string
	Steps          string
	Where          string
	Success        string
	Report         string
	Evidence       string
	Preserved      string
	Context        string
	// Blocks lists the beads blocked at filing time, one Reference line each.
	Blocks []string
	// ReferenceLines are Reference lines kept verbatim (a replace keeps the
	// lines the old body held); they follow the Blocks lines.
	ReferenceLines []string
}

type section struct {
	heading  string
	text     func(Input) string
	name     string // the flag-style name of the part, used in errors
	required map[string]bool
}

// order is the layout the helper owns, in order. A section is kept for a kind
// when it is required or its text is non-empty and the kind lists it.
var order = []section{
	{
		heading: "Ask", name: "ask", text: func(i Input) string { return i.Ask },
		required: map[string]bool{KindQuestion: true, KindAction: true, KindFault: true},
	},
	{
		heading: "Options", name: "options", text: func(i Input) string { return i.Options },
		required: map[string]bool{KindQuestion: false},
	},
	{
		heading: "Recommendation", name: "recommendation", text: func(i Input) string { return i.Recommendation },
		required: map[string]bool{KindQuestion: false},
	},
	{
		heading: "Steps", name: "steps", text: func(i Input) string { return i.Steps },
		required: map[string]bool{KindAction: true},
	},
	{
		heading: "Where to run", name: "where", text: func(i Input) string { return i.Where },
		required: map[string]bool{KindAction: true},
	},
	{
		heading: "Success looks like", name: "success", text: func(i Input) string { return i.Success },
		required: map[string]bool{KindAction: true},
	},
	{
		heading: "Report back", name: "report", text: func(i Input) string { return i.Report },
		required: map[string]bool{KindAction: true},
	},
	{
		heading: "Evidence", name: "evidence", text: func(i Input) string { return i.Evidence },
		required: map[string]bool{KindFault: true},
	},
	{
		heading: "Work preserved at", name: "preserved", text: func(i Input) string { return i.Preserved },
		required: map[string]bool{KindFault: true},
	},
	{
		heading: "Context", name: "context", text: func(i Input) string { return i.Context },
		required: map[string]bool{KindQuestion: true, KindAction: true, KindFault: true},
	},
}

// PartsFor lists the names of the parts a kind accepts, in layout order.
func PartsFor(kind string) []string {
	var out []string
	for _, s := range order {
		if _, ok := s.required[kind]; ok {
			out = append(out, s.name)
		}
	}
	return out
}

// Required lists the names of the parts a kind requires, in layout order.
func Required(kind string) []string {
	var out []string
	for _, s := range order {
		if s.required[kind] {
			out = append(out, s.name)
		}
	}
	return out
}

// Render lays out the body. A required part that is empty is an error naming
// the part; an optional part that is empty is omitted, never left empty. The
// Ask is the first section; each Blocks entry becomes a Reference line.
func Render(in Input) (string, error) {
	switch in.Kind {
	case KindQuestion, KindAction, KindFault:
	default:
		return "", fmt.Errorf("unknown kind %q", in.Kind)
	}
	var parts []string
	for _, s := range order {
		req, accepted := s.required[in.Kind]
		if !accepted {
			continue
		}
		text := strings.TrimSpace(s.text(in))
		if text == "" {
			if req {
				return "", fmt.Errorf("required part %q is missing for kind %s", s.name, in.Kind)
			}
			continue
		}
		parts = append(parts, "## "+s.heading+"\n\n"+text)
	}
	if len(in.Blocks)+len(in.ReferenceLines) > 0 {
		lines := make([]string, 0, len(in.Blocks)+len(in.ReferenceLines))
		for _, id := range in.Blocks {
			lines = append(lines, referenceLine(id))
		}
		lines = append(lines, in.ReferenceLines...)
		parts = append(parts, "## Reference\n\n"+strings.Join(lines, "\n"))
	}
	return strings.Join(parts, "\n\n") + "\n", nil
}

// Append adds an `## Added <UTC date> by <who>: <heading word>` section to desc.
func Append(desc, who, heading, text string, now time.Time) string {
	desc = strings.TrimRight(desc, "\n")
	return desc + "\n\n## Added " + now.UTC().Format("2006-01-02") + " by " + who + ": " + heading +
		"\n\n" + strings.TrimSpace(text) + "\n"
}

var sendBackLine = regexp.MustCompile(`(?m)^## Added \d{4}-\d{2}-\d{2} by [^\n]+: send-back$`)

// HasSendBack reports whether desc holds a section the send-back verb wrote: a
// line of the appended-section form whose heading word is send-back.
func HasSendBack(desc string) bool { return sendBackLine.MatchString(desc) }

var appendedHeading = regexp.MustCompile(`(?m)^## Added \d{4}-\d{2}-\d{2} by ([^\n]+): (\S+)$`)

// LastAppended reads the last appended section of desc: who wrote it, its
// heading word and its text (trimmed). ok is false when desc holds none.
func LastAppended(desc string) (who, heading, text string, ok bool) {
	locs := appendedHeading.FindAllStringSubmatchIndex(desc, -1)
	if len(locs) == 0 {
		return "", "", "", false
	}
	l := locs[len(locs)-1]
	return desc[l[2]:l[3]], desc[l[4]:l[5]], strings.TrimSpace(desc[l[1]:]), true
}

func referenceLine(id string) string { return "Blocks " + id + "; this request stands alone." }

var (
	referenceHeading = regexp.MustCompile(`(?m)^## Reference[ \t]*$`)
	anyHeading       = regexp.MustCompile(`(?m)^## `)
	addedHeading     = regexp.MustCompile(`(?m)^## Added \d{4}-\d{2}-\d{2} by [^\n]+: \S+$`)
)

// splitBody cuts desc into the text before the Reference section, the Reference
// lines, and the appended sections (everything from the first appended heading
// on, or empty). A body with no Reference section has no lines.
func splitBody(desc string) (head string, refs []string, appended string) {
	rest := desc
	if loc := addedHeading.FindStringIndex(desc); loc != nil {
		rest, appended = desc[:loc[0]], desc[loc[0]:]
	}
	loc := referenceHeading.FindStringIndex(rest)
	if loc == nil {
		return rest, nil, appended
	}
	head = rest[:loc[0]]
	section := rest[loc[1]:]
	if next := anyHeading.FindStringIndex(section); next != nil {
		head += section[next[0]:]
		section = section[:next[0]]
	}
	for _, l := range strings.Split(section, "\n") {
		if t := strings.TrimSpace(l); t != "" {
			refs = append(refs, t)
		}
	}
	return head, refs, appended
}

// join lays the three parts of a split body back together.
func join(head string, refs []string, appended string) string {
	var parts []string
	if h := strings.TrimSpace(head); h != "" {
		parts = append(parts, h)
	}
	if len(refs) > 0 {
		parts = append(parts, "## Reference\n\n"+strings.Join(refs, "\n"))
	}
	if a := strings.TrimSpace(appended); a != "" {
		parts = append(parts, a)
	}
	return strings.Join(parts, "\n\n") + "\n"
}

// HasReference reports whether desc holds a Reference line for bead.
func HasReference(desc, bead string) bool {
	_, refs, _ := splitBody(desc)
	return slices.Contains(refs, referenceLine(bead))
}

// AddReference adds the Reference line for bead at the end of the Reference
// section (creating the section before the appended ones when absent). It
// returns desc unchanged when the line is already there.
func AddReference(desc, bead string) string {
	if HasReference(desc, bead) {
		return desc
	}
	head, refs, appended := splitBody(desc)
	return join(head, append(refs, referenceLine(bead)), appended)
}

// Replace renders in as a new body and keeps what the old one held of its own
// making: every Reference line and every appended section.
func Replace(old string, in Input) (string, error) {
	_, refs, appended := splitBody(old)
	in.Blocks = nil
	in.ReferenceLines = refs
	out, err := Render(in)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(appended) == "" {
		return out, nil
	}
	return out + "\n" + strings.TrimSpace(appended) + "\n", nil
}
