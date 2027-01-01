package buildtools

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/x/gitfixture"
	"github.com/phillipgreenii/x/gittest"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/configrules"
)

const (
	markerPath = "scripts/check-marker.sh"
	commonPath = "common/just"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func resolved(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// runnerConfig is a runner entry for `just` with the roots given.
func runnerConfig(roots ...string) configrules.BuildtoolsConfig {
	return configrules.BuildtoolsConfig{
		ValueFlags:   map[string][]string{"just": {"-f", "--justfile", "-d", "--working-directory", "--color"}},
		AllowedFlags: map[string][]string{"just": {"--quiet", "--dry-run"}},
		RecipeRunners: []configrules.RecipeRunner{{
			Tool: "just", Roots: roots, HumanFlag: "--i-am-a-human",
			Requires:      []configrules.RecipeRequirement{{IfExists: commonPath, Exists: markerPath}},
			ExcludedVerbs: []string{"dev-run", "shell-app"},
			AllowedEnv:    []string{"CLUSTER", "TMPDIR", "FORCE"},
		}},
	}
}

// repoFixture is a git repository that holds a justfile and the marker.
func repoFixture(t *testing.T, marker bool) string {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	dir := resolved(t, gittest.New(t, gitfixture.RepoOptions{}).Dir)
	write(t, filepath.Join(dir, "justfile"), "build:\n\ttrue\n")
	write(t, filepath.Join(dir, commonPath), "")
	if marker {
		write(t, filepath.Join(dir, markerPath), "")
	}
	return dir
}

func evalCmd(t *testing.T, r *Rule, cwd, cmd string) (hookio.RuleResult, error) {
	t.Helper()
	return r.Evaluate(&hookio.HookInput{ToolName: "Bash", CWD: cwd, ToolInput: mustJSON(map[string]string{"command": cmd})})
}

// want is "approved" or a slug of the refusals.
func check(t *testing.T, r *Rule, cwd, cmd, want string) {
	t.Helper()
	res, err := evalCmd(t, r, cwd, cmd)
	if want == "approved" {
		if err != nil || res.Decision != hookio.Approve || !strings.HasPrefix(res.Reason, "recipe-runner/approved: ") {
			t.Errorf("%q: got %v %q err=%v, want recipe-runner/approved", cmd, res.Decision, res.Reason, err)
		}
		return
	}
	if !errors.Is(err, hookio.ErrRefused) || res.Decision != hookio.NoOpinion || !strings.HasPrefix(res.Reason, "recipe-runner/"+want+": ") {
		t.Errorf("%q: got %v %q err=%v, want refusal recipe-runner/%s", cmd, res.Decision, res.Reason, err, want)
	}
}

func TestRecipeRunner_Table(t *testing.T) {
	repo := repoFixture(t, true)
	sub := filepath.Join(repo, "sub")
	write(t, filepath.Join(sub, "x"), "")
	outside := resolved(t, t.TempDir())
	write(t, filepath.Join(outside, "justfile"), "build:\n")
	bare := resolved(t, t.TempDir()) // a directory with no justfile anywhere above
	r := New(testPE(), runnerConfig(repo))

	cases := []struct{ name, cwd, cmd, want string }{
		// approved
		{"recipe", repo, "just build", "approved"},
		{"from a subdirectory", sub, "just build", "approved"},
		{"absolute path of the tool", repo, "/usr/bin/just build", "approved"},
		{"two recipes in one call", repo, "just build test", "approved"},
		{"allowed flag", repo, "just --quiet build", "approved"},
		{"flag with a resolved value", repo, "c=never; just --color $c build", "approved"},
		{"shell variable the call does not use", repo, "W=/x; just build", "approved"},
		{"quoted index", repo, "just terraform plan -target='a.b[\"c\"]'", "approved"},
		{"braces that do not expand", repo, "just build {} {x}", "approved"},
		{"-f", repo, "just -f " + repo + "/justfile build", "approved"},
		{"-f relative", sub, "just -f ../justfile build", "approved"},
		{"-f wins over -d", repo, "just -f " + repo + "/justfile -d " + outside + " build", "approved"},
		{"allowed env on the leaf", repo, "FORCE=1 just build", "approved"},
		{"exported allowed env", repo, "export CLUSTER=a; just build", "approved"},
		{"variable argument", repo, "x=ok; just build $x", "approved"},
		{"for list", repo, "for f in a b; do just build $f; done", "approved"},
		{"bare", repo, "just", "approved"},
		{"list", repo, "just --list", "approved"},
		{"show", repo, "just --show build", "approved"},
		{"summary", repo, "just --summary", "approved"},
		{"usage", repo, "just --usage build", "approved"},
		{"redirect", repo, "just build > out.log", "approved"},
		{"pipe", repo, "just build | tail -n 3", "approved"},
		{"bare terraform output", repo, "just terraform output x", "approved"},
		{"the second leaf of a chain", repo, "just build && just test", "approved"},
		// refusals, one per slug
		{"flag", repo, "just --shell sh build", "flag"},
		{"-f with no value", repo, "just -f", "flag"},
		{"outside roots", outside, "just build", "outside-roots"},
		{"-d outside roots", repo, "just -d " + outside + " build", "outside-roots"},
		{"-f wins, outside", repo, "just -d " + repo + " -f " + outside + "/justfile build", "outside-roots"},
		{"info form outside", outside, "just --list", "outside-roots"},
		{"no justfile", bare, "just build", "target-unknown"},
		{"-f missing file", repo, "just -f " + repo + "/nope build", "target-unknown"},
		{"-f unresolved", repo, "just -f $J build", "target-unknown"},
		{"cwd with a variable", repo + "/$WT", "just build", "target-unknown"},
		{"env -C", repo, "env -C " + outside + " just build", "target-unknown"},
		{"cd is not followed directly", repo, "cd " + outside + " && just build", "target-unknown"},
		{"prefix variable", repo, "PATH=/x just build", "env-variable"},
		{"TC_SECRETS", repo, "TC_SECRETS= just build", "env-variable"},
		{"JUST_JUSTFILE", repo, "JUST_JUSTFILE=" + outside + "/justfile just build", "env-variable"},
		{"TF_CLI_ARGS", repo, "TF_CLI_ARGS_apply=-auto-approve just build", "env-variable"},
		{"TF_CLI_ARGS plain", repo, "TF_CLI_ARGS=x just build", "env-variable"},
		{"exported earlier", repo, "export PATH=/x; just build", "env-variable"},
		{"plain assignment of a session variable used as an argument", repo, "PATH=/x; just build $PATH", "env-variable"},
		{"assigned, then exported by name", repo, "MY_VAR=x; export MY_VAR; just build", "env-variable"},
		{"assignment under set -a", repo, "set -a; MY_VAR=x; just build $MY_VAR", "env-variable"},
		// a flag that a variable, a list or a brace expansion puts before the recipe
		{"flag from a variable", repo, "X=--command; just $X rm y", "flag"},
		{"flag from a loop", repo, "for f in build --command; do just $f rm; done", "flag"},
		{"empty variable before a flag", repo, "X=; just $X --command rm", "flag"},
		{"blank variable before a flag", repo, "X=' '; just $X --command rm", "flag"},
		{"words from a flag's value", repo, "X='never --command'; just --color $X rm", "flag"},
		{"empty value of a flag", repo, "X=; just --color $X rm", "flag"},
		{"brace expansion to a flag", repo, "just {--command,rm} y", "flag"},
		{"brace expansion to an excluded recipe", repo, "just {dev-run,build}", "excluded-recipe"},
		{"declare -x earlier", repo, "declare -x PATH=/x; just build", "env-variable"},
		{"assigned earlier, unused", repo, "PATH=/x; just build", "env-variable"},
		{"module path", repo, "just dir/build", "recipe-name"},
		{"module", repo, "just mod::build", "recipe-name"},
		{"variable override", repo, "just X=1 build", "recipe-name"},
		{"excluded recipe", repo, "just dev-run", "excluded-recipe"},
		{"second recipe excluded", repo, "just build dev-run", "excluded-recipe"},
		{"excluded as argument", repo, "just build shell-app", "excluded-recipe"},
		{"underscore recipe", repo, "just _private", "excluded-recipe"},
		{"excluded through a variable", repo, "r=dev-run; just $r", "excluded-recipe"},
		{"semicolon", repo, "just build 'a;b'", "shell-character"},
		{"pipe character", repo, "just build 'a|b'", "shell-character"},
		{"ampersand", repo, "just build 'a&b'", "shell-character"},
		{"dollar in single quotes", repo, "just build '$HOME'", "shell-character"},
		{"redirect character", repo, "just build 'a>b'", "shell-character"},
		{"parenthesis", repo, "just build '(a)'", "shell-character"},
		{"newline", repo, "just build $'a\nb'", "shell-character"},
		{"variable holding a shell character", repo, "X='a;b'; just build $X", "shell-character"},
		{"for list with one bad value", repo, "for x in good 'bad;value'; do just build $x; done", "shell-character"},
		{"unknown variable", repo, "just build $FOO", "unresolved-argument"},
		{"substitution", repo, "just build $(id)", "unresolved-argument"},
		{"backtick", repo, "just build `id`", "unresolved-argument"},
		{"glob", repo, "just build *.txt", "unresolved-argument"},
		{"question glob", repo, "just build a?", "unresolved-argument"},
		{"tilde", repo, "just build ~/x", "unresolved-argument"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { check(t, r, c.cwd, c.cmd, c.want) })
	}
}

func TestRecipeRunner_Marker(t *testing.T) {
	with, without := repoFixture(t, true), repoFixture(t, false)
	r := New(testPE(), runnerConfig(with, without))
	check(t, r, with, "just build", "approved")
	check(t, r, without, "just build", "marker-missing")
	// The marker is only asked of a repository that holds the common directory.
	if err := os.RemoveAll(filepath.Join(without, "common")); err != nil {
		t.Fatal(err)
	}
	check(t, r, without, "just build", "approved")
	// An informational call needs the directory check only.
	write(t, filepath.Join(without, commonPath), "")
	check(t, r, without, "just --list", "approved")
}

func TestRecipeRunner_NoGitRepository(t *testing.T) {
	dir := resolved(t, t.TempDir())
	if repoRoot(dir) != "" {
		t.Skip("the temporary directory lies inside a git repository")
	}
	write(t, filepath.Join(dir, "justfile"), "build:\n")
	r := New(testPE(), runnerConfig(dir))
	check(t, r, dir, "just build", "approved")
}

func TestRecipeRunner_Symlinks(t *testing.T) {
	real := resolved(t, t.TempDir())
	write(t, filepath.Join(real, "justfile"), "build:\n")
	link := filepath.Join(resolved(t, t.TempDir()), "ws")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	// A root that is itself a symlink holds the justfile under it.
	check(t, New(testPE(), runnerConfig(link)), link, "just build", "approved")
	check(t, New(testPE(), runnerConfig(link)), real, "just build", "approved")

	// A link inside a root that leads out of every root.
	root := resolved(t, t.TempDir())
	write(t, filepath.Join(root, "placeholder"), "")
	elsewhere := resolved(t, t.TempDir())
	write(t, filepath.Join(elsewhere, "justfile"), "build:\n")
	if err := os.Symlink(elsewhere, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	check(t, New(testPE(), runnerConfig(root)), filepath.Join(root, "escape"), "just build", "outside-roots")
	check(t, New(testPE(), runnerConfig(root)), root, "just -f "+filepath.Join(root, "escape", "justfile")+" build", "outside-roots")
}

func TestRecipeRunner_HomeRoot(t *testing.T) {
	home := resolved(t, t.TempDir())
	t.Setenv("HOME", home)
	write(t, filepath.Join(home, "workspace", "justfile"), "build:\n")
	r := New(testPE(), runnerConfig("~/workspace"))
	check(t, r, filepath.Join(home, "workspace"), "just build", "approved")
}

func TestRecipeRunner_WithoutEntry(t *testing.T) {
	repo := repoFixture(t, true)
	cfg := runnerConfig(repo)
	cfg.RecipeRunners = nil
	// Without a runner entry the call is judged by the old rows only.
	res, err := evalCmd(t, New(testPE(), cfg), repo, "just build")
	if !errors.Is(err, hookio.ErrNotApplicable) {
		t.Errorf("no entry: got %v err=%v, want the unchanged abstain", res.Decision, err)
	}
	// An invalid entry is no entry.
	cfg = runnerConfig(repo)
	cfg.RecipeRunners[0].HumanFlag = ""
	res, err = evalCmd(t, New(testPE(), cfg), repo, "just build")
	if !errors.Is(err, hookio.ErrNotApplicable) {
		t.Errorf("invalid entry: got %v err=%v", res.Decision, err)
	}
}

func TestRecipeRunner_IgnoresVerbScopedRows(t *testing.T) {
	repo := repoFixture(t, true)
	outside := resolved(t, t.TempDir())
	write(t, filepath.Join(outside, "justfile"), "build:\n")
	cfg := runnerConfig(repo)
	cfg.VerbScopedApprovals = []configrules.VerbScopedApproval{{Tool: "just", Verb: "build"}}
	r := New(testPE(), cfg)
	// The row would approve this call; with a runner entry it does not.
	check(t, r, outside, "just build", "outside-roots")
	// valueFlags and allowedFlags still apply.
	check(t, r, repo, "just -f "+repo+"/justfile build", "approved")
	check(t, r, repo, "just --dry-run build", "approved")
	check(t, r, repo, "just --evaluate build", "flag")
	// Another tool keeps its rows.
	cfg.VerbScopedApprovals = append(cfg.VerbScopedApprovals, configrules.VerbScopedApproval{Tool: "other", Verb: "go"})
	res, err := evalCmd(t, New(testPE(), cfg), repo, "other go")
	if err != nil || res.Decision != hookio.Approve {
		t.Errorf("other tool: got %v err=%v, want its own row to approve", res.Decision, err)
	}
}

func TestRecipeRunner_NoDepsIsTheDatas(t *testing.T) {
	repo := repoFixture(t, true)
	r := New(testPE(), runnerConfig(repo))
	check(t, r, repo, "just --no-deps build", "flag")
	cfg := runnerConfig(repo)
	cfg.AllowedFlags["just"] = append(cfg.AllowedFlags["just"], "--no-deps")
	check(t, New(testPE(), cfg), repo, "just --no-deps build", "approved")
}
