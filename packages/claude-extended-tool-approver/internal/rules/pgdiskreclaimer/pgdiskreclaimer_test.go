package pgdiskreclaimer

import (
	"encoding/json"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

func TestSurface(t *testing.T) {
	cases := []struct {
		cmd  string
		want bool
	}{
		// approved: read-only forms
		{"pg-disk-reclaimer reclaim --aggressiveness 1 claude-code-tmp", true},
		{"pg-disk-reclaimer reclaim --aggressiveness 2 a-id b.id", true},
		{"pg-disk-reclaimer reclaim claude-code-tmp --aggressiveness 1", true},
		{"pg-disk-reclaimer reclaim -v --aggressiveness 4 stray-nix-gcroots", true},
		{"pg-disk-reclaimer list", true},
		{"pg-disk-reclaimer list --aggressiveness 2", true},
		{"pg-disk-reclaimer list --verbose", true},
		{"pg-disk-reclaimer --help", true},
		{"pg-disk-reclaimer -h", true},
		{"pg-disk-reclaimer reclaim --help", true},
		{"pg-disk-reclaimer list --help", true},

		// --apply in first, middle and last argument position: not approved
		{"pg-disk-reclaimer reclaim --apply --aggressiveness 1 claude-code-tmp", false},
		{"pg-disk-reclaimer reclaim --aggressiveness 1 --apply claude-code-tmp", false},
		{"pg-disk-reclaimer reclaim --aggressiveness 1 claude-code-tmp --apply", false},
		{"pg-disk-reclaimer reclaim --aggressiveness 1 claude-code-tmp --apply --yes", false},
		{"pg-disk-reclaimer reclaim --aggressiveness 1 --apply", false},
		{"pg-disk-reclaimer reclaim --aggressiveness --apply claude-code-tmp", false},
		{"pg-disk-reclaimer reclaim --aggressiveness 1 claude-code-tmp --apply=1", false},
		{"pg-disk-reclaimer reclaim --aggressiveness 1 -- --apply", false},
		{"pg-disk-reclaimer reclaim --aggressiveness 1 claude-code-tmp --help --apply", false},
		{"pg-disk-reclaimer list --apply", false},

		// bare reclaim (no item ids): decision is not approved
		{"pg-disk-reclaimer reclaim --aggressiveness 1", false},
		{"pg-disk-reclaimer reclaim --aggressiveness 5 --verbose", false},
		{"pg-disk-reclaimer reclaim", false},

		// go-cache helpers without --dry-run and auto: not approved
		{"pg-disk-reclaimer go-cache-trim --cache /tmp/c --older-than-days 3", false},
		{"pg-disk-reclaimer go-cache-wipe --cache /tmp/c", false},
		{"pg-disk-reclaimer go-cache-trim --dry-run --cache /tmp/c --older-than-days 3", false},
		{"pg-disk-reclaimer go-cache-wipe --cache /tmp/c --dry-run", false},
		{"pg-disk-reclaimer auto", false},
		{"pg-disk-reclaimer auto --apply", false},
		{"pg-disk-reclaimer auto --max-level 1", false},

		// other shapes
		{"pg-disk-reclaimer", false},
		{"pg-disk-reclaimer validate /tmp/r.json", false},
		{"pg-disk-reclaimer --help list", false},
		{"pg-disk-reclaimer list extra", false},
		{"pg-disk-reclaimer list --aggressiveness", false},
		{"pg-disk-reclaimer list --aggressiveness x", false},
		{"pg-disk-reclaimer list --aggressiveness=2", false},
		{"pg-disk-reclaimer reclaim --aggressiveness 1 -x", false},
		{"pg-disk-reclaimer reclaim --aggressiveness 1 'a b'", false},
		{"pg-disk-reclaimer reclaim --aggressiveness 1 $(id)", false},
		{"pg-disk-reclaimer reclaim --aggressiveness 1 claude-code-tmp > out", false},
		{"PGDR_SIZE_TIMEOUT_SECONDS=300 pg-disk-reclaimer reclaim --aggressiveness 1 claude-code-tmp", false},
		{"/usr/bin/pg-disk-reclaimer list", false},
	}
	for _, c := range cases {
		ti, _ := json.Marshal(map[string]string{"command": c.cmd})
		res, err := New().Evaluate(&hookio.HookInput{ToolName: "Bash", ToolInput: ti})
		got := err == nil && res.Decision == hookio.Approve
		if got != c.want {
			t.Errorf("%q approve = %v, want %v", c.cmd, got, c.want)
		}
	}
}
