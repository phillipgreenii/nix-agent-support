package claudecodeadapter

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/effectpolicy"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/specfmt"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/targetspec"
)

func sshTargetLookup(t *testing.T, class specfmt.TargetClass, kind specfmt.TargetKind, name string) *targetspec.Lookup {
	t.Helper()
	dir := t.TempDir()
	data, err := json.Marshal(specfmt.Spec{
		Version: specfmt.FormatVersion,
		Kind:    specfmt.KindTarget,
		Name:    name,
		Target:  &specfmt.TargetSpecV1{TargetKind: kind, Class: class, Citation: specfmt.Citation{Source: "test fixture"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "t.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	lookup, _, invalid, err := targetspec.NewRepository(nil, dir, "").Load()
	if err != nil || len(invalid) != 0 {
		t.Fatalf("load: err=%v invalid=%v", err, invalid)
	}
	return lookup
}

func TestVettedHostsIncludesSSHHostTargetsOfAnyClass(t *testing.T) {
	for _, class := range []specfmt.TargetClass{targetspec.TargetClassTrustedDev, targetspec.TargetClassProduction} {
		cfg := RequestConfig{
			VettedHosts: []string{"configured.example"},
			TargetSpec:  sshTargetLookup(t, class, targetspec.TargetKindSSHHost, "box.example.com"),
		}
		got := vettedHosts(cfg)
		if want := []string{"configured.example", "box.example.com"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("class %s: vettedHosts = %v, want %v", class, got, want)
		}
		if len(cfg.VettedHosts) != 1 {
			t.Fatal("vettedHosts mutated cfg.VettedHosts")
		}
	}
}

func TestVettedHostsIgnoresOtherTargetKindsAndNilLookup(t *testing.T) {
	cfg := RequestConfig{
		VettedHosts: []string{"a"},
		TargetSpec:  sshTargetLookup(t, targetspec.TargetClassTrustedDev, targetspec.TargetKindKubeContext, "kctx"),
	}
	if got := vettedHosts(cfg); !reflect.DeepEqual(got, []string{"a"}) {
		t.Fatalf("kube-context leaked into vetted hosts: %v", got)
	}
	if got := vettedHosts(RequestConfig{}); got != nil {
		t.Fatalf("zero config: %v", got)
	}
}

func notVetted(t *testing.T, cfg RequestConfig) bool {
	t.Helper()
	in := &hookio.HookInput{ToolName: "Bash", ToolInput: json.RawMessage(`{"command":"ssh user@box.example.com true"}`), CWD: t.TempDir()}
	resp, err := Evaluate(in, cfg, cmddesc.DefaultRegistry(), effectpolicy.DefaultPolicies(), effectpolicy.DefaultGraphPolicies())
	if err != nil {
		t.Fatal(err)
	}
	return strings.Contains(resp.Reason, "not vetted")
}

func TestEvaluateSSHHostVettedByTargetSpec(t *testing.T) {
	if !notVetted(t, RequestConfig{}) {
		t.Fatal("control: an unlisted ssh host should be reported not vetted")
	}
	cfg := RequestConfig{TargetSpec: sshTargetLookup(t, targetspec.TargetClassProduction, targetspec.TargetKindSSHHost, "box.example.com")}
	if notVetted(t, cfg) {
		t.Fatal("a target-spec ssh-host entry must make the host vetted")
	}
}
