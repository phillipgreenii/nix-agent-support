package effectpolicy

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

var (
	testSSHUsers    = []string{"deploy"}
	testSSHPatterns = []string{"passwordauthentication=yes", "preferredauthentications=password", "pubkeyauthentication=no"}
)

func evalSSH(t *testing.T, cmd string, users, patterns []string) evalcontract.Decision {
	t.Helper()
	root := t.TempDir()
	return Evaluate(evalcontract.Request{
		Command: cmd, CWD: root, ProjectRoot: root, VettedHosts: []string{"host"},
		SSHAllowedUsers: users, SSHPasswordFlagPatterns: patterns,
	}, cmddesc.DefaultRegistry(), DefaultPolicies(), DefaultGraphPolicies()).Decision
}

// Every spelling of a disallowed user rejects, for ssh and scp.
func TestSSHAuth_DisallowedUserSpellingsReject(t *testing.T) {
	for _, cmd := range []string{
		"ssh root@host ls",
		"ssh -l root host ls",
		"ssh -lroot host ls",
		"ssh -o User=root host ls",
		"ssh -oUser=root host ls",
		"ssh -o user=root host ls",
		"ssh -oUSER=root host ls",
		"ssh -o 'User root' host ls",
		"ssh -o User=ROOT host ls",
		"ssh ssh://root@host/ ls",
		"scp root@host:/tmp/f .",
		"scp ./f root@host:/tmp/",
		"scp -o User=root host:/tmp/f .",
		"scp scp://root@host/tmp/f .",
	} {
		if got := evalSSH(t, cmd, testSSHUsers, nil); got != evalcontract.Reject {
			t.Errorf("%q: got %v, want Reject", cmd, got)
		}
	}
}

// Two different users in one invocation reject even when both are allowed.
func TestSSHAuth_TwoUsersReject(t *testing.T) {
	for _, cmd := range []string{
		"ssh -l deploy other@host ls",
		"ssh -o User=deploy -l other host ls",
	} {
		if got := evalSSH(t, cmd, []string{"deploy", "other"}, nil); got != evalcontract.Reject {
			t.Errorf("%q: got %v, want Reject", cmd, got)
		}
	}
	// The same user spelled twice is one user.
	if got := evalSSH(t, "ssh -l deploy deploy@host ls", testSSHUsers, nil); got == evalcontract.Reject {
		t.Errorf("same user twice rejected")
	}
}

// Password-style options reject, separate or glued, any key case.
func TestSSHAuth_PasswordOptionsReject(t *testing.T) {
	for _, cmd := range []string{
		"ssh -o PasswordAuthentication=yes host ls",
		"ssh -oPasswordAuthentication=yes host ls",
		"ssh -o passwordauthentication=yes host ls",
		"ssh -o PASSWORDAUTHENTICATION=YES host ls",
		"ssh -o 'PasswordAuthentication yes' host ls",
		"ssh -oPubkeyAuthentication=no host ls",
		"ssh -o PreferredAuthentications=password host ls",
		"scp -o PasswordAuthentication=yes host:/f .",
		"scp -oPubkeyAuthentication=no host:/f .",
	} {
		if got := evalSSH(t, cmd, nil, testSSHPatterns); got != evalcontract.Reject {
			t.Errorf("%q: got %v, want Reject", cmd, got)
		}
	}
}

// Negative controls: an allowed user, no user and an unrelated option are not
// rejected, and an empty config has no opinion on a disallowed user.
func TestSSHAuth_NotRejected(t *testing.T) {
	for _, cmd := range []string{
		"ssh deploy@host ls",
		"ssh DEPLOY@host ls",
		"ssh -l deploy host ls",
		"ssh host ls",
		"ssh -o ServerAliveInterval=5 host ls",
		"ssh -o PasswordAuthentication=no host ls",
		"scp deploy@host:/f .",
	} {
		if got := evalSSH(t, cmd, testSSHUsers, testSSHPatterns); got == evalcontract.Reject {
			t.Errorf("%q: rejected, want not Reject", cmd)
		}
	}
	for _, cmd := range []string{"ssh root@host ls", "ssh -o PasswordAuthentication=yes host ls", "ssh -l a b@host ls"} {
		if got := evalSSH(t, cmd, nil, nil); got == evalcontract.Reject {
			t.Errorf("%q: rejected with empty config", cmd)
		}
	}
}

// The policy rejects inside a compound and a pipeline too.
func TestSSHAuth_InCompound(t *testing.T) {
	if got := evalSSH(t, "echo hi && ssh root@host ls", testSSHUsers, nil); got != evalcontract.Reject {
		t.Errorf("got %v, want Reject", got)
	}
}
