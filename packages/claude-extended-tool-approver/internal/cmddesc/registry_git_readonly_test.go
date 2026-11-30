package cmddesc

import "testing"

// Every read-only git query schema must fail closed on an unmodeled flag,
// carry no verdict-bearing write role on any flag, and be reachable through
// the registered git schema.
func TestGitReadonlySubcommandsAreReadOnlyAndClosed(t *testing.T) {
	reg, _ := DefaultRegistry().Lookup("git")
	for name, s := range gitReadonlySubcommands() {
		if s.UnknownFlag != UnknownFlagInsufficient {
			t.Errorf("%s: UnknownFlag = %v, want insufficient", name, s.UnknownFlag)
		}
		if _, ok := reg.Subcommands[name]; !ok {
			t.Errorf("%s: not registered under git", name)
		}
		for flag, f := range s.Flags {
			switch f.Operand.Kind {
			case KindPathCreate, KindPathModify, KindPathDelete, KindPathTruncate, KindExec, KindProgram:
				t.Errorf("%s %s: write or exec role %v on a read-only query", name, flag, f.Operand.Kind)
			}
		}
		for _, e := range s.ImplicitEffects {
			if e.Role.Kind != KindPathRead {
				t.Errorf("%s: implicit effect role %v, want path-read", name, e.Role.Kind)
			}
		}
	}
}
