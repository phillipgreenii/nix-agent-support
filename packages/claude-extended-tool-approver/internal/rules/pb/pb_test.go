package pb

import (
	"encoding/json"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

func TestSurface(t *testing.T) {
	cases := []struct {
		cmd  string
		want bool
	}{
		{"pb actor --role drain --scratchpad /tmp/x", true},
		{"pb drain isolate --bead X --repo /abs/repo --actor A", true},
		{"pb drain isolate --bead X --repo /abs/repo --bogus 1", false},
		{"pb drain isolate --bead X --repo /abs/repo --json", true},
		{"pb drain reclaim --bead X --repo /abs/repo --actor A", true},
		{"pb drain reclaim --bead X --repo /abs/repo --actor A --dir /abs/repo --reason halt --comment-only --json", true},
		{"pb drain reclaim --bead X --repo /abs/repo --actor A --reason pinned", true},
		{"pb drain reclaim --bead X --repo /abs/repo --actor A --reason", false},
		{"pb drain reclaim --bead X --repo /abs/repo --actor A --reason 'two words'", false},
		{"pb drain reclaim --bead X --repo /abs/repo --actor A --reason 'a;b'", false},
		{"pb drain reclaim --bead X --repo /abs/repo --actor A --reason=halt", false},
		{"pb drain reclaim --bead X --repo /abs/repo --actor A --comment-only --force", false},
		{"pb drain claim-next --actor X --skip B --retries 2 --json", true},
		{"pb drain release --bead X --repo /abs/repo --landed ff-merge", true},
		{"pb drain release --bead X --repo /abs/repo --landed ff-merge --json", true},
		{"pb drain release --bead X --repo /abs/repo --landed ff-merge --bogus 1", false},
		{"pb drain release --bead=X", false},
		{"pb drain start --scratchpad /tmp/claude-1/proj/11111111-2222-4333-8444-555555555555/drain", true},
		{"pb drain start --scratchpad /tmp/s --detail P1,db --prime --dir /abs/repo --json", true},
		{"pb drain start --scratchpad /tmp/s --detail", false},
		{"pb drain start --scratchpad /tmp/s --bogus", false},
		{"pb drain container-hit --bead example-1 --actor example-drain --scratchpad /tmp/s/11111111-2222-4333-8444-555555555555/drain", true},
		{"pb drain container-hit --bead example-1 --actor example-drain --scratchpad /tmp/s --dir /abs/repo --json", true},
		{"pb drain container-hit --bead example-1 --actor example-drain --scratchpad", false},
		{"pb drain container-hit --bead example-1 --actor example-drain --bogus", false},
		{"pb drain container-hit --bead example-1 --actor 'an actor' --scratchpad /tmp/s", false},
		{"pb drain container-hit --bead example-1 --actor $(id) --scratchpad /tmp/s", false},
		{"pb drain verify-landed --repo /abs/repo --sha abc1234", true},
		{"pb drain verify-landed --pr 7 --slug example/repo --repo /abs/repo --branch drain/example-1 --json", true},
		{"pb drain verify-landed --repo /abs/repo --sha", false},
		{"pb drain verify-landed --repo /abs/repo --sha abc1234 --bogus", false},
		{"pb drain verify-landed --repo /abs/repo --sha $(id)", false},
		{"pb drain brief --role implementer --bead example-1 --repo /abs/repo --worktree /abs/wt --branch drain/example-1 --doc /a.md --doc /b.md --precommit stale --leased --set --note-file /tmp/n.txt --triager-answer --release-policy park --push-authority draft-pr --json", true},
		{"pb drain brief --role lander --bead example-1 --repo /abs/repo --worktree /abs/wt", true},
		{"pb drain brief --role lander --bead example-1 --note 'free text'", false},
		{"pb drain brief --role lander --bead example-1 --note-file", false},
		{"pb drain brief --role 'a b' --bead example-1", false},
		{"pb drain stamp-check --bead example-1 --dir /abs/repo --json", true},
		{"pb drain stamp-check --bead example-1 --force", false},
		{"pb drain stamp-refuse --bead example-1 --repo /abs/repo --actor example-drain --branch drain/example-1 --docket-comment skip --dir /abs/repo --json", true},
		{"pb drain stamp-refuse --bead example-1 --repo /abs/repo --actor example-drain --docket-comment 'two words'", false},
		{"pb drain stamp-refuse --bead example-1 --repo /abs/repo --actor $(id)", false},
		{"pb drain land-status --bead example-1 --repo /abs/repo --branch drain/example-1 --json", true},
		{"pb drain land-status --bead example-1 --repo /abs/repo --abort", false},
		{"pb drain claim-next --actor X --descendant-of example-e --scratchpad /tmp/s", true},
		{"pb drain claim-next --actor X --label a --label b --priority 2 --parent example-p --type task", true},
		{"pb drain claim-next --actor X --ready-arg=--label=x", true},
		{"pb drain claim-next --actor X --ready-arg=--priority=2 --ready-arg=--type=task", true},
		{"pb drain claim-next --actor X --ready-arg=--assignee=x", false},
		{"pb drain claim-next --actor X --ready-arg=--label=$(id)", false},
		{"pb drain claim-next --actor X --ready-arg=--label='a b'", false},
		{"pb drain claim-next --actor X --ready-arg --label=x", false},
		{"pb drain claim-next --actor X --label 'two words'", false},
		{"pb drain claim-next --actor X --descendant-of -x", false},
		{"pb drain claim-next --actor X --descendant-of=example-e", false},
		{"pb drain show --bead example-1 --actor example-drain", true},
		{"pb drain show --bead example-1 --actor example-drain --probe --design --dir /abs/repo --json", true},
		{"pb drain show --bead example-1 --actor example-drain --force", false},
		{"pb drain renew --bead example-1 --repo /abs/repo", true},
		{"pb drain renew --bead example-1 --repo /abs/repo --isolation pg-gwm --json", true},
		{"pb drain renew --bead example-1 --repo /abs/repo --isolation", false},
		// free text abstains: a sentence value is never a plain token
		{"pb drain start --scratchpad /tmp/s --detail 'two words'", false},
		{"pb drain start --scratchpad /tmp/s --detail \"two words\"", false},
		{"pb drain start --scratchpad /tmp/s --detail 'a;b'", false},
		{"pb drain start --scratchpad /tmp/s --detail $(id)", false},
		{"pb drain start --scratchpad /tmp/s --detail=P1", false},
		{"pb drain start --scratchpad /tmp/s --detail -x", false},
		{"pb drain show --bead example-1 --actor 'an actor'", false},
		{"pb drain renew --bead example-1 --repo '/abs/my repo'", false},
		{"pb gate check --dry-run", true},
		{"pb gate check --json", true},
		{"pb gate create --blocks X --repo r --commit abc --reason why", true},
		{"pb gate attach-verified-child --impl X --title t --body-file /tmp/b.md", true},
		{"pb gate attach-verified-child --impl X --title \"verify a works after apply (X): sum\" --gate r=abc --body-file /tmp/b.md --acceptance \"- the observable (result)\" --actor ID", true},
		{"pb gate attach-verified-child --impl X --title \"v $(id)\" --actor ID", false},
		{"pb gate attach-verified-child --impl X --title 'v $x' --actor ID", false},
		{"pb gate attach-verified-child --impl X --acceptance \"- a;b\" --actor ID", false},
		{"pb gate attach-verified-child --impl X --body-file -x", false},
		{"pb unstick prepare --workdir /tmp/w", true},
		{"pb claims reclaim-dormant --actor drain-1 --dir /ws --threshold 6h --dry-run", true},
		{"pb claims reclaim-dormant --actor drain-1 --force", false},
		{"pb unstick withdraw-orphans --workdir /tmp/w --actor drain-1 --root /ws", true},
		{"pb unstick withdraw-orphans --workdir /tmp/w", true},
		{"pb unstick withdraw-orphans --force", false},
		{"pb convert-stops prepare --workdir /tmp/w --dir /ws --batch-size 10", true},
		{"pb convert-stops report --workdir /tmp/w", true},
		{"pb convert-stops report --workdir /tmp/w --force", false},
		{"pb convert-stops", false},
		{"pb gate --help", false},
		{"pb gate check --help", true},
		{"pb --version", true},
		// deliberately absent / unmodeled
		{"pb gate check --stale-handler close", false},
		{"pb gate check --strict", false},
		{"pb gate check --last-n 3", false},
		{"pb completion bash", false},
		{"pb help drain", false},
		{"pb frobnicate", false},
		{"pb", false},
		{"pb drain", false},
		{"pb drain isolate", true},
		{"pb drain isolate stray", false},
		{"pb drain isolate --bead", false},
		{"pb drain isolate --bead --repo x", false},
		{"pb drain isolate --bead=X", false},
		{"pb drain isolate -- --bead X", false},
		// shell metacharacters and expansion
		{"pb drain isolate --bead $(id)", false},
		{"pb drain isolate --bead \"$B\"", false},
		{"pb drain isolate --bead X > out", false},
		{"pb drain isolate --bead `id`", false},
		{"pb gate attach-verified-child --impl X --body-file <(echo hi)", false},
		{"/usr/bin/pb gate check --dry-run", false},
		{"other gate check --dry-run", false},
	}
	for _, c := range cases {
		ti, _ := json.Marshal(map[string]string{"command": c.cmd})
		res, err := New().Evaluate(&hookio.HookInput{ToolName: "Bash", ToolInput: ti})
		got := err == nil && res.Decision == hookio.Approve
		if got != c.want {
			t.Errorf("%q approve = %v, want %v", c.cmd, got, c.want)
		}
	}
}
