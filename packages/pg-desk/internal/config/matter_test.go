package config

import (
	"strings"
	"testing"
)

// TestReachCapConfig pins matter.reach_cap: a missing key reads as 20, a
// positive value is kept, and zero, a negative and a non-integer value fail
// the load with an error naming the key. INV-MATTER-30.
func TestReachCapConfig(t *testing.T) {
	cfg, err := LoadFile(writeYAML(t, t.TempDir(), changeFlowBase))
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if DefaultMatterReachCap != 20 {
		t.Errorf("DefaultMatterReachCap = %d, want 20", DefaultMatterReachCap)
	}
	if got := cfg.MatterReachCap(); got != 20 {
		t.Errorf("MatterReachCap() = %d, want the default 20", got)
	}
	var nilCfg *Config
	if got := nilCfg.MatterReachCap(); got != 20 {
		t.Errorf("nil config MatterReachCap() = %d, want 20", got)
	}

	cfg, err = LoadFile(writeYAML(t, t.TempDir(), changeFlowBase+"matter:\n  reach_cap: 7\n"))
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if got := cfg.MatterReachCap(); got != 7 {
		t.Errorf("MatterReachCap() = %d, want the configured 7", got)
	}

	for name, block := range map[string]string{
		"zero":        "matter:\n  reach_cap: 0\n",
		"negative":    "matter:\n  reach_cap: -1\n",
		"non-integer": "matter:\n  reach_cap: lots\n",
		"fraction":    "matter:\n  reach_cap: 2.5\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := LoadFile(writeYAML(t, t.TempDir(), changeFlowBase+block))
			if err == nil || !strings.Contains(err.Error(), "matter.reach_cap") {
				t.Fatalf("LoadFile: err = %v, want an error naming matter.reach_cap", err)
			}
		})
	}
	_, err = LoadFile(writeYAML(t, t.TempDir(), changeFlowBase+"matter:\n  reach_cap: 0\n"))
	if err == nil || !strings.Contains(err.Error(), "matter.reach_cap 0 must be positive") {
		t.Errorf("LoadFile zero: err = %v, want %q", err, "matter.reach_cap 0 must be positive")
	}
}
