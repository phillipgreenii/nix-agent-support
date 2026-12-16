package matter

import (
	"os"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/ticketkey"
)

// INV-MATTER-2: every accepted spelling parses to the same id; every refused
// spelling is an error.
func TestParseIDSpellings(t *testing.T) {
	ok := map[string]ID{
		"17":         17,
		"matter:17":  17,
		"MATTER:17":  17,
		"Matter:17":  17,
		" 17 ":       17,
		" matter:9 ": 9,
	}
	for in, want := range ok {
		got, err := ParseID(in)
		if err != nil || got != want {
			t.Errorf("ParseID(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{
		"0", "-1", "017", "#17", "x", "matter:", "", " ", "matter:0",
		"matter:017", "matter: 17", "1.5", "+17", "99999999999999999999",
	} {
		if got, err := ParseID(in); err == nil {
			t.Errorf("ParseID(%q) = %v, want error", in, got)
		}
	}
}

// INV-MATTER-2: output spelling.
func TestIDStrings(t *testing.T) {
	id := ID(17)
	if id.Ref() != "matter:17" || id.String() != "17" {
		t.Fatalf("Ref=%q String=%q", id.Ref(), id.String())
	}
}

// INV-MATTER-3: no id spelling is shaped like a ticket key of the shipped
// example configuration.
func TestIDNeverTicketShaped(t *testing.T) {
	raw, err := os.ReadFile("../config/testdata/config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		TicketPatterns []string `yaml:"ticket_patterns"`
	}
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.TicketPatterns) == 0 {
		t.Fatal("example config has no ticket_patterns")
	}
	for _, in := range []string{"17", "matter:17", "MATTER:17"} {
		if ticketkey.MatchesShape(in, cfg.TicketPatterns) {
			t.Errorf("%q is ticket-shaped under %v", in, cfg.TicketPatterns)
		}
	}
}

// INV-MATTER-3: a matter ref is recognized by its own spelling before any
// ticket pattern, even a pattern that would match it.
func TestParseTargetMatterBeatsTicketPattern(t *testing.T) {
	got, err := ParseTarget("matter:17", []string{"[A-Z]+:[0-9]+", "[0-9]+"})
	if err != nil || got != (Target{Type: "matter", ID: "17"}) {
		t.Fatalf("got %v, %v", got, err)
	}
}

// INV-MATTER-11, INV-MATTER-17: target types and issue-key normalization.
func TestParseTarget(t *testing.T) {
	pats := []string{"ABC-[0-9]+"}
	ok := map[string]Target{
		"issue:abc-9":     {"issue", "ABC-9"},
		"issue:ABC-9":     {"issue", "ABC-9"},
		"issue:bd-x1y":    {"issue", "bd-x1y"},
		"thread:C1/1.5":   {"thread", "C1/1.5"},
		"pr:123":          {"pr", "123"},
		"pr:acme/api#123": {"pr", "acme/api#123"},
		"matter:17":       {"matter", "17"},
		"MATTER:17":       {"matter", "17"},
		" matter:17 ":     {"matter", "17"},
	}
	for in, want := range ok {
		got, err := ParseTarget(in, pats)
		if err != nil || got != want {
			t.Errorf("ParseTarget(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	// INV-MATTER-2: a matter target takes exactly the spellings ParseID
	// takes, so a space after the colon is refused as ParseID refuses it.
	for _, in := range []string{"matter: 17 ", "matter: 17", "matter :17"} {
		if _, err := ParseID(in); err == nil {
			t.Errorf("ParseID(%q) accepted; the two parsers must agree", in)
		}
	}
	for _, in := range []string{"widget:1", "matter:017", "matter:0", "17", "", "pr:", "issue:", ":x", "matter: 17 ", "matter: 17", "matter :17"} {
		if got, err := ParseTarget(in, pats); err == nil {
			t.Errorf("ParseTarget(%q) = %v, want error", in, got)
		}
	}
	if got := (Target{"pr", "123"}).Ref(); got != "pr:123" {
		t.Errorf("Ref = %q", got)
	}
}
