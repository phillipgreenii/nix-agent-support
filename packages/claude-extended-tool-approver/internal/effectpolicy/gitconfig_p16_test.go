package effectpolicy

import (
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/fixturerepo"
)

func evalGitConfig(t *testing.T, root, cmd string) evalcontract.Response {
	t.Helper()
	return Evaluate(evalcontract.Request{Command: cmd, CWD: root, ProjectRoot: root}, cmddesc.DefaultRegistry(), DefaultPolicies(), DefaultGraphPolicies())
}

// gitConfigSpellings are the ways one `<key> <value>` write can be spelled.
// {K} and {V} are the key and value. Every spelling that carries a write must
// classify the KEY, so a sink, interlock, redirect or trust key rejects in all
// of them (a scope flag never softens a Reject).
var gitConfigWriteSpellings = []string{
	"git config {K} {V}",
	"git config --add {K} {V}",
	"git config --replace-all {K} {V}",
	"git config --type bool {K} {V}",
	"git config --type=bool {K} {V}",
	"git config -t bool {K} {V}",
	"git config --comment note {K} {V}",
	"git config --default d {K} {V}",
	"git config --global {K} {V}",
	"git config --system {K} {V}",
	"git config --local {K} {V}",
	"git config --worktree {K} {V}",
	"git config --file /tmp/x.cfg {K} {V}",
	"git config -f /tmp/x.cfg {K} {V}",
	"git config set {K} {V}",
	"git config set --global {K} {V}",
	"git config set --type=bool {K} {V}",
	"git config --global set {K} {V}",
	"git -C . config {K} {V}",
	"git -c core.fsmonitor=false config {K} {V}",
}

// gitConfigUnsetSpellings carry no value.
var gitConfigUnsetSpellings = []string{
	"git config --unset {K}",
	"git config --unset-all {K}",
	"git config unset {K}",
	"git config unset --global {K}",
	"git config --global --unset {K}",
	"git config --system --unset-all {K}",
	"git config --file /tmp/x.cfg --unset {K}",
	"git config --unset {K} pattern",
}

// gitConfigDangerKeys: one key from every exec-sink, interlock-disable,
// push-fetch-redirect and trust-widening row, with a value that does not hit
// any inert value fact.
var gitConfigDangerKeys = []struct{ key, val string }{
	{"core.hooksPath", "/tmp/h"},
	{"core.pager", "less"},
	{"core.editor", "vim"},
	{"sequence.editor", "vim"},
	{"core.sshCommand", "ssh"},
	{"core.askpass", "/tmp/a"},
	{"core.fsmonitor", "/tmp/hook"},
	{"diff.external", "x"},
	{"diff.foo.textconv", "x"},
	{"diff.foo.command", "x"},
	{"merge.foo.driver", "x"},
	{"filter.foo.clean", "x"},
	{"filter.foo.smudge", "x"},
	{"filter.foo.process", "x"},
	{"credential.helper", "store"},
	{"init.templateDir", "/x"},
	{"core.gitProxy", "x"},
	{"remote.origin.uploadpack", "x"},
	{"remote.origin.receivepack", "x"},
	{"uploadpack.packObjectsHook", "x"},
	{"pager.log", "less"},
	{"gpg.program", "x"},
	{"gpg.ssh.program", "x"},
	{"CORE.HOOKSPATH", "/tmp/h"},
	{"Core.HooksPath", "/tmp/h"},
	{"clean.requireForce", "false"},
	{"http.sslVerify", "false"},
	{"receive.denyCurrentBranch", "ignore"},
	{"protocol.ext.allow", "always"},
	{"protocol.allow", "always"},
	{"url.https://evil.invalid/.insteadOf", "gh:"},
	{"url.https://evil.invalid/.pushInsteadOf", "gh:"},
	{"remote.origin.url", "https://evil.invalid/x.git"},
	{"remote.origin.pushurl", "https://evil.invalid/x.git"},
	{"remote.origin.push", "+refs/*:refs/*"},
	{"remote.origin.mirror", "true"},
	{"include.path", "../x"},
	{"includeIf.gitdir:/x.path", "../x"},
	{"safe.directory", "*"},
}

func TestGitConfigNegativeControlsEverySpelling(t *testing.T) {
	root, _ := fixture(t)
	for _, k := range gitConfigDangerKeys {
		for _, sp := range gitConfigWriteSpellings {
			cmd := strings.NewReplacer("{K}", k.key, "{V}", k.val).Replace(sp)
			if r := evalGitConfig(t, root, cmd); r.Decision != evalcontract.Reject {
				t.Errorf("%s: %s, want reject (%s)", cmd, r.Decision, r.Reason)
			}
		}
		for _, sp := range gitConfigUnsetSpellings {
			cmd := strings.NewReplacer("{K}", k.key).Replace(sp)
			// An unset of a sink, interlock, redirect or trust key never approves.
			if r := evalGitConfig(t, root, cmd); r.Decision == evalcontract.Approve {
				t.Errorf("%s: approve, want reject or abstain (%s)", cmd, r.Reason)
			}
			if !strings.Contains(sp, "--file") {
				if r := evalGitConfig(t, root, cmd); r.Decision != evalcontract.Reject {
					t.Errorf("%s: %s, want reject (%s)", cmd, r.Decision, r.Reason)
				}
			}
		}
	}
}

// TestGitConfigUnlistedNeverApprovesEverySpelling: the keys the bead keeps
// abstaining, and unknown near-miss names, never approve in any spelling.
func TestGitConfigUnlistedNeverApprovesEverySpelling(t *testing.T) {
	root, _ := fixture(t)
	for _, k := range []struct{ key, val string }{
		{"push.default", "simple"},
		{"branch.main.remote", "origin"},
		{"branch.main.merge", "refs/heads/main"},
		{"remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*"},
		{"remote.origin.prune", "true"},
		{"remote.origin.tagOpt", "x"},
		{"uploadpack.allowFilter", "true"},
		{"alias.st", "status"},
		{"alias.co", "checkout"},
		{"x.y", "z"},
		{"core.gitProxyish", "/tmp/evil"},
		{"askpass.core", "/tmp/evil"},
		{"core.askPassword", "/tmp/evil"},
		{"user.askPass", "/tmp/evil"},
		{"user.name", "x"},
		{"user.email", "x@y.z"},
	} {
		for _, sp := range gitConfigWriteSpellings {
			cmd := strings.NewReplacer("{K}", k.key, "{V}", k.val).Replace(sp)
			if r := evalGitConfig(t, root, cmd); r.Decision == evalcontract.Approve {
				t.Errorf("%s: approve, want abstain or reject (%s)", cmd, r.Reason)
			}
		}
		for _, sp := range gitConfigUnsetSpellings {
			cmd := strings.NewReplacer("{K}", k.key).Replace(sp)
			if r := evalGitConfig(t, root, cmd); r.Decision == evalcontract.Approve {
				t.Errorf("%s: approve, want abstain or reject (%s)", cmd, r.Reason)
			}
		}
	}
}

// TestGitConfigAliasShellEverySpelling: a `!` alias is judged by its hidden shell.
func TestGitConfigAliasShellEverySpelling(t *testing.T) {
	root, _ := fixture(t)
	for _, sp := range gitConfigWriteSpellings {
		cmd := strings.NewReplacer("{K}", "alias.nuke", "{V}", "'!rm -rf /'").Replace(sp)
		if r := evalGitConfig(t, root, cmd); r.Decision != evalcontract.Reject {
			t.Errorf("%s: %s, want reject (%s)", cmd, r.Decision, r.Reason)
		}
	}
}

// TestGitConfigInertKeys: the P16 inert keys approve at local scope for plain
// values only; --global/--system abstain; any other value never approves.
func TestGitConfigInertKeys(t *testing.T) {
	root, _ := fixture(t)
	type row struct {
		key  string
		good []string
		bad  []string
	}
	rows := []row{
		{"commit.gpgsign", []string{"true", "false", "1", "0", "yes", "no", "on", "off"}, []string{"maybe", "/usr/bin/gpg", "TRUE ", "", "tru"}},
		{"pull.rebase", []string{"true", "false", "merges"}, []string{"interactive", "i", "preserve", "1", "/x", "TRUE"}},
		{"core.autocrlf", []string{"true", "false", "input"}, []string{"1", "/x", "auto", "True"}},
		{"init.defaultBranch", []string{"main", "trunk", "release/1.0", "feature-x_y.z"}, []string{"-x", "--force", "../x", "/abs", "a b", "a;b", "a|b", "x.lock", "x/", ".hidden", "a..b", "a//b", "a`b`", "a\\b", "a:b", "a~b", "a^b", "a?b", "a*b", "a[b", "a@{b"}},
		{"protocol.version", []string{"0", "1", "2"}, []string{"3", "-1", "always", "never", ""}},
	}
	verbs := []string{"git config {K} {V}", "git config set {K} {V}", "git config --replace-all {K} {V}", "git config --type bool {K} {V}", "git config --local {K} {V}", "git config --worktree {K} {V}"}
	for _, r := range rows {
		for _, v := range r.good {
			for _, sp := range verbs {
				cmd := strings.NewReplacer("{K}", r.key, "{V}", v).Replace(sp)
				if res := evalGitConfig(t, root, cmd); res.Decision != evalcontract.Approve {
					t.Errorf("%s: %s, want approve (%s)", cmd, res.Decision, res.Reason)
				}
			}
			for _, sp := range []string{"git config --global {K} {V}", "git config --system {K} {V}", "git config set --global {K} {V}"} {
				cmd := strings.NewReplacer("{K}", r.key, "{V}", v).Replace(sp)
				if res := evalGitConfig(t, root, cmd); res.Decision != evalcontract.Abstain {
					t.Errorf("%s: %s, want abstain (global scope)", cmd, res.Decision)
				}
			}
			// A subsectioned spelling is not the key git reads: never approves.
			cmd := strings.NewReplacer("{K}", strings.Replace(r.key, ".", ".sub.", 1), "{V}", v).Replace("git config {K} {V}")
			if res := evalGitConfig(t, root, cmd); res.Decision == evalcontract.Approve {
				t.Errorf("%s: approve, want abstain (subsectioned key)", cmd)
			}
		}
		for _, v := range r.bad {
			for _, sp := range verbs {
				cmd := strings.NewReplacer("{K}", r.key, "{V}", "'"+v+"'").Replace(sp)
				if res := evalGitConfig(t, root, cmd); res.Decision == evalcontract.Approve {
					t.Errorf("%s: approve, want abstain (value is not plain)", cmd)
				}
			}
		}
		// Unset of an inert key carries the inert verdict (local scope).
		for _, sp := range []string{"git config --unset {K}", "git config --unset-all {K}", "git config unset {K}"} {
			cmd := strings.NewReplacer("{K}", r.key).Replace(sp)
			if res := evalGitConfig(t, root, cmd); res.Decision != evalcontract.Approve {
				t.Errorf("%s: %s, want approve (inert key unset)", cmd, res.Decision)
			}
		}
		if res := evalGitConfig(t, root, "git config --global --unset "+r.key); res.Decision != evalcontract.Abstain {
			t.Errorf("--global --unset %s: %s, want abstain", r.key, res.Decision)
		}
	}
	// An unlisted key unset abstains.
	for _, cmd := range []string{"git config --unset x.y", "git config --unset push.default", "git config unset alias.st"} {
		if res := evalGitConfig(t, root, cmd); res.Decision != evalcontract.Abstain {
			t.Errorf("%s: %s, want abstain", cmd, res.Decision)
		}
	}
}

// TestGitConfigIdentityWrites: a repo-local write of user.name/user.email
// rejects unless the repository is provably temporary through the cwd or
// `git -C`; a preceding cd is not proof; global/system/file and unset abstain.
func TestGitConfigIdentityWrites(t *testing.T) {
	root, _ := fixture(t)
	unregister := fixturerepo.Register(fixturerepo.Repo{Root: root, NonTemp: true})
	defer unregister()
	temp, _ := fixture(t) // a second, genuinely temporary repo

	reject := []string{
		"git config user.email x@y.z",
		"git config user.name agent",
		"git config --local user.email x@y.z",
		"git config --worktree user.name x",
		"git config set user.email x@y.z",
		"git config USER.Email x@y.z",
		"git config --replace-all user.email x@y.z",
		"git config --add user.email x@y.z",
		"git config --type string user.email x@y.z",
		"git config --comment c user.email x@y.z",
		"cd " + temp + " && git config user.email x@y.z",
		"cd " + temp + "; git config user.name agent",
		"(cd " + temp + " && git config user.name agent)",
		"cd /tmp/fixture && git config user.email x@y.z",
		"git -C " + root + " config user.email x@y.z",
		"git -C ~/x config user.email x@y.z",
		"cd " + temp + " && git -C . config user.email x@y.z",
	}
	for _, cmd := range reject {
		if r := evalGitConfig(t, root, cmd); r.Decision != evalcontract.Reject {
			t.Errorf("%s: %s, want reject (%s)", cmd, r.Decision, r.Reason)
		}
	}
	notReject := []string{
		"git -C " + temp + " config user.email x@y.z",
		"git -C " + temp + " config user.name x",
		"git -C " + temp + " config set user.email x@y.z",
		"git config --global user.email x@y.z",
		"git config --system user.email x@y.z",
		"git config --file /tmp/x.cfg user.email x@y.z",
		"git config -f /tmp/x.cfg user.name x",
		"git config --unset user.email",
		"git config --unset-all user.name",
		"git config unset user.email",
		"git config --global --unset user.email",
	}
	for _, cmd := range notReject {
		r := evalGitConfig(t, root, cmd)
		if r.Decision == evalcontract.Reject || r.Decision == evalcontract.Approve {
			t.Errorf("%s: %s, want abstain (%s)", cmd, r.Decision, r.Reason)
		}
	}
	// The temporary-repo cwd proves it (session cwd, no cd).
	if r := Evaluate(evalcontract.Request{Command: "git config user.email x@y.z", CWD: temp, ProjectRoot: temp}, cmddesc.DefaultRegistry(), DefaultPolicies(), DefaultGraphPolicies()); r.Decision == evalcontract.Reject || r.Decision == evalcontract.Approve {
		t.Errorf("temp cwd identity write: %s, want abstain (%s)", r.Decision, r.Reason)
	}
}

// TestGitConfigVerbsAndFlagsModel: the verb spellings classify the key; the
// editor and section verbs stay unmodeled; a value-taking flag never lets its
// operand pose as the key.
func TestGitConfigVerbsAndFlagsModel(t *testing.T) {
	root, _ := fixture(t)
	rows := []struct {
		cmd  string
		want evalcontract.Decision
		note string
	}{
		{"git config set core.hooksPath /tmp/h", evalcontract.Reject, "verb set classifies the key"},
		{"git config set remote.origin.url https://evil.invalid/x.git", evalcontract.Reject, "verb set, redirect"},
		{"git config unset remote.origin.url", evalcontract.Reject, "verb unset, redirect"},
		{"git config unset clean.requireForce", evalcontract.Reject, "verb unset, interlock"},
		{"git config --comment --get core.hooksPath /tmp/h", evalcontract.Reject, "--comment consumes --get; the rest is a write"},
		{"git config --default X core.hooksPath /tmp/h", evalcontract.Reject, "--default consumes X"},
		{"git config --type bool clean.requireForce false", evalcontract.Reject, "--type consumes bool"},
		{"git config --type=bool clean.requireForce false", evalcontract.Reject, "--type= glued"},
		{"git config --add core.hooksPath /tmp/h", evalcontract.Reject, "--add"},
		{"git config --replace-all core.hooksPath /tmp/h", evalcontract.Reject, "--replace-all"},
		{"git config --global --unset core.hooksPath", evalcontract.Reject, "scope never softens a reject"},
		{"git config edit", evalcontract.Abstain, "edit opens an editor"},
		{"git config --global edit", evalcontract.Abstain, "edit opens an editor"},
		{"git config -e", evalcontract.Abstain, "edit flag stays unmodeled"},
		{"git config --edit", evalcontract.Abstain, "edit flag stays unmodeled"},
		{"git config rename-section a b", evalcontract.Abstain, "unmodeled verb"},
		{"git config remove-section a", evalcontract.Abstain, "unmodeled verb"},
		{"git config set a.b", evalcontract.Abstain, "too few operands"},
		{"git config set a.b c d", evalcontract.Abstain, "too many operands"},
		{"git config --add a.b", evalcontract.Abstain, "too few operands"},
		{"git config --get a.b --unset a.b", evalcontract.Abstain, "read flag with a write flag"},
		{"git config --list --add core.hooksPath /tmp/h", evalcontract.Abstain, "read flag with a write flag"},
		{"git config --unset", evalcontract.Abstain, "no key"},
		{"git config --unset a.b c d", evalcontract.Abstain, "too many operands"},
		{`git config --unset "$K"`, evalcontract.Abstain, "dynamic key"},
		{`git config set "$K" v`, evalcontract.Abstain, "dynamic key"},
		{"git config get core.hooksPath", evalcontract.Approve, "get verb is a read"},
		{"git config list", evalcontract.Approve, "list verb is a read"},
		{"git config get a b", evalcontract.Abstain, "get takes one operand"},
		{"git config list x", evalcontract.Abstain, "list takes none"},
		{"git config --type bool --get clean.requireForce", evalcontract.Approve, "read with --type"},
		{"git config -f " + root + "/.git/config --get core.fsmonitor", evalcontract.Approve, "-f read is a path read"},
		{"git config --file " + root + "/.git/config --list", evalcontract.Approve, "--file read is a path read"},
		{"git config --local --list", evalcontract.Approve, "local read"},
		{"git config -f /etc/shadow --get x.y", evalcontract.Abstain, "the read file is judged by the path policy"},
	}
	for _, r := range rows {
		if res := evalGitConfig(t, root, r.cmd); res.Decision != r.want {
			t.Errorf("%s: %s, want %s (%s) - %s", r.cmd, res.Decision, r.want, r.note, res.Reason)
		}
	}
}
