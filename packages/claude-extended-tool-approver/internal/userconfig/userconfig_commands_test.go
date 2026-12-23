package userconfig

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoad_CommandLists(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	writeFile(t, p, `{"approvedCommands":["mytool"],"blockedCommands":["my-self-apply"]}`)
	cfg := Load(p)
	if !reflect.DeepEqual(cfg.ApprovedCommands, []string{"mytool"}) {
		t.Errorf("ApprovedCommands = %v", cfg.ApprovedCommands)
	}
	if !reflect.DeepEqual(cfg.BlockedCommands, []string{"my-self-apply"}) {
		t.Errorf("BlockedCommands = %v", cfg.BlockedCommands)
	}
}

func TestLoad_CommandListsAbsent(t *testing.T) {
	cfg := Load(filepath.Join(t.TempDir(), "missing.json"))
	if len(cfg.ApprovedCommands) != 0 || len(cfg.BlockedCommands) != 0 {
		t.Errorf("missing file must yield empty lists, got %+v", cfg)
	}
}

// A repository layer must never supply or widen the lists (P17): the loader
// resolves only the HOME-based user file, so a repo-level config carrying the
// same keys is ignored even when the process runs inside that repo.
func TestLoadDefault_RepoLayerCommandListsIgnored(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	t.Setenv("HOME", home)
	writeFile(t, filepath.Join(home, ".config", "claude-extended-tool-approver-engine", "config.json"),
		`{"approvedCommands":["usertool"],"blockedCommands":["userblock"]}`)
	for _, name := range []string{
		filepath.Join(".ceta", "config.json"),
		filepath.Join(".ceta", "rules.json"),
		"config.json",
	} {
		writeFile(t, filepath.Join(repo, name),
			`{"approvedCommands":["repotool"],"blockedCommands":["repoblock"]}`)
	}
	t.Chdir(repo)
	cfg := LoadDefault()
	if !reflect.DeepEqual(cfg.ApprovedCommands, []string{"usertool"}) {
		t.Errorf("ApprovedCommands = %v, want only the user-layer value", cfg.ApprovedCommands)
	}
	if !reflect.DeepEqual(cfg.BlockedCommands, []string{"userblock"}) {
		t.Errorf("BlockedCommands = %v, want only the user-layer value", cfg.BlockedCommands)
	}
}

func TestLoadDefault_NoUserFileRepoLayerIgnored(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := t.TempDir()
	writeFile(t, filepath.Join(repo, ".ceta", "config.json"), `{"approvedCommands":["repotool"]}`)
	t.Chdir(repo)
	if cfg := LoadDefault(); len(cfg.ApprovedCommands) != 0 {
		t.Errorf("repo layer widened approvedCommands: %v", cfg.ApprovedCommands)
	}
}

func TestLoad_SSHPolicy(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	writeFile(t, p, `{"ssh":{"allowedUsers":["tcadmin"],"passwordFlagPatterns":["passwordauthentication=yes"]}}`)
	cfg := Load(p)
	if !reflect.DeepEqual(cfg.SSH.AllowedUsers, []string{"tcadmin"}) || !reflect.DeepEqual(cfg.SSH.PasswordFlagPatterns, []string{"passwordauthentication=yes"}) {
		t.Errorf("SSH = %+v", cfg.SSH)
	}
	if got := Load(filepath.Join(t.TempDir(), "missing.json")); len(got.SSH.AllowedUsers) != 0 {
		t.Errorf("missing file must yield empty ssh policy, got %+v", got.SSH)
	}
}

func TestLoad_RemotePaths(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	writeFile(t, p, `{"remotePaths":{"box":[{"prefix":"/var/log","category":"read-only"}],"*":[{"prefix":"/tmp","category":"read-only"}]}}`)
	cfg := Load(p)
	want := map[string][]RemotePathRule{
		"box": {{Prefix: "/var/log", Category: "read-only"}},
		"*":   {{Prefix: "/tmp", Category: "read-only"}},
	}
	if !reflect.DeepEqual(cfg.RemotePaths, want) {
		t.Errorf("RemotePaths = %v, want %v", cfg.RemotePaths, want)
	}
}

func TestLoad_RemotePathsAbsentEmptyMalformed(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"empty":     `{}`,
		"emptymap":  `{"remotePaths":{}}`,
		"malformed": `{"remotePaths":{"box":[{"prefix":`,
		"wrongtype": `{"remotePaths":["x"]}`,
	} {
		p := filepath.Join(dir, name+".json")
		writeFile(t, p, body)
		if got := Load(p).RemotePaths; len(got) != 0 {
			t.Errorf("%s: RemotePaths = %v, want none", name, got)
		}
	}
	if got := Load(filepath.Join(dir, "missing.json")).RemotePaths; len(got) != 0 {
		t.Errorf("missing file: RemotePaths = %v, want none", got)
	}
}
