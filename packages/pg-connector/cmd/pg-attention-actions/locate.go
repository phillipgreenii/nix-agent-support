//go:build !pgaatest

package main

import "os"

// registryPath returns the registry beside this binary's own real path. It
// reads no environment variable and takes no flag.
func registryPath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return locateFrom(exe, storeRoot)
}
