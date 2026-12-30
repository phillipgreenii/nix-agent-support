package effectpolicy

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/patheval"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/specfmt"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/targetspec"
)

// TestPathAccessPolicy_Delete walks PathAccessPolicy's AccessDelete ladder
// (see judgeDelete's doc comment) against the shared golden fixture: dynamic
// and no-evaluator are Unknown; a sandbox denyWrite/denyRead hit, a secret
// path, and a read-only zone are Forbidden; a writable-but-tracked path is
// Unknown (consent); a gitignored path is Permitted. This is the ADR 0068 P5
// (tc-mkpaz.5) collapse of the pre-existing TestDeleteAccessPolicy — every
// case it pinned against the old DeleteAccess type is preserved verbatim
// here against the new, unified PathAccessPolicy.
func TestPathAccessPolicy_Delete(t *testing.T) {
	root, home := fixture(t)
	pe := patheval.NewWithCWD(root, root)
	pe.SetSandboxConfig(&patheval.SandboxFilesystemConfig{
		DenyWrite: []string{filepath.Join(root, "sub")},
		DenyRead:  []string{filepath.Join(root, "build", "secretish")},
	})
	if err := os.MkdirAll(filepath.Join(root, "build", "secretish"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx := PolicyContext{PathEval: pe, CWD: root}
	del := func(p string, dynamic bool) cmddesc.Effect {
		return cmddesc.Effect{Kind: cmddesc.EffectPath, Access: cmddesc.AccessDelete, Path: p, Dynamic: dynamic}
	}
	cases := []struct {
		name    string
		e       cmddesc.Effect
		ctx     PolicyContext
		verdict FindingVerdict
	}{
		{"dynamic path", del("$D", true), ctx, Unknown},
		{"no evaluator", del("README.md", false), PolicyContext{}, Unknown},
		{"denyWrite wins", del("sub", false), ctx, Forbidden},
		{"denyRead wins even under a gitignored dir", del("build/secretish", false), ctx, Forbidden},
		{"secret path wins even when gitignored", del(".env", false), ctx, Forbidden},
		{"ssh key", del(filepath.Join(home, ".ssh", "id_rsa"), false), ctx, Forbidden},
		{"read-only zone", del("/nix/store/x", false), ctx, Forbidden},
		{"tracked writable needs consent", del("README.md", false), ctx, Unknown},
		{"gitignored file permitted", del("ignored.log", false), ctx, Permitted},
		{"gitignored dir permitted", del("build", false), ctx, Permitted},
		{"un-ignored dir needs consent", del("newsub", false), ctx, Unknown},
		// Workspace declarations (tc-z806.3).
		{"gradle build dir permitted by declaration", del("gradleproj/build", false), ctx, Permitted},
		{"gradle src kept by git", del("gradleproj/src", false), ctx, Unknown},
		{".git protected", del(".git", false), ctx, Forbidden},
		{"home cache deletable though unzoned", del(filepath.Join(home, ".cache", "x"), false), ctx, Permitted},
		// (an unzoned, undeclared path cannot be isolated in this fixture —
		// its HOME sits under a temp root on this machine — so that ladder
		// step is pinned by internal/pathspec's own workspace_test.go)
	}
	for _, tc := range cases {
		f, applies := PathAccessPolicy{}.Judge(tc.e, tc.ctx)
		if !applies || f.Verdict != tc.verdict {
			t.Errorf("%s: applies=%v verdict=%s (%s), want %s", tc.name, applies, f.Verdict, f.Reason, tc.verdict)
		}
	}
	if _, applies := (PathAccessPolicy{}).Judge(cmddesc.Effect{Kind: cmddesc.EffectRemote, Operation: "read"}, ctx); applies {
		t.Error("applied to a non-path effect")
	}
	if f, applies := (PathAccessPolicy{}).Judge(cmddesc.Effect{Kind: cmddesc.EffectPath, Access: cmddesc.AccessModify, Path: "README.md"}, ctx); !applies || f.Verdict != Permitted {
		t.Errorf("modify on a writable project file: applies=%v verdict=%s", applies, f.Verdict)
	}
}

// TestRemoteMutationPolicy: dynamic is Unknown, "push" is Permitted ONLY for
// a plain configured remote name (ADR 0075 R6; a URL/path remote is Unknown),
// "tracker-write" ONLY for the beads resource, "fetch" ONLY for a plain remote
// name, the gh draft-first and pn workspace operations ONLY for their own
// resources, "force-push"/"delete-ref"/"push-bulk"/"pr-create" are Forbidden,
// "dolt-server" defaults to
// Unknown and is Forbidden only when PolicyContext.RemoteLifecycle configures
// the effect's Resource ("dolt") as "reject" (slice 3u, operator ruling on
// tc-vn5z), and an unrecognised Operation fails closed to Unknown rather than
// guessing. Permitted is returned for exactly the operations above and never
// for "mutate".
func TestRemoteMutationPolicy(t *testing.T) {
	remote := func(op string, dynamic bool) cmddesc.Effect {
		return cmddesc.Effect{Kind: cmddesc.EffectRemote, Resource: "origin", Operation: op, Dynamic: dynamic}
	}
	on := func(op, resource string) cmddesc.Effect {
		return cmddesc.Effect{Kind: cmddesc.EffectRemote, Resource: resource, Operation: op}
	}
	cases := []struct {
		name    string
		e       cmddesc.Effect
		ctx     PolicyContext
		verdict FindingVerdict
	}{
		{"dynamic resource", remote("push", true), PolicyContext{}, Unknown},
		{"default-remote push permitted", cmddesc.Effect{Kind: cmddesc.EffectRemote, Resource: "<default-remote>", Operation: "push", Dynamic: true, Source: "implicit"}, PolicyContext{}, Permitted},
		{"default-remote lease permitted", cmddesc.Effect{Kind: cmddesc.EffectRemote, Resource: "<default-remote>", Operation: "push-lease", Dynamic: true, Source: "implicit"}, PolicyContext{}, Permitted},
		{"default-remote force is rejected (R6: plain --force rejects whatever the remote)", cmddesc.Effect{Kind: cmddesc.EffectRemote, Resource: "<default-remote>", Operation: "force-push", Dynamic: true, Source: "implicit"}, PolicyContext{}, Forbidden},
		{"push to url unknown", on("push", "https://example.invalid/r.git"), PolicyContext{}, Unknown},
		{"push to path unknown", on("push", "../other"), PolicyContext{}, Unknown},
		{"push-lease to remote name permitted", on("push-lease", "origin"), PolicyContext{}, Permitted},
		{"push-bulk forbidden", on("push-bulk", "origin"), PolicyContext{}, Forbidden},
		{"fetch plain remote permitted", on("fetch", "origin"), PolicyContext{}, Permitted},
		{"fetch url unknown", on("fetch", "https://example.invalid/r.git"), PolicyContext{}, Unknown},
		// A bare fetch / ls-remote names the repository's own configured default
		// remote (ruling of agent session 59874cef, 2026-12-26); any other
		// dynamic resource, and --all's "<all-remotes>", stays a runtime expansion.
		{"fetch default remote permitted", cmddesc.Effect{Kind: cmddesc.EffectRemote, Resource: "<default-remote>", Operation: "fetch", Dynamic: true, Source: "implicit"}, PolicyContext{}, Permitted},
		{"remote-read default remote permitted", cmddesc.Effect{Kind: cmddesc.EffectRemote, Resource: "<default-remote>", Operation: "remote-read", Dynamic: true, Source: "implicit"}, PolicyContext{}, Permitted},
		{"fetch all remotes unknown", cmddesc.Effect{Kind: cmddesc.EffectRemote, Resource: "<all-remotes>", Operation: "fetch", Dynamic: true, Source: "implicit"}, PolicyContext{}, Unknown},
		{"fetch explicit dynamic default unknown", cmddesc.Effect{Kind: cmddesc.EffectRemote, Resource: "<default-remote>", Operation: "fetch", Dynamic: true}, PolicyContext{}, Unknown},
		{"tracker-write on beads permitted", on("tracker-write", "beads"), PolicyContext{}, Permitted},
		{"tracker-write on another resource unknown", on("tracker-write", "dolt"), PolicyContext{}, Unknown},
		{"tracker-write on jira permitted (pg2-19hdz)", on("tracker-write", "jira"), PolicyContext{}, Permitted},
		{"tracker-write on github unknown", on("tracker-write", "github"), PolicyContext{}, Unknown},
		{"pr-edit on github permitted (pg2-19hdz)", on("pr-edit", "github"), PolicyContext{}, Permitted},
		{"pr-edit elsewhere unknown", on("pr-edit", "gitlab"), PolicyContext{}, Unknown},
		{"pr-edit on jira unknown", on("pr-edit", "jira"), PolicyContext{}, Unknown},
		{"stack-unstack on github permitted (pg2-19hdz)", on("stack-unstack", "github"), PolicyContext{}, Permitted},
		{"stack-unstack elsewhere unknown", on("stack-unstack", "gitlab"), PolicyContext{}, Unknown},
		{"stack-link on github permitted (pg2-19hdz)", on("stack-link", "github"), PolicyContext{}, Permitted},
		{"stack-link elsewhere unknown", on("stack-link", "gitlab"), PolicyContext{}, Unknown},
		{"pr-create-draft on github permitted", on("pr-create-draft", "github"), PolicyContext{}, Permitted},
		{"pr-create-draft elsewhere unknown", on("pr-create-draft", "gitlab"), PolicyContext{}, Unknown},
		{"non-draft pr-create forbidden", on("pr-create", "github"), PolicyContext{}, Forbidden},
		{"dynamic read is still unknown", remote("read", true), PolicyContext{}, Unknown},
		{"read permitted", remote("read", false), PolicyContext{}, Permitted},
		{"push to a configured remote permitted (R6)", remote("push", false), PolicyContext{}, Permitted},
		{"mutate needs consent", remote("mutate", false), PolicyContext{}, Unknown},
		{"force-push forbidden", remote("force-push", false), PolicyContext{}, Forbidden},
		{"push-multiref permitted to a configured remote", remote("push-multiref", false), PolicyContext{}, Permitted},
		{"push-multiref to a url unknown", on("push-multiref", "https://example.invalid/r.git"), PolicyContext{}, Unknown},
		{"default-remote push-multiref permitted", cmddesc.Effect{Kind: cmddesc.EffectRemote, Resource: "<default-remote>", Operation: "push-multiref", Dynamic: true, Source: "implicit"}, PolicyContext{}, Permitted},
		{"delete of the primary branch forbidden", cmddesc.Effect{Kind: cmddesc.EffectRemote, Resource: "origin", Operation: "delete-ref", DelRefs: "main"}, PolicyContext{}, Forbidden},
		{"delete of a tag forbidden", cmddesc.Effect{Kind: cmddesc.EffectRemote, Resource: "origin", Operation: "delete-ref", DelRefs: "refs/tags/v1"}, PolicyContext{}, Forbidden},
		{"delete of another branch abstains", cmddesc.Effect{Kind: cmddesc.EffectRemote, Resource: "origin", Operation: "delete-ref", DelRefs: "feature"}, PolicyContext{}, Unknown},
		{"delete-ref without a readable ref abstains", remote("delete-ref", false), PolicyContext{}, Unknown},
		{"dolt-server abstains by default", remote("dolt-server", false), PolicyContext{}, Unknown},
		{"dolt-server unaffected by an unrelated target's configuration", remote("dolt-server", false), PolicyContext{RemoteLifecycle: map[string]string{"other": "reject"}}, Unknown},
		{"dolt-server forbidden when the operator configures reject", remote("dolt-server", false), PolicyContext{RemoteLifecycle: map[string]string{"origin": "reject"}}, Forbidden},
		{"unrecognised operation fails closed", remote("mirror", false), PolicyContext{}, Unknown},
	}
	for _, tc := range cases {
		f, applies := RemoteMutation{}.Judge(tc.e, tc.ctx)
		if !applies || f.Verdict != tc.verdict {
			t.Errorf("%s: applies=%v verdict=%s (%s), want %s", tc.name, applies, f.Verdict, f.Reason, tc.verdict)
		}
		if f.Verdict == Permitted && tc.e.Operation == "mutate" {
			t.Errorf("%s: remote-mutation must never permit the consent-only \"mutate\" operation", tc.name)
		}
	}
	if _, applies := (RemoteMutation{}).Judge(cmddesc.Effect{Kind: cmddesc.EffectPath, Path: "x"}, PolicyContext{}); applies {
		t.Error("applied to a path effect")
	}
	// slice 3y (tc-lc8f item 4f; tc-vn5z item 3): a Family!="" EffectRemote
	// (kubectl's own) is excluded — KubeContextPolicy owns it instead.
	if _, applies := (RemoteMutation{}).Judge(cmddesc.Effect{Kind: cmddesc.EffectRemote, Operation: "read", Resource: "dev", Family: "kubectl"}, PolicyContext{}); applies {
		t.Error("RemoteMutation applied to a Family==\"kubectl\" effect; KubeContextPolicy must own it alone")
	}
}

// TestKubeContextPolicy exercises KubeContextPolicy's own ladder (slice 3y,
// tc-lc8f item 4f; tc-vn5z item 3): a dynamic or unnamed context is Unknown;
// a listed context permits only its own Allow classes and Forbids anything
// else; an unlisted context falls back to KubeContextDefaultAllow (Unknown
// when that default is empty); a DryRun-marked "mutation" is judged as a
// "read". A non-kubectl (Family=="") EffectRemote, and any non-EffectRemote
// effect, does not apply.
func TestKubeContextPolicy(t *testing.T) {
	kube := func(op, context string, dryRun, dynamic bool) cmddesc.Effect {
		return cmddesc.Effect{Kind: cmddesc.EffectRemote, Operation: op, Resource: context, Family: "kubectl", DryRun: dryRun, Dynamic: dynamic}
	}
	kubeVerb := func(verb, context string) cmddesc.Effect {
		e := kube("mutation", context, false, false)
		e.RemoteVerb = verb
		return e
	}
	ctx := PolicyContext{
		KubeContexts: map[string]evalcontract.KubeContextRule{
			"mgmt":    {Allow: []string{"read"}, AbstainOther: true, AllowVerbs: []string{"delete-pod", "delete-job", "scale"}},
			"mgmtpod": {Allow: []string{"read"}, AbstainOther: true, AllowVerbs: []string{"delete-pod"}},
			"dev":     {Allow: []string{"read", "mutation", "exec"}},
			"prod":    {Allow: []string{"read"}},
			"ro":      {Allow: []string{"read"}, AbstainOther: true},
		},
	}
	cases := []struct {
		name    string
		e       cmddesc.Effect
		ctx     PolicyContext
		verdict FindingVerdict
	}{
		{"dynamic context", kube("read", "dev", false, true), ctx, Unknown},
		{"no context (empty Resource)", kube("read", "", false, false), ctx, Unknown},
		{"dev read permitted", kube("read", "dev", false, false), ctx, Permitted},
		{"dev mutation permitted", kube("mutation", "dev", false, false), ctx, Permitted},
		{"dev exec permitted", kube("exec", "dev", false, false), ctx, Permitted},
		{"prod read permitted", kube("read", "prod", false, false), ctx, Permitted},
		{"prod mutation forbidden", kube("mutation", "prod", false, false), ctx, Forbidden},
		{"prod exec forbidden", kube("exec", "prod", false, false), ctx, Forbidden},
		{"verb approved on a listed context", kubeVerb("delete-pod", "mgmt"), ctx, Permitted},
		{"scale approved on a listed context", kubeVerb("scale", "mgmt"), ctx, Permitted},
		{"verb not in allow_verbs abstains", kubeVerb("delete-job", "mgmtpod"), ctx, Unknown},
		{"mutation with no narrow verb abstains", kube("mutation", "mgmt", false, false), ctx, Unknown},
		{"verb on a context without allow_verbs abstains", kubeVerb("delete-pod", "ro"), ctx, Unknown},
		{"verb does not lift a non-abstain context", kubeVerb("delete-pod", "prod"), ctx, Forbidden},
		{"abstain_other read permitted", kube("read", "ro", false, false), ctx, Permitted},
		{"abstain_other mutation abstains", kube("mutation", "ro", false, false), ctx, Unknown},
		{"abstain_other exec abstains", kube("exec", "ro", false, false), ctx, Unknown},
		{"unlisted context abstains by default", kube("read", "staging", false, false), ctx, Unknown},
		{"unlisted context, unrelated default configured", kube("read", "staging", false, false), PolicyContext{KubeContextDefaultAllow: []string{"exec"}}, Unknown},
		{"unlisted context, matching default configured", kube("read", "staging", false, false), PolicyContext{KubeContextDefaultAllow: []string{"read"}}, Permitted},
		{"prod dry-run mutation judged as read: permitted", kube("mutation", "prod", true, false), ctx, Permitted},
		{"dev dry-run mutation judged as read: still permitted", kube("mutation", "dev", true, false), ctx, Permitted},
	}
	for _, tc := range cases {
		f, applies := KubeContextPolicy{}.Judge(tc.e, tc.ctx)
		if !applies || f.Verdict != tc.verdict {
			t.Errorf("%s: applies=%v verdict=%s (%s), want %s", tc.name, applies, f.Verdict, f.Reason, tc.verdict)
		}
	}
	if _, applies := (KubeContextPolicy{}).Judge(cmddesc.Effect{Kind: cmddesc.EffectRemote, Operation: "read", Resource: "origin"}, ctx); applies {
		t.Error("applied to a Family==\"\" (non-kubectl) remote effect")
	}
	if _, applies := (KubeContextPolicy{}).Judge(cmddesc.Effect{Kind: cmddesc.EffectPath, Path: "x"}, ctx); applies {
		t.Error("applied to a path effect")
	}
}

// TestStdioIsLocalPolicy: every EffectStdio effect is Permitted; a non-stdio
// effect does not apply.
func TestStdioIsLocalPolicy(t *testing.T) {
	f, applies := StdioIsLocal{}.Judge(cmddesc.Effect{Kind: cmddesc.EffectStdio, Stream: cmddesc.StreamStdout}, PolicyContext{})
	if !applies || f.Verdict != Permitted {
		t.Errorf("stdout: applies=%v verdict=%s", applies, f.Verdict)
	}
	if _, applies := (StdioIsLocal{}).Judge(cmddesc.Effect{Kind: cmddesc.EffectPath, Path: "x"}, PolicyContext{}); applies {
		t.Error("applied to a path effect")
	}
}

// TestProgramInterpretedPolicy: every EffectProgram effect is Permitted; a
// non-program effect does not apply.
func TestProgramInterpretedPolicy(t *testing.T) {
	f, applies := ProgramInterpreted{}.Judge(cmddesc.Effect{Kind: cmddesc.EffectProgram, Dialect: "sed", Program: "s/a/b/"}, PolicyContext{})
	if !applies || f.Verdict != Permitted {
		t.Errorf("program: applies=%v verdict=%s", applies, f.Verdict)
	}
	if _, applies := (ProgramInterpreted{}).Judge(cmddesc.Effect{Kind: cmddesc.EffectPath, Path: "x"}, PolicyContext{}); applies {
		t.Error("applied to a path effect")
	}
}

// TestChdirScopedPolicy: a static cd target is Permitted, a dynamic one (a
// live expansion, or `-`) is Unknown; a non-chdir effect does not apply.
func TestChdirScopedPolicy(t *testing.T) {
	if f, applies := (ChdirScoped{}).Judge(cmddesc.Effect{Kind: cmddesc.EffectChdir, Path: "sub"}, PolicyContext{}); !applies || f.Verdict != Permitted {
		t.Errorf("static: applies=%v verdict=%s", applies, f.Verdict)
	}
	if f, applies := (ChdirScoped{}).Judge(cmddesc.Effect{Kind: cmddesc.EffectChdir, Path: "$D", Dynamic: true}, PolicyContext{}); !applies || f.Verdict != Unknown {
		t.Errorf("dynamic: applies=%v verdict=%s", applies, f.Verdict)
	}
	if f, applies := (ChdirScoped{}).Judge(cmddesc.Effect{Kind: cmddesc.EffectChdir, Path: "-", Dynamic: true, Detail: "previous directory"}, PolicyContext{}); !applies || f.Verdict != Unknown || f.Reason == "" {
		t.Errorf("previous dir: applies=%v verdict=%s reason=%q", applies, f.Verdict, f.Reason)
	}
	if _, applies := (ChdirScoped{}).Judge(cmddesc.Effect{Kind: cmddesc.EffectPath, Path: "x"}, PolicyContext{}); applies {
		t.Error("applied to a path effect")
	}
}

// TestEnvAssignmentPolicy: reads are always Permitted; a dynamic NAME is
// Unknown; an injector name is Forbidden; an injector-ask/ask name is
// Unknown; any other static name is Permitted. It never returns Forbidden
// for a read, and a non-env effect does not apply.
func TestEnvAssignmentPolicy(t *testing.T) {
	set := func(name string, dynamic bool) cmddesc.Effect {
		return cmddesc.Effect{Kind: cmddesc.EffectEnv, EnvName: name, EnvSet: true, Dynamic: dynamic}
	}
	read := func(name string) cmddesc.Effect {
		return cmddesc.Effect{Kind: cmddesc.EffectEnv, EnvName: name, EnvSet: false}
	}
	cases := []struct {
		name    string
		e       cmddesc.Effect
		verdict FindingVerdict
	}{
		{"read is always permitted", read("LD_PRELOAD"), Permitted},
		{"dynamic name is unknown", set("$NAME", true), Unknown},
		{"injector var forbidden", set("LD_PRELOAD", false), Forbidden},
		{"another injector var forbidden", set("ZDOTDIR", false), Forbidden},
		{"BASH_FUNC_ prefix forbidden", set("BASH_FUNC_foo", false), Forbidden},
		{"BASH_FUNC_ with percent suffix forbidden", set("BASH_FUNC_foo%%", false), Forbidden},
		{"BASH_FUNC without trailing underscore is unknown", set("BASH_FUNC", false), Unknown},
		{"MY_BASH_FUNC_ is not a prefix match (unknown name)", set("MY_BASH_FUNC_x", false), Unknown},
		{"injector-ask var unknown", set("ENV", false), Unknown},
		{"ask var PATH unknown", set("PATH", false), Unknown},
		{"ask var HOME unknown", set("HOME", false), Unknown},
		{"unknown name abstains in prefix/export/env-operand form", set("FOO", false), Unknown},
		{"allowlisted name permitted", set("NO_COLOR", false), Permitted},
		{"allowlisted locale pattern name permitted", set("LC_ALL", false), Permitted},
		{"config-selecting name stays unknown", set("PAGER", false), Unknown},
		{"search-path name stays unknown", set("PYTHONPATH", false), Unknown},
	}
	for _, tc := range cases {
		f, applies := EnvAssignment{}.Judge(tc.e, PolicyContext{})
		if !applies || f.Verdict != tc.verdict {
			t.Errorf("%s: applies=%v verdict=%s (%s), want %s", tc.name, applies, f.Verdict, f.Reason, tc.verdict)
		}
	}
	if _, applies := (EnvAssignment{}).Judge(cmddesc.Effect{Kind: cmddesc.EffectPath, Path: "x"}, PolicyContext{}); applies {
		t.Error("applied to a path effect")
	}
}

// TestEnvAssignmentPolicy_ValueModeling (slice 3an, tc-8og1 item 5; tc-ife3
// item 5) exercises the three ported hermetic-value-approval predicates
// directly against cmddesc.Effect's new EnvValue/EnvExpansion/EnvCleared
// fields — see EnvAssignment's own doc comment for exactly what was ported
// from internal/rules/envvars.go and what was deliberately left out.
func TestEnvAssignmentPolicy_ValueModeling(t *testing.T) {
	env := func(name, value string, expansion cmdparse.ExpansionKind, cleared bool) cmddesc.Effect {
		return cmddesc.Effect{
			Kind: cmddesc.EffectEnv, EnvName: name, EnvSet: true,
			EnvValue: value, EnvExpansion: expansion, EnvCleared: cleared,
		}
	}
	cases := []struct {
		name    string
		e       cmddesc.Effect
		verdict FindingVerdict
	}{
		// preservesCallerValue's EXTEND shape: self-reference preserved, only
		// static absolute components added — Permitted.
		{"PATH extend, append", env("PATH", "$PATH:/nix/store/x/bin", cmdparse.ExpansionVarRef, false), Permitted},
		{"PATH extend, prepend", env("PATH", "/nix/store/x/bin:$PATH", cmdparse.ExpansionVarRef, false), Permitted},
		{"PATH extend, brace form", env("PATH", "${PATH}:/nix/store/x/bin", cmdparse.ExpansionVarRef, false), Permitted},
		{"HOME extend degenerate no-op", env("HOME", "$HOME", cmdparse.ExpansionVarRef, false), Permitted},
		// Not the extend shape: a REPLACEMENT (no self-reference) stays Unknown.
		{"PATH replacement no env -i", env("PATH", "/replaced", cmdparse.ExpansionNone, false), Unknown},
		// Extend shape, but a non-self component is not a static absolute
		// path (an ambient $VAR, e.g. $PWD/bin) — stays Unknown, matching
		// envvars.go's own coherence ruling (pg2-553z3, KEEP STRICT).
		{"PATH extend with ambient var component", env("PATH", "$PWD/bin:$PATH", cmdparse.ExpansionUnknown, false), Unknown},
		// Extend shape, but the added component embeds a substitution — this
		// slice's own conservative exclusion (pg2-kzqw2 not ported).
		{"PATH extend with substitution component", env("PATH", "$(dirname /a/b)/bin:$PATH", cmdparse.ExpansionUnknown, false), Unknown},
		// isHermeticEnvReplacement: env -i + static replacement — Permitted;
		// without EnvCleared the identical value stays Unknown.
		{"PATH replacement under env -i", env("PATH", "/usr/bin:/bin", cmdparse.ExpansionNone, true), Permitted},
		{"HOME replacement under env -i", env("HOME", "/tmp", cmdparse.ExpansionNone, true), Permitted},
		{"PATH replacement, env -i but relative component", env("PATH", "relative/bin", cmdparse.ExpansionNone, true), Unknown},
		{"PATH replacement, env -i but empty component (CWD hazard)", env("PATH", "/usr/bin:", cmdparse.ExpansionNone, true), Unknown},
		// isHermeticHomeReplacement's mktemp -d idiom — Permitted; PATH is
		// out of scope for this HOME-only relief even with the same value
		// shape.
		{"HOME mktemp -d fresh", env("HOME", "$(mktemp -d)", cmdparse.ExpansionSafeCmd, false), Permitted},
		{"PATH mktemp -d is not a HOME-only relief", env("PATH", "$(mktemp -d)", cmdparse.ExpansionSafeCmd, false), Unknown},
	}
	for _, tc := range cases {
		f, applies := EnvAssignment{}.Judge(tc.e, PolicyContext{})
		if !applies || f.Verdict != tc.verdict {
			t.Errorf("%s: applies=%v verdict=%s (%s), want %s", tc.name, applies, f.Verdict, f.Reason, tc.verdict)
		}
	}
}

// TestEnvAssignmentPolicy_GitLocating (docket tc-o14i5.3, packet
// tc-o14i5.3.3; absorbs tc-j0aa): GIT_DIR/GIT_INDEX_FILE are Forbidden only
// for a leaf that invokes git (EnvGitInvoking); the identical assignment on
// a non-git-invoking leaf (e.g. `GIT_DIR=/tmp/x go test ./...`) is no
// longer auto-rejected on the env-prefix alone — tc-j0aa's own narrowing
// ask — and instead falls to the same "static name outside the known-bad
// vocabulary" default any other unclassified name gets.
func TestEnvAssignmentPolicy_GitLocating(t *testing.T) {
	set := func(name string, gitInvoking bool) cmddesc.Effect {
		return cmddesc.Effect{Kind: cmddesc.EffectEnv, EnvName: name, EnvSet: true, EnvGitInvoking: gitInvoking}
	}
	cases := []struct {
		name    string
		e       cmddesc.Effect
		verdict FindingVerdict
	}{
		{"GIT_DIR on a git-invoking leaf is forbidden", set("GIT_DIR", true), Forbidden},
		{"GIT_INDEX_FILE on a git-invoking leaf is forbidden", set("GIT_INDEX_FILE", true), Forbidden},
		{"GIT_WORK_TREE on a git-invoking leaf is forbidden", set("GIT_WORK_TREE", true), Forbidden},
		{"GIT_COMMON_DIR on a git-invoking leaf is forbidden", set("GIT_COMMON_DIR", true), Forbidden},
		{"GIT_OBJECT_DIRECTORY on a git-invoking leaf is forbidden", set("GIT_OBJECT_DIRECTORY", true), Forbidden},
		{"GIT_COMMON_DIR on a non-git-invoking leaf is permitted", set("GIT_COMMON_DIR", false), Permitted},
		{"GIT_WORK_TREE on a non-git-invoking leaf is permitted", set("GIT_WORK_TREE", false), Permitted},
		{"GIT_DIR on a non-git-invoking leaf is permitted (tc-j0aa)", set("GIT_DIR", false), Permitted},
		{"GIT_INDEX_FILE on a non-git-invoking leaf is permitted (tc-j0aa)", set("GIT_INDEX_FILE", false), Permitted},
	}
	for _, tc := range cases {
		f, applies := EnvAssignment{}.Judge(tc.e, PolicyContext{})
		if !applies || f.Verdict != tc.verdict {
			t.Errorf("%s: applies=%v verdict=%s (%s), want %s", tc.name, applies, f.Verdict, f.Reason, tc.verdict)
		}
	}
}

// TestEnvAssignmentPolicy_PathPrependAgentWritable (docket tc-o14i5.3,
// packet tc-o14i5.3.3, Binding decision c): a PATH extend whose added
// component resolves into a zone this package's own write ladder treats as
// writable (here, the fixture's own project root) is Forbidden regardless
// of the preserves-caller-value shape matching; the identical shape against
// a directory outside every configured zone (unrecognized — PathUnknown)
// is unaffected by this check and keeps its pre-existing Permitted verdict
// (see TestEnvAssignmentPolicy_ValueModeling's "PATH extend, prepend" case
// for the zero-PathEval variant of the same shape). A PolicyContext with no
// PathEval configured at all (the zero value) cannot classify anything, so
// the hijack check is a no-op there — proven separately by every
// ValueModeling case above continuing to pass unchanged.
func TestEnvAssignmentPolicy_PathPrependAgentWritable(t *testing.T) {
	root, _ := fixture(t)
	pe := patheval.NewWithCWD(root, root)
	ctx := PolicyContext{PathEval: pe}

	writable := cmddesc.Effect{
		Kind: cmddesc.EffectEnv, EnvName: "PATH", EnvSet: true,
		EnvValue: filepath.Join(root, "bin") + ":$PATH", EnvExpansion: cmdparse.ExpansionVarRef,
	}
	if f, applies := (EnvAssignment{}).Judge(writable, ctx); !applies || f.Verdict != Forbidden {
		t.Errorf("prepend into project (agent-writable) root: applies=%v verdict=%s (%s), want forbidden", applies, f.Verdict, f.Reason)
	}

	unrecognized := cmddesc.Effect{
		Kind: cmddesc.EffectEnv, EnvName: "PATH", EnvSet: true,
		EnvValue: "/usr/bin:$PATH", EnvExpansion: cmdparse.ExpansionVarRef,
	}
	if f, applies := (EnvAssignment{}).Judge(unrecognized, ctx); !applies || f.Verdict != Permitted {
		t.Errorf("prepend into an unrecognized (non-agent-writable) dir: applies=%v verdict=%s (%s), want permitted (unaffected)", applies, f.Verdict, f.Reason)
	}
}

// TestTrustedCheckoutExecPolicy (slice 3x, tc-lc8f item 4e): CWD inside the
// shared fixture (a declared git workspace) is Permitted; CWD in a bare
// temp directory with no git/go marker is Unknown; a non-exec effect does
// not apply.
func TestTrustedCheckoutExecPolicy(t *testing.T) {
	root, _ := fixture(t)
	exec := cmddesc.Effect{Kind: cmddesc.EffectExec, Detail: "trusted checkout code", Source: "go test"}

	if f, applies := (TrustedCheckoutExec{}).Judge(exec, PolicyContext{CWD: root}); !applies || f.Verdict != Permitted {
		t.Errorf("inside git workspace: applies=%v verdict=%s (%s)", applies, f.Verdict, f.Reason)
	}
	if f, applies := (TrustedCheckoutExec{}).Judge(exec, PolicyContext{CWD: t.TempDir()}); !applies || f.Verdict != Unknown {
		t.Errorf("outside any declared workspace: applies=%v verdict=%s (%s)", applies, f.Verdict, f.Reason)
	}
	if f, applies := (TrustedCheckoutExec{}).Judge(exec, PolicyContext{}); !applies || f.Verdict != Unknown {
		t.Errorf("no CWD: applies=%v verdict=%s", applies, f.Verdict)
	}
	if _, applies := (TrustedCheckoutExec{}).Judge(cmddesc.Effect{Kind: cmddesc.EffectPath, Path: "x"}, PolicyContext{CWD: root}); applies {
		t.Error("applied to a path effect")
	}
}

// TestTrustedCheckoutExecPolicy_BuildToolFamily (tc-8og1 item 3 sub-slice
// 3; tc-vn5z Q1-Q5, ruled 2026-09-08) exercises judgeBuildToolVerb's own
// ladder: a Family!="" EffectExec is routed here, not the git/go
// marker-workspace branch, and Permitted requires BOTH an operator
// BuildToolVerbs declaration AND independent confirmation from
// deletable.DiscoveredVerbs (slice 3ag) that the verb is literally
// defined in-project — either alone abstains (Unknown), per Q3's "abstain
// otherwise, never guess".
//
// The "no BuildToolVerbs entries at all" case is this slice's migration-
// safety proof (the "5. SIZING" plan's own "needs a migration-safety test
// like TestBuildtools_EmptyConfig_JustAbstains's sibling" — production's
// analogue in internal/rules/buildtools/buildtools_test.go): an
// absent/empty operator config must leave the safe abstain default
// unchanged, exactly like RemoteLifecycle/KubeContexts/RemotePaths before
// it.
func TestTrustedCheckoutExecPolicy_BuildToolFamily(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "justfile"), []byte("check:\n    echo ok\n\nbuild:\n    echo build\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	noJustfile := t.TempDir()

	exec := func(tool, verb string, dynamic bool) cmddesc.Effect {
		return cmddesc.Effect{Kind: cmddesc.EffectExec, Family: tool, Operation: verb, Dynamic: dynamic}
	}
	justCheck := []evalcontract.VerbScopedApproval{{Tool: "just", Verb: "check"}}

	cases := []struct {
		name    string
		e       cmddesc.Effect
		ctx     PolicyContext
		verdict FindingVerdict
	}{
		{"dynamic verb", exec("just", "$V", true), PolicyContext{CWD: root, BuildToolVerbs: justCheck}, Unknown},
		{"no BuildToolVerbs configured at all (migration safety)", exec("just", "check", false), PolicyContext{CWD: root}, Unknown},
		{"unrelated tool configured, this one absent", exec("just", "check", false), PolicyContext{CWD: root, BuildToolVerbs: []evalcontract.VerbScopedApproval{{Tool: "npm", Verb: "build"}}}, Unknown},
		{"verb not declared for this tool", exec("just", "build", false), PolicyContext{CWD: root, BuildToolVerbs: justCheck}, Unknown},
		{"declared but workspace has no justfile", exec("just", "check", false), PolicyContext{CWD: noJustfile, BuildToolVerbs: justCheck}, Unknown},
		{"declared and default class, workspace confirms: permitted", exec("just", "check", false), PolicyContext{CWD: root, BuildToolVerbs: justCheck}, Permitted},
		{"declared with explicit class=project-tied, workspace confirms: permitted", exec("just", "check", false), PolicyContext{CWD: root, BuildToolVerbs: []evalcontract.VerbScopedApproval{{Tool: "just", Verb: "check", Class: evalcontract.VerbClassProjectTied}}}, Permitted},
		{"declared with an unrecognised/future class: not yet judged", exec("just", "check", false), PolicyContext{CWD: root, BuildToolVerbs: []evalcontract.VerbScopedApproval{{Tool: "just", Verb: "check", Class: "wrapper"}}}, Unknown},
	}
	for _, tc := range cases {
		f, applies := (TrustedCheckoutExec{}).Judge(tc.e, tc.ctx)
		if !applies || f.Verdict != tc.verdict {
			t.Errorf("%s: applies=%v verdict=%s (%s), want %s", tc.name, applies, f.Verdict, f.Reason, tc.verdict)
		}
	}
	// Family=="" is untouched by this branch — the pre-existing git/go
	// marker-workspace ladder still governs, proven by
	// TestTrustedCheckoutExecPolicy above; not re-asserted here.
}

// TestTrustedCheckoutExecPolicy_InstallableReference (tc-8og1 item 3
// sub-slice 5, the final sub-slice; tc-vn5z Q1-Q4) exercises
// judgeBuildToolVerb's second judged class, evalcontract.
// VerbClassInstallableReference: unlike VerbClassProjectTied (proven by
// TestTrustedCheckoutExecPolicy_BuildToolFamily above), an operator's
// declaration is sufficient BY ITSELF here — no deletable.DiscoveredVerbs
// confirmation is consulted or possible (no nixKind.Verbs facet exists,
// deliberately, per Q1) — but ONLY for an installable this policy
// classifies as LOCAL ("." or ".#<attr>"); a remote/registry-resolved
// installable stays Unknown even when explicitly declared under this
// class, proving the local-only guardrail is enforced in CODE, not merely
// left to operator discipline.
func TestTrustedCheckoutExecPolicy_InstallableReference(t *testing.T) {
	// Deliberately NO nix-related marker file anywhere: this class never
	// consults deletable.DiscoveredVerbs, so an empty CWD (no justfile/
	// package.json/devbox.json/flake.nix at all) must still permit a
	// declared local installable.
	root := t.TempDir()

	exec := func(verb string, dynamic bool) cmddesc.Effect {
		return cmddesc.Effect{Kind: cmddesc.EffectExec, Family: "nix", Operation: verb, Dynamic: dynamic}
	}
	installable := func(verb string) []evalcontract.VerbScopedApproval {
		return []evalcontract.VerbScopedApproval{{Tool: "nix", Verb: verb, Class: evalcontract.VerbClassInstallableReference}}
	}

	cases := []struct {
		name    string
		e       cmddesc.Effect
		ctx     PolicyContext
		verdict FindingVerdict
	}{
		{"declared local \".\": permitted, no discovery needed", exec(".", false), PolicyContext{CWD: root, BuildToolVerbs: installable(".")}, Permitted},
		{"declared local \".#build\": permitted", exec(".#build", false), PolicyContext{CWD: root, BuildToolVerbs: installable(".#build")}, Permitted},
		{"declared local \".#foo^bin\" (output selector): permitted", exec(".#foo^bin", false), PolicyContext{CWD: root, BuildToolVerbs: installable(".#foo^bin")}, Permitted},
		{"undeclared local \".\": unknown (no operator declaration)", exec(".", false), PolicyContext{CWD: root}, Unknown},
		{"declared but a DIFFERENT installable string: unknown", exec(".#build", false), PolicyContext{CWD: root, BuildToolVerbs: installable(".#deploy")}, Unknown},
		{"declared remote registry ref \"nixpkgs#hello\": still unknown — not local", exec("nixpkgs#hello", false), PolicyContext{CWD: root, BuildToolVerbs: installable("nixpkgs#hello")}, Unknown},
		{"declared remote github ref: still unknown — not local", exec("github:owner/repo#app", false), PolicyContext{CWD: root, BuildToolVerbs: installable("github:owner/repo#app")}, Unknown},
		{"declared relative path ref \"./sub#foo\": still unknown — deliberately out of the narrow local scope", exec("./sub#foo", false), PolicyContext{CWD: root, BuildToolVerbs: installable("./sub#foo")}, Unknown},
		{"dynamic installable: unknown regardless of declaration", exec("$INSTALLABLE", true), PolicyContext{CWD: root, BuildToolVerbs: installable(".")}, Unknown},
		{"no BuildToolVerbs configured at all (migration safety)", exec(".", false), PolicyContext{CWD: root}, Unknown},
	}
	for _, tc := range cases {
		f, applies := (TrustedCheckoutExec{}).Judge(tc.e, tc.ctx)
		if !applies || f.Verdict != tc.verdict {
			t.Errorf("%s: applies=%v verdict=%s (%s), want %s", tc.name, applies, f.Verdict, f.Reason, tc.verdict)
		}
	}
}

// TestRemotePathGuard (slice 3aa, tc-lc8f item 4g; tc-vn5z item 4): a PATH
// effect tagged Remote abstains by default under every one of the four
// wrapped policies, even where the LOCAL verdict would have been Forbidden
// (a secret, a read-only zone) or Permitted (an ordinary writable path) —
// the guard overrides the wrapped policy's own verdict unconditionally once
// it applies. The categorized-path hook (PolicyContext.RemotePaths)
// overrides that default per RemotePathRule's own proposed taxonomy; an
// unmatched host/prefix, or an unrecognised category, falls back to the
// ordinary abstain. A non-remote effect is untouched (regression: the
// wrapped policy's own verdict rides straight through).
func TestRemotePathGuard(t *testing.T) {
	root, home := fixture(t)
	pe := patheval.NewWithCWD(root, root)
	baseCtx := PolicyContext{PathEval: pe, CWD: root}

	read := func(p, remote string) cmddesc.Effect {
		return cmddesc.Effect{Kind: cmddesc.EffectPath, Access: cmddesc.AccessRead, Path: p, Remote: remote}
	}
	write := func(p, remote string) cmddesc.Effect {
		return cmddesc.Effect{Kind: cmddesc.EffectPath, Access: cmddesc.AccessTruncate, Path: p, Remote: remote}
	}
	del := func(p, remote string) cmddesc.Effect {
		return cmddesc.Effect{Kind: cmddesc.EffectPath, Access: cmddesc.AccessDelete, Path: p, Remote: remote}
	}

	// Local (non-remote) effects are UNCHANGED by the wrap: a secret read is
	// still Forbidden, a read-only-zone write is still Forbidden.
	if f, applies := (remotePathGuard{PathAccessPolicy{}}).Judge(read(filepath.Join(home, ".ssh", "id_rsa"), ""), baseCtx); !applies || f.Verdict != Forbidden {
		t.Errorf("local secret read: applies=%v verdict=%s, want Forbidden", applies, f.Verdict)
	}
	if f, applies := (remotePathGuard{PathAccessPolicy{}}).Judge(write("/nix/store/x", ""), baseCtx); !applies || f.Verdict != Forbidden {
		t.Errorf("local read-only-zone write: applies=%v verdict=%s, want Forbidden", applies, f.Verdict)
	}

	// Remote effects abstain by DEFAULT, even where the local verdict would
	// have been Forbidden or Permitted. ADR 0068 P5 (tc-mkpaz.5) collapsed
	// the four distinct policy VALUES this table used to exercise
	// (NoReadOfSecretPath, NoWriteToReadOnlyPath, NoReadOfUnreadablePath,
	// DeleteAccess) into the single PathAccessPolicy, so every row now
	// wraps the same value — the point of the table is still that the
	// REMOTE default abstains regardless of what the local verdict would
	// have been for each effect shape.
	remoteCases := []struct {
		name string
		e    cmddesc.Effect
	}{
		{"remote read-only-zone write no longer forbidden", write("/nix/store/x", "host")},
		{"remote ordinary read no longer permitted", read("README.md", "host")},
		{"remote delete-of-root no longer forbidden", del("/", "host")},
	}
	for _, tc := range remoteCases {
		f, applies := (remotePathGuard{PathAccessPolicy{}}).Judge(tc.e, baseCtx)
		if !applies || f.Verdict != Unknown {
			t.Errorf("%s: applies=%v verdict=%s (%s), want Unknown", tc.name, applies, f.Verdict, f.Reason)
		}
	}

	// A remote read of a secret-pattern path stays Forbidden (ADR 0142 item 4),
	// ahead of any categorized override.
	if f, applies := (remotePathGuard{PathAccessPolicy{}}).Judge(read(filepath.Join(home, ".ssh", "id_rsa"), "host"), baseCtx); !applies || f.Verdict != Forbidden {
		t.Errorf("remote secret read: applies=%v verdict=%s (%s), want Forbidden", applies, f.Verdict, f.Reason)
	}

	// The categorized-path hook overrides the default per host+prefix,
	// first match wins; a non-matching host/prefix or an unrecognised
	// category falls back to the ordinary abstain.
	hookCtx := baseCtx
	hookCtx.RemotePaths = map[string][]evalcontract.RemotePathRule{
		"host": {
			{Prefix: "/var/log", Category: "read-only"},
			{Prefix: "/srv/data", Category: "writable"},
			{Prefix: "/srv/scratch", Category: "deletable"},
			{Prefix: "/srv/locked", Category: "protected"},
			{Prefix: "/srv/mystery", Category: "not-a-real-category"},
		},
	}
	hookCases := []struct {
		name    string
		e       cmddesc.Effect
		verdict FindingVerdict
	}{
		{"read-only: read permitted", read("/var/log/syslog", "host"), Permitted},
		{"read-only: write forbidden", write("/var/log/syslog", "host"), Forbidden},
		{"writable: write permitted", write("/srv/data/x", "host"), Permitted},
		{"writable: delete needs consent", del("/srv/data/x", "host"), Unknown},
		{"deletable: delete permitted", del("/srv/scratch/x", "host"), Permitted},
		{"protected: read forbidden", read("/srv/locked/x", "host"), Forbidden},
		{"protected: write forbidden", write("/srv/locked/x", "host"), Forbidden},
		{"unrecognised category falls back to abstain", read("/srv/mystery/x", "host"), Unknown},
		{"non-matching prefix falls back to abstain", read("/var/lib/other", "host"), Unknown},
		{"non-matching host falls back to abstain", read("/var/log/syslog", "otherhost"), Unknown},
	}
	for _, tc := range hookCases {
		f, applies := (remotePathGuard{PathAccessPolicy{}}).Judge(tc.e, hookCtx)
		if !applies || f.Verdict != tc.verdict {
			t.Errorf("%s: applies=%v verdict=%s (%s), want %s", tc.name, applies, f.Verdict, f.Reason, tc.verdict)
		}
	}

	// The wildcard/default entry (evalcontract.RemoteHostWildcard, slice
	// 3am, tc-vn5z item 4b) applies to any host with no per-host entry of
	// its own (or whose per-host entry doesn't match); a host-specific
	// entry, when present and matching, ALWAYS wins over the wildcard for
	// the SAME effect — this slice's own conservative call for the
	// precedence question the ruling left open (normal override semantics:
	// specific beats general). Kept in a SEPARATE context from hookCtx
	// above so this table cannot change any of hookCases' own assertions
	// (in particular "non-matching host falls back to abstain").
	wildcardCtx := baseCtx
	wildcardCtx.RemotePaths = map[string][]evalcontract.RemotePathRule{
		"host": {
			{Prefix: "/var/log", Category: "protected"},
		},
		evalcontract.RemoteHostWildcard: {
			{Prefix: "/var/log", Category: "read-only"},
			{Prefix: "/var/tmp", Category: "deletable"},
		},
	}
	wildcardCases := []struct {
		name    string
		e       cmddesc.Effect
		verdict FindingVerdict
	}{
		{"wildcard: unlisted host reads via wildcard read-only", read("/var/log/syslog", "otherhost"), Permitted},
		{"wildcard: unlisted host delete via wildcard deletable", del("/var/tmp/x", "otherhost"), Permitted},
		{"wildcard: unlisted host, unmatched prefix still abstains", read("/etc/passwd", "otherhost"), Unknown},
		{"host-specific entry overrides the wildcard for the same host+prefix", read("/var/log/syslog", "host"), Forbidden},
	}
	for _, tc := range wildcardCases {
		f, applies := (remotePathGuard{PathAccessPolicy{}}).Judge(tc.e, wildcardCtx)
		if !applies || f.Verdict != tc.verdict {
			t.Errorf("%s: applies=%v verdict=%s (%s), want %s", tc.name, applies, f.Verdict, f.Reason, tc.verdict)
		}
	}
}

// targetLookupEntry is one fixture row for buildTargetLookup.
type targetLookupEntry struct {
	name  string
	kind  targetspec.TargetKind
	class targetspec.TargetClass
}

// buildTargetLookup builds a real *targetspec.Lookup (via
// targetspec.Repository, an in-memory embedded fs.FS layer — never a fake/
// hand-rolled stand-in) from entries, exactly mirroring how a real caller
// would load one. This is deliberately NOT a hand-built struct literal:
// targetspec.Lookup's field is unexported, and going through the real
// Repository is what proves TargetSpecPolicy composes correctly with the
// actual loader this packet's Contract promises, not just with a shape that
// happens to satisfy PolicyContext.TargetSpec's type.
func buildTargetLookup(t *testing.T, entries []targetLookupEntry) *targetspec.Lookup {
	t.Helper()
	fsys := fstest.MapFS{}
	for i, e := range entries {
		spec := specfmt.Spec{
			Version: specfmt.FormatVersion,
			Kind:    specfmt.KindTarget,
			Name:    e.name,
			Target: &specfmt.TargetSpecV1{
				TargetKind: e.kind,
				Class:      e.class,
				Citation:   specfmt.Citation{Source: "test fixture"},
			},
		}
		data, err := json.Marshal(spec)
		if err != nil {
			t.Fatalf("marshal target fixture %d: %v", i, err)
		}
		fsys[fmt.Sprintf("%d.json", i)] = &fstest.MapFile{Data: data}
	}
	lookup, conflicts, invalid, err := targetspec.NewRepository(fsys, "", "").Load()
	if err != nil {
		t.Fatalf("targetspec Load: %v", err)
	}
	if len(conflicts) != 0 || len(invalid) != 0 {
		t.Fatalf("targetspec Load: conflicts=%#v invalid=%#v, want none", conflicts, invalid)
	}
	return lookup
}

// TestTargetSpecPolicy_Kubectl exercises TargetSpecPolicy's P8 ladder
// (docket tc-o14i5.3, packet tc-o14i5.3.4) against kubectl EffectRemote
// effects: production rejects, unlisted abstains, trusted-dev defers
// (applies=false), a "read" Operation never applies, and a dynamic/unnamed
// context is Unknown regardless of configuration.
func TestTargetSpecPolicy_Kubectl(t *testing.T) {
	lookup := buildTargetLookup(t, []targetLookupEntry{
		{"prod-k8s", targetspec.TargetKindKubeContext, targetspec.TargetClassProduction},
		{"dev", targetspec.TargetKindKubeContext, targetspec.TargetClassTrustedDev},
	})
	ctx := PolicyContext{TargetSpec: lookup}

	kube := func(op, context string, dynamic bool) cmddesc.Effect {
		return cmddesc.Effect{Kind: cmddesc.EffectRemote, Operation: op, Resource: context, Family: "kubectl", Dynamic: dynamic}
	}

	cases := []struct {
		name    string
		e       cmddesc.Effect
		applies bool
		verdict FindingVerdict
	}{
		{"production mutation rejected", kube("mutation", "prod-k8s", false), true, Forbidden},
		{"production exec rejected (Binding decision d: exec folds into mutation-class)", kube("exec", "prod-k8s", false), true, Forbidden},
		{"unlisted context abstains", kube("mutation", "staging", false), true, Unknown},
		{"trusted-dev defers to the effect (applies=false)", kube("mutation", "dev", false), false, Unknown},
		{"read never applies, any context", kube("read", "prod-k8s", false), false, Unknown},
		{"dynamic context is Unknown even if it matches a configured name", kube("mutation", "prod-k8s", true), true, Unknown},
		{"empty context (no --context at all) is Unknown", kube("mutation", "", false), true, Unknown},
	}
	for _, tc := range cases {
		f, applies := (TargetSpecPolicy{}).Judge(tc.e, ctx)
		if applies != tc.applies {
			t.Errorf("%s: applies=%v, want %v (finding=%+v)", tc.name, applies, tc.applies, f)
			continue
		}
		if applies && f.Verdict != tc.verdict {
			t.Errorf("%s: verdict=%s (%s), want %s", tc.name, f.Verdict, f.Reason, tc.verdict)
		}
	}

	if _, applies := (TargetSpecPolicy{}).Judge(cmddesc.Effect{Kind: cmddesc.EffectPath, Path: "x"}, ctx); applies {
		t.Error("applied to a path effect with no Remote")
	}
}

// TestTargetSpecPolicy_SSH exercises the same P8 ladder against ssh/scp
// remote-scope EffectPath effects: a WRITE-class access to a production ssh
// host rejects, an unlisted host abstains, a trusted-dev host defers, and a
// READ is never judged by this policy (remotePathGuard's own remote-abstain
// default governs reads).
func TestTargetSpecPolicy_SSH(t *testing.T) {
	lookup := buildTargetLookup(t, []targetLookupEntry{
		{"prod.internal", targetspec.TargetKindSSHHost, targetspec.TargetClassProduction},
		{"dev.internal", targetspec.TargetKindSSHHost, targetspec.TargetClassTrustedDev},
	})
	ctx := PolicyContext{TargetSpec: lookup}

	path := func(access cmddesc.PathAccess, remote string) cmddesc.Effect {
		return cmddesc.Effect{Kind: cmddesc.EffectPath, Access: access, Path: "/etc/x", Remote: remote}
	}

	cases := []struct {
		name    string
		e       cmddesc.Effect
		applies bool
		verdict FindingVerdict
	}{
		{"write to production host rejected", path(cmddesc.AccessTruncate, "prod.internal"), true, Forbidden},
		{"delete on production host rejected", path(cmddesc.AccessDelete, "prod.internal"), true, Forbidden},
		{"write to unlisted host abstains", path(cmddesc.AccessModify, "other.internal"), true, Unknown},
		{"write to trusted-dev host defers (applies=false)", path(cmddesc.AccessCreate, "dev.internal"), false, Unknown},
		{"read on production host never applies", path(cmddesc.AccessRead, "prod.internal"), false, Unknown},
		{"local (non-remote) write never applies", path(cmddesc.AccessTruncate, ""), false, Unknown},
	}
	for _, tc := range cases {
		f, applies := (TargetSpecPolicy{}).Judge(tc.e, ctx)
		if applies != tc.applies {
			t.Errorf("%s: applies=%v, want %v (finding=%+v)", tc.name, applies, tc.applies, f)
			continue
		}
		if applies && f.Verdict != tc.verdict {
			t.Errorf("%s: verdict=%s (%s), want %s", tc.name, f.Verdict, f.Reason, tc.verdict)
		}
	}
}

// TestTargetSpecPolicy_NilTargetSpecIsCompleteNoOp is the P6 rollback
// regression guard: an operator who has never configured ANY target-spec
// data (PolicyContext.TargetSpec's zero value, nil) must see TargetSpecPolicy
// contribute NOTHING — applies=false for every effect it would otherwise
// judge, including a production-NAMED context, so every pre-existing
// KubeContexts-based verdict (KubeContextPolicy) is byte-identical to before
// this policy existed. Without this, EVERY kubectl mutation on EVERY
// operator who has not yet adopted target-spec would silently downgrade
// from whatever KubeContexts already permitted to Abstain (found=false =>
// "unlisted", for every context, since none would ever be listed) — this
// test is what caught exactly that regression during this packet's own
// implementation.
func TestTargetSpecPolicy_NilTargetSpecIsCompleteNoOp(t *testing.T) {
	ctx := PolicyContext{} // TargetSpec is nil — the zero value
	effects := []cmddesc.Effect{
		{Kind: cmddesc.EffectRemote, Operation: "mutation", Resource: "prod", Family: "kubectl"},
		{Kind: cmddesc.EffectRemote, Operation: "exec", Resource: "prod", Family: "kubectl"},
		{Kind: cmddesc.EffectPath, Access: cmddesc.AccessTruncate, Path: "/etc/x", Remote: "prod.internal"},
	}
	for _, e := range effects {
		if _, applies := (TargetSpecPolicy{}).Judge(e, ctx); applies {
			t.Errorf("%s: applies=true with a nil TargetSpec, want false (P6 rollback no-op)", e)
		}
	}
}

// TestTargetSpecKubectlFlagScanAnywhereAbstains is an end-to-end
// (Evaluate()-driven) check that the cmddesc-level "anywhere in argv" fix
// (interpreter_kubectl.go's kubectlScanTargetFlags) actually reaches the
// SAME Abstain outcome KubeContextPolicy already gives a dynamic/unnamed
// context — this packet's Validation item 2 ("kubectl flag scan finds
// --kubeconfig/--server anywhere in argv, not only leading position;
// KUBECONFIG= env assignment triggers the same unlisted-target Abstain
// path"). This does not need PolicyContext.TargetSpec configured at all:
// forcing Dynamic true is what routes the effect into KubeContextPolicy's
// own pre-existing Dynamic-is-Unknown branch (and would ALSO route into
// TargetSpecPolicy's identical branch were TargetSpec configured) — the
// fix's whole point is to make BOTH policies see the SAME "this context's
// identity is not trustworthy" signal, not just this packet's own new
// policy.
func TestTargetSpecKubectlFlagScanAnywhereAbstains(t *testing.T) {
	reg := cmddesc.DefaultRegistry()
	policies := DefaultPolicies()

	cases := []struct {
		name string
		cmd  string
	}{
		{"--context after the subcommand still resolves (sanity: not itself an abstain case)", "kubectl --context dev get pods"},
		{"--server given anywhere alongside --context forces abstain", "kubectl --context dev get pods --server https://other"},
		{"--kubeconfig given anywhere alongside --context forces abstain", "kubectl get pods --context dev --kubeconfig /tmp/other.yaml"},
		{"inline KUBECONFIG= env assignment alongside --context forces abstain", "KUBECONFIG=/tmp/other.yaml kubectl --context dev get pods"},
	}
	// Every case above uses a context name ("dev") that is NOT configured in
	// KubeContextDefaultAllow/KubeContexts, so absent the kubeconfig/server
	// override every one of them abstains anyway (an unconfigured context is
	// Unknown by KubeContextPolicy's own default) -- to prove the override
	// specifically is what forces the SAME context name that WOULD otherwise
	// resolve to Abstain, configure "dev" as a fully-permitted context and
	// confirm the override cases still abstain despite that.
	req := evalcontract.Request{
		CWD: "/repo", ProjectRoot: "/repo",
		KubeContexts: map[string]evalcontract.KubeContextRule{"dev": {Allow: []string{"read"}}},
	}

	for _, tc := range cases {
		req.Command = tc.cmd
		resp := Evaluate(req, reg, policies, DefaultGraphPolicies())
		if tc.name == "--context after the subcommand still resolves (sanity: not itself an abstain case)" {
			if resp.Decision != evalcontract.Approve {
				t.Errorf("%s: decision=%s, want approve (dev's own KubeContexts entry allows read)", tc.cmd, resp.Decision)
			}
			continue
		}
		if resp.Decision != evalcontract.Abstain {
			t.Errorf("%s: decision=%s, want abstain (reason: %s)", tc.cmd, resp.Decision, resp.Reason)
		}
	}
}
