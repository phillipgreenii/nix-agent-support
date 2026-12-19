//go:build pgaatest

package main

import (
	"errors"
	"os"
)

// registryPath, in a test build only (go test -tags pgaatest), takes the
// registry path directly from PG_ATTENTION_ACTIONS_TEST_REGISTRY and skips the
// executable-location and store checks. The production build has no such path.
func registryPath() (string, error) {
	p := os.Getenv("PG_ATTENTION_ACTIONS_TEST_REGISTRY")
	if p == "" {
		return "", errors.New("PG_ATTENTION_ACTIONS_TEST_REGISTRY is not set")
	}
	return p, nil
}
