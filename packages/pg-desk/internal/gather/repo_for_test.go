package gather

import (
	"reflect"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
)

func TestGathererRepoForAndBeadsDir(t *testing.T) {
	g := &Gatherer{cfg: &config.Config{Repos: []config.RepoConfig{
		{Remote: "Example-Org/work-repo", BeadsDir: "/b/zr"},
		{Remote: "example-user/pending-review-scratch"},
	}}}
	if got := g.repoFor("pr", "example-user/pending-review-scratch#2"); got != "example-user/pending-review-scratch" {
		t.Errorf("repoFor second = %q", got)
	}
	if g.repo() != "Example-Org/work-repo" {
		t.Errorf("repo = %q", g.repo())
	}
	want := []string{"PG_CONNECTOR_ISSUE_BEADS_DIR=/b/zr"}
	if got := g.issueBeadsDirEnv(); !reflect.DeepEqual(got, want) {
		t.Errorf("primary env = %v", got)
	}
	if got := g.issueBeadsDirEnvFor("example-org/work-repo"); !reflect.DeepEqual(got, want) {
		t.Errorf("primary env by name = %v", got)
	}
	if got := g.issueBeadsDirEnvFor("example-user/pending-review-scratch"); got != nil {
		t.Errorf("second repo sets no beads_dir, got %v", got)
	}
}
