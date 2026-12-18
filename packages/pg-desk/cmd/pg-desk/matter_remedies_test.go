package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

// Tests of the remedy lines and help text of the matter verbs
// (docs/behavior/pg-desk/matter.md, "Shared flags, exit codes and errors",
// INV-MATTER-53).

// The not-found remedy lists closed matters too, which the default list hides.
func TestMatterNotFoundRemedyListsClosed(t *testing.T) {
	f := newMatterFixture(t)
	s := f.fails(4, "show", "99")
	if !strings.Contains(s, "matter 99 does not exist; list them: pg-desk matter list --status all") {
		t.Errorf("remedy = %q", s)
	}
}

// The generic link refusal is one line: no cobra usage block (INV-MATTER-20).
func TestGenericLinkRefusalIsOneLine(t *testing.T) {
	f := newMatterFixture(t)
	for _, args := range [][]string{
		{"pr", "link", "add", "5", "matter:1"},
		{"pr", "link", "remove", "5", "matter:1"},
	} {
		out, errOut, code := f.run(args...)
		if code != 2 || out != "" {
			t.Fatalf("%v: exit %d stdout %q", args, code, out)
		}
		if n := strings.Count(strings.TrimRight(errOut, "\n"), "\n"); n != 0 || strings.Contains(errOut, "Usage:") {
			t.Errorf("%v: stderr must be the one refusal line, got %q", args, errOut)
		}
	}
}

// A read of a store that does not exist names the store and the command that
// creates it, once.
func TestMatterReadMissingStoreRemedy(t *testing.T) {
	f := newMatterFixture(t)
	missing := filepath.Join(t.TempDir(), "absent.db")
	deskStoreOpenReadOnly = func() (*store.Store, error) { return store.OpenReadOnly(missing) }
	for _, args := range [][]string{{"show", "1"}, {"list"}, {"history", "1"}, {"export"}} {
		s := f.fails(3, args...)
		if !strings.Contains(s, "no pg-desk store at ") || !strings.Contains(s, "pg-desk matter create --title T") {
			t.Errorf("%v: %q", args, s)
		}
		if strings.Contains(s, missing) {
			t.Errorf("%v: the seam's path is repeated in %q", args, s)
		}
	}
}

// Target errors name only what the verb accepts, with one remedy, and a PR
// page URL pasted without pr: is a PR.
func TestMatterTargetErrors(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "one")
	s := f.fails(2, "add", "1", "widget:1")
	if strings.Count(s, "; ") != 1 || strings.Contains(s, "or matter") {
		t.Errorf("unknown type: %q", s)
	}
	s = f.fails(2, "list", "--member", "widget:1")
	if strings.Count(s, "; ") != 1 || strings.Contains(s, "or matter") {
		t.Errorf("list --member unknown type: %q", s)
	}
	s = f.fails(2, "add", "1", "https://example.com/not-a-pr")
	if strings.Contains(s, "unknown target type") {
		t.Errorf("a URL is sent to the PR parser: %q", s)
	}
	for _, u := range []string{
		"https://github.com/acme/api/pull/123/files",
		"https://github.com/acme/api/pull/123/commits",
		"https://github.com/acme/api/pull/123#discussion_r1",
		"https://github.com/acme/api/pull/123/files#diff-1",
	} {
		v := f.ok("add", "1", u)
		if len(v.Changes) != 1 || !strings.HasPrefix(v.Changes[0].Ref, "pr:") || !strings.HasSuffix(v.Changes[0].Ref, "#123") {
			t.Errorf("%s: changes %v", u, v.Changes)
		}
	}
	// The untyped fallback example is not the input retyped under a wrong type.
	s = f.fails(2, "add", "1", "C1/1.5")
	if strings.Contains(s, "issue:C1/1.5") {
		t.Errorf("fallback example repeats the input: %q", s)
	}
}

// Including a matter in a matter names the commands.
func TestMatterIncludeMatterRemedyIsCommands(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "one")
	f.ok("create", "--title", "two")
	s := f.fails(2, "add", "2", "matter:1")
	if !strings.Contains(s, "pg-desk matter update <child> --parent <parent>") || !strings.Contains(s, "pg-desk matter relate <n> <m>") {
		t.Errorf("remedy = %q", s)
	}
}

// A stray argument to a verb that takes none says what to do instead of
// cobra's unknown command.
func TestMatterStrayArgumentRemedy(t *testing.T) {
	f := newMatterFixture(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"create", "My title"}, "pass the title as --title"},
		{[]string{"list", "2"}, "pg-desk matter show <n>"},
		{[]string{"export", "f"}, "--output FILE"},
	} {
		s := f.fails(2, tc.args...)
		if strings.Contains(s, "unknown command") || !strings.Contains(s, tc.want) {
			t.Errorf("%v: %q", tc.args, s)
		}
	}
}

// A matter ref that holds "; " keeps its whole text in the problem and the
// spelling in the remedy.
func TestMatterRefWithSemicolonKeepsRemedy(t *testing.T) {
	f := newMatterFixture(t)
	s := f.fails(2, "show", "1; x")
	if !strings.Contains(s, `"1; x"`) || !strings.HasSuffix(strings.TrimSpace(s), "use 17 or matter:17") {
		t.Errorf("show '1; x': %q", s)
	}
}

// An unwritable --output names the path the operator gave, not the temporary
// file next to it.
func TestMatterExportUnwritableNamesOutput(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "one")
	out := filepath.Join(t.TempDir(), "absent-dir", "x.jsonl")
	s := f.fails(3, "export", "--output", out)
	if !strings.Contains(s, out) || strings.Contains(s, ".tmp-") {
		t.Errorf("export error = %q", s)
	}
}

// The exit-code column is aligned for one- and two-digit codes, and --status
// prints its default once.
func TestMatterHelpAlignment(t *testing.T) {
	text := matterHelp(t, "add")
	if !strings.Contains(text, "\n   0  done") || !strings.Contains(text, "\n  11  conflict") {
		t.Errorf("exit codes are not aligned:\n%s", text)
	}
	for _, line := range strings.Split(matterHelp(t, "list"), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "--status") && strings.Count(line, "default") != 1 {
			t.Errorf("--status line names its default %d times: %q", strings.Count(line, "default"), line)
		}
	}
}

// An empty human list says so instead of printing nothing, and the JSON form
// stays an empty array.
func TestMatterListEmptyIsNotSilent(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "one") // the store exists
	t.Setenv(outputEnvVar, "")
	out, errOut, code := f.run("matter", "list", "--tag", "nothing-has-this")
	if code != 0 || strings.TrimSpace(out) != "no matters" {
		t.Errorf("exit %d stdout %q stderr %q", code, out, errOut)
	}
	t.Setenv(outputEnvVar, "json")
	out, _, code = f.run("matter", "list", "--tag", "nothing-has-this")
	if code != 0 || !strings.Contains(out, `"matters": []`) {
		t.Errorf("json: exit %d stdout %q", code, out)
	}
}
