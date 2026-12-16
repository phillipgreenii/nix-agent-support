package failsig

import (
	"strings"
	"testing"
)

func TestClassifyHandbackReadsTheHandbackLineFirst(t *testing.T) {
	cases := []struct {
		name    string
		comment string
		want    Signature
	}{
		{"git-auth", "HANDBACK reason=git-auth: git push failed, the ssh agent is unreachable", GitAuth},
		{"permission-denied", "HANDBACK reason=permission-denied: gh refused the label change", PermissionDenied},
		{"needs-person", "HANDBACK reason=needs-person: the bead asks for a design choice", NeedsPerson},
		{"transient", "HANDBACK reason=transient: the registry timed out", Transient},
		{"leading blank lines", "\n\n  HANDBACK reason=git-auth: push failed\nmore text", GitAuth},
		// The stated reason outranks error text that classifies differently.
		{"stated reason beats raw text", "HANDBACK reason=needs-person: see below\nssh: Could not resolve hostname github.com", NeedsPerson},
		{"stated git-auth beats network text", "HANDBACK reason=git-auth: push failed\nConnection timed out", GitAuth},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ClassifyHandback(c.comment)
			if got.Signature != c.want {
				t.Fatalf("ClassifyHandback(%q) = %q, want %q", c.comment, got.Signature, c.want)
			}
			if !strings.HasPrefix(got.Evidence, "HANDBACK reason=") {
				t.Errorf("evidence = %q, want the HANDBACK line", got.Evidence)
			}
		})
	}
}

func TestClassifyHandbackFallsBackToRawText(t *testing.T) {
	cases := []struct {
		name    string
		comment string
		want    Signature
	}{
		{"reason other, raw git-auth text", "HANDBACK reason=other: push failed\nerror connecting with ssh-agent\nPermission denied (publickey).", GitAuth},
		{"unknown reason token", "HANDBACK reason=bogus: x\nConnection refused", GitNetwork},
		{"no handback line, raw git-auth text", "pushed and failed: Permission denied (publickey).", GitAuth},
		{"HANDBACK not on the first line is not a stated reason", "I tried.\nHANDBACK reason=needs-person: x", Unknown},
		{"plain comment", "handing this back, ran out of time", Unknown},
		{"empty", "", Unknown},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ClassifyHandback(c.comment)
			if got.Signature != c.want {
				t.Fatalf("ClassifyHandback(%q) = %q, want %q", c.comment, got.Signature, c.want)
			}
		})
	}
}

func TestClassifyHandbackEvidenceIsRedactedAndBounded(t *testing.T) {
	line := "HANDBACK reason=git-auth: token ghp_abcdefghijklmnopqrstuvwxyz0123456789ABCD " + strings.Repeat("x", 600)
	got := ClassifyHandback(line)
	if got.Signature != GitAuth {
		t.Fatalf("signature = %q, want git-auth", got.Signature)
	}
	if len(got.Evidence) > MaxEvidenceLen {
		t.Errorf("evidence len %d exceeds %d", len(got.Evidence), MaxEvidenceLen)
	}
	if strings.Contains(got.Evidence, "ghp_abcdefghijklmnopqrstuvwxyz") {
		t.Errorf("evidence leaks a token: %q", got.Evidence)
	}
}
