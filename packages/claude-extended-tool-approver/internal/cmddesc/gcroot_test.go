package cmddesc

import "testing"

// gcRootPaths returns the paths of the GC-root path effects of command.
func gcRootPaths(t *testing.T, command string) []string {
	t.Helper()
	var out []string
	for _, e := range interpretDefault(t, command).Effects {
		if e.Kind == EffectPath && e.GCRoot {
			out = append(out, e.Path)
		}
	}
	return out
}

func resultEffects(t *testing.T, command string) int {
	t.Helper()
	n := 0
	for _, e := range interpretDefault(t, command).Effects {
		if e.Kind == EffectPath && e.Access == AccessCreate && e.Source == "implicit" {
			n++
		}
	}
	return n
}

func TestNixBuildGCRootEffects(t *testing.T) {
	for _, c := range []string{"nix build --no-link .#x", "nix build -o /t/r .#x", "nix build --out-link /t/r .#x", "nix build --dry-run .#x"} {
		if n := resultEffects(t, c); n != 0 {
			t.Errorf("%q: %d implicit result effects, want none", c, n)
		}
	}
	if got := gcRootPaths(t, "nix build .#x"); len(got) != 1 || got[0] != "result" {
		t.Errorf("nix build .#x GC roots = %v, want [result]", got)
	}
	if got := gcRootPaths(t, "nix build -o /t/r .#x"); len(got) != 1 || got[0] != "/t/r" {
		t.Errorf("nix build -o GC roots = %v, want [/t/r]", got)
	}
	if got := gcRootPaths(t, "nix build --out-link /t/r .#x"); len(got) != 1 || got[0] != "/t/r" {
		t.Errorf("nix build --out-link GC roots = %v, want [/t/r]", got)
	}
	if got := gcRootPaths(t, "darwin-rebuild build --flake .#h"); len(got) != 1 || got[0] != "result" {
		t.Errorf("darwin-rebuild build GC roots = %v, want [result]", got)
	}
	if got := gcRootPaths(t, "darwin-rebuild build --flake .#h --dry-run"); len(got) != 0 {
		t.Errorf("darwin-rebuild --dry-run GC roots = %v, want none", got)
	}
}

// A plain path-create is not a GC root.
func TestPlainPathCreateIsNotGCRoot(t *testing.T) {
	for _, e := range interpretDefault(t, "touch f").Effects {
		if e.GCRoot {
			t.Errorf("touch produced a GC-root effect: %v", e)
		}
	}
}
