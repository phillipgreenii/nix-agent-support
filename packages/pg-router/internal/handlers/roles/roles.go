// Package roles is this module's OWN role model: the ccpool/command role-kind
// distinction ADR 0065's "Open question resolved" section keeps as this
// module's own private concern, never exposed to packages/pg-router's core
// (which, after Task 5.4, keeps only Name/Enabled/Binds/RetryBackoff on its
// own roles.Role — see docs/adr/0065's "Wire contract" section). This is NOT
// a copy of packages/pg-router/internal/roles: that package stays in-core and
// is unreachable from here (Go's internal-package visibility rule); this
// Config carries only the launch-time fields the moved ccpool/command
// executor logic actually reads, dropping the core-only RoleSet/Binds/
// RetryBackoff/DeclaredBindTypes machinery that has no meaning on this side
// of the wire boundary.
package roles

import (
	"text/template"
	"time"

	"github.com/phillipgreenii/pg-router/internal/handlers/budget"
	"github.com/phillipgreenii/pg-router/internal/handlers/gwm"
)

// Role is one dispatched participant role, resolved from this module's own
// (not-yet-built, Task 5.7's job) config at process start rather than
// per-dispatch over the wire — dispatch's wire message carries only the
// event; which role this running process IS gets decided once, at startup.
type Role struct {
	Name    string
	CCPool  *CCPoolConfig  // set for a ccpool-adapter role
	Command *CommandConfig // set for a command-adapter role
	// SessionEnv is a generic string-to-string map ([role.config] key
	// "sessionEnv", absent = empty) the ccpool adapter passes through
	// `ccpool new --env`, uninterpreted. A command role ignores it at dispatch.
	// loadRole rejects a key that is empty, contains "=", or collides with an
	// adapter marker (BEADS_ACTOR, BEADS_DIR, WORKSPACE_ROOT, any PG_ROUTER_*).
	// It MUST NOT carry secrets: it is visible in the session's env.
	SessionEnv map[string]string
}

// CCPoolConfig is a ccpool-adapter role's behavior + launch config.
type CCPoolConfig struct {
	Actor           string
	SkillMD         string
	Completion      Completion
	OnFailure       FailureAction
	OnDispatchFail  DispatchFailAction
	AuthorshipGuard bool
	PromptBody      string             // the task prompt template source (no rails)
	Prompt          *template.Template // parsed PromptBody (missingkey=error)
	Budget          budget.Budget      // finite => watchdog + prompt line; unlimited => neither
	Isolation       IsolationConfig    // how the dispatched session's WORKSPACE_ROOT is prepared
	// PoolDir is this role's own dedicated ccpool pool directory (bead
	// pg2-mr0sl): every ccpool call this role's dispatch makes (Capacity's
	// admission gate, Ensure/Send/Close, and every List call the wait-loop
	// polls) is scoped to it by overriding CCPOOL_POOL for just that
	// subprocess invocation (internal/ccpool.NewCLIRunnerForPool) — never by
	// mutating this process's own environment, which every OTHER role's
	// dispatch running in the same process must not see change. "" (the
	// default) is unchanged behavior: the ccpool CLI resolves CCPOOL_POOL
	// however it is already inherited from this process's own environment
	// (today, pg-router core's single, process-wide
	// daemon.handlerCcpoolPool / periodicDrain.handlerCcpoolPool override, or
	// ccpool's own default XDG pool when that is unset too) — every role
	// sharing that one pool, exactly as before this bead.
	PoolDir string
	// BeadsDir (bead pg2-2grpj) is the workspace directory of the bd tracker the
	// items this role dispatches live in, when that is NOT cfg.RepoRoot's
	// tracker (e.g. the pg2 tracker for the escalation triager). Every bd call
	// the handler makes for this role -- completion polling, OnFailure,
	// Unclaim, Comment -- resolves against it, and the dispatched session's
	// BEADS_DIR is BeadsDir/.beads. "" (default) keeps cfg.RepoRoot.
	BeadsDir string
	// BudgetStopEscalateAfter (bead pg2-6akgz): the per-bead budget-stop count
	// at which later beads escalate (split-review, then human). This part only
	// RECORDS and counts stops; 0 disables recording (kill switch). Loaded from
	// the role config; the loader defaults an absent value to 3. Budgets are
	// never changed by it.
	BudgetStopEscalateAfter int
	// WorktreeQuietWindow (bead pg2-uyahp, INV-CCH-23) overrides, for THIS role
	// only, how long a finished dispatch's session and its Agent-tool
	// subagents' transcripts must be quiet before the handler removes the
	// worktree and closes the settled session (config.Config.WorktreeQuietWindow
	// is the handler-wide default, 2m). 0 (the zero value, an absent key) means
	// "use the handler-wide value", so a role that never sets it is unchanged.
	// While the session is idle but not yet closed it still counts against the
	// pool's max_sessions, so a shorter window returns the slot sooner; the
	// cost is a higher chance of mistaking a silent-but-running subagent for a
	// finished one (see executor.waitSessionQuiet). Validated at load: > 0, at
	// least config.QuietWindowOverrideMinPolls x PollInterval, and no more than
	// WorktreeQuietMax.
	WorktreeQuietWindow time.Duration
	// NeedsInputStall (bead pg2-zybju, INV-CCH-29) overrides, for THIS role only,
	// how long a drain session (Completion == CloseOrRelease; every other role is
	// never subject to the stall bound) may sit in needs_input before the handler
	// clears it without a person (config.Config.NeedsInputStall is the
	// handler-wide default, 15m). 0 (an absent key) means "use the handler-wide
	// value". Validated at dispatch against the loaded Config
	// (config.Config.ValidateNeedsInputStall).
	NeedsInputStall time.Duration
	// ExtraAllowedTools (bead pg2-nk6th.5) are tool grants, in the same syntax
	// as config.Config.AllowedTools (e.g. "Bash(gh pr create:*)"), merged onto
	// the handler-wide AllowedTools for THIS role's dispatches only
	// (config.MergeAllowedTools, applied in buildDeps): handler-wide grants
	// first, then these in order, duplicates dropped. Empty (the default) leaves
	// the handler-wide list unchanged. A grant that only one role needs (e.g.
	// `git push`) belongs here, never in the handler-wide list, which would
	// widen every role.
	ExtraAllowedTools []string
	// RequestLabels (setting request_labels, INV-CCH-46) are the plain label
	// tokens the handler adds, besides the rung's labels, to every
	// support-request it files for this role: the handler has no agent to name
	// labels, so the role's configuration does. Empty (the default) adds none.
	// Validated at load (beads.IsPlainLabel).
	RequestLabels []string
	// Effort (bead pg2-svkob, INV-CCH-31) overrides, for THIS role's dispatches
	// only, the handler-wide launch-config effort (config.Config.Effort, "medium" by
	// default), which is what `ccpool new --effort` and so `claude --effort`
	// receive (applied in buildDeps). "" (an absent key) keeps the handler-wide
	// value. Validated at load: empty or one of config.ValidEfforts.
	Effort string
	// Model (bead pg2-vsepbz, INV-CCH-40) overrides, for THIS role's dispatches
	// only, the handler-wide launch-config model (config.Config.Model,
	// "claude-sonnet-5-5" by default), which is what `ccpool new --model` and so
	// `claude --model` receive (applied in dispatchlib.BuildDeps before the
	// runner is built). "" (an absent key) keeps the handler-wide value.
	// Validated at load: empty or a name config.ValidateModelOverride accepts.
	Model string
	// Precheck (bead pg2-nk6th.3, INV-CCH-22) opts this role in to a dispatch
	// precheck; the zero value leaves the historical behavior (the role named
	// "review" runs the review precheck, every other role none).
	Precheck Precheck
	// WaitFallback, MinWait and MaxWaits tune a close-or-triage role's end
	// fallback (INV-CCH-45). WaitFallback is how long the handler defers a bead
	// whose triage ended without a guaranteed-return state; MinWait is the shortest
	// deferral it accepts from a triager (a shorter one is extended); MaxWaits is
	// how many counted waits a bead may have before the next one hands it to the
	// operator. 0 (an absent key) means the default (see WaitFallbackOr, MinWaitOr,
	// MaxWaitsOr). Other completions ignore them.
	WaitFallback time.Duration
	MinWait      time.Duration
	MaxWaits     int
	// SendRetryDefer and MaxRetries tune the same role's uncounted defers: how
	// long the handler defers a bead whose session never took the nudge (a send
	// failure) or whose death was on a usage limit or API outage, and how many
	// such defers a bead may accumulate, without a launched dispatch settling it,
	// before the next one hands it to the operator. 0 (an absent key) means the
	// default (see SendRetryDeferOr, MaxRetriesOr).
	SendRetryDefer time.Duration
	MaxRetries     int
}

// Defaults of the close-or-triage end fallback.
const (
	DefaultWaitFallback   = 6 * time.Hour
	DefaultMinWait        = 10 * time.Minute
	DefaultMaxWaits       = 3
	DefaultSendRetryDefer = 30 * time.Minute
	DefaultMaxRetries     = 24
)

// SendRetryDeferOr is SendRetryDefer, or DefaultSendRetryDefer when unset.
func (c *CCPoolConfig) SendRetryDeferOr() time.Duration {
	if c.SendRetryDefer > 0 {
		return c.SendRetryDefer
	}
	return DefaultSendRetryDefer
}

// MaxRetriesOr is MaxRetries, or DefaultMaxRetries when unset.
func (c *CCPoolConfig) MaxRetriesOr() int {
	if c.MaxRetries > 0 {
		return c.MaxRetries
	}
	return DefaultMaxRetries
}

// WaitFallbackOr is WaitFallback, or DefaultWaitFallback when unset.
func (c *CCPoolConfig) WaitFallbackOr() time.Duration {
	if c.WaitFallback > 0 {
		return c.WaitFallback
	}
	return DefaultWaitFallback
}

// MinWaitOr is MinWait, or DefaultMinWait when unset.
func (c *CCPoolConfig) MinWaitOr() time.Duration {
	if c.MinWait > 0 {
		return c.MinWait
	}
	return DefaultMinWait
}

// MaxWaitsOr is MaxWaits, or DefaultMaxWaits when unset.
func (c *CCPoolConfig) MaxWaitsOr() int {
	if c.MaxWaits > 0 {
		return c.MaxWaits
	}
	return DefaultMaxWaits
}

// IsolationConfig selects how a ccpool role's WORKSPACE_ROOT is prepared before
// dispatch. The zero value (Type == "") means "worktree", the long-standing
// behavior (a fresh per-item git worktree off RepoRoot) — so an existing config
// that never sets this is unaffected.
type IsolationConfig struct {
	// Type is one of: "" / "worktree" (a pg-gwm worktree lease off RepoRoot — the default), "none" (no isolation;
	// WORKSPACE_ROOT = RepoRoot), "path" (create-or-reuse one fixed configured
	// directory, see Path), or "workforest" (create-or-reuse a coordinated
	// multi-repo set keyed by item id), or "bead-worktree" (look at an existing
	// drain/<item id> worktree in Repos, else Fallback; creates and removes
	// nothing, see Repos and Fallback).
	Type string
	// Path is the fixed directory to create-or-reuse; set iff Type == "path".
	Path string
	// Repos (bead pg2-b49ydt) are the repository checkouts a "bead-worktree"
	// role searches, in order, for a worktree on drain/<item id>. Empty means
	// just the handler's RepoRoot. Set only with Type == "bead-worktree". The
	// order is only the order of the search and of any error message: a bead
	// found in two repositories fails the dispatch, it is never resolved by
	// position.
	Repos []string
	// Fallback (bead pg2-b49ydt) is the directory a "bead-worktree" role runs in
	// when no drain/<item id> worktree exists in Repos (the pn workspace root, for
	// a deployment whose triager has no tree of its own). It is never created.
	// Empty means the handler's RepoRoot. Set only with Type == "bead-worktree".
	Fallback string
	// Prefetch (bead pg2-hh32y), when non-nil, has the HANDLER pin the freshly
	// ensured worktree to a commit and pre-generate the diff before the session
	// starts, instead of leaving the model to fetch/checkout/diff on its own
	// clock. Valid only with the "worktree" strategy (anything else would
	// check out into a directory this handler does not own).
	Prefetch *PrefetchConfig
	// BranchAccess says whether a worktree-isolation role commits: "write" (or
	// empty, the default) leases the worktree on pg-router/<item id>; "read"
	// leases it detached, so the role cannot move a branch. Worktree isolation
	// only.
	BranchAccess string
	// WorktreeLeaseTTL is the pg-gwm lease the dispatch takes and renews while
	// the session works, in pg-gwm's duration grammar ("30m"). Empty means
	// DefaultWorktreeLeaseTTL. Worktree isolation only.
	WorktreeLeaseTTL string
	// ParkedTTL is the lease a session keeps while it is parked (still live when
	// the dispatch returns), in pg-gwm's grammar ("3d"). Empty means
	// DefaultParkedTTL. Worktree isolation only.
	ParkedTTL string
	// LeaseTimeout bounds the pg-gwm lease call (not renew, release or expire),
	// in pg-gwm's grammar ("10m"). Creating or switching a monorepo worktree can
	// take minutes. Empty means DefaultLeaseCallTimeout. Worktree isolation only.
	LeaseTimeout string
}

const (
	// BranchWrite and BranchRead are the BranchAccess values.
	BranchWrite = "write"
	BranchRead  = "read"
	// DefaultWorktreeLeaseTTL and DefaultParkedTTL are the lease TTL defaults.
	DefaultWorktreeLeaseTTL = 30 * time.Minute
	DefaultParkedTTL        = 72 * time.Hour
	// DefaultLeaseCallTimeout is the default LeaseTimeout.
	DefaultLeaseCallTimeout = 10 * time.Minute
)

// ReadOnly reports whether the role leases its worktree detached.
func (c IsolationConfig) ReadOnly() bool { return c.BranchAccess == BranchRead }

// LeaseTTL is the parsed WorktreeLeaseTTL, or the default when empty or invalid
// (the role file loader rejects an invalid one).
func (c IsolationConfig) LeaseTTL() time.Duration {
	return ttlOr(c.WorktreeLeaseTTL, DefaultWorktreeLeaseTTL)
}

// LeaseCallTimeout is the parsed LeaseTimeout, or the default when empty or
// invalid (the role file loader rejects an invalid one).
func (c IsolationConfig) LeaseCallTimeout() time.Duration {
	return ttlOr(c.LeaseTimeout, DefaultLeaseCallTimeout)
}

// ParkTTL is the parsed ParkedTTL, or the default when empty or invalid.
func (c IsolationConfig) ParkTTL() time.Duration { return ttlOr(c.ParkedTTL, DefaultParkedTTL) }

func ttlOr(s string, def time.Duration) time.Duration {
	if s == "" {
		return def
	}
	if d, err := gwm.ParseTTL(s); err == nil && d > 0 {
		return d
	}
	return def
}

// PrefetchConfig configures the handler-side pre-fetch of a worktree-isolation
// role (bead pg2-hh32y). Every *Tmpl-style field is a text/template rendered
// against prompt.Context (so {{index .Item.Metadata "head_sha"}} works). The
// pre-fetch is BEST EFFORT: a failure is logged and surfaces to the prompt as
// {{.Prefetch.OK}} == false so the prompt can fall back to its own steps.
type PrefetchConfig struct {
	// Remote is the git remote Refspec is fetched from. "" means "origin".
	Remote string
	// Refspec is the ref to fetch when Rev is not already a local commit
	// (e.g. pull/{{index .Item.Metadata "pr_number"}}/head). "" disables the
	// fetch: Rev must then already be local.
	Refspec string
	// Rev is the commit the worktree is checked out at, detached. Required;
	// must render to a hex object id (7-64 hex digits).
	Rev string
	// DiffBase, when non-empty, names the base the diff is taken against; the
	// handler writes `git diff --numstat <base>...<rev>` and `git diff
	// <base>...<rev>` files. "" writes neither.
	DiffBase string
	// Timeout bounds the whole pre-fetch (a Go duration string, e.g. "5m").
	// "" means the default (5m).
	Timeout string
}

// CommandConfig is a command-adapter role's config.
type CommandConfig struct {
	Argv     []string
	ArgvTmpl []*template.Template // parsed Argv elements
}

// ExternalID builds the per-attempt ccpool external_id:
// <prefix><name>-<beadid>-<stamp>. The stamp makes it unique per attempt.
func (r Role) ExternalID(prefix, beadID, stamp string) string {
	return prefix + r.Name + "-" + beadID + "-" + stamp
}

// DisplayName builds the stable per-bead ccpool --name label: <prefix><name>-<beadid>.
func (r Role) DisplayName(prefix, beadID string) string {
	return prefix + r.Name + "-" + beadID
}
