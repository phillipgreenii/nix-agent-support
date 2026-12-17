package setup

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/patheval"
)

// TestLiveHook_MarketplaceBehaviorDocsScripts drives the factory-built live
// engine over a hermetic copy of the install layout and pins the approve of the
// behavior-docs-conformance skill-local scripts, each on the argument surface
// its SKILL.md instructs, plus negative controls.
func TestLiveHook_MarketplaceBehaviorDocsScripts(t *testing.T) {
	withXDGConfig(t, "")
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	storeRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(patheval.SetMarketplaceStoreRootForTest(storeRoot))
	project, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(project, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	set := filepath.Join(project, "packages", "x", "docs", "behavior")
	set2 := filepath.Join(project, "packages", "y", "docs", "behavior")
	impl := filepath.Join(project, "packages", "x")
	for _, d := range []string{set, set2} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	type sk struct{ skill, script string }
	all := []sk{
		{"behavior-docs-intra-conformance", "self-checks.sh"},
		{"behavior-docs-intra-conformance", "trace-extract.sh"},
		{"behavior-docs-intra-conformance", "relocation-check.sh"},
		{"behavior-docs-intra-conformance", "capture-prefix-snapshots.sh"},
		{"behavior-docs-impl-conformance", "impl-traces.sh"},
		{"behavior-docs-inter-conformance", "resolve-imports.sh"},
		{"behavior-docs-inter-conformance", "reconcile-imports.sh"},
		{"behavior-docs-inter-conformance", "name-collisions.sh"},
		{"behavior-docs-inter-conformance", "resolve-links.sh"},
	}
	mk := func(base string) {
		for _, s := range all {
			p := filepath.Join(base, "behavior-docs-conformance", "skills", s.skill, "scripts", s.script)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	storeDir := filepath.Join(storeRoot, "0123456789abcdfghijklmnpqrsvwxyz-claude-marketplace-fake")
	mk(storeDir)
	installRoot := filepath.Join(home, ".local", "share", "pgii-marketplaces")
	if err := os.MkdirAll(installRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(installRoot, "fake-marketplace-local")
	if err := os.Symlink(storeDir, installed); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	planted := filepath.Join(installRoot, "planted-marketplace-local")
	mk(planted)

	p := func(base, skill, script string) string {
		return filepath.Join(base, "behavior-docs-conformance", "skills", skill, "scripts", script)
	}
	intra := "behavior-docs-intra-conformance"
	inter := "behavior-docs-inter-conformance"
	impls := "behavior-docs-impl-conformance"
	self := p(installed, intra, "self-checks.sh")
	trace := p(installed, intra, "trace-extract.sh")

	tests := []struct {
		name    string
		command string
		approve bool
	}{
		{"self-checks", self + " " + set, true},
		{"trace-extract", trace + " " + set, true},
		{"trace-extract strict", trace + " --strict " + set, true},
		{"relocation-check", p(installed, intra, "relocation-check.sh") + " " + set, true},
		{"impl-traces", p(installed, impls, "impl-traces.sh") + " " + set + " " + impl, true},
		{"impl-traces strict", p(installed, impls, "impl-traces.sh") + " --strict " + set + " " + impl, true},
		{"resolve-imports", p(installed, inter, "resolve-imports.sh") + " " + set2 + " " + set, true},
		{"reconcile-imports", p(installed, inter, "reconcile-imports.sh") + " " + set2 + " " + set, true},
		{"name-collisions three sets", p(installed, inter, "name-collisions.sh") + " --strict " + set + " " + set2 + " " + set, true},
		{"quoted argv0", `"` + self + `" ` + set, true},
		{"impl-traces piped to tail", p(installed, impls, "impl-traces.sh") + " " + set + " " + impl + " | tail -50", true},
		{"impl-traces strict piped to tail -n", p(installed, impls, "impl-traces.sh") + " --strict " + set + " " + impl + " | tail -n 20", true},
		{"name-collisions two sets", p(installed, inter, "name-collisions.sh") + " " + set + " " + set2, true},
		{"name-collisions piped to tail", p(installed, inter, "name-collisions.sh") + " " + set + " " + set2 + " | tail -20", true},

		// Left out on purpose: network and writing scripts.
		{"resolve-links is a network call", p(installed, inter, "resolve-links.sh") + " " + set, false},
		{"capture-prefix-snapshots writes", p(installed, intra, "capture-prefix-snapshots.sh") + " " + filepath.Join(project, "out"), false},

		// Identity negatives.
		{"planted real directory under the install root", p(planted, intra, "self-checks.sh") + " " + set, false},
		{"lookalike outside the install", p(project, intra, "self-checks.sh") + " " + set, false},
		{"script under the wrong skill", p(installed, inter, "self-checks.sh") + " " + set, false},
		{"missing script", p(installed, intra, "nope.sh") + " " + set, false},
		{"bare basename", "self-checks.sh " + set, false},
		{"variable argv0", "S=" + filepath.Dir(self) + "; $S/self-checks.sh " + set, false},

		// Argument negatives.
		{"target outside any readable zone", self + " /etc/shadow", false},
		{"target is a credential store", self + " " + home + "/.ssh", false},
		{"dynamic target", self + ` "$D"`, false},
		{"command substitution target", self + " $(rm -rf /)", false},
		{"unknown flag", self + " --out /tmp/x " + set, false},
		{"strict not accepted by self-checks", self + " --strict " + set, false},
		{"no target", self, false},
		{"too many targets", self + " " + set + " " + set2, false},
		{"impl-traces piped to a non-tail command", p(installed, impls, "impl-traces.sh") + " " + set + " " + impl + " | sh", false},
		{"impl-traces piped to tail with substitution", p(installed, impls, "impl-traces.sh") + " " + set + " " + impl + " | tail $(echo -1)", false},
		{"impl-traces with a substituted set", p(installed, impls, "impl-traces.sh") + " $(echo " + set + ") " + impl, false},
		{"resolve-links piped to tail", p(installed, inter, "resolve-links.sh") + " " + set + " | tail -5", false},
		{"capture-prefix-snapshots piped to tail", p(installed, intra, "capture-prefix-snapshots.sh") + " " + filepath.Join(project, "out") + " | tail -5", false},
		{"one set for resolve-imports", p(installed, inter, "resolve-imports.sh") + " " + set, false},
		{"one set for name-collisions", p(installed, inter, "name-collisions.sh") + " " + set, false},
	}

	eng := NewEngineForCWD(project)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := eng.EvaluateHook(bashHook(project, tt.command))
			if tt.approve && got.Decision != hookio.Approve {
				t.Errorf("cmd %q\n  got %s (%s: %s), want approve", tt.command, got.Decision, got.Module, got.Reason)
			}
			if !tt.approve && got.Decision == hookio.Approve {
				t.Errorf("cmd %q\n  got approve (%s: %s), want anything but approve", tt.command, got.Module, got.Reason)
			}
		})
	}
}
