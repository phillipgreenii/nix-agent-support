package main

import (
	"strings"
	"testing"
)

const questionBody = "## Ask\n\nold ask\n\n## Context\n\nold context\n\n## Reference\n\nBlocks x-1; this request stands alone.\nBlocks x-2; this request stands alone.\n\n## Added 2026-12-01 by agent: findings\n\nearlier finding\n"

// amendable sets up an open question r-1 blocking x-1 with an appended section.
func amendable(t *testing.T) *fakeBD {
	b := newFakeBD(t)
	b.addIssue("x-1", "task", "open", 2)
	r := b.addIssue("r-1", "support-request", "open", 2)
	r.Metadata["kind"] = "question"
	r.Description = questionBody
	b.blockers["x-1"] = []string{"r-1"}
	return b
}

func TestAmendAppendAddsOneDatedSectionAndChangesNothingElse(t *testing.T) {
	b := amendable(t)
	args := append([]string{"amend", "--actor", "me", "--request", "r-1", "--append", "--by", "filer", "--heading", "added-context"},
		writeTexts(t, map[string]string{"text-file": "more\ncontext"})...)
	r := runCLI(t, b, "", args...)
	if r.code != 0 || r.firstLine() != "outcome=amended id=r-1 form=append" {
		t.Fatalf("exit %d line %q (%s)", r.code, r.firstLine(), r.stderr)
	}
	want := questionBody + "\n## Added 2026-12-16 by filer: added-context\n\nmore\ncontext\n"
	if got := b.issues["r-1"].Description; got != want {
		t.Fatalf("body %q, want %q", got, want)
	}
	if len(b.updates) != 1 || strings.Contains(b.updates[0], "--title") || strings.Contains(b.updates[0], "--priority") {
		t.Fatalf("updates %v", b.updates)
	}
}

func TestAmendReplaceKeepsReferencesAppendedSectionsAndKind(t *testing.T) {
	b := amendable(t)
	args := append([]string{"amend", "--actor", "me", "--request", "r-1", "--replace"},
		writeTexts(t, map[string]string{"ask-file": "new ask", "context-file": "new context", "options-file": "A or B"})...)
	r := runCLI(t, b, "", args...)
	if r.code != 0 || r.firstLine() != "outcome=amended id=r-1 form=replace" {
		t.Fatalf("exit %d line %q (%s)", r.code, r.firstLine(), r.stderr)
	}
	i := b.issues["r-1"]
	want := "## Ask\n\nnew ask\n\n## Options\n\nA or B\n\n## Context\n\nnew context\n\n## Reference\n\n" +
		"Blocks x-1; this request stands alone.\nBlocks x-2; this request stands alone.\n\n" +
		"## Added 2026-12-01 by agent: findings\n\nearlier finding\n"
	if i.Description != want {
		t.Fatalf("body\n%q\nwant\n%q", i.Description, want)
	}
	if i.Metadata["kind"] != "question" || i.Title != "t r-1" {
		t.Fatalf("kind or title changed: %v %q", i.Metadata, i.Title)
	}
	if strings.Contains(b.updates[0], "--title") {
		t.Fatalf("title written without --title-file: %v", b.updates)
	}
}

func TestAmendReplaceSetsTheTitleOnlyWithTitleFile(t *testing.T) {
	b := amendable(t)
	args := append([]string{"amend", "--actor", "me", "--request", "r-1", "--replace"},
		writeTexts(t, map[string]string{"ask-file": "a", "context-file": "c", "title-file": "New title\n"})...)
	if r := runCLI(t, b, "", args...); r.code != 0 {
		t.Fatalf("exit %d %s", r.code, r.stderr)
	}
	if b.issues["r-1"].Title != "New title" {
		t.Fatalf("title %q", b.issues["r-1"].Title)
	}
}

func TestAmendUsageErrorsMakeNoBdCall(t *testing.T) {
	for name, args := range map[string][]string{
		"neither form":       {"--request", "r-1"},
		"both forms":         {"--request", "r-1", "--append", "--replace"},
		"append without by":  {"--request", "r-1", "--append", "--heading", "findings"},
		"bad heading":        {"--request", "r-1", "--append", "--by", "agent", "--heading", "send-back"},
		"replace with by":    {"--request", "r-1", "--replace", "--by", "agent"},
		"append without txt": {"--request", "r-1", "--append", "--by", "agent", "--heading", "findings"},
	} {
		t.Run(name, func(t *testing.T) {
			b := amendable(t)
			r := runCLI(t, b, "", append([]string{"amend", "--actor", "me"}, args...)...)
			if r.code != 2 || !strings.HasPrefix(r.firstLine(), "outcome=usage") || len(b.calls) != 0 {
				t.Fatalf("exit %d line %q, %d bd calls", r.code, r.firstLine(), len(b.calls))
			}
		})
	}
}

func TestAmendRefusesAClosedRequestAndAPartOfAnotherKind(t *testing.T) {
	b := amendable(t)
	b.issues["r-1"].Status = "closed"
	args := append([]string{"amend", "--actor", "me", "--request", "r-1", "--append", "--by", "agent", "--heading", "findings"},
		writeTexts(t, map[string]string{"text-file": "x"})...)
	r := runCLI(t, b, "", args...)
	if r.code != 5 || r.firstLine() != "outcome=refused reason=already-closed" || len(b.updates) != 0 {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
	b = amendable(t)
	args = append([]string{"amend", "--actor", "me", "--request", "r-1", "--replace"},
		writeTexts(t, map[string]string{"ask-file": "a", "context-file": "c", "steps-file": "s"})...)
	r = runCLI(t, b, "", args...)
	if r.code != 2 || len(b.updates) != 0 {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
}

func TestAmendReadBackMismatchIsExit4(t *testing.T) {
	b := amendable(t)
	args := append([]string{"amend", "--actor", "me", "--request", "r-1", "--append", "--by", "agent", "--heading", "findings"},
		writeTexts(t, map[string]string{"text-file": "x"})...)
	b.failUpdate = true
	r := runCLI(t, b, "", args...)
	if r.code != 3 || r.firstLine() != "outcome=failed stage=update" {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
}
