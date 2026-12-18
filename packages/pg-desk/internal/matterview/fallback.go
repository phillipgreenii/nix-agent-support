package matterview

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/dependency"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/matter"
)

// maxFallbackRunes is the longest fallback line; a longer line is cut to one
// rune less and ends in an ellipsis, so it stays within the bound.
const maxFallbackRunes = 120

// FallbackLine is the line of an item's own text a read row shows when the
// matter holds no note for it (docs/behavior/pg-desk/matter.md, "Reading a
// matter"): the first meaningful line of a pull request's body, an issue's
// description or a matter's description, from the item's stored facts. It is
// "" for a thread (its first line is already the title), for an item with no
// such text and for facts that cannot be read.
func FallbackLine(typ, facts string) string {
	var f struct {
		PRShow *struct {
			Body string `json:"body"`
		} `json:"pr_show"`
		IssueShow *struct {
			Description string `json:"description"`
		} `json:"issue_show"`
		Matter *struct {
			Description string `json:"description"`
		} `json:"matter"`
	}
	if json.Unmarshal([]byte(facts), &f) != nil {
		return ""
	}
	switch {
	case typ == dependency.TypePR && f.PRShow != nil:
		return firstMeaningfulLine(f.PRShow.Body)
	case typ == dependency.TypeIssue && f.IssueShow != nil:
		return firstMeaningfulLine(f.IssueShow.Description)
	case typ == matter.EntityType && f.Matter != nil:
		return firstMeaningfulLine(f.Matter.Description)
	}
	return ""
}

var (
	headingLine   = regexp.MustCompile(`^#{1,6}(?:\s+(.*))?$`)
	checkboxEmpty = regexp.MustCompile(`^[-*+]\s*\[[ xX]?\]\s*$`)
	ruleLine      = regexp.MustCompile(`^(?:-{3,}|\*{3,}|_{3,})$`)
)

// templateHeadings are the common template headings whose line says nothing
// about the item.
var templateHeadings = map[string]bool{
	"summary": true, "description": true, "context": true,
	"why": true, "background": true, "overview": true,
}

// firstMeaningfulLine is the first line of text that says something: not
// empty, not only heading marks, not a heading whose text is a template word,
// not an HTML comment, not a horizontal rule and not an empty checkbox. A
// heading with real text counts, without its marks. The line is trimmed and
// cut to maxFallbackRunes runes with an ellipsis; "" when no line qualifies.
func firstMeaningfulLine(text string) string {
	inComment := false
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if inComment {
			end := strings.Index(line, "-->")
			if end < 0 {
				continue
			}
			inComment = false
			line = strings.TrimSpace(line[end+len("-->"):])
		}
		// Drop each leading comment; text after the close marker is the line.
		for strings.HasPrefix(line, "<!--") {
			end := strings.Index(line, "-->")
			if end < 0 {
				inComment = true
				line = ""
				break
			}
			line = strings.TrimSpace(line[end+len("-->"):])
		}
		if line == "" || ruleLine.MatchString(line) || checkboxEmpty.MatchString(line) {
			continue
		}
		if m := headingLine.FindStringSubmatch(line); m != nil {
			title := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(m[1]), "#"))
			if title == "" || templateHeadings[strings.ToLower(strings.TrimRight(title, ":"))] {
				continue
			}
			line = title
		}
		if utf8.RuneCountInString(line) > maxFallbackRunes {
			line = string([]rune(line)[:maxFallbackRunes-1]) + "…"
		}
		return line
	}
	return ""
}
