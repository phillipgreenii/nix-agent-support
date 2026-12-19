package supportrequest

import (
	"encoding/json"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

func decide(t *testing.T, cmd string) bool {
	t.Helper()
	ti, _ := json.Marshal(map[string]string{"command": cmd})
	res, err := New().Evaluate(&hookio.HookInput{ToolName: "Bash", ToolInput: ti})
	return err == nil && res.Decision == hookio.Approve
}

func TestSurface(t *testing.T) {
	cases := []struct {
		cmd  string
		want bool
	}{
		// the calls the plan's tasks write
		{"support-request file --blocks x --kind question --title-file /tmp/t --ask-file /tmp/a --actor a1", true},
		{"support-request file --kind question --rung human --blocks b1 --title-file - --ask-file /tmp/a --actor a1", true},
		{"support-request withdraw --request r1 --responder agent --bd-dir /abs/root --actor a1", true},
		{"support-request list --bead b1 --status closed --json --bd-dir /abs/root", true},
		// one approved case per verb family
		{"support-request file --blocks x --kind action --steps-file /s --where-file /w --success-file /o --report-file /r --title-file /t --ask-file /a --label l1 --label l2 --meta filed_by=me --stop-filed r1 --stop-linked r2 --actor a1", true},
		{"support-request file --blocks x --kind fault --evidence-file /e --preserved-file /p --context-file - --title-file /t --ask-file /a --actor a1", true},
		{"support-request add-bead --request r1 --bead b2 --context-file /c --stop-filed r3 --actor a1", true},
		{"support-request release --bead b1 --actor a1", true},
		{"support-request rollback --bead b1 --withdraw r1 --withdraw r2 --unlink r3 --actor a1", true},
		{"support-request list --bead b1 --filed-by me --actor a1", true},
		{"support-request pending --bead b1 --json", true},
		{"support-request blocks --request r1", true},
		{"support-request open --rung human", true},
		{"support-request open", true},
		{"support-request fold --bead b1 --request r1 --actor a1", true},
		{"support-request respond --request r1 --responder triager --resolution answered --response-file /tmp/r --actor a1", true},
		{"support-request ask-context --request r1 --rung none --title-file /t --ask-file /a --context-file /c --label l --actor a1", true},
		{"support-request hand-up --request r1 --from triager --findings-file /f --backend be --also-remove l --actor a1", true},
		{"support-request send-back --request r1 --responder operator --note-file /n --actor a1", true},
		{"support-request not-now --request r1 --responder triager --until 2026-12-20T10:00:00Z --actor a1", true},
		{"support-request cancel-work --bead b1 --responder agent --reason-file /r --actor a1", true},
		{"support-request amend --request r1 --append --by agent --heading findings --text-file /t --actor a1", true},
		{"support-request amend --request r1 --replace --ask-file /a --steps-file /s --actor a1", true},
		// a lone "-" for a --*-file flag reads standard input; the rule approves it on
		// purpose (the spec's stdin fact stays never), on every verb whose help documents it
		{"support-request add-bead --request r1 --bead b2 --context-file - --actor a1", true},
		{"support-request cancel-work --bead b1 --responder agent --reason-file - --actor a1", true},
		{"support-request hand-up --request r1 --from triager --findings-file - --actor a1", true},
		{"support-request respond --request r1 --responder triager --resolution answered --response-file - --actor a1", true},
		{"support-request withdraw --request r1 --responder agent --reason-file - --actor a1", true},
		// but "-" on a flag that is not a --*-file flag stays refused
		{"support-request respond --request r1 --responder - --resolution answered --response-file /r --actor a1", false},
		{"support-request release --help", true},
		{"support-request --help", true},
		{"support-request --version", true},
		// decline abstains, whatever its flags (the operator ruling; never attended-aware)
		{"support-request decline --request r1 --responder operator --reason-file /r --actor a1", false},
		{"support-request decline --request r1 --responder operator --reason-file - --actor a1 --json", false},
		{"support-request decline", false},
		{"support-request decline --help", false},
		// unknown verb, unknown flag, and another verb's flag
		{"support-request frobnicate --bead b1", false},
		{"support-request release --bead b1 --bogus x", false},
		{"support-request release --bead b1 --request r1", false},
		{"support-request list --bead b1 --blocks x", false},
		{"support-request respond --request r1 --reason-file /r", false},
		{"support-request", false},
		// global flag before the verb abstains
		{"support-request --actor a1 release --bead b1", false},
		{"support-request --json list --bead b1", false},
		// malformed
		{"support-request release --bead", false},
		{"support-request release --bead b1 stray", false},
		{"support-request release --bead=b1", false},
		{"support-request release --bead -x", false},
		{"support-request release --bead - --actor a1", false},
		{"support-request release -- --bead b1", false},
		{"support-request file --blocks 'two words'", false},
		{"support-request file --title \"free text\"", false},
		// shell metacharacters, expansion and wrappers
		{"support-request release --bead $(id)", false},
		{"support-request release --bead \"$B\"", false},
		{"support-request release --bead `id`", false},
		{"support-request release --bead b1 > out", false},
		{"support-request file --ask-file <(echo hi)", false},
		{"/usr/bin/support-request release --bead b1", false},
		{"other release --bead b1", false},
	}
	for _, c := range cases {
		if got := decide(t, c.cmd); got != c.want {
			t.Errorf("%q approve = %v, want %v", c.cmd, got, c.want)
		}
	}
}

func TestDeclineIsNeverApproved(t *testing.T) {
	if _, ok := leaves["decline"]; ok {
		t.Fatal("decline MUST NOT be a rule leaf: the operator ruling abstains on it in every session")
	}
	// The rule has no notion of an attended session: nothing in the input can change the answer.
	for _, env := range []string{"", "CLAUDE_CODE_ENTRYPOINT=cli ", "CLAUDE_UNATTENDED=1 "} {
		cmd := env + "support-request decline --request r1 --responder operator --reason-file /r --actor a1"
		if decide(t, cmd) {
			t.Errorf("%q approved", cmd)
		}
	}
}

func TestNonBashAbstains(t *testing.T) {
	res, err := New().Evaluate(&hookio.HookInput{ToolName: "Read"})
	if err == nil {
		t.Fatalf("Read tool: res=%v err=%v", res, err)
	}
}
