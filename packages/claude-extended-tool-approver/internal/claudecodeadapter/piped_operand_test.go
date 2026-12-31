package claudecodeadapter

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/effectpolicy"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

// TestPipedOperandIsNotAssumedHarmless runs xargs and find -exec with a
// NON-EMPTY environment snapshot, as in the hook: the known-variable resolver
// only runs then, and it used to turn the placeholder of a runtime item into an
// ordinary file name in the working directory.
func TestPipedOperandIsNotAssumedHarmless(t *testing.T) {
	root := fixture(t)
	home := filepath.Join(tempDirUnderRealTmp(t), "home")
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	cases := map[string]evalcontract.Decision{
		"echo ~/.config/beads/credentials | xargs cat":                                                             evalcontract.Abstain,
		"echo ~/.ssh/id_ed25519 | xargs cat":                                                                       evalcontract.Abstain,
		"echo ~/.ssh/id_ed25519 | xargs -I{} cat {}":                                                               evalcontract.Abstain,
		"echo ~/.ssh/id_ed25519 | xargs -I F cat F":                                                                evalcontract.Abstain,
		"echo ~/.ssh/id_ed25519 | xargs -I{} sh -c 'cat {}'":                                                       evalcontract.Abstain,
		"echo ~/.ssh/id_ed25519 | xargs -I{} cp {} /tmp/x":                                                         evalcontract.Abstain,
		"rg -l foo | xargs cat":                                                                                    evalcontract.Abstain,
		"git diff --name-only | xargs git checkout --":                                                             evalcontract.Abstain,
		"echo .claude/settings.json | xargs touch":                                                                 evalcontract.Abstain,
		"echo --force | xargs git push origin":                                                                     evalcontract.Abstain,
		`find . -name x -exec cat {} \;`:                                                                           evalcontract.Abstain,
		"find . -name x -exec cat {} +":                                                                            evalcontract.Abstain,
		"echo x | xargs -I{} cat $HOME/.ssh/{}":                                                                    evalcontract.Reject,
		"echo x | xargs -I{} cat " + home + "/.ssh/{}":                                                             evalcontract.Reject,
		"echo x | xargs -I{} git diff -- " + home + "/.ssh/{}":                                                     evalcontract.Reject,
		"echo x | xargs -I{} git push origin +{}":                                                                  evalcontract.Reject,
		"echo x | xargs sh -c 'cat ~/.ssh/id_ed25519'":                                                             evalcontract.Reject,
		"echo ~/.ssh/id_ed25519 | xargs echo":                                                                      evalcontract.Approve,
		"echo ~/.config/beads/credentials | xargs head":                                                            evalcontract.Abstain,
		"echo ~/.config/beads/credentials | xargs less":                                                            evalcontract.Abstain,
		"echo ~/.config/beads/credentials | xargs bd show --db":                                                    evalcontract.Abstain,
		"echo x | xargs -I{} git show {}":                                                                          evalcontract.Abstain,
		"bd list --json | jq -r .[].id | xargs -I{} bd show {} --json":                                             evalcontract.Approve,
		"bd ready | head -3 | xargs bd show":                                                                       evalcontract.Approve,
		"git log --format=%H -n1 | xargs -I{} git merge-base --is-ancestor {} main":                                evalcontract.Approve,
		"bd show --db ~/.config/beads/credentials":                                                                 evalcontract.Reject,
		"echo --db=$HOME/.config/beads/credentials | xargs -I{} bd show {}":                                        evalcontract.Abstain,
		"echo x | xargs -I{} bd show {}":                                                                           evalcontract.Abstain,
		"cat ids.txt | xargs -I{} git merge-base {} main":                                                          evalcontract.Abstain,
		"xargs -a ids.txt -I{} bd show {}":                                                                         evalcontract.Abstain,
		"git log --format=%s | xargs -I{} git merge-base {} main":                                                  evalcontract.Abstain,
		"echo x | xargs -I{} bd show {} $UNSET":                                                                    evalcontract.Abstain,
		"git log --grep=x -n1 --format='%H' | xargs -I{} git merge-base --is-ancestor {} main":                     evalcontract.Approve,
		`git log -n1 --format="%H" | xargs -I{} git merge-base --is-ancestor {} main`:                              evalcontract.Approve,
		"git log -n1 --pretty=tformat:%h | xargs -I{} git merge-base --is-ancestor {} main":                        evalcontract.Approve,
		"git log -n1 -p | git patch-id --stable | cut -d' ' -f2 | xargs -I{} git merge-base --is-ancestor {} main": evalcontract.Approve,
		"git log -n1 --format='%s' | xargs -I{} git merge-base --is-ancestor {} main":                              evalcontract.Abstain,
		"git log -n1 --format='%H %s' | xargs -I{} git merge-base --is-ancestor {} main":                           evalcontract.Abstain,
		"git log -n1 --format='%an' | xargs -I{} git merge-base --is-ancestor {} main":                             evalcontract.Abstain,
		"git log -n1 --oneline | xargs -I{} git merge-base --is-ancestor {} main":                                  evalcontract.Abstain,
		"echo --db=$HOME/.config/beads/credentials | git patch-id | echo --db=$HOME/.config/beads/credentials | xargs -I{} bd show {}": evalcontract.Abstain,
		"echo --db=$HOME/.config/beads/credentials | cut -c1-80 | xargs bd show":                                                       evalcontract.Abstain,
		"xargs -a ids.txt bd show --json --":                         evalcontract.Approve,
		"xargs -a ids.txt bd show --json":                            evalcontract.Abstain,
		"xargs -a $HOME/.config/beads/credentials bd show --json --": evalcontract.Reject,
		"xargs -a $HOME/.config/beads/credentials bd show --json":    evalcontract.Reject,
		"echo README.md | cat":                                       evalcontract.Approve,
		"cat $HOME/../../$USER_FILE":                                 evalcontract.Abstain,
		"cat README.md | xargs -n1 echo":                             evalcontract.Approve,
	}
	for command, want := range cases {
		raw, err := json.Marshal(map[string]string{"command": command})
		if err != nil {
			t.Fatal(err)
		}
		in := &hookio.HookInput{CWD: root, ToolName: "Bash", ToolInput: raw}
		cfg := RequestConfig{ProjectRoot: root, EnvSnapshot: map[string]string{"HOME": home}}
		got, err := Evaluate(in, cfg, cmddesc.DefaultRegistry(), effectpolicy.DefaultPolicies(), effectpolicy.DefaultGraphPolicies())
		if err != nil {
			t.Fatal(err)
		}
		if got.Decision != want {
			t.Errorf("%s = %s (%s), want %s", command, got.Decision, strings.ReplaceAll(got.Reason, "\n", " "), want)
		}
	}
}
