package main

import (
	"fmt"
	"path/filepath"
	"strings"
)

// storeRoot is the nix store the registry must resolve inside.
const storeRoot = "/nix/store"

// registryRel is the registry's location relative to the executable's directory.
const registryRel = "../share/pg-attention-actions/actions.json"

// locateFrom finds the registry beside exe: the real path of exe (symlinks
// resolved), then registryRel from its directory, which must itself resolve
// inside store. A binary copied out of the store, or a base binary with no
// registry beside it, yields an error.
func locateFrom(exe, store string) (string, error) {
	real, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return "", fmt.Errorf("resolve executable: %w", err)
	}
	cand := filepath.Join(filepath.Dir(real), registryRel)
	resolved, err := filepath.EvalSymlinks(cand)
	if err != nil {
		return "", fmt.Errorf("no registry beside the binary: %w", err)
	}
	root, err := filepath.EvalSymlinks(store)
	if err != nil {
		root = store
	}
	if !strings.HasPrefix(resolved, root+string(filepath.Separator)) {
		return "", fmt.Errorf("registry %s is not inside %s", resolved, root)
	}
	return resolved, nil
}
