package effectpolicy

import (
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// hostprobeForms grades the tar, mktemp, unzip, jar, sysctl, xxd and strings
// specs through the full effect engine. Every write-capable flag has a
// negative control that must not approve.
var hostprobeForms = []struct {
	command string
	want    evalcontract.Decision
	note    string
}{
	// tar: extraction into a writable directory and listing approve.
	{"tar -xf /tmp/pg2-b1lir/a.tar -C /tmp/pg2-b1lir/out", evalcontract.Approve, ""},
	{"tar -xzvf /tmp/pg2-b1lir/a.tgz -C /tmp/out", evalcontract.Approve, ""},
	{"tar -x -f /tmp/a.tar -C /tmp/out", evalcontract.Approve, ""},
	{"tar --extract --file=/tmp/a.tar --directory=/tmp/out", evalcontract.Approve, ""},
	{"tar --extract --file /tmp/a.tar --directory /tmp/out", evalcontract.Approve, ""},
	{"tar -xf /tmp/a.tar -C /tmp/out sub/member.txt", evalcontract.Approve, ""},
	{"tar -tf /tmp/a.tar", evalcontract.Approve, ""},
	{"tar -tvf /tmp/a.tar", evalcontract.Approve, ""},
	// negative controls: write, exec and path-escape flags.
	{"tar -cf /tmp/a.tar x", evalcontract.Abstain, "create mode is unmodeled"},
	{"tar -rf /tmp/a.tar x", evalcontract.Abstain, "append mode is unmodeled"},
	{"tar -xf /tmp/a.tar -C /etc", evalcontract.Abstain, "destination outside a writable zone"},
	{"tar -xf /tmp/a.tar -C /tmp/out --absolute-names", evalcontract.Abstain, "--absolute-names is unmodeled"},
	{"tar -xPf /tmp/a.tar -C /tmp/out", evalcontract.Abstain, "-P cluster is unmodeled"},
	{"tar -xf /tmp/a.tar -C /tmp/out --to-command=sh", evalcontract.Abstain, "--to-command runs a program"},
	{"tar -xf /tmp/a.tar -C /tmp/out --use-compress-program=sh", evalcontract.Abstain, "runs a program"},
	{"tar -xf /tmp/a.tar -C /tmp/out --checkpoint-action=exec=sh", evalcontract.Abstain, "runs a program"},
	{"tar -xf /tmp/a.tar -C /tmp/out /etc/passwd", evalcontract.Abstain, "absolute member operand"},
	{"tar -xf /tmp/a.tar -C /tmp/out ../evil", evalcontract.Abstain, "climbing member operand"},
	{"tar -xf /etc/shadow -C /tmp/out", evalcontract.Abstain, "archive path outside any known zone"},
	// mktemp
	{"mktemp -d", evalcontract.Approve, ""},
	{"mktemp -d -t pg2x", evalcontract.Approve, ""},
	{"mktemp -d /tmp/pg2-b1lir-XXXXXX", evalcontract.Approve, ""},
	{"mktemp -d -p /tmp pg2x.XXXXXX", evalcontract.Approve, ""},
	{"mktemp -d -q /tmp/a.XXXX /tmp/b.XXXX", evalcontract.Approve, ""},
	{"mktemp -d /etc/x.XXXXXX", evalcontract.Abstain, "template outside a writable zone"},
	{"mktemp -d -p /etc", evalcontract.Abstain, "directory outside a writable zone"},
	{"mktemp --suffix=.x", evalcontract.Abstain, "--suffix is unmodeled"},
	// unzip
	{"unzip -d /tmp /tmp/archive.zip", evalcontract.Approve, ""},
	{"unzip /tmp/archive.zip -d /tmp", evalcontract.Approve, ""},
	{"unzip -l /nix/store/abc123/archive.zip", evalcontract.Approve, ""},
	{"unzip -t /tmp/archive.zip", evalcontract.Approve, ""},
	{"unzip -d /etc/somewhere /tmp/archive.zip", evalcontract.Abstain, "destination outside a writable zone"},
	{"unzip -d /nix/store/abc123 /tmp/archive.zip", evalcontract.Reject, "the nix store is forbidden for writes"},
	{"unzip -P secret /tmp/archive.zip", evalcontract.Abstain, "-P is unmodeled"},
	{"unzip /tmp/archive.zip /etc/passwd", evalcontract.Abstain, "absolute member operand"},
	// jar
	{"jar tf /tmp/lib/file.jar", evalcontract.Approve, ""},
	{"jar xf /tmp/cache/some.jar", evalcontract.Approve, ""},
	{"jar xf /tmp/a.jar META-INF/MANIFEST.MF", evalcontract.Approve, ""},
	{"jar cf out.jar src/", evalcontract.Abstain, "create mode is unmodeled"},
	{"jar xvf /tmp/a.jar", evalcontract.Abstain, "only the tf and xf modes are modeled"},
	{"jar xf @/etc/args /tmp/a.jar", evalcontract.Abstain, "an @file operand is not a plain archive path"},
	// sysctl
	{"sysctl -n hw.ncpu", evalcontract.Approve, ""},
	{"sysctl -n hw.ncpu hw.memsize", evalcontract.Approve, ""},
	{"sysctl hw.ncpu", evalcontract.Approve, ""},
	{"sysctl -w kern.maxfiles=1", evalcontract.Abstain, "-w writes"},
	{"sysctl kern.maxfiles=1", evalcontract.Abstain, "name=value writes"},
	{"sysctl -n kern.maxfiles=1", evalcontract.Abstain, "name=value writes"},
	{"sysctl -a", evalcontract.Abstain, "-a dumps everything"},
	{"sysctl -f /etc/sysctl.conf", evalcontract.Abstain, "-f loads settings from a file"},
	{"sysctl -p", evalcontract.Abstain, "-p loads settings from a file"},
	{"sysctl -n", evalcontract.Abstain, "no variable name"},
	{"sysctl -n /etc/passwd", evalcontract.Abstain, "not a variable name"},
	// xxd
	{"xxd /tmp/data.bin", evalcontract.Approve, ""},
	{"xxd -l 64 /tmp/data.bin", evalcontract.Approve, ""},
	{"xxd /etc/shadow", evalcontract.Abstain, "path outside any known zone"},
	{"xxd /tmp/data.bin /tmp/out.hex", evalcontract.Abstain, "an outfile operand writes"},
	{"xxd -r /tmp/data.hex /tmp/out.bin", evalcontract.Abstain, "-r reverses into a binary"},
	// strings
	{"strings /tmp/bin/tool", evalcontract.Approve, ""},
	{"strings -n 8 /tmp/bin/tool", evalcontract.Approve, ""},
	{"strings /etc/shadow", evalcontract.Abstain, "path outside any known zone"},
}

func TestHostprobeForms(t *testing.T) {
	root, _ := fixture(t)
	reg := cmddesc.DefaultRegistry()
	for _, f := range hostprobeForms {
		resp := Evaluate(evalcontract.Request{Command: f.command, CWD: root, ProjectRoot: root}, reg, DefaultPolicies(), DefaultGraphPolicies())
		if resp.Decision != f.want {
			t.Errorf("%s\n  decision = %s, want %s (%s)\n  reason: %s", f.command, resp.Decision, f.want, f.note, strings.TrimSpace(resp.Reason))
		}
		if f.want != evalcontract.Approve && f.note == "" {
			t.Errorf("%s: a non-Approve row must say why", f.command)
		}
	}
}
