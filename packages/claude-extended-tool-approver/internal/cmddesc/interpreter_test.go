package cmddesc

import (
	"reflect"
	"sort"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"
)

func leaf(t *testing.T, command string) cmdparse.ParsedCommand {
	t.Helper()
	sp := cmdparse.ParseShell(command)
	if sp.Unparseable || len(sp.Leaves) != 1 {
		t.Fatalf("expected one leaf for %q: %+v", command, sp)
	}
	return sp.Leaves[0]
}

// TestHeadIsRegistryOnly: head is a plain schema VALUE with no interpreter
// name, so the generic interpreter is the one resolved for it, and that
// interpreter produces the same result whatever the schema is CALLED.
func TestHeadIsRegistryOnly(t *testing.T) {
	reg := DefaultRegistry()
	schema, ok := reg.Lookup("head")
	if !ok {
		t.Fatal("head not registered")
	}
	if schema.Interpreter != "" {
		t.Fatalf("head names interpreter %q; must be generic", schema.Interpreter)
	}
	in, ok := LookupInterpreter(schema.Interpreter)
	if !ok {
		t.Fatal("no interpreter for the empty name")
	}
	if _, isGeneric := in.(GenericInterpreter); !isGeneric {
		t.Fatalf("resolved %T, want GenericInterpreter", in)
	}
	if schema.Provenance == "" || len(schema.Flags) == 0 || schema.Positionals.Rest != PathRead {
		t.Errorf("head schema is not a complete value: %+v", schema)
	}

	l := leaf(t, "head -n 5 README.md")
	got := in.Interpret(l, schema, Context{})
	renamed := schema
	renamed.Name = "not-head"
	if again := in.Interpret(l, renamed, Context{}); !reflect.DeepEqual(got, again) {
		t.Errorf("interpreter result depends on schema.Name:\n%+v\n%+v", got, again)
	}
	want := []Effect{
		{Kind: EffectPath, Path: "README.md", Access: AccessRead, Source: "arg 2", FromPositional: true},
		{Kind: EffectStdio, Stream: StreamStdout},
	}
	if !got.Sufficient || !reflect.DeepEqual(got.Effects, want) {
		t.Errorf("got %+v, want effects %+v", got, want)
	}
}

// TestRmIsRegistryOnly: the same proof for rm — a plain schema value, the
// generic interpreter, and a result that does not depend on schema.Name.
func TestRmIsRegistryOnly(t *testing.T) {
	reg := DefaultRegistry()
	schema, ok := reg.Lookup("rm")
	if !ok {
		t.Fatal("rm not registered")
	}
	if schema.Interpreter != "" {
		t.Fatalf("rm names interpreter %q; must be generic", schema.Interpreter)
	}
	in, ok := LookupInterpreter(schema.Interpreter)
	if !ok {
		t.Fatal("no interpreter for the empty name")
	}
	if _, isGeneric := in.(GenericInterpreter); !isGeneric {
		t.Fatalf("resolved %T, want GenericInterpreter", in)
	}
	if schema.Provenance == "" || len(schema.Flags) == 0 || schema.Positionals.Rest != PathDelete {
		t.Errorf("rm schema is not a complete value: %+v", schema)
	}

	l := leaf(t, "rm -rf a -- -b")
	got := in.Interpret(l, schema, Context{})
	renamed := schema
	renamed.Name = "not-rm"
	if again := in.Interpret(l, renamed, Context{}); !reflect.DeepEqual(got, again) {
		t.Errorf("interpreter result depends on schema.Name:\n%+v\n%+v", got, again)
	}
	want := []Effect{
		{Kind: EffectPath, Path: "a", Access: AccessDelete, Source: "arg 1", FromPositional: true},
		{Kind: EffectPath, Path: "-b", Access: AccessDelete, Source: "arg 3", FromPositional: true},
	}
	if !got.Sufficient || !reflect.DeepEqual(got.Effects, want) {
		t.Errorf("got %+v, want effects %+v", got, want)
	}
}

// TestMkdirIsRegistryOnly: the same proof as TestHeadIsRegistryOnly/
// TestRmIsRegistryOnly for slice 3e's new top-level command mkdir — a plain
// schema value, the generic interpreter, and a result that does not depend
// on schema.Name.
func TestMkdirIsRegistryOnly(t *testing.T) {
	reg := DefaultRegistry()
	schema, ok := reg.Lookup("mkdir")
	if !ok {
		t.Fatal("mkdir not registered")
	}
	if schema.Interpreter != "" {
		t.Fatalf("mkdir names interpreter %q; must be generic", schema.Interpreter)
	}
	in, ok := LookupInterpreter(schema.Interpreter)
	if !ok {
		t.Fatal("no interpreter for the empty name")
	}
	if _, isGeneric := in.(GenericInterpreter); !isGeneric {
		t.Fatalf("resolved %T, want GenericInterpreter", in)
	}
	if schema.Provenance == "" || len(schema.Flags) == 0 || schema.Positionals.Rest != PathCreate {
		t.Errorf("mkdir schema is not a complete value: %+v", schema)
	}

	l := leaf(t, "mkdir -p a")
	got := in.Interpret(l, schema, Context{})
	renamed := schema
	renamed.Name = "not-mkdir"
	if again := in.Interpret(l, renamed, Context{}); !reflect.DeepEqual(got, again) {
		t.Errorf("interpreter result depends on schema.Name:\n%+v\n%+v", got, again)
	}
	want := []Effect{
		{Kind: EffectPath, Path: "a", Access: AccessCreate, Source: "arg 1", FromPositional: true},
	}
	if !got.Sufficient || !reflect.DeepEqual(got.Effects, want) {
		t.Errorf("got %+v, want effects %+v", got, want)
	}
}

func TestGenericInterpreter(t *testing.T) {
	reg := DefaultRegistry()
	cat, _ := reg.Lookup("cat")
	head, _ := reg.Lookup("head")
	in := GenericInterpreter{}

	cases := []struct {
		name       string
		schema     CommandSchema
		command    string
		sufficient bool
		effects    []Effect
	}{
		{
			"stdin when no path operands", cat, "cat", true,
			[]Effect{{Kind: EffectStdio, Stream: StreamStdin, Source: "stdin"}, {Kind: EffectStdio, Stream: StreamStdout}},
		},
		{
			"stdin token is stdin not a path", cat, "cat -", true,
			[]Effect{{Kind: EffectStdio, Stream: StreamStdin, Source: "stdin"}, {Kind: EffectStdio, Stream: StreamStdout}},
		},
		{
			"bundled short flags", cat, "cat -nb a b", true,
			[]Effect{
				{Kind: EffectPath, Path: "a", Access: AccessRead, Source: "arg 1", FromPositional: true},
				{Kind: EffectPath, Path: "b", Access: AccessRead, Source: "arg 2", FromPositional: true},
				{Kind: EffectStdio, Stream: StreamStdout},
			},
		},
		{
			"end of options", cat, "cat -- --number", true,
			[]Effect{{Kind: EffectPath, Path: "--number", Access: AccessRead, Source: "arg 1", FromPositional: true}, {Kind: EffectStdio, Stream: StreamStdout}},
		},
		{"unknown long flag", cat, "cat --weird a", false, nil},
		{"unknown short in bundle", cat, "cat -nz a", false, nil},
		{
			"live expansion is dynamic", cat, `cat "$F"`, true,
			[]Effect{{Kind: EffectPath, Path: "$F", Access: AccessRead, Dynamic: true, Source: "arg 0", FromPositional: true}, {Kind: EffectStdio, Stream: StreamStdout}},
		},
		{
			"glued long value", head, "head --lines=3 a", true,
			[]Effect{{Kind: EffectPath, Path: "a", Access: AccessRead, Source: "arg 1", FromPositional: true}, {Kind: EffectStdio, Stream: StreamStdout}},
		},
		{
			"glued short value", head, "head -n5 a", true,
			[]Effect{{Kind: EffectPath, Path: "a", Access: AccessRead, Source: "arg 1", FromPositional: true}, {Kind: EffectStdio, Stream: StreamStdout}},
		},
		{
			"separate value is not a path", head, "head -n README.md", true,
			[]Effect{{Kind: EffectStdio, Stream: StreamStdin, Source: "stdin"}, {Kind: EffectStdio, Stream: StreamStdout}},
		},
		{"missing value", head, "head -n", false, nil},
		{"arity-0 flag given a value", cat, "cat --number=3 a", false, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := in.Interpret(leaf(t, tc.command), tc.schema, Context{})
			if got.Sufficient != tc.sufficient {
				t.Fatalf("sufficient = %v (%s), want %v", got.Sufficient, got.Insufficiency, tc.sufficient)
			}
			if tc.sufficient && !reflect.DeepEqual(got.Effects, tc.effects) {
				t.Errorf("effects = %+v\nwant     %+v", got.Effects, tc.effects)
			}
			if !tc.sufficient && got.Insufficiency == "" {
				t.Error("insufficient without a reason")
			}
		})
	}
}

// TestUnknownFlagInert: the schema-level policy, not a command, decides that
// unmodeled flags are inert.
func TestUnknownFlagInert(t *testing.T) {
	s := CommandSchema{Name: "x", Positionals: PositionalSpec{Rest: PathRead}, UnknownFlag: UnknownFlagInert}
	got := GenericInterpreter{}.Interpret(leaf(t, "x --anything a"), s, Context{})
	if !got.Sufficient || len(got.Effects) != 1 || got.Effects[0].Path != "a" {
		t.Errorf("got %+v", got)
	}
}

// TestUnknownTransformFailsClosed: a transform value the interpreter does not
// know makes the interpretation insufficient rather than passing effects on.
func TestUnknownTransformFailsClosed(t *testing.T) {
	s := CommandSchema{
		Name:        "x",
		Flags:       map[string]FlagSpec{"-z": {Transform: EffectTransform{Kind: TransformKind(99)}}},
		Positionals: PositionalSpec{Rest: PathRead},
	}
	got := GenericInterpreter{}.Interpret(leaf(t, "x -z a"), s, Context{})
	if got.Sufficient {
		t.Errorf("expected insufficient, got %+v", got)
	}
}

// TestExportNUnexportUnknownFlag: slice 3g — `-n` (unexport) is removed
// from exportSchema's Flags entirely, so it is an unknown flag: the whole
// interpretation is insufficient and FOO's positional is never routed
// through EnvAssign at all. This replaces the old (incorrect) modeling that
// treated `export -n FOO` as if `-n` were inert and FOO were a plain SET of
// FOO, which would have wrongly reached the EnvAssignment policy as
// EffectEnv{EnvSet: true} for a name that is actually being un-exported.
func TestExportNUnexportUnknownFlag(t *testing.T) {
	reg := DefaultRegistry()
	schema, ok := reg.Lookup("export")
	if !ok {
		t.Fatal("export not registered")
	}
	in, ok := LookupInterpreter(schema.Interpreter)
	if !ok {
		t.Fatal("no interpreter for export")
	}
	got := in.Interpret(leaf(t, "export -n FOO"), schema, Context{})
	if got.Sufficient {
		t.Errorf("export -n FOO: sufficient = true, want false (unknown flag)")
	}
	if got.Insufficiency == "" {
		t.Error("insufficient without a reason")
	}
	for _, e := range got.Effects {
		if e.Kind == EffectEnv {
			t.Errorf("export -n FOO: unexpected EffectEnv %+v — -n must not route FOO through EnvAssign", e)
		}
	}
}

func TestRegistryNames(t *testing.T) {
	// The pre-pg2-cjfpy.2 registry, then the plugin-instructed additions
	// (registry_plugin_tools.go): kept as two lists so a reader can see which
	// names are the original core and which the epic added.
	want := []string{
		".", "[", "assume", "awk", "bash", "bd", "cat", "cd", "cp", "curl", "devbox", "echo", "export", "false", "find", "gawk", "git", "go", "gofmt", "grep",
		"head", "jq", "just", "kubectl", "ls", "mkdir", "nix", "npm", "pb", "pg-git-lander", "pg-reconcile-repo", "pgrep", "pn", "pnwf", "pre-land-eval", "printf", "ps", "rm", "rtk", "scp", "sed", "sh", "sleep", "sort", "source", "ssh", "tail", "tee",
		"test", "treefmt", "true", "wc", "which", "xargs", "yq",
	}
	want = append(
		want,
		"assemble-packet.sh", "audit-docket-label-leak.sh", "bats", "bgcheck", "bgwait", "capture-prefix-snapshots.sh", "chunk-for-bd-field.sh",
		"claude-extended-tool-approver", "create-packet.sh", "du", "fd", "gh", "handoff-create", "impl-traces.sh",
		"integrate-branch-support", "launchctl", "lsof", "man", "name-collisions.sh", "pg-ccaudit", "ping", "pg-go-mutate",
		"pg-gwm", "pg-hooks", "pg-review", "pg-test-runner", "pg-wi-flow", "prek", "relocation-check.sh", "resolve-imports.sh", "rg", "self-checks.sh",
		"session-mode", "trace-extract.sh", "update-packet.sh", "wtdone",
	)
	// pg2-cjfpy.4: the ZR plugin CLIs (registry_workplace.go). `gh` is NOT
	// repeated here: it is one schema (registry_plugin_tools.go) that also
	// carries the ZR auth/extension/stack subcommands.
	want = append(
		want,
		"cut", "df", "df-jira-refs", "lat-survey",
		"pg-connector", "pg-desk", "pg-disk-reclaimer", "pjira", "rc-branch", "rc-preflight", "rc-probe", "rc-sentinel",
	)
	// pg2-maars: the bd-writing class D scripts of the same plugins.
	want = append(
		want,
		"lat-wire", "rc-claim", "rc-fp", "rc-park",
	)
	// pg2-19hdz: the class D publish script that needed a new policy judgment.
	want = append(want, "rc-publish")
	// pg2-niyyq: the plugin support tools whose schema was missing
	// (registry_plugin_support_tools.go).
	want = append(want, "hand-to-human", "pg-router", "wtnew")
	want = append(want, "support-request")
	// The pool-worker tool schema (registry_ccpool.go).
	want = append(want, "ccpool")
	// pg2-ve5xen: the Rust CLI tools sd and ast-grep (registry_plugin_tools.go).
	want = append(want, "ast-grep", "sd")
	// pg2-dbrsg: the shell builtins skills' control-flow statements use.
	want = append(want, "exit", "pwd", "read", "shift")
	// pg2-slsc0: the read-only probes the pb plugin instructs
	// (registry_plugin_probes.go; pwd is pg2-dbrsg's builtin schema).
	want = append(want, "command", "date", "diff", "readlink")
	// pg2-33slg: darwin-rebuild (build only) and pa-monitor (status / info).
	want = append(want, "darwin-rebuild", "pa-monitor")
	// Read-only recorder status for dontAsk pool sessions.
	want = append(want, "pg-claude-code-recorder")
	// tc-o14i5.3.5: sqlite3 (-init config source, -cmd exec program).
	want = append(want, "sqlite3")
	// pg2-02knr: the session/actor id idiom's pure filters.
	want = append(want, "tr", "uuidgen")
	// Remote host-administration schemas (registry_remote_exec.go).
	want = append(want, "journalctl", "dmesg", "systemctl", "sshpass", "qm", "ipmitool", "pvesh", "ssacli", "iostat", "getent", "groups", "timedatectl", "synopkg", "tc-support", "ha", "forgejo-api", "tc-secrets", "vmstat", "lscpu", "vainfo", "upower")
	// Phase 4 safe-commands specs for programs that had no schema
	// (registry_safecmds_nospec.go).
	want = append(want, "shellcheck", "python3", "perl", "uniq", "env", "basename", "dirname", "realpath", "printenv", "id",
		"whoami", "uname", "uptime", "stat", "base64", "paste", "touch", "chmod", "mv",
		"truncate", "ln", "install",
		"break", "continue", "return", "type", "set")
	// Phase 4 dangerous-commands specs (registry_dangerouscmds.go).
	want = append(want, "sudo", "su", "doas", "reboot", "shutdown", "halt", "poweroff",
		"fdisk", "parted", "mkfs", "dd", "wget", "nc", "ncat", "netcat", "telnet", "sftp",
		"umount", "mount", "mkfs.ext2", "mkfs.ext3", "mkfs.ext4", "mkfs.xfs", "mkfs.btrfs",
		"mkfs.vfat", "mkfs.fat", "mkfs.ntfs", "mkfs.exfat", "mkfs.f2fs")
	// Archive, temp-file and host-probe specs (registry_hostprobe_tools.go).
	want = append(want, "tar", "mktemp", "unzip", "jar", "sysctl", "xxd", "strings", "prove", "pre-commit")
	// Phase 4 infrastructure specs (registry_infra.go).
	want = append(want, "docker", "vault", "kill", "terraform")
	// Phase 4 build-tool specs (registry_buildtools.go).
	want = append(want, "nix-store", "nix-env", "nix-instantiate", "statix", "cue", "nixos-rebuild")
	// gradle, gradlew and cargo help forms (registry_gradle_cargo.go).
	want = append(want, "gradle", "gradlew", "cargo")
	// yath test, home-manager build, nix-prefetch-url and nix-prefetch-git (registry_yath_prefetch.go).
	want = append(want, "yath", "home-manager", "nix-prefetch-url", "nix-prefetch-git", "colima", "pmset", "log", "sw_vers")
	// A repository's own bin/worktree script (registry_worktree_script.go).
	want = append(want, "worktree")
	sort.Strings(want)
	if got := DefaultRegistry().Names(); !reflect.DeepEqual(got, want) {
		t.Errorf("names = %v, want %v", got, want)
	}
	if _, ok := DefaultRegistry().Lookup("frobnicate"); ok {
		t.Error("frobnicate must not be registered")
	}
}

func TestEffectString(t *testing.T) {
	cases := map[Effect]string{
		{Kind: EffectPath, Path: "a", Access: AccessTruncate, Source: "redirect >"}:        "path:truncate a [redirect >]",
		{Kind: EffectPath, Path: "$F", Access: AccessRead, Dynamic: true, Source: "arg 0"}: "path:read $F (dynamic) [arg 0]",
		{Kind: EffectStdio, Stream: StreamStdout, Metadata: true}:                          "stdio:stdout metadata",
		{Kind: EffectEnv, EnvName: "X", EnvSet: true}:                                      "env:set X",
		{Kind: EffectOpaque, Detail: "no schema for z"}:                                    "opaque (no schema for z)",
		{Kind: EffectProgram, Program: "ls", Dialect: "bash"}:                              `program:bash "ls"`,
		{Kind: EffectNet, Host: "h", Direction: NetInbound}:                                "net:inbound h",
	}
	for e, want := range cases {
		if got := e.String(); got != want {
			t.Errorf("%+v.String() = %q, want %q", e, got, want)
		}
	}
}
