package effectpolicy

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/patheval"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/sweptroots"
)

func TestGcRootPlacement(t *testing.T) {
	root := t.TempDir()
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "claude-1", "proj", "sess"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx := PolicyContext{
		CWD:        filepath.Join(root, "claude-1", "proj", "sess"),
		PathEval:   patheval.NewWithCWD(root, filepath.Join(root, "claude-1", "proj", "sess")),
		SweptRoots: []sweptroots.Root{{Path: root, Marker: ".m", Depth: 3, Exempt: []string{"shared"}}},
	}
	link := func(p string, gc bool) cmddesc.Effect {
		return cmddesc.Effect{Kind: cmddesc.EffectPath, Path: p, Access: cmddesc.AccessCreate, GCRoot: gc}
	}
	p := GcRootPlacement{}

	cases := []struct {
		name string
		e    cmddesc.Effect
		ctx  PolicyContext
		want FindingVerdict
		ok   bool
	}{
		{"inside a unit", link(filepath.Join(root, "claude-1", "proj", "sess", "result"), true), ctx, Permitted, true},
		{"relative result from a unit cwd", link("result", true), ctx, Permitted, true},
		{"depth 1 link", link(filepath.Join(root, "gwm-result"), true), ctx, Forbidden, true},
		{"depth 3 link", link(filepath.Join(root, "claude-502", "p", "result"), true), ctx, Forbidden, true},
		{"exempt shared", link(filepath.Join(root, "shared", "a", "b", "r"), true), ctx, Forbidden, true},
		{"relative parent escape", link("../result", true), ctx, Forbidden, true},
		{"outside any root", link("/elsewhere/result", true), ctx, Forbidden, true},
		{"dynamic", cmddesc.Effect{Kind: cmddesc.EffectPath, Path: "$X/result", GCRoot: true, Dynamic: true}, ctx, Unknown, true},
		// Negative control: the same forbidden place, but a plain path-create.
		{"plain create outside", link(filepath.Join(root, "gwm-result"), false), ctx, 0, false},
	}
	for _, c := range cases {
		f, ok := p.Judge(c.e, c.ctx)
		if ok != c.ok || (ok && f.Verdict != c.want) {
			t.Errorf("%s: got (%v, %v), want (%v, %v)", c.name, f.Verdict, ok, c.want, c.ok)
		}
	}

	empty := ctx
	empty.SweptRoots = nil
	if _, ok := p.Judge(link("/elsewhere/result", true), empty); ok {
		t.Error("policy applied with empty SweptRoots")
	}
}

func TestGcRootPlacementIsDefault(t *testing.T) {
	for _, p := range DefaultPolicies() {
		if p.Name() == "gc-root-placement" {
			return
		}
	}
	t.Fatal("GcRootPlacement missing from DefaultPolicies")
}
