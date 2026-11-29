package cmddesc

import "testing"

// TestGhSearchRepoFlagMatchesGhHelp pins, from the `gh search <leaf> --help` of gh 2.105.0, which
// search leaves take -R/--repo: code, issues, prs and commits list it; repos does not and gh
// rejects it there as an unknown flag, so the spec MUST NOT model it.
func TestGhSearchRepoFlagMatchesGhHelp(t *testing.T) {
	want := map[string]bool{"code": true, "issues": true, "prs": true, "commits": true, "repos": false}
	for leaf, has := range want {
		s, ok := ghSearchSchema.Subcommands[leaf]
		if !ok {
			t.Fatalf("gh search %s: not modeled", leaf)
		}
		for _, f := range []string{"-R", "--repo"} {
			if _, got := s.Flags[f]; got != has {
				t.Errorf("gh search %s: flag %s present=%v, gh --help says %v", leaf, f, got, has)
			}
		}
	}
}
