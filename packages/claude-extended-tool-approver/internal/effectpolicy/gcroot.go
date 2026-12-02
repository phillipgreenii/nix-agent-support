package effectpolicy

import (
	"path/filepath"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/sweptroots"
)

// GcRootPlacement forbids a GC-root path effect (a Nix out-link such as the
// `result` link of `nix build`) outside a swept unit of the request's swept
// roots: a link nothing sweeps pins its closure forever (rule L-6). It is a rule
// about an effect, not a command. The swept-unit definition is
// internal/sweptroots', shared with the live nix-out-link rule.
//
// It does not apply when ctx.SweptRoots is empty, nor to an effect that is not a
// GC-root path. A link whose path is a runtime expansion is Unknown.
type GcRootPlacement struct{}

// Name implements Policy.
func (GcRootPlacement) Name() string { return "gc-root-placement" }

// Judge implements Policy.
func (GcRootPlacement) Judge(e cmddesc.Effect, ctx PolicyContext) (Finding, bool) {
	if e.Kind != cmddesc.EffectPath || !e.GCRoot || len(ctx.SweptRoots) == 0 {
		return Finding{}, false
	}
	if e.Dynamic {
		return Finding{Verdict: Unknown, Reason: "GC-root link path " + e.Path + " is a runtime expansion"}, true
	}
	abs := e.Path
	if ctx.PathEval != nil {
		abs = ctx.PathEval.CleanPath(e.Path)
	}
	if !filepath.IsAbs(abs) {
		if ctx.CWD == "" {
			return Finding{Verdict: Unknown, Reason: "GC-root link path " + e.Path + " has no known working directory"}, true
		}
		abs = filepath.Join(ctx.CWD, abs)
	}
	if sweptroots.Allowed(ctx.SweptRoots, abs) {
		return Finding{Verdict: Permitted, Reason: "GC-root link " + abs + " is inside a swept unit"}, true
	}
	return Finding{
		Verdict: Forbidden,
		Reason:  "GC-root link " + abs + " is outside a swept tmp-root unit; pass --no-link, or -o a path inside a swept unit",
	}, true
}
