package pb

import (
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
)

// TestRuleAndSchemaAcceptSameFlags pins the live-hook rule's closed flag
// surface to the cmddesc schema the effect engine uses: for every leaf the
// rule models, the schema MUST accept exactly the same flags with the same
// arity (-h/--help excluded, both accept them everywhere).
func TestRuleAndSchemaAcceptSameFlags(t *testing.T) {
	root, ok := cmddesc.DefaultRegistry().Lookup("pb")
	if !ok {
		t.Fatal("pb missing from cmddesc.DefaultRegistry")
	}
	for path, ruleFlags := range leaves {
		node := root
		for _, part := range strings.Fields(path) {
			next, ok := node.Subcommands[part]
			if !ok {
				t.Fatalf("schema has no subcommand %q (path %q)", part, path)
			}
			node = next
		}
		schemaFlags := map[string]bool{}
		for name, fs := range node.Flags {
			if name == "-h" || name == "--help" {
				continue
			}
			schemaFlags[name] = fs.Arity == cmddesc.ArityOne
		}
		for name, takes := range ruleFlags {
			got, ok := schemaFlags[name]
			if !ok {
				t.Errorf("pb %s: rule accepts %s but the schema does not", path, name)
			} else if got != takes {
				t.Errorf("pb %s %s: rule takesValue=%v, schema takesValue=%v", path, name, takes, got)
			}
		}
		for name := range schemaFlags {
			if _, ok := ruleFlags[name]; !ok {
				t.Errorf("pb %s: schema accepts %s but the rule does not", path, name)
			}
		}
	}
}

// TestEverySchemaDrainLeafHasARule makes the leaf-level parity two-way for the
// drain group: every leaf the schema declares under `pb drain` MUST also be a
// rule leaf, so a verb added to the registry alone cannot abstain live.
func TestEverySchemaDrainLeafHasARule(t *testing.T) {
	root, ok := cmddesc.DefaultRegistry().Lookup("pb")
	if !ok {
		t.Fatal("pb missing from cmddesc.DefaultRegistry")
	}
	drain, ok := root.Subcommands["drain"]
	if !ok {
		t.Fatal("schema has no drain group")
	}
	if len(drain.Subcommands) == 0 {
		t.Fatal("schema drain group has no leaves")
	}
	for name := range drain.Subcommands {
		if _, ok := leaves["drain "+name]; !ok {
			t.Errorf("schema declares pb drain %s but the rule has no leaf for it", name)
		}
	}
}

// TestIsolateFlagsMatchInstalledPb checks the isolate surface against the
// installed pb's own --help when pb is on PATH (skipped otherwise).
func TestIsolateFlagsMatchInstalledPb(t *testing.T) {
	bin, err := exec.LookPath("pb")
	if err != nil {
		t.Skip("pb not on PATH")
	}
	out, err := exec.CommandContext(t.Context(), bin, "drain", "isolate", "--help").CombinedOutput()
	if err != nil {
		t.Skipf("pb drain isolate --help failed: %v", err)
	}
	re := regexp.MustCompile(`(?m)^\s+(?:-\w, )?(--[a-z-]+)(?: [a-z]+)?\s`)
	helpFlags := map[string]bool{}
	for _, m := range re.FindAllStringSubmatch(string(out), -1) {
		if m[1] != "--help" {
			helpFlags[m[1]] = true
		}
	}
	if len(helpFlags) == 0 {
		t.Fatalf("parsed no flags from help:\n%s", out)
	}
	for f := range helpFlags {
		if _, ok := leaves["drain isolate"][f]; !ok {
			t.Errorf("installed pb documents %s but the rule/schema lack it", f)
		}
	}
	for f := range leaves["drain isolate"] {
		if !helpFlags[f] {
			t.Errorf("rule accepts %s but the installed pb does not document it", f)
		}
	}
}
