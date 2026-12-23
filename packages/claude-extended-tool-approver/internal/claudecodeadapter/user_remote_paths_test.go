package claudecodeadapter

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/effectpolicy"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/userconfig"
)

func TestWithUserConfigNilAndEmptyChangeNothing(t *testing.T) {
	base := RequestConfig{VettedHosts: []string{"box"}}
	for name, uc := range map[string]*userconfig.Config{
		"nil":      nil,
		"empty":    {},
		"emptymap": {RemotePaths: map[string][]userconfig.RemotePathRule{}},
	} {
		got := base.WithUserConfig(uc)
		if got.RemotePaths != nil || !reflect.DeepEqual(got.VettedHosts, base.VettedHosts) {
			t.Errorf("%s: cfg changed: %+v", name, got)
		}
	}
}

func TestWithUserConfigConvertsAndKeepsWildcard(t *testing.T) {
	uc := &userconfig.Config{RemotePaths: map[string][]userconfig.RemotePathRule{
		evalcontract.RemoteHostWildcard: {{Prefix: "/var/log", Category: "read-only"}},
	}}
	got := RequestConfig{}.WithUserConfig(uc).RemotePaths
	want := map[string][]evalcontract.RemotePathRule{
		evalcontract.RemoteHostWildcard: {{Prefix: "/var/log", Category: "read-only"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("RemotePaths = %v, want %v", got, want)
	}
}

func TestWithUserConfigExplicitRemotePathsWin(t *testing.T) {
	explicit := map[string][]evalcontract.RemotePathRule{"a": {{Prefix: "/x", Category: "writable"}}}
	uc := &userconfig.Config{RemotePaths: map[string][]userconfig.RemotePathRule{"b": {{Prefix: "/y", Category: "read-only"}}}}
	got := RequestConfig{RemotePaths: explicit}.WithUserConfig(uc).RemotePaths
	if !reflect.DeepEqual(got, explicit) {
		t.Fatalf("explicit RemotePaths overridden: %v", got)
	}
}

func evalSSH(t *testing.T, cfg RequestConfig, command string) evalcontract.Response {
	t.Helper()
	raw, _ := json.Marshal(map[string]string{"command": command})
	in := &hookio.HookInput{ToolName: "Bash", ToolInput: raw, CWD: t.TempDir()}
	resp, err := Evaluate(in, cfg, cmddesc.DefaultRegistry(), effectpolicy.DefaultPolicies(), effectpolicy.DefaultGraphPolicies())
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

// A user-level read-only prefix lets a spec-correct remote read approve; with
// no user config the identical request abstains exactly as before.
func TestUserRemotePathsEndToEnd(t *testing.T) {
	base := RequestConfig{VettedHosts: []string{"box"}}
	const cmd = "ssh box cat /var/log/app.log"

	absent := evalSSH(t, base.WithUserConfig(&userconfig.Config{}), cmd)
	if absent.Decision == evalcontract.Approve {
		t.Fatalf("no user remote paths must not approve: %s", absent.Reason)
	}
	if plain := evalSSH(t, base, cmd); plain.Decision != absent.Decision || plain.Reason != absent.Reason {
		t.Fatalf("empty user config changed the verdict: %v vs %v", plain, absent)
	}

	uc := &userconfig.Config{RemotePaths: map[string][]userconfig.RemotePathRule{
		"box": {{Prefix: "/var/log", Category: "read-only"}},
	}}
	if got := evalSSH(t, base.WithUserConfig(uc), cmd); got.Decision != evalcontract.Approve {
		t.Fatalf("categorized read must approve, got %v: %s", got.Decision, got.Reason)
	}
	// Other host and a write stay unapproved.
	if got := evalSSH(t, base.WithUserConfig(uc), "ssh box rm /var/log/app.log"); got.Decision == evalcontract.Approve {
		t.Fatalf("write under read-only prefix approved: %s", got.Reason)
	}
}

func TestUserRemotePathsHostWildcard(t *testing.T) {
	base := RequestConfig{VettedHosts: []string{"other"}}
	uc := &userconfig.Config{RemotePaths: map[string][]userconfig.RemotePathRule{
		"*": {{Prefix: "/var/log", Category: "read-only"}},
	}}
	if got := evalSSH(t, base.WithUserConfig(uc), "ssh other cat /var/log/syslog"); got.Decision != evalcontract.Approve {
		t.Fatalf("wildcard entry must apply to any host, got %v: %s", got.Decision, got.Reason)
	}
}
