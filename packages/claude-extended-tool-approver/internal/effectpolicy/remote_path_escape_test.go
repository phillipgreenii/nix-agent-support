package effectpolicy

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

func TestRemotePathRulesDirectoryBoundaryAndEscapes(t *testing.T) {
	logRO := []evalcontract.RemotePathRule{{Prefix: "/var/log", Category: "read-only"}}
	etc := []evalcontract.RemotePathRule{
		{Prefix: "/etc/shadow", Category: "secret"},
		{Prefix: "/etc", Category: "read-only"},
	}
	cases := []struct {
		name  string
		rules []evalcontract.RemotePathRule
		path  string
		want  FindingVerdict
		match bool
	}{
		{"inside", logRO, "/var/log/syslog", Permitted, true},
		{"dir itself", logRO, "/var/log", Permitted, true},
		{"repeated slashes and dot", logRO, "/var//log/./syslog", Permitted, true},
		{"dotdot escape shadow", logRO, "/var/log/../../etc/shadow", 0, false},
		{"dotdot escape root", logRO, "/var/log/../../root/notes.txt", 0, false},
		{"dotdot escape opt", logRO, "/var/log/../../opt/x", 0, false},
		{"glob star", logRO, "/var/log/*", 0, false},
		{"glob question", logRO, "/var/log/a?c", 0, false},
		{"glob bracket", logRO, "/var/log/[a]", 0, false},
		{"sibling prefix", logRO, "/var/logfoo/x", 0, false},
		{"outside", logRO, "/opt/x", 0, false},
		{"secret direct", etc, "/etc/shadow", Forbidden, true},
		{"secret via dotdot", etc, "/etc/../etc/shadow", 0, false},
		{"secret via glob", etc, "/etc/sh?dow", 0, false},
		{"secret via double slash", etc, "/etc//shadow", Forbidden, true},
		{"etc other file", etc, "/etc/hostname", Permitted, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, ok := matchRemotePathRules(tc.rules, cmddesc.Effect{Path: tc.path, Access: cmddesc.AccessRead})
			if ok != tc.match || (ok && f.Verdict != tc.want) {
				t.Errorf("%s: got (%v, %v), want (%v, %v)", tc.path, f.Verdict, ok, tc.want, tc.match)
			}
		})
	}
}

func TestRemotePathRulesWriteToReadOnlyStillForbidden(t *testing.T) {
	rules := []evalcontract.RemotePathRule{{Prefix: "/var/log", Category: "read-only"}}
	f, ok := matchRemotePathRules(rules, cmddesc.Effect{Path: "/var/log/x", Access: cmddesc.AccessModify})
	if !ok || f.Verdict != Forbidden {
		t.Errorf("got (%v, %v), want Forbidden", f.Verdict, ok)
	}
}
