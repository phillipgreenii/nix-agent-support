package changes

import (
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
)

// The poll reads and writes a listed pull request under the repository its id
// names, and every other entity under the primary repository.
func TestEngineRepoFor(t *testing.T) {
	e := &Engine{Cfg: &config.Config{Repos: []config.RepoConfig{
		{Remote: "Example-Org/work-repo"},
		{Remote: "example-user/pending-review-scratch"},
	}}}
	if got := e.repoFor("pr", "example-user/pending-review-scratch#3"); got != "example-user/pending-review-scratch" {
		t.Errorf("second repo pr: %q", got)
	}
	if got := e.repoFor("pr", "Example-Org/work-repo#3"); got != "Example-Org/work-repo" {
		t.Errorf("primary repo pr: %q", got)
	}
	if got := e.repoFor("issue", "example-user/pending-review-scratch#3"); got != "Example-Org/work-repo" || e.repo() != got {
		t.Errorf("issue: %q", got)
	}
	if (&Engine{}).repoFor("pr", "a/b#1") != "" {
		t.Error("no config: no repo")
	}
}
