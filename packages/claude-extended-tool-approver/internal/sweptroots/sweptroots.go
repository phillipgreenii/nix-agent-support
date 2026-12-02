// Package sweptroots is the one definition of "swept root", "swept unit" and
// "allowed link" shared by every consumer that must agree on where a Nix
// GC-root out-link may live (the nix-out-link live rule today; the effect
// engine and the stray-root backstop are expected to reuse it).
//
// A swept root is a directory a sweeper removes unit by unit: an entry
// {path, marker, depth, exempt}. The root counts only while <path>/<marker>
// exists. A swept unit of a root with depth d is a directory R/<c1>/.../<cd>
// whose first component is not exempt and no component of which starts with
// ".sweeping.". An allowed link is a link whose parent directory, after symlink
// resolution, lies under the real path of R with the link at least d+1
// components below R: the link is then strictly inside a unit.
//
// The wire form is the CETA_SWEPT_ROOTS variable: one line per root,
// <depth>\t<marker>\t<exempt,comma>\t<path>, newline-joined. An empty exempt
// field means no exempt entries.
package sweptroots

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/patheval"
)

// EnvName is the variable the home-manager wrapper renders the roots into.
const EnvName = "CETA_SWEPT_ROOTS"

const sweepingPrefix = ".sweeping."

// Root is one swept root.
type Root struct {
	Path   string
	Marker string
	Depth  int
	Exempt []string
}

// Parse reads the wire form and returns the roots that are active: well formed
// and whose marker file exists (exists reports it). Malformed lines are skipped.
func Parse(raw string, exists func(path string) bool) []Root {
	var out []Root
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		f := strings.SplitN(line, "\t", 4)
		if len(f) != 4 || f[1] == "" || f[3] == "" {
			continue
		}
		depth, err := strconv.Atoi(f[0])
		if err != nil || depth < 1 {
			continue
		}
		var exempt []string
		for _, e := range strings.Split(f[2], ",") {
			if e = strings.TrimSpace(e); e != "" {
				exempt = append(exempt, e)
			}
		}
		r := Root{Path: f[3], Marker: f[1], Depth: depth, Exempt: exempt}
		if exists != nil && exists(filepath.Join(r.Path, r.Marker)) {
			out = append(out, r)
		}
	}
	return out
}

// Allowed reports whether link (an absolute path) is an allowed link of at
// least one of roots. The link's parent directory is resolved through symlinks
// (with the not-yet-existing fallback of patheval.ResolveRealPath); the link
// itself is never followed.
func Allowed(roots []Root, link string) bool {
	link = filepath.Clean(link)
	full := filepath.Join(patheval.ResolveRealPath(filepath.Dir(link)), filepath.Base(link))
	for _, r := range roots {
		if r.allows(full) {
			return true
		}
	}
	return false
}

func (r Root) allows(full string) bool {
	rel, err := filepath.Rel(patheval.ResolveRealPath(r.Path), full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	comps := strings.Split(filepath.ToSlash(rel), "/")
	if len(comps) < r.Depth+1 {
		return false
	}
	for _, e := range r.Exempt {
		if comps[0] == e {
			return false
		}
	}
	for _, c := range comps {
		if strings.HasPrefix(c, sweepingPrefix) {
			return false
		}
	}
	return true
}
