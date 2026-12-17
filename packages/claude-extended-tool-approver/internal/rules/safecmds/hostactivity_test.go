package safecmds

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

// TestSafecmds_HostActivityClassify pins the read-only host-activity classifier:
// `classify --config <file> [--pid <n>]` is approved by bare name and by store
// path; serve, other verbs and malformed operands are not.
func TestSafecmds_HostActivityClassify(t *testing.T) {
	const store = "/nix/store/kxr7z4lnhvzppprsqy4hl0932hj1lrs8-host-activity-0.0.0-03a8817e/bin/host-activity"
	const cfg = "/nix/store/24x92v49m4v33q5gx4i8w1yzxynhyh51-host-activity-store/config.json"
	tests := []struct {
		cmd  string
		want hookio.Decision
	}{
		{"host-activity classify --config " + cfg, hookio.Approve},
		{"host-activity classify --config " + cfg + " --pid 123", hookio.Approve},
		{"host-activity classify --pid 123 --config " + cfg, hookio.Approve},
		{"host-activity classify --config=" + cfg, hookio.Approve},
		{store + " classify --config " + cfg, hookio.Approve},
		{store + " classify --config " + cfg + " --pid 4567", hookio.Approve},
		{store + " serve --config " + cfg, hookio.NoOpinion},
		{"host-activity serve", hookio.NoOpinion},
		{"host-activity", hookio.NoOpinion},
		{"host-activity classify", hookio.NoOpinion},
		{"host-activity classify --config " + cfg + " --pid abc", hookio.NoOpinion},
		{"host-activity classify --config " + cfg + " --pid $PID", hookio.NoOpinion},
		{"host-activity classify --config " + cfg + " --output /tmp/x", hookio.NoOpinion},
		{"host-activity classify --config " + cfg + " extra", hookio.NoOpinion},
		{"host-activity install --config " + cfg, hookio.NoOpinion},
		{"host-activity write --config " + cfg, hookio.NoOpinion},
	}
	for _, tt := range tests {
		if got := decideHost(t, tt.cmd); got != tt.want {
			t.Errorf("%q: got %s, want %s", tt.cmd, got, tt.want)
		}
	}
}
