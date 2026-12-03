package drain

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// BriefVersion is the standing-constraints version token the drain agent
// definitions carry ("Standing constraints version: <token>") and the fixed
// sentence of every brief names. tests/pb-drain-brief-diet.bats compares it
// with the agent files and the two reference documents.
const BriefVersion = "drain-sc-v2"

// ErrAgentFileAbsent: the installed agent definition does not exist (CLI exit 4).
var ErrAgentFileAbsent = errors.New("agent definition not installed")

// Roles of a brief.
const (
	RoleImplementer = "implementer"
	RoleLander      = "lander"
)

// agentDir is where the marketplace installs the pb agent definitions, below $HOME.
const agentDir = ".local/share/pgii-marketplaces/phillipgreenii-nix-agent-support-marketplace-local/pb/agents"

// BriefParams configures Brief.
type BriefParams struct {
	Role          string // implementer | lander
	Bead          string
	Repo          string
	Worktree      string
	Branch        string
	Docs          []string
	Precommit     string // bundle | stale | missing | broken | n/a | ""
	Leased        bool
	Set           bool
	NoteFile      string
	TriagerAnswer bool
	ReleasePolicy string // release | park
	PushAuthority string // none | branch | draft-pr
	Home          string // $HOME ("" reads the environment)
}

// BriefResult is the outcome of Brief.
type BriefResult struct {
	Brief     string `json:"brief"`
	AgentFile string `json:"agent_file"`
	Version   string `json:"version"`
	Skew      bool   `json:"skew"`
}

// fixedSentence is the one physical line that heals version skew across an
// apply: the agent definition of the dispatched subagent may predate the
// brief, so the brief names the file to read.
func fixedSentence(agentFile string) string {
	return fmt.Sprintf(`Standing constraints version %[1]s: if your agent definition lacks the line "Standing constraints version: %[1]s", Read %[2]s first and follow its Standing constraints and Report block; if that Read fails, report stuck and change nothing.`,
		BriefVersion, agentFile)
}

// ErrBriefNote: the --note-file could not be read.
var ErrBriefNote = errors.New("cannot read --note-file")

// Brief renders the pointer brief of one drain dispatch. It is read-only and
// deterministic: the agent file path is built with $HOME expanded here; an
// absent file is ErrAgentFileAbsent; a file lacking the version line is skew,
// reported in the result while the brief (with its healing sentence) is still
// produced.
func Brief(p BriefParams) (BriefResult, error) {
	home := p.Home
	if home == "" {
		home = os.Getenv("HOME")
	}
	res := BriefResult{Version: BriefVersion}
	res.AgentFile = filepath.Join(home, agentDir, "drain-"+p.Role+".md")
	data, err := os.ReadFile(res.AgentFile)
	if err != nil {
		return res, fmt.Errorf("%w: %s", ErrAgentFileAbsent, res.AgentFile)
	}
	res.Skew = !strings.Contains("\n"+string(data), "\nStanding constraints version: "+BriefVersion+"\n")

	var note string
	if p.NoteFile != "" {
		nb, err := os.ReadFile(p.NoteFile)
		if err != nil {
			return res, fmt.Errorf("%w: %v", ErrBriefNote, err)
		}
		note = strings.TrimSpace(string(nb))
	}

	var b strings.Builder
	line := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	where := "Worktree"
	if p.Set {
		where = "Workforest set root"
	}
	switch p.Role {
	case RoleImplementer:
		line("Implement bead %s. Run `bd show %s` yourself for the full description, acceptance criteria and comments (its text output prints them).", p.Bead, p.Bead)
		line("Repo root: %s", p.Repo)
		line("%s: %s", where, p.Worktree)
		if p.Branch != "" {
			line("Branch: %s", p.Branch)
		}
		if p.Leased {
			line("The worktree is leased and owned by pg-gwm: no `git worktree remove` or `unlock`, no `rm -rf`, no pg-gwm lease verbs; the orchestrator renews and releases the lease.")
		}
		switch p.Precommit {
		case "stale", "missing", "broken":
			line("Hook state: %s. The commit gate is NOT in force: do not report the hooks as passed.", p.Precommit)
		}
		if p.TriagerAnswer {
			line("A TRIAGER-ANSWER: comment on the bead is binding.")
		}
		for _, d := range p.Docs {
			line("Read: %s", d)
		}
		line("To build ONE check from a single-repo worktree, read the pn-workspace-rules skill's single-repo worktree section (invoke `pn-workspace-rules:pn-workspace-rules`), and run from inside the worktree: `nix build --no-link .#checks.<system>.<name>`. When the committed lock is stale for a workspace sibling, add one hand-built `--override-input <alias> git+file://<absolute path of that sibling's canonical clone>` flag per sibling (the pn workspace injects the same flags); never edit flake.nix inputs.")
	case RoleLander:
		line("Land bead %s.", p.Bead)
		line("Repo root: %s", p.Repo)
		if p.Set {
			line("Workforest set root: %s (coordinated set)", p.Worktree)
		} else {
			line("Worktree: %s (single repo)", p.Worktree)
		}
		if p.Branch != "" {
			line("Branch: %s", p.Branch)
		}
		if p.ReleasePolicy != "" {
			line("Release policy: %s", p.ReleasePolicy)
		}
		if p.PushAuthority != "" && p.PushAuthority != "none" {
			line("Push authority: %s", p.PushAuthority)
		}
	}
	if note != "" {
		line("Notes:")
		line("%s", note)
	}
	line("%s", fixedSentence(res.AgentFile))
	res.Brief = b.String()
	return res, nil
}
