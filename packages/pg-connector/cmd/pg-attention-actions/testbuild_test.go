//go:build pgaatest

package main

import "testing"

func TestTestBuildTakesPathDirectly(t *testing.T) {
	reg := writeReg(t, registry)
	t.Setenv("PG_ATTENTION_ACTIONS_TEST_REGISTRY", reg)
	p, err := registryPath()
	if err != nil || p != reg {
		t.Fatalf("%s %v", p, err)
	}
}
