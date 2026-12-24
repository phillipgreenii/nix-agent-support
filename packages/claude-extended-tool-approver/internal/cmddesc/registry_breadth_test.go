package cmddesc

import (
	"reflect"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"
)

// TestBreadthSchemasAreRegistryOnly is the data-only proof for slice 3n:
// every schema it added is a plain value with a Provenance and no named
// interpreter, so the generic interpreter (or the generic subcommand
// dispatch) is what runs it — no command name reaches any code path.
func TestBreadthSchemasAreRegistryOnly(t *testing.T) {
	reg := DefaultRegistry()
	for _, name := range []string{"bd", "sleep", "which", "pgrep", "ps", "jq", "yq", "gofmt", "cd"} {
		s, ok := reg.Lookup(name)
		if !ok {
			t.Errorf("%s not registered", name)
			continue
		}
		if s.Interpreter != "" {
			t.Errorf("%s names interpreter %q; must be generic", name, s.Interpreter)
		}
		if s.Provenance == "" {
			t.Errorf("%s has no provenance", name)
		}
	}
	// Every bd verb, including the nested ones, is likewise data.
	var walk func(prefix string, s CommandSchema)
	walk = func(prefix string, s CommandSchema) {
		for k, sub := range s.Subcommands {
			if sub.Interpreter != "" {
				t.Errorf("%s %s names interpreter %q", prefix, k, sub.Interpreter)
			}
			// `bd help` prints usage and opens no tracker connection, so it is
			// the one verb with no remote effect (helpVerb).
			if len(sub.Subcommands) == 0 && len(sub.ImplicitEffects) != 1 && k != "help" {
				t.Errorf("%s %s: want exactly one implicit remote effect, got %d", prefix, k, len(sub.ImplicitEffects))
			}
			walk(prefix+" "+k, sub)
		}
	}
	bd, _ := reg.Lookup("bd")
	walk("bd", bd)
}

// TestCdInterpretation (slice 3o): `cd DIR` emits a metadata read of DIR
// and an EffectChdir; bare `cd` targets `~`; `cd -` and a live expansion
// are Dynamic; `cd OLD NEW` is insufficient (Unmodeled second positional).
func TestCdInterpretation(t *testing.T) {
	schema, _ := DefaultRegistry().Lookup("cd")
	run := func(cmd string) Interpretation {
		return GenericInterpreter{}.Interpret(leaf(t, cmd), schema, Context{})
	}
	find := func(in Interpretation) (chdir *Effect) {
		for i := range in.Effects {
			if in.Effects[i].Kind == EffectChdir {
				return &in.Effects[i]
			}
		}
		return nil
	}
	if in := run("cd sub"); !in.Sufficient || find(in) == nil || find(in).Path != "sub" || find(in).Dynamic {
		t.Errorf("cd sub: %+v (%s)", in.Effects, in.Insufficiency)
	}
	if in := run("cd"); !in.Sufficient || find(in) == nil || find(in).Path != "~" {
		t.Errorf("bare cd: %+v (%s)", in.Effects, in.Insufficiency)
	}
	if in := run("cd -"); !in.Sufficient || find(in) == nil || !find(in).Dynamic || find(in).Detail != "previous directory" {
		t.Errorf("cd -: %+v (%s)", in.Effects, in.Insufficiency)
	}
	if in := run(`cd "$D"`); !in.Sufficient || find(in) == nil || !find(in).Dynamic {
		t.Errorf("cd $D: %+v (%s)", in.Effects, in.Insufficiency)
	}
	if in := run("cd a b"); in.Sufficient {
		t.Error("cd OLD NEW must be insufficient")
	}
	if in := run("cd -P sub"); !in.Sufficient || find(in) == nil || find(in).Path != "sub" {
		t.Errorf("cd -P sub: %+v (%s)", in.Effects, in.Insufficiency)
	}
}

// TestArityN: an ArityN flag consumes exactly len(Operands) separate tokens,
// each with its own role, and fails closed on a glued value or on running
// out of argv.
func TestArityN(t *testing.T) {
	schema := CommandSchema{
		Name: "x",
		Flags: map[string]FlagSpec{
			"--pair": {Arity: ArityN, Operands: []OperandRole{Literal, PathRead}},
		},
		Positionals:  PositionalSpec{Rest: PathRead},
		Stdin:        StdinNever,
		Stdout:       StdoutNone,
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
	}
	run := func(cmd string) Interpretation {
		return GenericInterpreter{}.Interpret(leaf(t, cmd), schema, Context{})
	}
	in := run("x --pair name f.txt g.txt")
	if !in.Sufficient {
		t.Fatalf("insufficient: %s", in.Insufficiency)
	}
	want := []Effect{
		{Kind: EffectPath, Path: "f.txt", Access: AccessRead, Source: "arg 2"},
		{Kind: EffectPath, Path: "g.txt", Access: AccessRead, Source: "arg 3", FromPositional: true},
	}
	if !reflect.DeepEqual(in.Effects, want) {
		t.Errorf("effects = %+v, want %+v", in.Effects, want)
	}
	if in := run("x --pair name"); in.Sufficient {
		t.Error("missing second value must be insufficient")
	}
	if in := run("x --pair=name f.txt"); in.Sufficient {
		t.Error("glued value must be insufficient")
	}
}

// TestDefaultSubcommand: with DefaultSubcommand set, a first positional
// that is not a key is handed to the default subcommand unconsumed; a real
// key still dispatches normally; without DefaultSubcommand the same token
// is an unmodeled subcommand.
func TestDefaultSubcommand(t *testing.T) {
	eval := CommandSchema{
		Name:         "eval",
		Flags:        map[string]FlagSpec{"-i": {Transform: EffectTransform{Kind: TransformInPlace}}},
		Positionals:  PositionalSpec{Leading: []OperandRole{Literal}, Rest: PathRead},
		Stdin:        StdinNever,
		Stdout:       StdoutContent,
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
	}
	parent := CommandSchema{
		Name:              "y",
		Flags:             eval.Flags,
		UnknownFlag:       UnknownFlagInsufficient,
		EndOfOptions:      true,
		DefaultSubcommand: "eval",
		Subcommands:       map[string]CommandSchema{"eval": eval, "e": renamed(eval, "e")},
	}
	run := func(cmd string, s CommandSchema) Interpretation {
		return interpretSubcommand(leaf(t, cmd), s, Context{})
	}
	read := Effect{Kind: EffectPath, Path: "f.yaml", Access: AccessRead, Source: "arg 1", FromPositional: true}
	if in := run("y .a f.yaml", parent); !in.Sufficient || !reflect.DeepEqual(in.Effects[:1], []Effect{read}) {
		t.Errorf("bare form: sufficient=%v effects=%+v (%s)", in.Sufficient, in.Effects, in.Insufficiency)
	}
	if in := run("y e .a f.yaml", parent); !in.Sufficient || in.Effects[0].Path != "f.yaml" || in.Effects[0].Access != AccessRead {
		t.Errorf("keyed form: sufficient=%v effects=%+v (%s)", in.Sufficient, in.Effects, in.Insufficiency)
	}
	// A parent-level -i transforms the default subcommand's effects too.
	if in := run("y -i .a=1 f.yaml", parent); !in.Sufficient || in.Effects[0].Access != AccessModify {
		t.Errorf("parent -i over default subcommand: sufficient=%v effects=%+v (%s)", in.Sufficient, in.Effects, in.Insufficiency)
	}
	noDefault := parent
	noDefault.DefaultSubcommand = ""
	if in := run("y .a f.yaml", noDefault); in.Sufficient {
		t.Error("without DefaultSubcommand, a non-key first positional must be an unmodeled subcommand")
	}
}

// TestBareSubcommand: BareSubcommand dispatches only a zero-argument
// invocation to the implied subcommand; an unmodeled verb, a flags-only
// invocation and a verb with operands never reach it, and the same schema
// without BareSubcommand abstains on the bare form.
func TestBareSubcommand(t *testing.T) {
	sub := CommandSchema{Name: "status", Stdin: StdinNever, Stdout: StdoutContent, UnknownFlag: UnknownFlagInsufficient, EndOfOptions: true}
	schema := CommandSchema{
		Name:           "tool",
		Flags:          map[string]FlagSpec{"--no-pager": inert},
		Subcommands:    map[string]CommandSchema{"status": sub},
		BareSubcommand: "status",
		Stdin:          StdinNever,
		Stdout:         StdoutContent,
		UnknownFlag:    UnknownFlagInsufficient,
		EndOfOptions:   true,
	}
	run := func(s CommandSchema, args ...string) Interpretation {
		return interpretSubcommand(cmdparse.ParsedCommand{Executable: "tool", Args: args}, s, Context{})
	}
	if got := run(schema); !got.Sufficient {
		t.Errorf("bare invocation must dispatch to the implied subcommand: %+v", got)
	}
	for _, args := range [][]string{{"set-timezone", "UTC"}, {"set-ntp", "false"}, {"frobnicate"}, {"--no-pager"}, {"status", "x"}} {
		if args[0] == "status" {
			continue // a modeled verb dispatches normally
		}
		if got := run(schema, args...); got.Sufficient {
			t.Errorf("%v must abstain, got %+v", args, got)
		}
	}
	noBare := schema
	noBare.BareSubcommand = ""
	if got := run(noBare); got.Sufficient {
		t.Errorf("without BareSubcommand the bare form must abstain: %+v", got)
	}
}
