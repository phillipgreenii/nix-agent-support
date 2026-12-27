package pggwmconfig

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestLoadReadsReposAndExceptionPaths(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	cfg := filepath.Join(dir, "config.toml")
	text := "[general]\nx = \"y\"\n\n[repos.\"" + a + "\"]\nworktree-root = \"/w\"\n\n" +
		"[[repos.\"" + a + "\".exceptions]]\npath = \"" + a + "/slot-*\"\nreason = \"r\"\n\n" +
		"[[repos.\"" + a + "\".exceptions]]\npath = '" + a + "/x/**'\n\n" +
		"[repos.'" + b + "']\n"
	if err := os.WriteFile(cfg, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Load(cfg)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{RealPath(a): {a + "/slot-*", a + "/x/**"}, RealPath(b): {}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Load = %#v, want %#v", got, want)
	}
}

func TestLoadMissingFileIsEmptyAndUnreadableIsAnError(t *testing.T) {
	dir := t.TempDir()
	got, err := Load(filepath.Join(dir, "none.toml"))
	if err != nil || len(got) != 0 {
		t.Fatalf("missing file: got %v, %v; want empty, nil", got, err)
	}
	if _, err := Load(dir); err == nil {
		t.Fatal("a directory in place of the file must be an error")
	}
}

func TestMatchGlobSemantics(t *testing.T) {
	for _, c := range []struct {
		glob, p string
		want    bool
	}{
		{"/a/slot-a", "/a/slot-a", true},
		{"/a/*", "/a/slot-a", true},
		{"/a/*", "/a/x/slot-a", false},
		{"/a/**", "/a/x/y/tool", true},
		{"/a/s?ot", "/a/slot", true},
		{"/a/s?ot", "/a/s/ot", false},
		{"", "/a", false},
	} {
		if got := Match(c.glob, c.p); got != c.want {
			t.Errorf("Match(%q, %q) = %v, want %v", c.glob, c.p, got, c.want)
		}
	}
}

func TestMainCheckoutOfMainAndLinkedWorktree(t *testing.T) {
	root := t.TempDir()
	main := filepath.Join(root, "main")
	if err := os.MkdirAll(filepath.Join(main, ".git", "worktrees", "wt"), 0o755); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(root, "linked", "deep")
	if err := os.MkdirAll(linked, 0o755); err != nil {
		t.Fatal(err)
	}
	gitdir := filepath.Join(main, ".git", "worktrees", "wt")
	if err := os.WriteFile(filepath.Join(gitdir, "commondir"), []byte("../..\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "linked", ".git"), []byte("gitdir: "+gitdir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	want := RealPath(main)
	for _, dir := range []string{main, filepath.Join(main, "sub", "not", "yet"), linked} {
		got, ok := MainCheckout(dir)
		if !ok || got != want {
			t.Errorf("MainCheckout(%s) = %q, %v; want %q", dir, got, ok, want)
		}
	}
	if _, ok := MainCheckout(filepath.Join(root, "outside")); ok {
		t.Error("a directory outside any repository must report ok=false")
	}
}
