package matterview

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// INV-MATTER-76: the fallback is the first meaningful line, cut to 120 runes.
func TestFirstMeaningfulLine(t *testing.T) {
	long := strings.Repeat("é", 130)
	for _, tc := range []struct{ name, in, want string }{
		{"plain", "Adds the flag", "Adds the flag"},
		{"trimmed", "   Adds the flag  \nmore", "Adds the flag"},
		{"empty lines", "\n\n  \nAdds the flag", "Adds the flag"},
		{"heading marks only", "##\n###  \nAdds the flag", "Adds the flag"},
		{"template heading", "## Summary\n\nAdds the flag", "Adds the flag"},
		{"template heading case", "# DESCRIPTION\n### why:\nAdds the flag", "Adds the flag"},
		{"every template word", "## Context\n## Background\n## Overview\nAdds the flag", "Adds the flag"},
		{"heading with real text", "## Retry budget\nbody", "Retry budget"},
		{"heading closing marks", "## Retry budget ##", "Retry budget"},
		{"html comment", "<!-- fill this in -->\nAdds the flag", "Adds the flag"},
		{"multi-line html comment", "<!--\nfill this in\n-->\nAdds the flag", "Adds the flag"},
		{"text after a comment close", "<!-- note --> Adds the flag\nmore", "Adds the flag"},
		{"text after a multi-line comment close", "<!--\nfill\n--> Adds the flag", "Adds the flag"},
		{"two comments then text", "<!-- a --><!-- b -->Adds the flag", "Adds the flag"},
		{"comment only line", "<!-- a -->\nAdds the flag", "Adds the flag"},
		{"horizontal rules", "---\n***\n___\nAdds the flag", "Adds the flag"},
		{"empty checkbox", "- [ ]\n- [x]  \n* [ ]\nAdds the flag", "Adds the flag"},
		{"checkbox with text kept", "- [ ] write the docs", "- [ ] write the docs"},
		{"hash that is not a heading", "#123 fixes the flag", "#123 fixes the flag"},
		{"crlf", "## Summary\r\n\r\nAdds the flag\r\nmore\r\n", "Adds the flag"},
		{"only skipped lines", "## Summary\n<!-- x -->\n---\n- [ ]\n", ""},
		{"empty", "", ""},
		{"exactly 120 runes kept", strings.Repeat("a", 120), strings.Repeat("a", 120)},
		{"130 runes cut to 119 plus ellipsis", long, strings.Repeat("é", 119) + "…"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := firstMeaningfulLine(tc.in)
			if got != tc.want {
				t.Errorf("firstMeaningfulLine(%q) = %q, want %q", tc.in, got, tc.want)
			}
			if n := utf8.RuneCountInString(got); n > 120 {
				t.Errorf("%d runes, want at most 120", n)
			}
		})
	}
}

// INV-MATTER-76: the fallback reads a pull request's body, an issue's
// description and a matter's description, and nothing for a thread or
// facts it cannot read.
func TestFallbackLine(t *testing.T) {
	for _, tc := range []struct{ name, typ, facts, want string }{
		{"pr body", "pr", `{"pr_show":{"title":"t","body":"## Summary\n\nAdds RETRY_MAX\nmore"}}`, "Adds RETRY_MAX"},
		{"pr without body", "pr", `{"pr_show":{"title":"t"}}`, ""},
		{"issue description", "issue", `{"issue_show":{"id":"ABC-9","description":"Review the wrapper"}}`, "Review the wrapper"},
		{"issue without description", "issue", `{"issue_show":{"id":"ABC-9","title":"t"}}`, ""},
		{"thread", "thread", `{"thread_show":{"text":"503s from api"}}`, ""},
		{"matter description", "matter", `{"matter":{"title":"t","description":"Adds the flag\nmore"}}`, "Adds the flag"},
		{"matter without description", "matter", `{"matter":{"title":"t"}}`, ""},
		{"unreadable facts", "pr", `not json`, ""},
		{"empty facts", "issue", ``, ""},
		{"wrong section for the type", "pr", `{"issue_show":{"description":"x"}}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := FallbackLine(tc.typ, tc.facts); got != tc.want {
				t.Errorf("FallbackLine(%q, %s) = %q, want %q", tc.typ, tc.facts, got, tc.want)
			}
		})
	}
}
