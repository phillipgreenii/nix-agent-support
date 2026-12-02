package claudecodeadapter

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

// SweptRoots keeps only the roots whose marker file exists.
func TestSweptRootsKeepsOnlyRootsWithMarker(t *testing.T) {
	dir := t.TempDir()
	present := filepath.Join(dir, "present")
	absent := filepath.Join(dir, "absent")
	for _, d := range []string{present, absent} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(present, ".m"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	wire := "3\t.m\tshared\t" + present + "\n1\t.m\t\t" + absent
	req, err := BuildBashRequest(&hookio.HookInput{ToolName: "Bash", ToolInput: []byte(`{"command":"true"}`), CWD: dir},
		RequestConfig{SweptRoots: wire, EnvSnapshot: map[string]string{}})
	if err != nil {
		t.Fatal(err)
	}
	if len(req.SweptRoots) != 1 || req.SweptRoots[0].Path != present || req.SweptRoots[0].Depth != 3 {
		t.Fatalf("SweptRoots = %+v, want only the root with a marker", req.SweptRoots)
	}

	// Falls back to the snapshot variable; none set means none.
	req, _ = BuildBashRequest(&hookio.HookInput{ToolName: "Bash", ToolInput: []byte(`{"command":"true"}`), CWD: dir},
		RequestConfig{EnvSnapshot: map[string]string{"CETA_SWEPT_ROOTS": wire}})
	if len(req.SweptRoots) != 1 {
		t.Fatalf("snapshot fallback SweptRoots = %+v", req.SweptRoots)
	}
	req, _ = BuildBashRequest(&hookio.HookInput{ToolName: "Bash", ToolInput: []byte(`{"command":"true"}`), CWD: dir},
		RequestConfig{EnvSnapshot: map[string]string{}})
	if len(req.SweptRoots) != 0 {
		t.Fatalf("SweptRoots = %+v, want none", req.SweptRoots)
	}
}
