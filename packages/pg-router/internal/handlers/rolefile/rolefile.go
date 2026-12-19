// Package rolefile decodes and validates a handler process's own ccpool role
// settings and launch config: the ccpool role decode (RoleFile, DecodeRole), the
// sessionEnv key rules, the handler-wide LoadConfig and
// OverlayBudgetThresholds, the env var name that names the launch config, and
// the strict ShapeChecker the `validate` subcommand runs over a role's
// [role.config].
//
// Shared by every adapter binary of this module (bead pg2-12gr4.10.3).
package rolefile

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/phillipgreenii/pg-router/internal/handlers/beads"
	"github.com/phillipgreenii/pg-router/internal/handlers/budget"
	"github.com/phillipgreenii/pg-router/internal/handlers/config"
	"github.com/phillipgreenii/pg-router/internal/handlers/executor"
	"github.com/phillipgreenii/pg-router/internal/handlers/gwm"
	"github.com/phillipgreenii/pg-router/internal/handlers/prompt"
	"github.com/phillipgreenii/pg-router/internal/handlers/roles"
)

// EnvConfig names this module's OWN launch/prompt Config input: a JSON file
// (decoded by LoadConfig) holding the handler-wide settings. A per-role setting
// is never read from a file: it arrives as the request's role.config.
//
// LoadConfig calls config.Config.Validate(), which rejects an invalid claude
// --permission-mode value at THIS module's own config-load time (the real enum
// check pg-router's own config used to duplicate).
const EnvConfig = "PG_ROUTER_CCPOOL_HANDLER_CONFIG"

// DefaultBudgetStopEscalateAfter is the default budget_stop_escalate_after
// (bead pg2-6akgz): stops of one bead before escalation; 0 disables.
const DefaultBudgetStopEscalateAfter = 3

// RoleFile is the JSON shape of a ccpool role's settings: the adapter's
// [role.config] with the role's name added. Completion/FailureAction/
// DispatchFailAction already implement encoding.TextUnmarshaler
// (internal/roles/enums.go), so encoding/json calls those directly for the
// matching string fields — only PromptBody needs a second pass to parse into
// internal/prompt's *template.Template form roles.CCPoolConfig actually
// carries.
type RoleFile struct {
	Name string `json:"name"`
	// SessionEnv (INV-CCH-33): a generic string-to-string map the ccpool adapter
	// passes through `ccpool new --env`; absent = empty. Keys are checked by
	// ValidateSessionEnv at load.
	SessionEnv map[string]string `json:"sessionEnv"`
	CCPool     *struct {
		Actor           string                   `json:"actor"`
		SkillMD         string                   `json:"skillMD"`
		Completion      roles.Completion         `json:"completion"`
		OnFailure       roles.FailureAction      `json:"onFailure"`
		OnDispatchFail  roles.DispatchFailAction `json:"onDispatchFail"`
		AuthorshipGuard bool                     `json:"authorshipGuard"`
		PromptBody      string                   `json:"promptBody"`
		// Budget carries this role's own Tokens/Cost/Time ceiling
		// (roles.CCPoolConfig.Budget's own shape, minus Thresholds/Prices —
		// those stay pool-wide, see OverlayBudgetThresholds below; the OLD
		// TOML schema's per-role [role.ccpool.budget] had this same
		// three-key shape). Time is a time.ParseDuration string ("25m"), not
		// raw nanoseconds, for the same human-friendly reason
		// packages/pg-router's own TOML `duration` type parses "25m"/"30m"
		// strings rather than requiring nanosecond integers. Absent/zero
		// means unlimited (budget.Limit(0).Unlimited() == true; Time <= 0
		// means no time bound) — matching the old schema's own explicit
		// `budget.time = "0s"` meaning "deliberately unlimited".
		Budget struct {
			Tokens int64  `json:"tokens"`
			Cost   int64  `json:"cost"`
			Time   string `json:"time"`
		} `json:"budget"`
		Isolation roles.IsolationConfig `json:"isolation"`
		// PoolDir (bead pg2-mr0sl): this role's own dedicated ccpool pool
		// directory override -- see roles.CCPoolConfig.PoolDir's own doc
		// comment for the full rationale. "" (absent/omitted, the
		// zero-value default) means unchanged behavior: no override, this
		// process's own inherited CCPOOL_POOL still applies.
		PoolDir string `json:"poolDir"`
		// BeadsDir (bead pg2-2grpj): workspace dir of the bd tracker this
		// role's items live in, when not cfg.RepoRoot's. See
		// roles.CCPoolConfig.BeadsDir.
		BeadsDir string `json:"beadsDir"`
		// BudgetStopEscalateAfter (TOML key budget_stop_escalate_after, bead
		// pg2-6akgz): per-bead budget-stop threshold. Absent => DefaultBudgetStopEscalateAfter
		// (3); 0 => disabled (kill switch). A pointer distinguishes absent from 0.
		BudgetStopEscalateAfter *int `json:"budgetStopEscalateAfter"`
		// WorktreeQuietWindow (bead pg2-uyahp, INV-CCH-23): per-role override of
		// the handler-wide worktree quiet window, a time.ParseDuration string
		// ("30s"). Absent/"" => no override (the handler default applies). An
		// explicit zero or negative value is rejected (it would read as "disable
		// the check"). The bounds that depend on the handler Config
		// (pollInterval, worktreeQuietMax) are checked at dispatch, where both
		// are loaded (config.Config.ValidateQuietWindowOverride).
		WorktreeQuietWindow string `json:"worktreeQuietWindow"`
		// NeedsInputStall (bead pg2-zybju, INV-CCH-29): per-role override of the
		// handler-wide needs_input stall bound, a time.ParseDuration string ("20m").
		// It applies only to a drain role (completion close-or-release). Absent/""
		// => no override (the handler default applies); an explicit zero or negative
		// value is rejected (the handler-wide value 0 is the only kill switch). The
		// lower bound that depends on the handler Config (pollInterval) is checked
		// at dispatch, where both are loaded (config.Config.ValidateNeedsInputStall).
		NeedsInputStall string `json:"needsInputStall"`
		// ExtraAllowedTools (bead pg2-nk6th.5): per-role tool grants merged onto
		// the handler-wide allowedTools for this role only; see
		// roles.CCPoolConfig.ExtraAllowedTools. Absent/empty => no extra grants.
		ExtraAllowedTools []string `json:"extraAllowedTools"`
		// RequestLabels (setting request_labels, nix option requestLabels,
		// INV-CCH-46): the plain label tokens the handler adds, besides the
		// rung's, to every support-request it files for this role. Absent/empty
		// => none. A token that is not plain, or that is escalated, human or
		// attention, is rejected at load.
		RequestLabels []string `json:"requestLabels"`
		// Effort (bead pg2-svkob, INV-CCH-31): per-role override of the handler-wide
		// claude --effort; see roles.CCPoolConfig.Effort. Absent/"" => no override;
		// anything else must be one of config.ValidEfforts (rejected at load).
		Effort string `json:"effort"`
		// Model (bead pg2-vsepbz, INV-CCH-40): per-role override of the
		// handler-wide claude --model; see roles.CCPoolConfig.Model. Absent/"" =>
		// no override; anything else must pass config.ValidateModelOverride
		// (rejected at load).
		Model string `json:"model"`
		// Precheck (bead pg2-nk6th.3, INV-CCH-22): opts the role in to a dispatch
		// precheck, "review", "ready", "triage" or "split-triage"; see roles.CCPoolConfig.Precheck. Absent
		// or "" => the historical behavior.
		Precheck roles.Precheck `json:"precheck"`
		// WaitFallback, MinWait and MaxWaits (INV-CCH-45) tune a close-or-triage
		// role's end fallback; see roles.CCPoolConfig.WaitFallback. The durations
		// are time.ParseDuration strings. Absent => the handler-side default
		// (6h, 10m, 3); an explicit zero or negative value is rejected.
		WaitFallback string `json:"waitFallback"`
		MinWait      string `json:"minWait"`
		MaxWaits     *int   `json:"maxWaits"`
		// SendRetryDefer and MaxRetries tune the uncounted defers (a send failure
		// or an exempt death); see roles.CCPoolConfig.SendRetryDefer. Absent =>
		// the handler-side default (30m, 24); an explicit zero or negative value is
		// rejected.
		SendRetryDefer string `json:"sendRetryDefer"`
		MaxRetries     *int   `json:"maxRetries"`
	} `json:"ccpool,omitempty"`
}

// DecodeRole decodes data (a RoleFile as JSON; path names it only in error
// text) into a ccpool roles.Role, parsing its prompt template. The
// sessionEnv key rules (ValidateSessionEnv) are applied only when
// checkSessionEnv is set; the validate subcommand passes false because it
// reports every offending key itself, one problem per key, rather than the
// first one only.
func DecodeRole(path string, data []byte, checkSessionEnv bool) (roles.Role, error) {
	var rf RoleFile
	if err := json.Unmarshal(data, &rf); err != nil {
		return roles.Role{}, fmt.Errorf("decode role config %s: %w", path, err)
	}
	if checkSessionEnv {
		if err := ValidateSessionEnv(rf.SessionEnv); err != nil {
			return roles.Role{}, fmt.Errorf("role config %s: sessionEnv: %w", path, err)
		}
	}
	r := roles.Role{Name: rf.Name}
	if len(rf.SessionEnv) > 0 {
		r.SessionEnv = rf.SessionEnv
	}
	if rf.CCPool == nil {
		return roles.Role{}, fmt.Errorf("role config %s: no [ccpool] block", path)
	}
	// The actor is the bd identity this role's worker sessions claim under
	// (exported as BEADS_ACTOR) and its handler-side bd writes carry as
	// --actor. Empty would make bd fall back to git user.name -- the
	// operator -- so a claim would be recorded in their name (pg2-lhi3b).
	if strings.TrimSpace(rf.CCPool.Actor) == "" {
		return roles.Role{}, fmt.Errorf("role config %s: ccpool.actor is required (an empty actor makes bd attribute claims to the operator)", path)
	}
	if err := ValidateActor(rf.CCPool.Actor); err != nil {
		return roles.Role{}, fmt.Errorf("role config %s: ccpool.actor: %w", path, err)
	}
	tmpl, err := prompt.Parse(rf.Name, rf.CCPool.PromptBody)
	if err != nil {
		return roles.Role{}, fmt.Errorf("role config %s: parse promptBody: %w", path, err)
	}
	// budget.time is a "25m"-style duration string (see RoleFile's own
	// doc comment above); "" (absent) means no time bound, matching
	// budget.Budget's own zero value rather than erroring on
	// time.ParseDuration("").
	var budgetTime time.Duration
	if rf.CCPool.Budget.Time != "" {
		budgetTime, err = time.ParseDuration(rf.CCPool.Budget.Time)
		if err != nil {
			return roles.Role{}, fmt.Errorf("role config %s: parse budget.time %q: %w", path, rf.CCPool.Budget.Time, err)
		}
	}
	stopAfter := DefaultBudgetStopEscalateAfter
	if rf.CCPool.BudgetStopEscalateAfter != nil {
		stopAfter = *rf.CCPool.BudgetStopEscalateAfter
	}
	if stopAfter < 0 {
		return roles.Role{}, fmt.Errorf("role config %s: budgetStopEscalateAfter %d must be >= 0", path, stopAfter)
	}
	var quietWindow time.Duration
	if rf.CCPool.WorktreeQuietWindow != "" {
		quietWindow, err = time.ParseDuration(rf.CCPool.WorktreeQuietWindow)
		if err != nil {
			return roles.Role{}, fmt.Errorf("role config %s: parse worktreeQuietWindow %q: %w", path, rf.CCPool.WorktreeQuietWindow, err)
		}
		if quietWindow <= 0 {
			return roles.Role{}, fmt.Errorf("role config %s: worktreeQuietWindow %q must be > 0 (omit it to use the handler default)", path, rf.CCPool.WorktreeQuietWindow)
		}
	}
	var needsInputStall time.Duration
	if rf.CCPool.NeedsInputStall != "" {
		needsInputStall, err = time.ParseDuration(rf.CCPool.NeedsInputStall)
		if err != nil {
			return roles.Role{}, fmt.Errorf("role config %s: parse needsInputStall %q: %w", path, rf.CCPool.NeedsInputStall, err)
		}
		if needsInputStall <= 0 {
			return roles.Role{}, fmt.Errorf("role config %s: needsInputStall %q must be > 0 (omit it to use the handler default)", path, rf.CCPool.NeedsInputStall)
		}
	}
	waitFallback, err := parsePositiveDuration(path, "waitFallback", rf.CCPool.WaitFallback)
	if err != nil {
		return roles.Role{}, err
	}
	minWait, err := parsePositiveDuration(path, "minWait", rf.CCPool.MinWait)
	if err != nil {
		return roles.Role{}, err
	}
	maxWaits := 0
	if rf.CCPool.MaxWaits != nil {
		if *rf.CCPool.MaxWaits <= 0 {
			return roles.Role{}, fmt.Errorf("role config %s: maxWaits %d must be > 0 (omit it to use the default)", path, *rf.CCPool.MaxWaits)
		}
		maxWaits = *rf.CCPool.MaxWaits
	}
	sendRetryDefer, err := parsePositiveDuration(path, "sendRetryDefer", rf.CCPool.SendRetryDefer)
	if err != nil {
		return roles.Role{}, err
	}
	maxRetries := 0
	if rf.CCPool.MaxRetries != nil {
		if *rf.CCPool.MaxRetries <= 0 {
			return roles.Role{}, fmt.Errorf("role config %s: maxRetries %d must be > 0 (omit it to use the default)", path, *rf.CCPool.MaxRetries)
		}
		maxRetries = *rf.CCPool.MaxRetries
	}
	// A triager must never be hard-stopped by the budget watchdog outside the end
	// fallback, so a close-or-triage role carries no finite budget (INV-CCH-45).
	// The pool-wide thresholds OverlayBudgetThresholds adds are not a limit.
	if rf.CCPool.Completion == roles.CloseOrTriage {
		if !budget.Limit(rf.CCPool.Budget.Tokens).Unlimited() || !budget.Limit(rf.CCPool.Budget.Cost).Unlimited() || budgetTime > 0 {
			return roles.Role{}, fmt.Errorf("role config %s: a close-or-triage role must not set a finite budget (tokens, cost or time): the budget watchdog would end the dispatch outside the wait fallback", path)
		}
	}
	for i, g := range rf.CCPool.ExtraAllowedTools {
		if strings.TrimSpace(g) == "" {
			return roles.Role{}, fmt.Errorf("role config %s: extraAllowedTools[%d] is empty", path, i)
		}
	}
	for i, l := range rf.CCPool.RequestLabels {
		if !beads.IsPlainLabel(l) {
			return roles.Role{}, fmt.Errorf("role config %s: role %q: requestLabels[%d] %q is not allowed: it must be a plain label token (letters, digits and . _ : / @ + -, starting with a letter or digit) and not escalated, human or attention, which the rung owns", path, rf.Name, i, l)
		}
	}
	if err := config.ValidateEffortOverride(rf.CCPool.Effort); err != nil {
		return roles.Role{}, fmt.Errorf("role config %s: %w", path, err)
	}
	if err := config.ValidateModelOverride(rf.CCPool.Model); err != nil {
		return roles.Role{}, fmt.Errorf("role config %s: %w", path, err)
	}
	// isolation.prefetch (bead pg2-hh32y) checks a commit out inside the
	// worktree this handler created, so it is valid ONLY with the
	// worktree strategy, and its templates must parse.
	if pf := rf.CCPool.Isolation.Prefetch; pf != nil {
		if t := rf.CCPool.Isolation.Type; t != "" && t != "worktree" {
			return roles.Role{}, fmt.Errorf("role config %s: isolation.prefetch requires worktree isolation, not %q", path, t)
		}
		if err := executor.ValidatePrefetch(*pf); err != nil {
			return roles.Role{}, fmt.Errorf("role config %s: isolation.%w", path, err)
		}
	}
	// branchAccess, worktreeLeaseTTL and parkedTTL configure the pg-gwm lease of
	// a worktree-isolation role.
	{
		iso := rf.CCPool.Isolation
		switch iso.BranchAccess {
		case "", roles.BranchWrite, roles.BranchRead:
		default:
			return roles.Role{}, fmt.Errorf("role config %s: isolation.branchAccess must be %q or %q, got %q", path, roles.BranchWrite, roles.BranchRead, iso.BranchAccess)
		}
		for name, v := range map[string]string{"worktreeLeaseTTL": iso.WorktreeLeaseTTL, "parkedTTL": iso.ParkedTTL, "leaseTimeout": iso.LeaseTimeout} {
			if v == "" {
				continue
			}
			if d, err := gwm.ParseTTL(v); err != nil || d <= 0 {
				return roles.Role{}, fmt.Errorf("role config %s: isolation.%s must be a positive duration like 30m or 3d, got %q", path, name, v)
			}
		}
	}
	// isolation.repos and isolation.fallback (bead pg2-b49ydt) belong to the
	// bead-worktree type alone, and name directories that must be absolute
	// (the handler's working directory is not the role's).
	if iso := rf.CCPool.Isolation; iso.Type != executor.BeadWorktreeIsolation {
		if len(iso.Repos) > 0 || iso.Fallback != "" {
			return roles.Role{}, fmt.Errorf("role config %s: isolation.repos and isolation.fallback require type %q, not %q", path, executor.BeadWorktreeIsolation, iso.Type)
		}
	} else {
		for i, repo := range iso.Repos {
			if !filepath.IsAbs(repo) {
				return roles.Role{}, fmt.Errorf("role config %s: isolation.repos[%d] must be an absolute path, got %q", path, i, repo)
			}
		}
		if iso.Fallback != "" && !filepath.IsAbs(iso.Fallback) {
			return roles.Role{}, fmt.Errorf("role config %s: isolation.fallback must be an absolute path, got %q", path, iso.Fallback)
		}
	}
	r.CCPool = &roles.CCPoolConfig{
		Actor: rf.CCPool.Actor, SkillMD: rf.CCPool.SkillMD,
		Completion: rf.CCPool.Completion, OnFailure: rf.CCPool.OnFailure, OnDispatchFail: rf.CCPool.OnDispatchFail,
		AuthorshipGuard: rf.CCPool.AuthorshipGuard, PromptBody: rf.CCPool.PromptBody, Prompt: tmpl,
		Budget: budget.Budget{
			Tokens: budget.Limit(rf.CCPool.Budget.Tokens),
			Cost:   budget.Limit(rf.CCPool.Budget.Cost),
			Time:   budgetTime,
		},
		Isolation: rf.CCPool.Isolation,
		PoolDir:   rf.CCPool.PoolDir,
		BeadsDir:  rf.CCPool.BeadsDir,

		BudgetStopEscalateAfter: stopAfter,
		WorktreeQuietWindow:     quietWindow,
		NeedsInputStall:         needsInputStall,
		ExtraAllowedTools:       rf.CCPool.ExtraAllowedTools,
		RequestLabels:           rf.CCPool.RequestLabels,
		Effort:                  rf.CCPool.Effort,
		Model:                   rf.CCPool.Model,
		Precheck:                rf.CCPool.Precheck,
		WaitFallback:            waitFallback,
		MinWait:                 minWait,
		MaxWaits:                maxWaits,
		SendRetryDefer:          sendRetryDefer,
		MaxRetries:              maxRetries,
	}
	return r, nil
}

// parsePositiveDuration parses an optional duration key: "" is absent (0), and a
// value that does not parse or is not positive is an error.
func parsePositiveDuration(path, key, v string) (time.Duration, error) {
	if v == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("role config %s: parse %s %q: %w", path, key, v, err)
	}
	if d <= 0 {
		return 0, fmt.Errorf("role config %s: %s %q must be > 0 (omit it to use the default)", path, key, v)
	}
	return d, nil
}

// SessionEnvReserved are the env names the ccpool adapter sets itself on every
// launch; a sessionEnv key may not collide with them (the PG_ROUTER_ item-context
// names are covered by the prefix test in ValidateSessionEnv).
var SessionEnvReserved = map[string]bool{
	"BEADS_ACTOR":    true,
	"BEADS_DIR":      true,
	"WORKSPACE_ROOT": true,
}

// ValidateSessionEnv enforces the load-time rules on a role's sessionEnv keys
// (INV-CCH-33): a key MUST be non-empty, MUST NOT contain "=", and MUST NOT
// collide with an adapter marker (BEADS_ACTOR, BEADS_DIR, WORKSPACE_ROOT, or any
// name starting PG_ROUTER_). The collision test is case-sensitive, because env
// var names are. Keys are checked in sorted order so the error is deterministic.
// Values are passed through uninterpreted and are not checked.
func ValidateSessionEnv(env map[string]string) error {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		switch {
		case k == "":
			return fmt.Errorf("key \"\" is empty")
		case strings.Contains(k, "="):
			return fmt.Errorf("key %q contains =", k)
		case SessionEnvReserved[k]:
			return fmt.Errorf("key %q collides with an adapter-set variable", k)
		case strings.HasPrefix(k, "PG_ROUTER_"):
			return fmt.Errorf("key %q collides with the reserved PG_ROUTER_ prefix", k)
		}
	}
	return nil
}

// LoadConfig reads and decodes the launch/prompt config.Config from path,
// overlaying config.Default() so an absent/partial file still yields sane
// values. An empty path uses config.Default() outright (still validated: a
// mis-edited Default() would otherwise ship silently).
//
// c.Validate() runs on every path — including the empty-path/Default() case
// — so an invalid PermissionMode (docket pg2-oju6w Task 5.7's real claude
// --permission-mode enum check) is rejected HERE, at this module's own
// config-load time, rather than surfacing later as a rejected ccpool argv.
func LoadConfig(path string) (config.Config, error) {
	c := config.Default()
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return config.Config{}, fmt.Errorf("read config %s: %w", path, err)
		}
		if err := json.Unmarshal(data, &c); err != nil {
			return config.Config{}, fmt.Errorf("decode config %s: %w", path, err)
		}
	}
	if err := c.Validate(); err != nil {
		return config.Config{}, fmt.Errorf("config %s: %w", path, err)
	}
	return c, nil
}

// OverlayBudgetThresholds sets a ccpool role's budget escalation Thresholds
// from cfg's pool-wide Config.WorkerBudget() — Thresholds (Reminder/Cancel/
// Hard fractions) are pool-wide only: RoleFile.CCPool.Budget carries no
// thresholds field of its own (see its doc comment above), so every ccpool
// role's watchdog escalates against the SAME percentages, while
// Tokens/Cost/Time (DecodeRole's own per-role decode) is the one per-role
// override. A no-op for a non-ccpool role (role.CCPool == nil).
//
// This is load-bearing, not cosmetic: without it, a role whose RoleFile sets
// any finite Tokens/Cost/Time would evaluate against a Thresholds{0,0,0}
// zero value — Hard == 0 makes budget.Budget.Evaluate return Hard on its
// very first tick (pct >= 0 is always true) — an instant false-positive
// hard-stop rather than the working watchdog this bead exists to restore.
func OverlayBudgetThresholds(role roles.Role, cfg config.Config) {
	if role.CCPool == nil {
		return
	}
	role.CCPool.Budget.Thresholds = cfg.WorkerBudget().Thresholds
}

// ValidateActor rejects an actor id that has an empty part: one that starts or
// ends with a separator ("-worker" is what "<session-id>-worker" becomes when
// the session id is empty) or holds a run of separators or whitespace. Such an
// id is unattributable, so a claim under it cannot be tied to its session.
func ValidateActor(actor string) error {
	if actor != strings.TrimSpace(actor) || strings.ContainsAny(actor, " \t\n") {
		return fmt.Errorf("%q must not contain whitespace", actor)
	}
	if strings.HasPrefix(actor, "-") || strings.HasSuffix(actor, "-") ||
		strings.HasPrefix(actor, "_") || strings.HasSuffix(actor, "_") ||
		strings.Contains(actor, "--") {
		return fmt.Errorf("%q has an empty part (a leading, trailing or doubled separator), which would be an unattributable claim", actor)
	}
	return nil
}
