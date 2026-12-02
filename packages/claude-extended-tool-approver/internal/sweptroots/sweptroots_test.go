package sweptroots

import (
	"os"
	"path/filepath"
	"testing"
)

func mkRoots(t *testing.T) (cc, bt string, roots []Root) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cc = filepath.Join(base, "cc")
	bt = filepath.Join(base, "bt")
	for _, d := range []string{cc, bt} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	touch := func(p string) {
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	touch(filepath.Join(cc, ".cc-marker"))
	touch(filepath.Join(bt, ".bt-marker"))
	raw := "3\t.cc-marker\tshared\t" + cc + "\n1\t.bt-marker\t\t" + bt + "\n"
	roots = Parse(raw, func(p string) bool { _, err := os.Lstat(p); return err == nil })
	if len(roots) != 2 {
		t.Fatalf("roots = %+v", roots)
	}
	return cc, bt, roots
}

func TestAllowed(t *testing.T) {
	cc, bt, roots := mkRoots(t)
	cases := []struct {
		link string
		want bool
	}{
		{cc + "/claude-502/p/sid/result", true},
		{cc + "/gwm-result", false},
		{cc + "/claude-502/p/result", false},
		{cc + "/shared/a/b/r", false},
		{cc + "/claude-502/p/.sweeping.x/result", false},
		{bt + "/n/result", true},
		{bt + "/result", false},
		{"/nowhere/else/result", false},
		{cc + "/claude-502/p/sid/../result", false},
	}
	for _, c := range cases {
		if got := Allowed(roots, c.link); got != c.want {
			t.Errorf("Allowed(%s) = %v, want %v", c.link, got, c.want)
		}
	}
}

func TestParseEmptyExemptAndMissingMarker(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "m"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	exists := func(p string) bool { _, err := os.Lstat(p); return err == nil }
	roots := Parse("1\tm\t\t"+dir+"\n1\tabsent\t\t"+dir+"\nnot a line\n2\tm\ta,b\t"+dir, exists)
	if len(roots) != 2 {
		t.Fatalf("roots = %+v", roots)
	}
	if len(roots[0].Exempt) != 0 {
		t.Errorf("empty exempt field must mean no exempt entries, got %v", roots[0].Exempt)
	}
	if len(roots[1].Exempt) != 2 {
		t.Errorf("exempt = %v", roots[1].Exempt)
	}
	if got := Parse("", exists); len(got) != 0 {
		t.Errorf("empty input: %+v", got)
	}
}

func TestAllowedFollowsParentSymlink(t *testing.T) {
	cc, _, roots := mkRoots(t)
	unit := filepath.Join(cc, "claude-1", "p", "s")
	if err := os.MkdirAll(unit, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	viaLink := filepath.Join(outside, "lnk")
	if err := os.Symlink(unit, viaLink); err != nil {
		t.Fatal(err)
	}
	if !Allowed(roots, filepath.Join(viaLink, "result")) {
		t.Error("a link whose parent resolves into a unit must be allowed")
	}
}
