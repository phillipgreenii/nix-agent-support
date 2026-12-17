package safecmds

import (
	"path/filepath"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/patheval"
)

// hostActivityIssue returns why args are not the read-only classifier
// `host-activity classify --config <file> [--pid <n>]`, or "". classify only reads
// the process table and the config file; `serve` (the daemon) and every other verb
// are not part of the approval. The rule matches on the executable's basename, so
// both the bare name and the daemon's /nix/store/<hash>-host-activity-*/bin path
// qualify; the config operand must be a statically known, readable path.
func hostActivityIssue(args []string, pe *patheval.PathEvaluator, cwd string) string {
	if len(args) == 0 || args[0] != "classify" {
		return "host-activity: only `classify --config <file> [--pid <n>]` (a read) is approved"
	}
	if argsHaveDynamicExpansion(args) {
		return "host-activity classify has a dynamically expanded argument, so its operands are not statically known"
	}
	pidOK := func(v string) bool {
		if v == "" {
			return false
		}
		for _, c := range v {
			if c < '0' || c > '9' {
				return false
			}
		}
		return true
	}
	var config string
	pidSeen := false
	for i := 1; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--config" && i+1 < len(args) && config == "":
			i++
			config = args[i]
		case strings.HasPrefix(a, "--config=") && config == "":
			config = strings.TrimPrefix(a, "--config=")
		case a == "--pid" && i+1 < len(args) && !pidSeen && pidOK(args[i+1]):
			i++
			pidSeen = true
		case strings.HasPrefix(a, "--pid=") && !pidSeen && pidOK(strings.TrimPrefix(a, "--pid=")):
			pidSeen = true
		default:
			return "host-activity classify operand " + a + " is not approved (only --config <file> and --pid <n>)"
		}
	}
	if config == "" {
		return "host-activity classify has no --config file"
	}
	p := config
	if !filepath.IsAbs(p) {
		p = filepath.Join(cwd, p)
	}
	if !pe.Evaluate(p).CanRead() {
		return "host-activity classify config " + config + " is not a readable path"
	}
	return ""
}
