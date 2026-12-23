package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/specfmt"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/targetspec"
)

func TestLoadUserTargetSpecReadsSSHHostsFromHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir, err := targetspec.DefaultUserDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(specfmt.Spec{
		Version: specfmt.FormatVersion,
		Kind:    specfmt.KindTarget,
		Name:    "box.example.com",
		Target: &specfmt.TargetSpecV1{
			TargetKind: targetspec.TargetKindSSHHost,
			Class:      targetspec.TargetClassTrustedDev,
			Citation:   specfmt.Citation{Source: "test fixture"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "box.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	got := loadUserTargetSpec(&stderr).Names(targetspec.TargetKindSSHHost)
	if want := []string{"box.example.com"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ssh-host names = %v, want %v (stderr: %s)", got, want, stderr.String())
	}
}

func TestLoadUserTargetSpecMissingDirIsEmpty(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var stderr bytes.Buffer
	if got := loadUserTargetSpec(&stderr).Names(targetspec.TargetKindSSHHost); len(got) != 0 {
		t.Fatalf("ssh-host names = %v, want none", got)
	}
	if stderr.Len() != 0 {
		t.Fatalf("unexpected stderr: %s", stderr.String())
	}
}
