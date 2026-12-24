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

// pathEffectsOf returns the path effects (path text, dynamic) a command's
// operands produce, in order, excluding implicit ones.
func pathEffectsOf(t *testing.T, cmd, exe string) []struct {
	Path    string
	Dynamic bool
} {
	t.Helper()
	schema, ok := DefaultRegistry().Lookup(exe)
	if !ok {
		t.Fatalf("%s not registered", exe)
	}
	got := GenericInterpreter{}.Interpret(leaf(t, cmd), schema, Context{})
	var out []struct {
		Path    string
		Dynamic bool
	}
	for _, e := range got.Effects {
		if e.Kind == EffectPath && e.Source != "implicit" {
			out = append(out, struct {
				Path    string
				Dynamic bool
			}{e.Path, e.Dynamic})
		}
	}
	return out
}

// TestMixedQuotedPathOperandsResolveLikeTheShell pins that a path word with
// mixed quoting is judged as the path the shell resolves it to, never as a
// relative name that still carries its quote characters, and that a word whose
// quoting cannot be resolved exactly is dynamic (the evaluator then abstains).
func TestMixedQuotedPathOperandsResolveLikeTheShell(t *testing.T) {
	cases := []struct {
		cmd, exe string
		path     string
		dynamic  bool
	}{
		{"touch ''/etc/x", "touch", "/etc/x", false},
		{"cat ''/etc/shadow", "cat", "/etc/shadow", false},
		{"cat ''.env", "cat", ".env", false},
		{"cat '.e'nv", "cat", ".env", false},
		{`cat ""/etc/passwd`, "cat", "/etc/passwd", false},
		{"cat '/etc'/passwd", "cat", "/etc/passwd", false},
		{"cp ./a.txt --target-directory=''/etc/''", "cp", "/etc/", false},
		{"cp ./a.txt --target-directory='/etc/'", "cp", "/etc/", false},
		{`cp ./a.txt --target-directory="/etc/"`, "cp", "/etc/", false},
		{"cp ./a.txt --target-directory='/etc'\"'\"'/passwd'", "cp", "/etc'/passwd", false},
		{"cp ./a.txt --target-directory='/etc/'x'/etc/'", "cp", "/etc/x/etc/", false},
		// Controls: plain and whole-wrapped words are unchanged.
		{"cat README.md", "cat", "README.md", false},
		{"cat 'sub dir/x'", "cat", "sub dir/x", false},
		{"cp ./a.txt --target-directory=sub/", "cp", "sub/", false},
		// Unresolvable quoting is dynamic.
		{`cat "a'b"`, "cat", "a'b", true},
		{`cat a\ b`, "cat", `a\ b`, true},
	}
	for _, tc := range cases {
		effs := pathEffectsOf(t, tc.cmd, tc.exe)
		if len(effs) == 0 {
			t.Errorf("%q: no path effect", tc.cmd)
			continue
		}
		last := effs[len(effs)-1]
		if last.Path != tc.path || last.Dynamic != tc.dynamic {
			t.Errorf("%q: path %q dynamic=%v, want %q dynamic=%v", tc.cmd, last.Path, last.Dynamic, tc.path, tc.dynamic)
		}
	}
}

func TestResolveQuotePairs(t *testing.T) {
	cases := []struct {
		in, want string
		ok       bool
	}{
		{"plain", "plain", true},
		{"''/etc/x", "/etc/x", true},
		{`a"b c"d`, "ab cd", true},
		{"'a'\"b\"", "ab", true},
		{"'unbalanced", "", false},
		{`"unbalanced`, "", false},
		{`back\slash`, "", false},
		{`"has $x"`, "", false},
	}
	for _, tc := range cases {
		got, ok := resolveQuotePairs(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("resolveQuotePairs(%q) = %q,%v want %q,%v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}
