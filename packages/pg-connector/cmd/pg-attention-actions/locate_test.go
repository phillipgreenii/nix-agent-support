//go:build !pgaatest

package main

import "testing"

func TestProductionLookupRefusesTestBinary(t *testing.T) {
	// The test binary lives outside /nix/store, or has no registry beside it.
	if p, err := registryPath(); err == nil {
		t.Errorf("production lookup accepted %s", p)
	}
}
