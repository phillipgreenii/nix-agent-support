package recipehumanonly

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/configrules"
)

func testRunner() configrules.RecipeRunner {
	return configrules.RecipeRunner{
		Tool:      "just",
		Roots:     []string{"/home/u/workspace"},
		HumanFlag: "--i-am-a-human",
		DisplayArgs: []configrules.RecipeDisplayArgs{{
			Verbs: []string{"terraform", "terraform-infra"},
			Forms: []configrules.RecipeDisplayForm{
				{Command: []string{"output"}, When: "any-arg"},
				{Command: []string{"show"}, When: "-json"},
				{Command: []string{"console"}, When: "always"},
				{Command: []string{"state", "pull"}, When: "always"},
			},
			Message: "this prints secret values; plain `just terraform output` masks them",
		}},
	}
}

func evaluate(t *testing.T, r *Rule, tool, command string) (hookio.RuleResult, error) {
	t.Helper()
	ti, err := json.Marshal(map[string]string{"command": command})
	if err != nil {
		t.Fatal(err)
	}
	return r.Evaluate(&hookio.HookInput{ToolName: tool, ToolInput: ti})
}

// check asserts the verdict of each command: a reject or abstain reason prefix,
// or "" for not applicable.
func check(t *testing.T, want string, commands []string) {
	t.Helper()
	r := New([]configrules.RecipeRunner{testRunner()})
	for _, command := range commands {
		t.Run(command, func(t *testing.T) {
			res, err := evaluate(t, r, "Bash", command)
			switch want {
			case "":
				if !errors.Is(err, hookio.ErrNotApplicable) || errors.Is(err, hookio.ErrRefused) {
					t.Fatalf("got %v %q (err %v), want not applicable", res.Decision, res.Reason, err)
				}
				return
			case ReasonDisplayPipe:
				if !errors.Is(err, hookio.ErrRefused) || res.Decision != hookio.NoOpinion {
					t.Fatalf("got %v %q (err %v), want a refusal", res.Decision, res.Reason, err)
				}
			default:
				if err != nil || res.Decision != hookio.Reject {
					t.Fatalf("got %v %q (err %v), want Reject", res.Decision, res.Reason, err)
				}
			}
			if !strings.HasPrefix(res.Reason, want) || res.Module != RuleName {
				t.Errorf("reason = %q, module = %q, want prefix %q", res.Reason, res.Module, want)
			}
		})
	}
}

func TestHumanFlagArgument(t *testing.T) {
	check(t, ReasonHumanFlag, []string{
		"just remove-volume --i-am-a-human",
		"just --i-am-a-human remove-volume",
		"just --yes remove-volume data --i-am-a-human",
		"just lint remove-volume --i-am-a-human",
		"just -f /home/u/workspace/justfile remove-volume --i-am-a-human",
		"/nix/store/abc-just/bin/just remove-volume --i-am-a-human",
		"just remove-volume --i-am-a-human=true",
		`just args=--i-am-a-human remove-volume`,
		// A recipe splits an interpolated argument again.
		`just remove-volume "data --i-am-a-human"`,
		// Quoting.
		`just remove-volume '--i-am-a-human'`,
		`just remove-volume --i-am-"a"-human`,
		`just remove-volume --i-am-a\-human`,
		`just remove-volume $'\x2d\x2di-am-a-human'`,
		`ju"st" remove-volume --i-am-a-human`,
		`\just remove-volume --i-am-a-human`,
		"just remove-volume \\\n  --i-am-a-human",
		// Variables and words the command itself sets.
		"F=--i-am; just remove-volume $F-a-human",
		`J=just; "$J" remove-volume --i-am-a-human`,
		"for f in --quiet --i-am-a; do just remove-volume $f-human; done",
		"just remove-volume --{quiet,i-am-a-human}",
		// Prefixes, and anywhere in a compound.
		"env CLUSTER=x just remove-volume --i-am-a-human",
		"CLUSTER=x just remove-volume --i-am-a-human",
		"nice -n 10 just remove-volume --i-am-a-human",
		"timeout 60 just remove-volume --i-am-a-human",
		"bgrun job -- just remove-volume --i-am-a-human",
		"cd infra && just remove-volume --i-am-a-human | tail -5",
		"if true; then just remove-volume --i-am-a-human; fi",
		"! just remove-volume --i-am-a-human",
		"f() { just remove-volume --i-am-a-human; }; f",
		"echo $(just remove-volume --i-am-a-human)",
		`echo "$(echo $(just remove-volume --i-am-a-human))"`,
		"x=$(just remove-volume --i-am-a-human)",
		"cat <(just remove-volume --i-am-a-human)",
		"cat <<EOF\n$(just remove-volume --i-am-a-human)\nEOF",
		"F=--i-am-a-human; x=$(just remove-volume $F)",
		"just remove-volume `echo --i-am-a-human`",
		"just remove-volume $(echo --i-am-a-human)",
	})
}

func TestHumanFlagWithLiveExpansion(t *testing.T) {
	check(t, ReasonHumanFlagExpansion, []string{
		"F=--i-am-a-human; just remove-volume ${F:-x}",
		"F=--i-am-a-human just remove-volume $F",
		"set -- remove-volume --i-am-a-human; just \"$@\"",
		`a=(remove-volume --i-am-a-human); just "${a[@]}"`,
		"f() { just \"$@\"; }; f remove-volume --i-am-a-human",
		"read -r f <<< --i-am-a-human; just remove-volume $f",
		"F='--i-am-a-'human; just remove-volume ${F:-x}",
		// The command name itself is unknown.
		"$J remove-volume --i-am-a-human",
		`"$(command -v just)" remove-volume --i-am-a-human`,
		"$(echo just) remove-volume --i-am-a-human",
	})
}

func TestHumanFlagThroughEvaluator(t *testing.T) {
	check(t, ReasonHumanFlagEvaluator, []string{
		"bash -c 'just remove-volume --i-am-a-human'",
		`bash -c "just remove-volume --i-am-a-human"`,
		"bash -lc 'cd infra && just remove-volume --i-am-a-human'",
		"bash -o pipefail -c 'just remove-volume --i-am-a-human'",
		"/bin/sh -c 'just remove-volume --i-am-a-human'",
		"bash -c 'just \"$@\"' _ remove-volume --i-am-a-human",
		"bash -c '\"$@\"' _ just remove-volume --i-am-a-human",
		"bash -c '$0 remove-volume --i-am-a-human' just",
		"F=--i-am-a-human bash -c 'just remove-volume $F'",
		"S='just remove-volume --i-am-a-human'; bash -c \"$S\"",
		"S='just remove-volume --i-am-a-human'; $S",
		"bash -c 'bash -c \"just remove-volume --i-am-a-human\"'",
		`bash -c "$(echo just remove-volume --i-am-a-human)"`,
		"bash -c 'echo `just remove-volume --i-am-a-human'", // unparseable text
		"eval just remove-volume --i-am-a-human",
		"eval 'just remove-volume' --i-am-a-human",
		`eval "$(printf 'just remove-volume %s' --i-am-a-human)"`,
		"bash <<'EOF'\njust remove-volume --i-am-a-human\nEOF",
		"bash -s <<EOF\ncd infra\njust remove-volume --i-am-a-human\nEOF",
		"sh <<< 'just remove-volume --i-am-a-human'",
		"echo just remove-volume --i-am-a-human | bash",
		`printf '%s %s %s\n' just remove-volume --i-am-a-human | sh`,
		`printf 'cd infra\njust remove-volume --i-am-a-human\n' | sh -x`,
		"cat <<'EOF' | bash\njust remove-volume --i-am-a-human\nEOF",
		"bash <(echo just remove-volume --i-am-a-human)",
		"source <(echo just remove-volume --i-am-a-human)",
		"source /dev/stdin <<< 'just remove-volume --i-am-a-human'",
		"xargs just remove-volume --i-am-a-human < names",
		"echo --i-am-a-human | xargs just remove-volume",
		"echo --i-am-a-human | xargs -n 1 -I{} bash -c 'just remove-volume {}'",
		"ssh host just remove-volume --i-am-a-human",
		"ssh -t host 'cd infra && just remove-volume --i-am-a-human'",
		"ssh host sudo just remove-volume --i-am-a-human",
		"ssh host bash -s <<'EOF'\njust remove-volume --i-am-a-human\nEOF",
		"ssh host <<'EOF'\njust remove-volume --i-am-a-human\nEOF",
		"direnv exec . just remove-volume --i-am-a-human",
		"direnv exec . env CLUSTER=x just remove-volume --i-am-a-human",
		"echo x | xargs nice -n 5 just remove-volume --i-am-a-human",
		"docker exec -i box sh <<'EOF'\njust remove-volume --i-am-a-human\nEOF",
		"direnv exec /home/u/workspace bash -c 'just remove-volume --i-am-a-human'",
		"tmux send-keys -t main 'just remove-volume --i-am-a-human' Enter",
		"tmux send-keys -t main 'just remove-volume ' && tmux send-keys -t main -- --i-am-a-human Enter",
		"tmux new-session -d 'just remove-volume --i-am-a-human'",
		"sudo -u deploy just remove-volume --i-am-a-human",
		"exec just remove-volume --i-am-a-human",
		"env -S 'just remove-volume --i-am-a-human'",
		"nix develop -c just remove-volume --i-am-a-human",
		"nix develop --command bash -c 'just remove-volume --i-am-a-human'",
		"nix run nixpkgs#just -- remove-volume --i-am-a-human",
		"nix-shell -p just --run 'just remove-volume --i-am-a-human'",
		`find . -name justfile -exec just -f {} remove-volume --i-am-a-human \;`,
		"flock /tmp/lock just remove-volume --i-am-a-human",
		"script -c 'just remove-volume --i-am-a-human' /dev/null",
		"parallel just remove-volume --i-am-a-human ::: a b",
	})
}

// TestMentionIsNotACall holds the ordinary work that names the tool and its flag
// without calling the tool.
func TestMentionIsNotACall(t *testing.T) {
	check(t, "", []string{
		"just lint",
		"just --list",
		"just deploy $CLUSTER",
		"just remove-volume --i-am-a-human-not",
		"just remove-volume --i-am-a-humanoid",
		`git commit -m "just: require --i-am-a-human for remove-volume"`,
		`git commit -m "$(cat <<'EOF'` + "\njust remove-volume needs --i-am-a-human\nEOF\n)\"",
		"rg -n -- --i-am-a-human common/just",
		"rg 'just .* --i-am-a-human' docs",
		"grep -rn 'just remove-volume --i-am-a-human' .",
		"cat > docs/recipes.md <<'EOF'\nRun `just remove-volume --i-am-a-human` yourself.\nEOF",
		"tee docs/recipes.md <<'EOF'\njust remove-volume --i-am-a-human\nEOF",
		"python3 - <<'EOF'\nprint('just remove-volume --i-am-a-human')\nEOF",
		"echo 'just remove-volume --i-am-a-human' >> docs/recipes.md",
		"bd comment x-1 'the operator runs just remove-volume --i-am-a-human'",
		"scripts/check-justfile-human-only.sh --i-am-a-human",
		"just lint && git commit -m 'recipes need --i-am-a-human'",
		// Evaluators whose text names the tool, or a path that ends in its name.
		"bash -c 'rg -n -- --i-am-a-human common/just'",
		"bash -c 'cat common/just | grep -- --i-am-a-human'",
		"bash scripts/common/just-check.sh --i-am-a-human",
		`bash -c 'git commit -m "just x needs --i-am-a-human"'`,
		"bash -c 'just lint' && git commit -m 'docs: --i-am-a-human'",
		"bash <<'EOF'\ncat > notes.md <<'EOT'\njust remove-volume --i-am-a-human\nEOT\nEOF",
		"rg -l -- --i-am-a-human | xargs rg -n just",
		"rg -l -- --i-am-a-human | xargs -n 1 cat common/just",
		"ssh host 'rg -- --i-am-a-human /srv/common/just'",
		"ssh host 'cat > recipes.md' <<'EOF'\njust remove-volume --i-am-a-human\nEOF",
		"ssh host cat /srv/common/just",
		"ssh host tee recipes.md <<'EOF'\njust remove-volume --i-am-a-human\nEOF",
		`find . -name just -exec rg -- --i-am-a-human {} \;`,
		"nix develop -c rg 'just .*--i-am-a-human' docs",
		"direnv exec . git commit -m \"don't pass --i-am-a-human to just recipes\"",
		"tmux send-keys -t main 'just lint' Enter",
		"nix build .#just",
	})
}

func TestDisplayReachesTranscript(t *testing.T) {
	check(t, ReasonDisplaySecret, []string{
		"just terraform output -json",
		"just terraform output -raw token",
		"just terraform output token",
		"just terraform-infra output token",
		"just terraform show -json",
		"just terraform show --json plan.out",
		"just terraform show -json=true",
		"just terraform console",
		"just terraform state pull",
		"just terraform -chdir=infra output -json",
		"just terraform -chdir=infra -no-color state pull",
		"just --quiet -f infra/justfile terraform output -json",
		"just infra/terraform output -json",
		"just infra::terraform output -json",
		// Two recipes in one call, either way round.
		"just lint terraform output -json",
		"just terraform plan terraform-infra state pull",
		// Words in one argument, quoting, variables of the command.
		`just terraform "output -json"`,
		`just terraform out"put" -json`,
		"C='output -json'; just terraform $C",
		"for c in plan console; do just terraform $c; done",
		"just terraform output $NAME",
		// Redirections that do not keep the output from the transcript.
		"just terraform output -json 2>/dev/null",
		"just terraform output -json 2> errors",
		"just terraform output -json > /dev/stderr",
		"just terraform output -json > /proc/self/fd/2",
		"just terraform output -json >&2",
		"just terraform output -json > out.json >&2",
		"T=/dev/tty; just terraform output -json > $T",
		// One printing call is enough.
		"just terraform output -json > a && just terraform output -json",
		"just terraform output -json | jq . ; just terraform output -json",
		"jq . in.json | just terraform output -json",
		// A capture by the shell, a group redirection and a pipe out of an
		// and-list are not told apart from printing.
		"(cd infra && just terraform output -json) | jq .",
		"TOKEN=$(just terraform output -raw token)",
		"{ just terraform output -json; } > out.json",
		// Through an evaluator.
		"bash -c 'just terraform output -json'",
		"ssh host just terraform state pull",
		"direnv exec . just terraform output -json",
		"nix develop -c just terraform console",
	})
}

func TestDisplayIntoPipe(t *testing.T) {
	check(t, ReasonDisplayPipe, []string{
		"just terraform output -json | jq -r .token.value",
		"just terraform output -json | tee out.json",
		"just terraform show -json | wc -c",
		"just terraform state pull | jq .serial",
		"echo 1 | just terraform console | tail -1",
		"(just terraform output -json) | jq .",
		"just terraform output -json |& cat",
		"just terraform output -json > >(cat)",
		"bash -c 'just terraform output -json' | jq .",
	})
}

func TestDisplayGoesOn(t *testing.T) {
	check(t, "", []string{
		"just terraform output",
		"just terraform -chdir=infra output",
		"just terraform output 2>&1",
		"just terraform output | cat",
		"just terraform show",
		"just terraform show plan.out",
		"just terraform plan -json",
		"just terraform state list",
		"just terraform apply -target=module.console",
		"just lint output -json",
		"terraform output -json", // not a recipe; other rules decide
		// Redirected to a file.
		"just terraform output -json > out.json",
		"just terraform output -json > out.json 2>&1",
		"just terraform show -json >> out.json",
		"echo 1 | just terraform console > out",
		"just terraform state pull > state.json",
		"just terraform state pull &> state.json",
		"bash -c 'just terraform state pull > state.json'",
		"bash -c 'just terraform state pull' > state.json",
		`git commit -m "just terraform output -json prints secrets"`,
	})
}

func TestReasonsNameTheConfiguration(t *testing.T) {
	r := New([]configrules.RecipeRunner{testRunner()})
	res, _ := evaluate(t, r, "Bash", "just terraform console")
	if want := ReasonDisplaySecret + testRunner().DisplayArgs[0].Message; res.Reason != want {
		t.Errorf("reason = %q, want %q", res.Reason, want)
	}
	res, _ = evaluate(t, r, "Bash", "just x --i-am-a-human")
	if !strings.Contains(res.Reason, "just --i-am-a-human") || !strings.Contains(res.Reason, "operator") {
		t.Errorf("reason = %q, want the tool, the flag and what to do", res.Reason)
	}
}

// TestRuleIsGeneric uses another runner, flag and verb than the operator's.
func TestRuleIsGeneric(t *testing.T) {
	r := New([]configrules.RecipeRunner{testRunner(), {
		Tool: "task", Roots: []string{"/"}, HumanFlag: "--person",
		DisplayArgs: []configrules.RecipeDisplayArgs{{
			Verbs: []string{"vault"}, Forms: []configrules.RecipeDisplayForm{{Command: []string{"read"}}}, Message: "m",
		}},
	}})
	for command, want := range map[string]string{
		"task drop --person":         ReasonHumanFlag,
		"task vault read":            ReasonDisplaySecret,
		"just drop --i-am-a-human":   ReasonHumanFlag,
		"bash -c 'task x --person'":  ReasonHumanFlagEvaluator,
		"task vault read | cat":      ReasonDisplayPipe,
		"task drop --i-am-a-human":   "",
		"just terraform vault read":  "",
		"task terraform output -raw": "",
	} {
		res, _ := evaluate(t, r, "Bash", command)
		if !strings.HasPrefix(res.Reason, want) || (want == "" && res.Reason != "") {
			t.Errorf("%s: reason = %q, want prefix %q", command, res.Reason, want)
		}
	}
}

func TestNotApplicable(t *testing.T) {
	configured := New([]configrules.RecipeRunner{testRunner()})
	for name, tc := range map[string]struct {
		rule *Rule
		tool string
	}{
		"no configuration": {New(nil), "Bash"},
		"other tool":       {configured, "Write"},
	} {
		if _, err := evaluate(t, tc.rule, tc.tool, "just x --i-am-a-human"); err != hookio.ErrNotApplicable {
			t.Errorf("%s: err = %v, want ErrNotApplicable", name, err)
		}
	}
}

func TestUnreadableInputIsAnError(t *testing.T) {
	r := New([]configrules.RecipeRunner{testRunner()})
	_, err := r.Evaluate(&hookio.HookInput{ToolName: "Bash", ToolInput: json.RawMessage(`{"command": 3}`)})
	if err == nil || errors.Is(err, hookio.ErrNotApplicable) || !strings.Contains(err.Error(), RuleName) {
		t.Errorf("err = %v, want a genuine error that names the rule", err)
	}
}

// TestDeepNesting checks that the depth bound ends in the word match, not in a
// silent pass.
func TestDeepNesting(t *testing.T) {
	r := New([]configrules.RecipeRunner{testRunner()})
	command := "just x --i-am-a-human"
	for range maxDepth + 4 {
		command = "eval " + command
	}
	if res, _ := evaluate(t, r, "Bash", command); res.Decision != hookio.Reject {
		t.Errorf("got %v, want Reject", res.Decision)
	}
}
