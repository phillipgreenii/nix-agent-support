package claudecodeadapter

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/effectpolicy"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/pggwmconfig"
)

// TestPgGwmWorktreeSessionTools pins operator rule R-4 for the tools that carry
// no environment: in a repository pg-gwm manages, EnterWorktree and an Agent call
// with isolation "worktree" reject unless the SESSION environment holds a
// non-empty PG_GWM_EXCEPTION, and an honored exception becomes a structured note
// on the response. An unlisted repository, and an Agent call without isolation,
// keep approving.
func TestPgGwmWorktreeSessionTools(t *testing.T) {
	t.Setenv("CETA_EXTRA_READONLY_ROOTS", "")
	t.Setenv("CETA_EXTRA_READWRITE_ROOTS", "")
	t.Setenv("WORKSPACE_ROOT", "/home/nobody-ws")
	root := tempDirUnderRealTmp(t)
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	managed := map[string][]string{pggwmconfig.RealPath(root): nil}
	const agentIso = `{"description":"d","prompt":"p","isolation":"worktree"}`

	cases := []struct {
		name    string
		tool    string
		input   string
		repos   map[string][]string
		session map[string]string
		mode    string
		want    evalcontract.Decision
		note    bool
	}{
		{"enter_worktree_rejects", "EnterWorktree", `{}`, managed, nil, "", evalcontract.Reject, false},
		{"agent_isolation_rejects", "Agent", agentIso, managed, nil, "", evalcontract.Reject, false},
		{"empty_marker_rejects", "EnterWorktree", `{}`, managed, map[string]string{"PG_GWM_EXCEPTION": ""}, "", evalcontract.Reject, false},
		{"blank_marker_rejects", "Agent", agentIso, managed, map[string]string{"PG_GWM_EXCEPTION": "   "}, "", evalcontract.Reject, false},
		{"enter_worktree_marker_approves", "EnterWorktree", `{}`, managed, map[string]string{"PG_GWM_EXCEPTION": "fixture"}, "", evalcontract.Approve, true},
		{"agent_isolation_marker_approves", "Agent", agentIso, managed, map[string]string{"PG_GWM_EXCEPTION": "fixture"}, "", evalcontract.Approve, true},
		{"honored_exception_is_capped_in_plan_mode", "EnterWorktree", `{}`, managed, map[string]string{"PG_GWM_EXCEPTION": "fixture"}, "plan", evalcontract.Abstain, true},
		{"agent_without_isolation_approves", "Agent", `{"description":"d","prompt":"p"}`, managed, nil, "", evalcontract.Approve, false},
		{"agent_other_isolation_value_approves", "Agent", `{"prompt":"p","isolation":"remote"}`, managed, nil, "", evalcontract.Approve, false},
		{"unlisted_repo_approves", "EnterWorktree", `{}`, map[string][]string{"/some/other": nil}, nil, "", evalcontract.Approve, false},
		{"unlisted_repo_agent_isolation_approves", "Agent", agentIso, map[string][]string{}, nil, "", evalcontract.Approve, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			session := c.session
			if session == nil {
				session = map[string]string{}
			}
			in := &hookio.HookInput{ToolName: c.tool, ToolInput: []byte(c.input), CWD: root, PermissionMode: c.mode}
			cfg := RequestConfig{ProjectRoot: root, PgGwmRepos: c.repos, EnvSnapshot: session}
			resp, err := Evaluate(in, cfg, cmddesc.DefaultRegistry(), effectpolicy.DefaultPolicies(), effectpolicy.DefaultGraphPolicies())
			if err != nil {
				t.Fatal(err)
			}
			if resp.Decision != c.want {
				t.Fatalf("%s = %v (%s), want %v", c.tool, resp.Decision, resp.Reason, c.want)
			}
			if c.want == evalcontract.Reject && !strings.Contains(resp.Reason, "session environment") {
				t.Errorf("reject reason %q should tell the session variable to set", resp.Reason)
			}
			var want []evalcontract.Note
			if c.note {
				want = []evalcontract.Note{{Kind: evalcontract.NoteKindExceptionHonored, Tool: c.tool, Repo: pggwmconfig.RealPath(root), Reason: "fixture"}}
			}
			if !reflect.DeepEqual(resp.Notes, want) {
				t.Errorf("notes = %+v, want %+v", resp.Notes, want)
			}
		})
	}
}

// TestPgGwmReposReadsTheConfigOnlyWhenAWorktreeCouldBeCreated: a nil
// cfg.PgGwmRepos loads the pg-gwm config file for EnterWorktree, an Agent call
// and a Bash command naming a worktree; an unrelated command never reads it, an
// explicit map is used as is, and an unreadable file fails open.
func TestPgGwmReposReadsTheConfigOnlyWhenAWorktreeCouldBeCreated(t *testing.T) {
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	cfgPath := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(cfgPath, []byte("[repos.\""+repo+"\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{pggwmconfig.RealPath(repo): {}}
	bash := func(cmd string) *hookio.HookInput {
		return &hookio.HookInput{ToolName: "Bash", ToolInput: []byte(`{"command":"` + cmd + `"}`), CWD: dir}
	}
	cfg := RequestConfig{PgGwmConfigPath: cfgPath, EnvSnapshot: map[string]string{}}
	for name, in := range map[string]*hookio.HookInput{
		"enter":   {ToolName: "EnterWorktree", ToolInput: []byte(`{}`), CWD: dir},
		"agent":   {ToolName: "Agent", ToolInput: []byte(`{}`), CWD: dir},
		"bash_wt": bash("git worktree add x"),
	} {
		if got := pgGwmRepos(in, cfg); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: pgGwmRepos = %v, want %v", name, got, want)
		}
	}
	if got := pgGwmRepos(bash("ls"), cfg); got != nil {
		t.Errorf("an unrelated command must not read the config, got %v", got)
	}
	explicit := RequestConfig{PgGwmRepos: map[string][]string{}, PgGwmConfigPath: cfgPath}
	if got := pgGwmRepos(bash("git worktree add x"), explicit); len(got) != 0 {
		t.Errorf("an explicit empty map must win over the file, got %v", got)
	}
	bad := RequestConfig{PgGwmConfigPath: dir, EnvSnapshot: map[string]string{}} // a directory: unreadable
	if got := pgGwmRepos(bash("git worktree add x"), bad); got != nil {
		t.Errorf("an unreadable config must fail open, got %v", got)
	}
}
