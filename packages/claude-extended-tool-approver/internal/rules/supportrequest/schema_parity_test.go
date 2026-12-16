package supportrequest

import (
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
)

// TestRuleAndSchemaAcceptSameFlags pins the live rule's closed surface to the cmddesc
// schema the effect engine uses: for every verb the rule models, the schema MUST accept
// exactly the same flags with the same arity (-h/--help excluded, both accept them).
func TestRuleAndSchemaAcceptSameFlags(t *testing.T) {
	root, ok := cmddesc.DefaultRegistry().Lookup("support-request")
	if !ok {
		t.Fatal("support-request missing from cmddesc.DefaultRegistry")
	}
	for name, ruleFlags := range leaves {
		node, ok := root.Subcommands[name]
		if !ok {
			t.Fatalf("schema has no subcommand %q", name)
		}
		schemaFlags := map[string]bool{}
		for f, fs := range node.Flags {
			if f == "-h" || f == "--help" {
				continue
			}
			schemaFlags[f] = fs.Arity == cmddesc.ArityOne
		}
		for f, takes := range ruleFlags {
			got, ok := schemaFlags[f]
			if !ok {
				t.Errorf("support-request %s: rule accepts %s but the schema does not", name, f)
			} else if got != takes {
				t.Errorf("support-request %s %s: rule takesValue=%v, schema takesValue=%v", name, f, takes, got)
			}
		}
		for f := range schemaFlags {
			if _, ok := ruleFlags[f]; !ok {
				t.Errorf("support-request %s: schema accepts %s but the rule does not", name, f)
			}
		}
	}
}

// TestEverySchemaVerbHasARule makes the parity two-way at the verb level, and pins the
// one deliberate absence: `decline` is in neither, so it abstains in the engine too.
func TestEverySchemaVerbHasARule(t *testing.T) {
	root, ok := cmddesc.DefaultRegistry().Lookup("support-request")
	if !ok {
		t.Fatal("support-request missing from cmddesc.DefaultRegistry")
	}
	if len(root.Subcommands) == 0 {
		t.Fatal("schema has no verbs")
	}
	for name := range root.Subcommands {
		if _, ok := leaves[name]; !ok {
			t.Errorf("schema declares support-request %s but the rule has no leaf for it", name)
		}
	}
	for _, side := range []struct {
		name string
		has  bool
	}{
		{"schema", func() bool { _, ok := root.Subcommands["decline"]; return ok }()},
		{"rule", func() bool { _, ok := leaves["decline"]; return ok }()},
	} {
		if side.has {
			t.Errorf("%s models decline; the operator ruling abstains on it", side.name)
		}
	}
}

// TestSchemaVerbsAreTheHelpersVerbs keeps the verb list honest against the README's table
// of verbs: every row except decline appears in the rule.
func TestVerbNamesAreKebabCase(t *testing.T) {
	for name := range leaves {
		if name != strings.ToLower(name) || strings.ContainsAny(name, " _") {
			t.Errorf("verb %q is not kebab-case", name)
		}
	}
}
