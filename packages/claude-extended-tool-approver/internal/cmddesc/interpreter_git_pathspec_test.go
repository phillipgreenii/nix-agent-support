package cmddesc

import (
	"sort"
	"testing"
)

// gitReadPaths returns the read paths a git command's operands produce
// (implicit reads of "." and ".git" excluded), and whether it is sufficient.
func gitReadPaths(t *testing.T, cmd string) ([]string, bool) {
	t.Helper()
	gitSchema, ok := DefaultRegistry().Lookup("git")
	if !ok {
		t.Fatal("git not registered")
	}
	got := GenericInterpreter{}.Interpret(leaf(t, cmd), gitSchema, Context{})
	var paths []string
	for _, e := range got.Effects {
		if e.Kind == EffectPath && e.Access == AccessRead && e.Source != "implicit" {
			paths = append(paths, e.Path)
		}
	}
	sort.Strings(paths)
	return paths, got.Sufficient
}

// TestGitPathspecOperands pins which operands of the read-only git history
// verbs become path reads: pathspecs and `rev:path` blob names do, revisions,
// the grep pattern, flag values and pathspec exclusions do not.
func TestGitPathspecOperands(t *testing.T) {
	cases := []struct {
		cmd  string
		want []string
	}{
		{"git grep TODO src/main.go", []string{"src/main.go"}},
		{"git grep foo server.pem", []string{"server.pem"}},
		{"git grep .env file.log", []string{"file.log"}},
		{"git grep -e .env -- file.log", []string{"file.log"}},
		{"git grep -e foo .env", []string{".env"}},
		{"git grep TODO main -- some/path", []string{"main", "some/path"}},
		{"git grep TODO -- ~/.ssh/id_rsa", []string{"~/.ssh/id_rsa"}},
		{"git diff -- .env", []string{".env"}},
		{"git diff HEAD~1 HEAD", []string{"HEAD", "HEAD~1"}},
		{"git log -p -- .env", []string{".env"}},
		{"git log --grep='.pem'", nil},
		{"git log main..HEAD", []string{"main..HEAD"}},
		{"git show HEAD:.env", []string{".env"}},
		{"git show :.env", []string{".env"}},
		{"git show :0:.env", []string{".env"}},
		{"git show origin/main:dir/server.pem", []string{"dir/server.pem"}},
		{"git cat-file -p HEAD:server.pem", []string{"server.pem"}},
		{"git blame -L 1,5 .env", []string{".env"}},
		{"git ls-files -o -- secrets/.ssh/id_rsa", []string{"secrets/.ssh/id_rsa"}},
		{"git ls-files '*.pem'", []string{"*.pem"}},
		{"git grep x -- ':(glob)**/.env'", []string{"**/.env"}},
		{"git grep x -- ':(top,icase).env'", []string{".env"}},
		{"git grep x -- ':/.env'", []string{".env"}},
		{"git grep x -- ':(attr:foo).env'", []string{".env"}},
		// Exclusions name nothing to read.
		{"git diff -- . ':!.env'", []string{"."}},
		{"git diff -- . ':^.env'", []string{"."}},
		{"git diff -- . ':(exclude).env'", []string{"."}},
		{"git diff -- . ':(exclude,glob)**/.env'", []string{"."}},
		// After -- a colon is part of the path, not a rev:path separator.
		{"git log -- a:b", []string{"a:b"}},
		// An unterminated magic group is read as a plain path.
		{"git ls-files ':(glob'", []string{":(glob"}},
	}
	for _, c := range cases {
		got, ok := gitReadPaths(t, c.cmd)
		if !ok {
			t.Errorf("%s: insufficient, want sufficient", c.cmd)
			continue
		}
		if len(got) != len(c.want) {
			t.Errorf("%s: read paths %q, want %q", c.cmd, got, c.want)
			continue
		}
		want := append([]string(nil), c.want...)
		sort.Strings(want)
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("%s: read paths %q, want %q", c.cmd, got, want)
				break
			}
		}
	}
}

// TestGitPathspecFromFileAbstains: `:(from-file=F)` reads pathspecs from a
// file the spec cannot see, so the command is insufficient.
func TestGitPathspecFromFileAbstains(t *testing.T) {
	if _, ok := gitReadPaths(t, "git ls-files ':(from-file=list.txt)'"); ok {
		t.Error("from-file pathspec magic must be insufficient")
	}
}

// TestGitPathspecLiveOperandsStayInert: a runtime expansion is never a path
// read (the integrate-branch plugin instructs `git log -- $X`).
func TestGitPathspecLiveOperandsStayInert(t *testing.T) {
	for _, cmd := range []string{`git log -p -- "$f"`, `git log main..$B`} {
		paths, _ := gitReadPaths(t, cmd)
		if len(paths) != 0 {
			t.Errorf("%s: unexpected path reads %q", cmd, paths)
		}
	}
}
