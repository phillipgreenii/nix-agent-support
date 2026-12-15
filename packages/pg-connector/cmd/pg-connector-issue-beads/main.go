// pg-connector-issue-beads is the issue capability's beads Tier-2 backend: a
// thin, standalone executable speaking only the scriptout wire protocol
// (pkg/scriptout.ServeLoop), with no independent human-facing CLI identity
// (actors.md's ACTOR-BACKEND). It implements pkg/provider/issue.Provider against
// this workspace's own bd tracker by shelling out to the `bd` CLI
// (internal), the first Tier-2 Issue backend built (interfaces.md's op catalog).
//
// This binary builds its own op-dispatch table (pkg/provider/issue's
// show/create/comment/transition entries) and hands it to the Tier-1 core's
// generic serve-loop entry point — it is the binary that actually calls
// ServeLoop, unlike either sibling packet (INV-WIRE-1). It does NOT add
// an auth_status entry: internal.Backend does not implement
// pkg/provider.AuthChecker (see backend.go's doc comment for why), so this
// table never gains a scriptout.OpAuthStatus key. capabilities.ops (see
// newDispatchTable's scriptout.AddCapabilities call) is computed straight
// from this table's own registered keys, so it automatically never claims
// scriptout.OpAuthStatus either, rather than this binary claiming an op it
// would actually answer with unknown_op.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	internal "github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-issue-beads/internal"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-issue-beads/internal/budget"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-issue-beads/internal/eventlog"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider/activity"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider/attention"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider/issue"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider/search"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// Version is stamped at build time (mkGoApp's default versionPath,
// mirroring pg-connector-pr-github's own the removed pg-connector-pr-github
// convention).
var Version = "dev"

func main() {
	os.Exit(run(os.Args[1:], os.Stderr))
}

// run builds this backend's Provider (a bd-CLI-backed Backend) and its
// op-dispatch table, then hands the table to the Tier-1 core's generic
// serve loop. args are the registry command's own arguments (the umbrella
// puts them before the stdin request); a bad argument is reported on stderr
// with exit code 2 before the serve loop ever starts, so stdout stays empty
// and the umbrella folds stderr into the unavailable reason.
func run(args []string, stderr io.Writer) int {
	runner, code := newRunner(args, stderr)
	if runner == nil {
		return code
	}
	backend := internal.New(runner)
	return scriptout.ServeLoop(instrument(newDispatchTable(backend), os.Getenv))
}

// EnvBudgetDir overrides the bd budget's state directory (slot files and the
// per-minute window). It is test-oriented: unset, the budget uses its default
// directory under the account's home, in a group directory (see budgetGroup).
const EnvBudgetDir = "PG_CONNECTOR_ISSUE_BEADS_BUDGET_DIR"

// newRunner builds the bd runner for args: --beads-dir DIR pins the tracker
// outright (internal.CLIRunner.Dir beats both env vars, so the precedence is
// flag > $PG_CONNECTOR_ISSUE_BEADS_DIR > $BEADS_DIR with no change to
// ResolveWorkspaceDir); without the flag the runner resolves from env exactly
// as before, and with no tracker at all it keeps refusing with
// internal.ErrWorkspaceNotConfigured. The runner carries the bd budget built
// from the budget flags (design 4.4). A nil runner means run should exit with
// the returned code (0 for -h, 2 for a bad argument).
func newRunner(args []string, stderr io.Writer) (*internal.CLIRunner, int) {
	opts, err := parseArgs(args, stderr)
	switch {
	case errors.Is(err, flag.ErrHelp):
		return nil, 0
	case err != nil:
		_, _ = fmt.Fprintln(stderr, strings.TrimPrefix(err.Error(), errUsage.Error()+": "))
		return nil, 2
	}
	runner := internal.NewCLIRunner()
	if opts.beadsDir != "" {
		runner = &internal.CLIRunner{Dir: opts.beadsDir}
	}
	// The group key hashes the same directory string the runner resolves, so
	// two instances serving one tracker share a budget by default.
	workspace, _ := runner.Workspace()
	bud, err := budget.New(budget.Config{
		MaxConcurrent: opts.maxConcurrent,
		MaxPerMinute:  opts.maxPerMinute,
		WaitBound:     opts.waitBound,
		WriteReserve:  opts.writeReserve,
		StateDir:      os.Getenv(EnvBudgetDir),
		Group:         budgetGroup(opts.budgetGroup, workspace),
	})
	if err != nil {
		// parseArgs already enforces what New checks; this is unreachable
		// unless the two drift apart.
		_, _ = fmt.Fprintf(stderr, "%s: %v\n", progName, err)
		return nil, 2
	}
	runner.Budget = bud
	return runner, 0
}

// budgetGroup is the directory name of the budget's group: a non-empty
// --budget-group is used verbatim, and an empty one is the first 12 hex
// characters of the SHA-256 of the resolved workspace directory string, so
// each tracker directory gets its own group. With no tracker resolved the
// group stays empty and the budget uses its default group.
func budgetGroup(flagValue, workspace string) string {
	if flagValue != "" {
		return flagValue
	}
	if workspace == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(workspace))
	return hex.EncodeToString(sum[:])[:12]
}

// instrument wraps table so every call writes a start row, heartbeats while
// it runs, and appends one event to this backend's own rotating event log
// (bead pg2-5dyz2; package eventlog explains the ownership contract). It
// lives apart from newDispatchTable so the wiring tests that drive
// newDispatchTable never write to the real state home. With the log disabled
// or unresolvable it returns table unchanged.
func instrument(table scriptout.DispatchTable, getenv func(string) string) scriptout.DispatchTable {
	return eventlog.InstrumentCaller(table, eventlog.SinkFromEnv(getenv), Version, eventlog.CallerFromEnv(getenv), time.Now)
}

// newDispatchTable builds the issue capability's table (show/create/
// comment/transition) via the sibling "generic issue entity/capability"
// packet's NewDispatchTable, then merges in the activity capability's
// table (list_activity), the search capability's table (search, a wrapped
// `bd search`) and the attention capability's table (list_attention, the
// label-driven to-do list; bead pg2-wyeq4), then adds this backend's own
// capabilities entry via scriptout.AddCapabilities — the concrete backing
// for that sibling packet's vocabulary.state check, which cites this
// backend's capabilities response but does not itself populate it
// (interfaces.md's vocabulary note). AddCapabilities computes
// capabilities.ops straight from this table's own registered op names, so
// this backend never hand-types a second, separately maintained ops list
// that could drift from what the table actually dispatches (bead
// pg2-fh2vh).
func newDispatchTable(backend *internal.Backend) scriptout.DispatchTable {
	table := issue.NewDispatchTable(backend)
	// activity (list_activity) built by pkg/provider/activity.NewDispatchTable:
	// this backend's own ListActivity, scoped to the operator through the
	// host-configured activity_actors list. Backend is not a
	// provider.AuthChecker, so the activity table adds no auth_status entry.
	for op, handler := range activity.NewDispatchTable(backend) {
		table[op] = handler
	}
	// search (search) built by pkg/provider/search.NewDispatchTable: this
	// backend's own Search over `bd search`, bead pg2-wyeq4.
	for op, handler := range search.NewDispatchTable(backend) {
		table[op] = handler
	}
	// attention (list_attention) built by pkg/provider/attention.NewDispatchTable:
	// the beads in this tracker carrying any host-configured attention_labels
	// label, bead pg2-wyeq4. This reverses D3 of pg2-m482k for the beads
	// backend only (ADR 0081, Amendment 2026-10-09). Neither capability adds an
	// auth_status entry: Backend is not a provider.AuthChecker.
	for op, handler := range attention.NewDispatchTable(backend) {
		table[op] = handler
	}
	table = scriptout.AddCapabilities(table, schema.IssueSchemaVersion, capabilitiesBase(backend, nil))
	// dependency_types is read live from bd (the list is bd's own, not a copy),
	// so the capabilities answer is built per call rather than once at start:
	// the static base above gives the ops list, and this wrapper adds the
	// vocabulary key. When bd cannot report the list the key is omitted, which
	// means "no dependency write", and a dep_add call then answers unavailable
	// instead of guessing.
	static := table[scriptout.OpCapabilities]
	table[scriptout.OpCapabilities] = scriptout.OpHandler{
		SchemaVersion: static.SchemaVersion,
		Handle: func(ctx context.Context, args json.RawMessage) (any, error) {
			out, err := static.Handle(ctx, args)
			if err != nil {
				return out, err
			}
			resp, ok := out.(scriptout.CapabilitiesResponse)
			if !ok {
				return out, nil
			}
			resp.Vocabulary = capabilitiesBase(backend, backend.DependencyVocabulary(ctx)).Vocabulary
			return resp, nil
		},
	}
	return table
}

// capabilitiesBase declares this backend's schemaVersions and its
// non-empty state and priority vocabularies (bd's actual accepted --status
// and --priority values) (INV-VER-1) — everything
// AddCapabilities needs except Ops, which it deliberately leaves unset for
// AddCapabilities to compute. vocabulary.priority was added by bead
// pg2-akfw5 (review finding A-33:
// capabilities.vocabulary previously omitted priority entirely). It also
// advertises the resolved bd workspace directory (bead pg2-1q9c0, AC2)
// when one is configured, so `pg-connector config validate`'s capabilities
// fan-out can surface which tracker each issue-beads instance targets
// without needing to run a real op first. capabilities must always answer
// regardless of workspace configuration (Backend.Workspace's error is
// deliberately swallowed here, not surfaced as a capabilities failure) —
// an unconfigured workspace is a Show/Create/Comment/Transition-time
// error, not a health-check failure. Version carries this binary's own
// ldflags-stamped build var, so capabilities is now the wire exposure for
// the version this binary otherwise had no way to report (bead pg2-a8uf2).
//
// dependencyTypes is the live list of dependency types bd accepts on a write
// (parent-child excluded); nil omits vocabulary.dependency_types.
func capabilitiesBase(backend *internal.Backend, dependencyTypes []string) scriptout.CapabilitiesResponse {
	vocabulary := map[string]any{
		"state":    internal.Vocabulary,
		"priority": internal.PriorityVocabulary,
		// The activity kinds this backend emits; capabilities.ops stays
		// derived from the table, never a hand-typed list.
		"activity_kinds": internal.ActivityKinds,
		// The attribute names Search fills on request: the umbrella's
		// --fields probe reads this key, so declaring them keeps a requested
		// one from drawing a warning.
		"search_attributes": internal.SearchAttributes,
		// This backend substitutes list --param values into configured
		// {name} placeholders. The umbrella refuses --param against a backend
		// that does not declare this key (bead pg2-eclw3j.3).
		"query_params": true,
	}
	if len(dependencyTypes) > 0 {
		vocabulary["dependency_types"] = dependencyTypes
	}
	if dir, err := backend.Workspace(); err == nil && dir != "" {
		vocabulary["workspace_dir"] = dir
	}
	return scriptout.CapabilitiesResponse{
		ProtocolVersion: scriptout.ProtocolVersion,
		SchemaVersions: map[string]int{
			"issue":     schema.IssueSchemaVersion,
			"activity":  schema.ActivitySchemaVersion,
			"search":    schema.SearchSchemaVersion,
			"attention": schema.AttentionSchemaVersion,
		},
		Vocabulary: scriptout.NewFeatures(vocabulary),
		Version:    Version,
	}
}
