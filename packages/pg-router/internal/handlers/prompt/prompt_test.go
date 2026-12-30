package prompt

import (
	"strings"
	"testing"

	"github.com/phillipgreenii/pg-router/internal/handlers/item"
)

func TestRender_namedFieldsAndMetadata(t *testing.T) {
	tmpl, err := Parse("worker", "bead {{.BeadID}} in {{.WorktreeDir}} by {{.SelfLogin}}; meta {{.Item.Metadata.author}}")
	if err != nil {
		t.Fatal(err)
	}
	ctx := Context{
		Item:        item.Item{ID: "pg2-x", Metadata: map[string]any{"author": "phillipg"}},
		WorktreeDir: "/wt",
		SelfLogin:   "phillipg",
	}
	got, err := Render(tmpl, ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got != "bead pg2-x in /wt by phillipg; meta phillipg" {
		t.Fatalf("render = %q", got)
	}
}

func TestRender_missingKeyIsError(t *testing.T) {
	tmpl, err := Parse("x", "hi {{.Item.Metadata.nope}}")
	if err != nil {
		t.Fatal(err)
	}
	_, err = Render(tmpl, Context{Item: item.Item{Metadata: map[string]any{}}})
	if err == nil {
		t.Fatal("expected error on missing metadata key")
	}
}

func TestAuthorshipPreamble_present(t *testing.T) {
	p := AuthorshipPreamble()
	for _, want := range []string{"phillipg.", "git push --force", "human"} {
		if !strings.Contains(p, want) {
			t.Fatalf("preamble missing %q: %s", want, p)
		}
	}
}

func TestProtectedPathNotice_present(t *testing.T) {
	p := ProtectedPathNotice()
	for _, want := range []string{"dontAsk", ".claude/", ".claude/worktrees", "denied", "stop", "hand", "diff"} {
		if !strings.Contains(p, want) {
			t.Fatalf("protected-path notice missing %q: %s", want, p)
		}
	}
	if !strings.HasSuffix(p, "\n\n") {
		t.Fatalf("notice must end with a blank line so the task prompt starts on its own paragraph: %q", p)
	}
	if !strings.HasPrefix(p, "Scope of this note: it concerns ONLY writes under .claude/") {
		t.Fatalf("notice must open by stating its scope: %q", p)
	}
	if strings.Contains(p, "immediately") {
		t.Fatalf("notice must not read as a stop on all work: %q", p)
	}
}

func TestActorNotice(t *testing.T) {
	p := ActorNotice("pgii-pool__worker")
	if !strings.Contains(p, "--actor pgii-pool__worker") || !strings.Contains(p, "BEADS_ACTOR") || !strings.HasSuffix(p, "\n\n") {
		t.Fatalf("actor notice = %q", p)
	}
	if ActorNotice("  ") != "" {
		t.Fatal("an empty actor must add no notice")
	}
}
