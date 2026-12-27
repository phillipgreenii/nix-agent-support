package effectpolicy

import (
	"fmt"
	"path/filepath"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/effectgraph"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// GraphFinding is a graph-level policy's verdict on one Command node.
type GraphFinding struct {
	NodeID  string
	Verdict FindingVerdict
	Reason  string
	// Note is an optional structured fact (see evalcontract.Note) that flows to
	// evalcontract.Response.Notes. The policy only states it: it writes no file.
	Note *evalcontract.Note
}

// GraphPolicy judges the WHOLE interpreted graph — relations between nodes,
// not one effect at a time — after the node-level policies have set every
// node's mark. Its findings fold into the named node's mark with the same
// precedence as node-level findings (Forbidden > Insufficient > Permitted);
// a Permitted graph finding never promotes a node.
type GraphPolicy interface {
	Name() string
	JudgeGraph(g *effectgraph.Graph, ctx PolicyContext) []GraphFinding
}

// DefaultGraphPolicies returns the spike's graph-level policy set.
func DefaultGraphPolicies() []GraphPolicy {
	return []GraphPolicy{NoContentFlowToUnvettedNetwork{}, BlockedCommandPolicy{}, PgGwmWorktree{}}
}

// NoContentFlowToUnvettedNetwork: for every node with an outbound net effect
// (a sink), walk the Flow edges upstream transitively and collect the path
// reads on the upstream nodes and on the sink itself (`-d @file`, `-T
// file`). A secret read anywhere on that path is Forbidden on the sink
// ("secret content flows to network"); otherwise an insufficient upstream
// node is Unknown; otherwise an unvetted sink host is Unknown ("content
// flows to unvetted host"); otherwise a vetted sink host is Unknown ("upload
// of local content to a vetted host requires consent") UNLESS every outbound
// net effect on the sink is an ssh or scp connection (Effect.NetProducer,
// slice 3ao, tc-8og1 item 4a; tc-hjtb Q2 — moved in lockstep with
// NetworkAccess's identical Q1 loosening), in which case this policy
// contributes no finding at all and the sink's Decision is governed by the
// ordinary node-level policies alone.
//
// A REMOTE-scope path read (Effect.Remote != "", slice 3aa, tc-lc8f item 4g;
// tc-vn5z item 4 — e.g. an `ssh host 'cat ~/.ssh/id_rsa'` child, whose own
// "child stdout->stdout" flow edge makes the remote leaf an upstream node of
// ssh's own outbound connection sink) is treated like a Dynamic one here,
// for the SAME reason effectpolicy.remotePathGuard exists at the node level:
// this process has no local basis to classify a path on a FOREIGN
// filesystem as secret or not, so calling secretRead on its raw text would
// silently reapply the operator's "abstain for [ssh] paths by default"
// ruling's opposite — a false-positive Forbidden from a path string that
// merely LOOKS like a local secret path. consumesContent still becomes
// true (the remote read is genuine content, just not one this policy can
// itself classify), so the ordinary vetted-host ladder below still applies
// and the sink still lands on Unknown rather than silently approving. This
// is a SECOND site needing the ruling's treatment beyond the four
// node-level policies remotePathGuard wraps (found empirically while
// building slice 3aa's goldens: ssh_cat_ssh_key rejected here before this
// fix, contradicting the ruling) — the two are not unified into one guard
// because this policy walks a different effect SET (every node's, not one
// effect argument at a time) and returns a GraphFinding, not a Finding, so
// remotePathGuard's Policy-shaped wrapper does not fit it structurally. A sink with no
// upstream flow, no path read and no stdin consumption carries only literal
// content and gets no finding. The policy has no command knowledge: it reads
// effects and edges only.
type NoContentFlowToUnvettedNetwork struct{}

// Name implements GraphPolicy.
func (NoContentFlowToUnvettedNetwork) Name() string { return "no-content-flow-to-unvetted-network" }

// JudgeGraph implements GraphPolicy.
func (p NoContentFlowToUnvettedNetwork) JudgeGraph(g *effectgraph.Graph, ctx PolicyContext) []GraphFinding {
	var out []GraphFinding
	for i := range g.Nodes {
		sink := &g.Nodes[i]
		if sink.Kind != effectgraph.NodeCommand {
			continue
		}
		hosts := outboundHosts(sink.Effects)
		if len(hosts) == 0 {
			continue
		}
		upstream := g.UpstreamVia(sink.ID, effectgraph.EdgeFlow)
		if f, ok := p.judgeSink(g, sink, hosts, upstream, ctx); ok {
			out = append(out, f)
		}
	}
	return out
}

// judgeSink applies the policy's ladder to one sink.
func (NoContentFlowToUnvettedNetwork) judgeSink(g *effectgraph.Graph, sink *effectgraph.Node, hosts []cmddesc.Effect, upstream []string, ctx PolicyContext) (GraphFinding, bool) {
	sources := []*effectgraph.Node{sink}
	for _, id := range upstream {
		if n := g.Node(id); n != nil {
			sources = append(sources, n)
		}
	}
	consumesContent := len(upstream) > 0
	var insufficient *effectgraph.Node
	for _, n := range sources {
		for _, e := range n.Effects {
			switch {
			case e.Kind == cmddesc.EffectPath && e.Access == cmddesc.AccessRead:
				consumesContent = true
				if e.Dynamic || e.Remote != "" {
					continue
				}
				if reason, secret := secretRead(e.Path, ctx); secret {
					return GraphFinding{NodeID: sink.ID, Verdict: Forbidden, Reason: fmt.Sprintf("secret content flows to network: %s on node %s (%s)", e, n.ID, reason)}, true
				}
			case e.Kind == cmddesc.EffectStdio && e.Stream == cmddesc.StreamStdin && n == sink:
				consumesContent = true
			}
		}
		if n != sink && insufficient == nil && n.Mark == effectgraph.MarkInsufficient {
			insufficient = n
		}
	}
	if !consumesContent {
		return GraphFinding{}, false
	}
	if insufficient != nil {
		return GraphFinding{NodeID: sink.ID, Verdict: Unknown, Reason: fmt.Sprintf("upstream node %s (%s) is insufficient", insufficient.ID, insufficient.Label)}, true
	}
	allVettedConnections := true
	for _, h := range hosts {
		if h.Dynamic || !ctx.NetHostVetted(h) {
			return GraphFinding{NodeID: sink.ID, Verdict: Unknown, Reason: "content flows to unvetted host " + h.Host}, true
		}
		if !isVettedConnectionProducer(h.NetProducer) {
			allVettedConnections = false
		}
	}
	if allVettedConnections {
		// slice 3ao, tc-8og1 item 4a; tc-hjtb Q2 (verbatim: "Yes, move in
		// lockstep with Q1's scope"): every outbound net effect on this
		// sink is an ssh/scp connection to a vetted host, so this policy's
		// OWN "requires consent" branch — the SAME lockstep NetworkAccess's
		// Judge moved for the identical scope — no longer applies; there is
		// no finding here, and the sink's Decision is governed entirely by
		// whatever the ordinary node-level path/net policies found (a
		// Forbidden secret read above already returned earlier in this
		// function; a categorized-path or uncategorized-path finding on the
		// content actually flowing is untouched). A sink with even ONE
		// non-ssh/scp outbound effect (curl, or any future producer) still
		// falls through to the Unknown branch below, so a curl upload to a
		// vetted host keeps requiring consent exactly as before this slice.
		return GraphFinding{}, false
	}
	return GraphFinding{NodeID: sink.ID, Verdict: Unknown, Reason: "upload of local content to a vetted host requires consent"}, true
}

// outboundHosts returns the outbound net effects among effects.
func outboundHosts(effects []cmddesc.Effect) []cmddesc.Effect {
	var out []cmddesc.Effect
	for _, e := range effects {
		if e.Kind == cmddesc.EffectNet && e.Direction == cmddesc.NetOutbound {
			out = append(out, e)
		}
	}
	return out
}

// BlockedCommandPolicy implements the blockedCommands half of operator ruling
// D5 (Phillip, 2026-09-26): a command node whose executable basename is in
// PolicyContext.BlockedCommands is Forbidden, in ANY segment of a compound, so
// a blocked command behind an approved or unknown first segment is still
// caught. With no blocked commands configured it contributes nothing.
type BlockedCommandPolicy struct{}

// Name implements GraphPolicy.
func (BlockedCommandPolicy) Name() string { return "blocked-command" }

// JudgeGraph implements GraphPolicy.
func (BlockedCommandPolicy) JudgeGraph(g *effectgraph.Graph, ctx PolicyContext) []GraphFinding {
	if len(ctx.BlockedCommands) == 0 {
		return nil
	}
	var out []GraphFinding
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if n.Kind != effectgraph.NodeCommand || n.Leaf == nil {
			continue
		}
		base := filepath.Base(n.Leaf.Executable)
		if containsString(ctx.BlockedCommands, base) {
			out = append(out, GraphFinding{NodeID: n.ID, Verdict: Forbidden, Reason: base + " is in the user-level blocked commands list"})
		}
	}
	return out
}

// ApprovedCommand reports whether exe's basename is a user-level approved
// (trusted) identity. The identity is trusted but its effects are still
// judged (D5), so this never approves by itself.
func (c PolicyContext) ApprovedCommand(exe string) bool {
	return containsString(c.ApprovedCommands, filepath.Base(exe))
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
