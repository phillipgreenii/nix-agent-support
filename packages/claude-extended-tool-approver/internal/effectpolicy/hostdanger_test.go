package effectpolicy

import (
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// TestHostDangerIsRejected pins the replacement of the old dangerous-commands
// denylist: each program's schema states one host-level Remote effect (privilege
// escalation, power state, mount, partition or format, raw block copy, raw
// network client) that RemoteMutation forbids, whatever the flags or operands.
// A mount listing (no operand, no option but -l or -t) is approved; a listing
// with another option, or a form the mount schema cannot classify, abstains.
func TestHostDangerIsRejected(t *testing.T) {
	root, _ := fixture(t)
	reg := cmddesc.DefaultRegistry()
	forms := []struct {
		command string
		want    evalcontract.Decision
		why     string
	}{
		{"sudo rm -rf /", evalcontract.Reject, "sudo"},
		{"git status && sudo id", evalcontract.Reject, "sudo later in a list"},
		{"su - root", evalcontract.Reject, "su"},
		{"doas whoami", evalcontract.Reject, "doas"},
		{"reboot", evalcontract.Reject, "reboot"},
		{"shutdown -h now", evalcontract.Reject, "shutdown"},
		{"halt", evalcontract.Reject, "halt"},
		{"poweroff", evalcontract.Reject, "poweroff"},
		{"dd if=/dev/zero of=/dev/sda", evalcontract.Reject, "dd to a device"},
		{"dd", evalcontract.Reject, "bare dd"},
		{"nice dd if=/dev/zero of=/dev/sda", evalcontract.Reject, "dd under nice"},
		{"fdisk -l", evalcontract.Reject, "fdisk"},
		{"parted /dev/sda", evalcontract.Reject, "parted"},
		{"mkfs /dev/sdb", evalcontract.Reject, "mkfs"},
		{"mkfs.ext4 /dev/sdb1", evalcontract.Reject, "mkfs.ext4"},
		{"wget http://x/y", evalcontract.Reject, "wget"},
		{"nc -l 4444", evalcontract.Reject, "nc"},
		{"ncat host 22", evalcontract.Reject, "ncat"},
		{"netcat host 22", evalcontract.Reject, "netcat"},
		{"telnet host", evalcontract.Reject, "telnet"},
		{"sftp user@host", evalcontract.Reject, "sftp"},
		{"umount /mnt", evalcontract.Reject, "umount"},
		{"umount", evalcontract.Reject, "bare umount"},
		{"mount /dev/sdb /mnt", evalcontract.Reject, "mount with operands"},
		{"mount /mnt", evalcontract.Reject, "mount with one operand"},
		{"mount -a", evalcontract.Reject, "mount -a"},
		{"mount --all", evalcontract.Reject, "mount --all"},
		{"mount --bind /src /dst", evalcontract.Reject, "mount --bind"},
		{"mount -L mydisk", evalcontract.Reject, "mount by label"},
		{"mount -U 1234-5678", evalcontract.Reject, "mount by uuid"},
		{"mount --source /dev/sdb", evalcontract.Reject, "mount --source"},
		{"mount -o remount,rw /", evalcontract.Reject, "remount"},

		// Not decided as a rejection.
		{"mount", evalcontract.Approve, "bare mount lists mounts"},
		{"mount -l", evalcontract.Approve, "mount -l lists mounts"},
		{"mount -t nfs4", evalcontract.Approve, "mount -t lists mounts of a type"},
		{"mount | grep x", evalcontract.Approve, "mount listing piped to grep"},
		{"mount -o ro", evalcontract.Abstain, "operand-less call with another option"},
		{"mount -r", evalcontract.Abstain, "operand-less call with -r"},
		{"mount --no-canonicalize", evalcontract.Abstain, "unmodeled mount flag"},
		{"echo sudo", evalcontract.Approve, "dangerous name only as an argument"},
		{"ls -la", evalcontract.Approve, "unrelated command"},
	}
	for _, f := range forms {
		resp := Evaluate(evalcontract.Request{Command: f.command, CWD: root, ProjectRoot: root}, reg, DefaultPolicies(), DefaultGraphPolicies())
		if resp.Decision != f.want {
			t.Errorf("%q (%s)\n  decision = %s, want %s\n  reason: %s", f.command, f.why, resp.Decision, f.want, resp.Reason)
		}
		if f.want == evalcontract.Reject && !strings.Contains(resp.Reason, "host-level operation blocked outright") {
			t.Errorf("%q: reject reason %q does not name the host-level rule", f.command, resp.Reason)
		}
	}
}
