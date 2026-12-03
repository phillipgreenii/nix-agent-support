package drain

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// briefHome installs a drain agent definition for role under a fresh HOME.
func briefHome(t *testing.T, role, body string) string {
	t.Helper()
	home := t.TempDir()
	dir := filepath.Join(home, agentDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "drain-"+role+".md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return home
}

func okAgent() string {
	return "---\nname: x\n---\n\n## Standing constraints\n\nStanding constraints version: " + BriefVersion + "\n\ntext\n"
}

func TestBrief_implementerGolden(t *testing.T) {
	home := briefHome(t, "implementer", okAgent())
	res, err := Brief(BriefParams{
		Role: RoleImplementer, Bead: "example-1", Repo: "/abs/repo", Worktree: "/abs/repo/.worktrees/example-1",
		Branch: "drain/example-1", Docs: []string{"/abs/doc.md"}, Precommit: "stale", Leased: true, TriagerAnswer: true, Home: home,
	})
	if err != nil || res.Skew {
		t.Fatalf("err = %v skew = %v", err, res.Skew)
	}
	for _, want := range []string{
		"Implement bead example-1. Run `bd show example-1` yourself",
		"Repo root: /abs/repo\n",
		"Worktree: /abs/repo/.worktrees/example-1\n",
		"Branch: drain/example-1\n",
		"leased and owned by pg-gwm",
		"Hook state: stale.",
		"TRIAGER-ANSWER: comment on the bead is binding.",
		"Read: /abs/doc.md\n",
		"pn-workspace-rules skill's single-repo worktree section",
		"nix build --no-link .#checks.<system>.<name>",
		"--override-input <alias> git+file://",
	} {
		if !strings.Contains(res.Brief, want) {
			t.Errorf("brief lacks %q:\n%s", want, res.Brief)
		}
	}
	if res.AgentFile != filepath.Join(home, agentDir, "drain-implementer.md") {
		t.Errorf("agent file = %q", res.AgentFile)
	}
	sentences := 0
	for _, l := range strings.Split(res.Brief, "\n") {
		if strings.HasPrefix(l, "Standing constraints version "+BriefVersion+": if your agent definition lacks the line") {
			sentences++
			for _, a := range []string{`"Standing constraints version: ` + BriefVersion + `"`, "Read " + res.AgentFile + " first and follow its Standing constraints and Report block", "if that Read fails, report stuck and change nothing."} {
				if !strings.Contains(l, a) {
					t.Errorf("fixed sentence lacks %q", a)
				}
			}
		}
	}
	if sentences != 1 {
		t.Errorf("want exactly one fixed-sentence line, got %d", sentences)
	}
}

func TestBrief_noHookTextForBundleAndNA(t *testing.T) {
	home := briefHome(t, "implementer", okAgent())
	for _, pc := range []string{"bundle", "n/a", ""} {
		res, err := Brief(BriefParams{Role: RoleImplementer, Bead: "example-1", Repo: "/r", Worktree: "/w", Precommit: pc, Home: home})
		if err != nil || strings.Contains(res.Brief, "Hook state") {
			t.Errorf("precommit=%q: err = %v brief = %s", pc, err, res.Brief)
		}
	}
}

func TestBrief_landerGoldenAndSet(t *testing.T) {
	home := briefHome(t, "lander", okAgent())
	res, err := Brief(BriefParams{
		Role: RoleLander, Bead: "example-1", Repo: "/abs/repo", Worktree: "/abs/ws/.workforests/b", Set: true,
		Branch: "b", ReleasePolicy: "park", PushAuthority: "draft-pr", Home: home,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Land bead example-1.", "Workforest set root: /abs/ws/.workforests/b (coordinated set)", "Release policy: park", "Push authority: draft-pr"} {
		if !strings.Contains(res.Brief, want) {
			t.Errorf("brief lacks %q:\n%s", want, res.Brief)
		}
	}
	res, _ = Brief(BriefParams{Role: RoleLander, Bead: "example-1", Repo: "/r", Worktree: "/w", PushAuthority: "none", Home: home})
	if strings.Contains(res.Brief, "Push authority") || !strings.Contains(res.Brief, "(single repo)") {
		t.Errorf("single repo / none authority:\n%s", res.Brief)
	}
}

func TestBrief_noteFileIsTheOnlyFreeText(t *testing.T) {
	home := briefHome(t, "implementer", okAgent())
	note := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(note, []byte("Read-only GET of https://example.test/spec is pre-granted.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Brief(BriefParams{Role: RoleImplementer, Bead: "example-1", Repo: "/r", Worktree: "/w", NoteFile: note, Home: home})
	if err != nil || !strings.Contains(res.Brief, "Notes:\nRead-only GET of https://example.test/spec is pre-granted.\n") {
		t.Fatalf("err = %v brief = %s", err, res.Brief)
	}
	if _, err := Brief(BriefParams{Role: RoleImplementer, Bead: "example-1", Repo: "/r", Worktree: "/w", NoteFile: "/nope", Home: home}); !errors.Is(err, ErrBriefNote) {
		t.Errorf("err = %v", err)
	}
}

func TestBrief_skewStillEmitsAndAbsentFails(t *testing.T) {
	home := briefHome(t, "implementer", "Standing constraints version: drain-sc-v0\n")
	res, err := Brief(BriefParams{Role: RoleImplementer, Bead: "example-1", Repo: "/r", Worktree: "/w", Home: home})
	if err != nil || !res.Skew || !strings.Contains(res.Brief, "Standing constraints version "+BriefVersion) {
		t.Errorf("skew: err = %v res = %+v", err, res)
	}
	if _, err := Brief(BriefParams{Role: RoleLander, Bead: "example-1", Repo: "/r", Worktree: "/w", Home: home}); !errors.Is(err, ErrAgentFileAbsent) {
		t.Errorf("absent lander file: err = %v", err)
	}
}

func TestBrief_deterministic(t *testing.T) {
	home := briefHome(t, "implementer", okAgent())
	p := BriefParams{Role: RoleImplementer, Bead: "example-1", Repo: "/r", Worktree: "/w", Docs: []string{"/a", "/b"}, Home: home}
	a, _ := Brief(p)
	b, _ := Brief(p)
	if a != b {
		t.Error("brief must be deterministic")
	}
}
