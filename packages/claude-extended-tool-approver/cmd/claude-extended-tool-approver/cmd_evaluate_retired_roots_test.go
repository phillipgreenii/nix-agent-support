package main

import "testing"

func TestRetiredRootOf(t *testing.T) {
	roots := []string{"/Volumes/workplace", "/Users/phillipg/phillipg_mbp"}
	tests := []struct {
		name, tool, input, want string
	}{
		{"grep path under retired root", "Grep", `{"pattern":"x","path":"/Volumes/workplace/monorepo/a"}`, "/Volumes/workplace"},
		{"root itself", "Grep", `{"pattern":"x","path":"/Volumes/workplace"}`, "/Volumes/workplace"},
		{"trailing slash and dot-dot are cleaned", "Grep", `{"path":"/Volumes/workplace/a/../b/"}`, "/Volumes/workplace"},
		{"dot-dot escaping the root is not under it", "Grep", `{"path":"/Volumes/workplace/../gitrepos/workplace"}`, ""},
		{"read file_path", "Read", `{"file_path":"/Users/phillipg/phillipg_mbp/x/y.go"}`, "/Users/phillipg/phillipg_mbp"},
		{"notebook_path", "NotebookEdit", `{"notebook_path":"/Volumes/workplace/n.ipynb"}`, "/Volumes/workplace"},
		{"sibling with shared prefix is not under the root", "Grep", `{"path":"/Volumes/workplace-new/a"}`, ""},
		{"live root", "Grep", `{"path":"/Volumes/gitrepos/workplace/a"}`, ""},
		{"glob pattern under retired root", "Glob", `{"pattern":"/Volumes/workplace/**/*.go"}`, "/Volumes/workplace"},
		{"pattern is only a path for Glob", "Grep", `{"pattern":"/Volumes/workplace/x"}`, ""},
		{"relative path never matches", "Grep", `{"path":"Volumes/workplace/a"}`, ""},
		{"bash command text is not a path", "Bash", `{"command":"ls /Volumes/workplace/a"}`, ""},
		{"agent prompt text is not a path", "Agent", `{"prompt":"look in /Volumes/workplace/a"}`, ""},
		{"malformed json", "Grep", `{"path":`, ""},
		{"non-string path", "Grep", `{"path":7}`, ""},
		{"empty input", "Grep", ``, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := retiredRootOf(tt.tool, tt.input, roots); got != tt.want {
				t.Errorf("retiredRootOf(%q, %s) = %q, want %q", tt.tool, tt.input, got, tt.want)
			}
		})
	}
	if got := retiredRootOf("Grep", `{"path":"/Volumes/workplace/a"}`, nil); got != "" {
		t.Errorf("no roots must match nothing, got %q", got)
	}
}

// TestDefaultRetiredRootsAreAbsolute guards the built-in list: a relative or
// empty entry would silently match every relative-looking prefix or nothing.
func TestDefaultRetiredRootsAreAbsolute(t *testing.T) {
	if len(defaultRetiredRoots) == 0 {
		t.Fatal("defaultRetiredRoots is empty")
	}
	for _, r := range defaultRetiredRoots {
		if len(r) < 2 || r[0] != '/' || r[len(r)-1] == '/' {
			t.Errorf("default retired root %q must be an absolute path without a trailing slash", r)
		}
	}
}
