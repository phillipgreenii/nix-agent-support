package main

import (
	"bytes"
	"testing"
)

func TestClaimsReclaimDormantCmd_rejectsBadInput(t *testing.T) {
	cases := map[string][]string{
		"no actor":       {},
		"blank actor":    {"--actor", " "},
		"relative dir":   {"--actor", "a", "--dir", "rel/x"},
		"zero thresh":    {"--actor", "a", "--threshold", "0"},
		"positional arg": {"--actor", "a", "extra"},
	}
	for name, args := range cases {
		cmd := newClaimsReclaimDormantCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(args)
		if err := cmd.Execute(); err == nil {
			t.Errorf("%s: expected rejection", name)
		}
	}
}

func TestClaimsIsRegistered(t *testing.T) {
	c, _, err := newRootCmd().Find([]string{"claims", "reclaim-dormant"})
	if err != nil || c.Name() != "reclaim-dormant" {
		t.Fatalf("not registered: %v", err)
	}
}
