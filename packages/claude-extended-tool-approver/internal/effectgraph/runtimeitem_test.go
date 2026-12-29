package effectgraph

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"
)

// childReads interprets command with the given known environment and returns
// the path effects of its one argv child (the last command node).
func childReads(t *testing.T, command string, known map[string]string) []cmddesc.Effect {
	t.Helper()
	g := BuildInterpreted(cmdparse.ParseShell(command), cmddesc.DefaultRegistry(), cmddesc.Context{CWD: "/w", KnownEnv: known})
	cmds := commandNodes(g)
	var out []cmddesc.Effect
	for _, e := range cmds[len(cmds)-1].Effects {
		if e.Kind == cmddesc.EffectPath {
			out = append(out, e)
		}
	}
	return out
}

// TestRuntimeItemNeverResolvesToItsPlaceholder: an xargs item or a find match
// is a runtime value. The known-variable resolver must not turn its placeholder
// into a literal file name, whatever the environment snapshot holds.
func TestRuntimeItemNeverResolvesToItsPlaceholder(t *testing.T) {
	for command, item := range map[string]string{
		"echo a | xargs cat":             "<stdin-item>",
		"echo a | xargs -I{} cat {}":     "{}",
		"echo a | xargs -I F cat d/F":    "d/F",
		"echo a | xargs -a list cat":     "<stdin-item>",
		`find . -name a -exec cat {} \;`: "{}",
	} {
		for name, known := range map[string]map[string]string{"no snapshot": nil, "with a snapshot": {"HOME": "/home/u"}} {
			dynamic := false
			for _, e := range childReads(t, command, known) {
				dynamic = dynamic || (e.Path == item && e.Dynamic)
			}
			if !dynamic {
				t.Errorf("%s, %s: no dynamic read of %q in %v", command, name, item, childReads(t, command, known))
			}
		}
	}
}

// TestKnownVariableInArgvChildStillResolves: a variable beside the item is
// resolved on the parent leaf, so it stays an ordinary static path.
func TestKnownVariableInArgvChildStillResolves(t *testing.T) {
	reads := childReads(t, "echo a | xargs -n1 cat $HOME/notes.txt", map[string]string{"HOME": "/home/u"})
	for _, e := range reads {
		if e.Path == "/home/u/notes.txt" && !e.Dynamic {
			return
		}
	}
	t.Errorf("no static read of /home/u/notes.txt in %v", reads)
}
