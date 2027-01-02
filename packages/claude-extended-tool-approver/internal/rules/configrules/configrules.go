package configrules

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

// Config is the JSON structure read from
// $XDG_CONFIG_HOME/claude-extended-tool-approver/rules.json.
//
// It is the single, auditable home for every consumer-specific (non-generic)
// rule extension. The flat approvedCommands/blockedCommands drive the
// config-rules Rule itself; the structured Kubectl, Buildtools, Ssh, Vault,
// Curl, and Monorepo sub-configs are loaded once and INJECTED (dependency
// injection) into their respective rules by internal/setup/factory.go, so those
// rules stay generic in the base and become consumer-aware only via this config
// (ADR 0033). Every structured block is DATA only — the classification MECHANISM
// lives in the rule package; an absent/empty block leaves the rule at its safe
// base default (Abstain for the command-aware ssh/vault/curl/monorepo rules).
type Config struct {
	ApprovedCommands []string         `json:"approvedCommands"`
	BlockedCommands  []string         `json:"blockedCommands"`
	Kubectl          KubectlConfig    `json:"kubectl"`
	Buildtools       BuildtoolsConfig `json:"buildtools"`
	Ssh              SshConfig        `json:"ssh"`
	Vault            VaultConfig      `json:"vault"`
	Curl             CurlConfig       `json:"curl"`
	Monorepo         MonorepoConfig   `json:"monorepo"`

	// KubeContexts is the new effect engine's per-kube-context policy, keyed by
	// context name. The key and the entry fields (allow, abstain_other,
	// allow_verbs) are the golden corpus's own rules_config shape
	// (internal/goldencorpus.KubeContextRule), so a corpus fixture's
	// kube_contexts block and the live rules.json carry the same text. Load
	// drops an invalid entry (see sanitizeKubeContexts); use KubeContextRules to
	// convert the survivors for claudecodeadapter.RequestConfig.KubeContexts.
	KubeContexts map[string]KubeContextRule `json:"kube_contexts,omitempty"`
}

// KubeContextRule is one kube context's operator-configured policy. It mirrors
// goldencorpus.KubeContextRule and evalcontract.KubeContextRule field for
// field (see the latter for the semantics of each field).
type KubeContextRule struct {
	Allow        []string `json:"allow"`
	AbstainOther bool     `json:"abstain_other,omitempty"`
	AllowVerbs   []string `json:"allow_verbs,omitempty"`
}

// sanitizeKubeContexts drops every entry that has an empty context name or a
// blank allow/allow_verbs value. Dropping is the safe direction: an unlisted
// context falls back to the engine default (needs consent), never to a wider
// grant than the operator wrote.
func sanitizeKubeContexts(m map[string]KubeContextRule) map[string]KubeContextRule {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]KubeContextRule, len(m))
	for name, r := range m {
		if strings.TrimSpace(name) == "" || hasBlank(r.Allow) || hasBlank(r.AllowVerbs) {
			continue
		}
		out[name] = r
	}
	return out
}

// hasBlank reports whether vs holds an empty or whitespace-only value.
func hasBlank(vs []string) bool {
	for _, v := range vs {
		if strings.TrimSpace(v) == "" {
			return true
		}
	}
	return false
}

// KubeContextRules converts KubeContexts into the engine's
// evalcontract.KubeContextRule map (nil when none are configured), the form
// claudecodeadapter.RequestConfig.KubeContexts takes.
func (c *Config) KubeContextRules() map[string]evalcontract.KubeContextRule {
	if c == nil || len(c.KubeContexts) == 0 {
		return nil
	}
	out := make(map[string]evalcontract.KubeContextRule, len(c.KubeContexts))
	for k, v := range c.KubeContexts {
		out[k] = evalcontract.KubeContextRule{Allow: v.Allow, AbstainOther: v.AbstainOther, AllowVerbs: v.AllowVerbs}
	}
	return out
}

// SshConfig carries the consumer-specific ssh/scp policy DATA injected into the
// ssh rule. Every field is data-only; the classification MECHANISM lives in the
// ssh rule. An empty SshConfig makes the ssh rule Abstain on every command (the
// safe base default) — a consumer must supply data for the rule to classify.
type SshConfig struct {
	// AllowedUsers are the ssh/scp login users that may be targeted (e.g.
	// "deploy"). An explicit user outside this set is Rejected.
	AllowedUsers []string `json:"allowedUsers"`
	// ReadonlyCommands are remote executable basenames considered read-only
	// (e.g. "ls", "cat", "systemctl").
	ReadonlyCommands []string `json:"readonlyCommands"`
	// ReadonlySubcommands restricts a read-only command to specific first
	// subcommands (e.g. "systemctl" -> ["status","is-active"]). A command absent
	// from this map is read-only for any subcommand.
	ReadonlySubcommands map[string][]string `json:"readonlySubcommands"`
	// DangerousInlineFlags maps a read-only command basename to flags that DEMOTE
	// it from read-only to Ask when present, even though the command is in
	// ReadonlyCommands (e.g. "journalctl" -> ["--vacuum-size","--rotate"], "sed" ->
	// ["-i"], "find" -> ["-delete","-exec"]). A token matches when it equals the
	// flag or begins with "<flag>=". This lets a consumer read-approve a read-mostly
	// command while still forcing Ask on a destructive invocation.
	DangerousInlineFlags map[string][]string `json:"dangerousInlineFlags"`
	// SecretPathPatterns are substrings that mark a referenced remote path as
	// secret (e.g. "/etc/shadow", "id_rsa", ".env"); a match forces Ask.
	SecretPathPatterns []string `json:"secretPathPatterns"`
	// PasswordFlagPatterns are lowercased `key=value` substrings that mark an
	// -o option as enabling password auth (e.g. "passwordauthentication=yes");
	// a match forces Reject.
	PasswordFlagPatterns []string `json:"passwordFlagPatterns"`
}

// VaultConfig carries the consumer-specific HashiCorp Vault verb DATA injected
// into the vault rule. An empty VaultConfig makes the vault rule Abstain on
// every command (the safe base default).
type VaultConfig struct {
	// ReadVerbs are vault subcommands (single token like "read", or an
	// "a b" compound like "kv get") approved as read-only.
	ReadVerbs []string `json:"readVerbs"`
	// WriteVerbs are vault subcommands (single token or compound) that require
	// approval (Ask).
	WriteVerbs []string `json:"writeVerbs"`
}

// CurlConfig carries the consumer-specific curl domain DATA injected into the
// curl rule. An empty CurlConfig leaves only the base generic hosts
// (localhost/loopback and the well-known GitHub read hosts) approved for
// read-only requests. The curl rule only ever Approves or Abstains — it never
// Rejects/Asks; a non-matching request Abstains (defers to Claude).
type CurlConfig struct {
	// AllowedDomainSuffixes name domains whose endpoints may be fetched with a
	// read-only method (GET/HEAD) without confirmation. An entry without a
	// leading dot (e.g. "nixos.org") matches the domain itself AND its
	// subdomains; an entry WITH a leading dot (e.g. ".internal.example") matches
	// subdomains ONLY (never the bare apex).
	AllowedDomainSuffixes []string `json:"allowedDomainSuffixes"`
	// DomainMethods grant additional (possibly non-read-only) HTTP methods to
	// specific domains — the mechanism for allowing, e.g., a POST to an internal
	// API. A request whose host matches a DomainSuffix and whose method is in
	// that entry's Methods is Approved.
	DomainMethods []CurlDomainMethods `json:"domainMethods"`
}

// CurlDomainMethods approves the listed HTTP Methods for hosts matching
// DomainSuffix. DomainSuffix uses the same matching rule as
// CurlConfig.AllowedDomainSuffixes (leading dot => subdomains only). Methods are
// case-insensitive HTTP verbs (e.g. "GET", "POST").
type CurlDomainMethods struct {
	DomainSuffix string   `json:"domainSuffix"`
	Methods      []string `json:"methods"`
}

// MonorepoConfig carries the consumer-specific monorepo command-boundary DATA
// injected into the monorepo rule. An empty MonorepoConfig makes the monorepo
// rule Abstain on every command (the safe base default).
type MonorepoConfig struct {
	// ApprovedCommands are monorepo command/script basenames approved
	// unconditionally (after normalizing the executable relative to the project
	// root), e.g. "tc", "uv".
	ApprovedCommands []string `json:"approvedCommands"`
	// DangerousEnvByWrapper maps an approved command basename to a set of env
	// var names that, when present as an inline assignment, cause the approval to
	// be withheld (Abstain, deferred to Claude) — e.g. a wrapper that honors a
	// dangerous override var.
	DangerousEnvByWrapper map[string][]string `json:"dangerousEnvByWrapper"`
}

// KubectlConfig carries consumer-specific kc/kubectl extensions injected into
// the kubectl rule. Every field is additive: an empty KubectlConfig leaves the
// base generic kubectl behavior fully intact (recognizes only `kubectl`, the
// standard read-only/exec verbs, and rollout status/history — no dev-workspace
// scope, no aliases). See ADR 0033 and the kubectl rule for the semantics of
// each key.
type KubectlConfig struct {
	// ExecutableAliases are extra command basenames treated as kubectl (e.g. "kc").
	ExecutableAliases []string `json:"executableAliases"`
	// ReadOnlyVerbs are extra verbs approved as read-only (e.g. plugin log verbs).
	ReadOnlyVerbs []string `json:"readOnlyVerbs"`
	// ExecVerbs are extra exec-family verbs that recurse into their inner command
	// when dev-scoped (in addition to the base `exec`).
	ExecVerbs []string `json:"execVerbs"`
	// ScopedApproveVerbs are mutating verbs auto-approved iff dev-workspace-scoped.
	ScopedApproveVerbs []string `json:"scopedApproveVerbs"`
	// PositionalWorkspaceVerbs take the dev workspace as a bare positional arg
	// (e.g. `kc sync -f <path> d-phillipg01`) rather than behind a --ws/-n flag.
	// MUST be a subset of ScopedApproveVerbs to have any effect.
	PositionalWorkspaceVerbs []string `json:"positionalWorkspaceVerbs"`
	// DevWorkspaceFlags are extra flags (beyond the generic -n/--namespace) whose
	// value names a workspace to check for the dev prefix (e.g. --ws/--workspace).
	DevWorkspaceFlags []string `json:"devWorkspaceFlags"`
	// ClusterEnvVar names an env var whose value must carry a dev-cluster prefix
	// for a command to be dev-scoped (e.g. "KC_CLUSTER"). Empty disables the check.
	ClusterEnvVar string `json:"clusterEnvVar"`
	// DevClusterPrefixes are the acceptable prefixes of ClusterEnvVar's value.
	DevClusterPrefixes []string `json:"devClusterPrefixes"`
	// DevWorkspacePrefix marks a personal dev workspace name (e.g. "d-"). Empty
	// means no name is ever treated as a personal dev workspace.
	DevWorkspacePrefix string `json:"devWorkspacePrefix"`
	// NonDevAccounts are AWS_PROFILE accounts (the part before '/') that force a
	// non-dev classification (prod/shared clusters). AWS_PROFILE itself is the
	// generic, hardcoded env var; only the account names are consumer-specific.
	NonDevAccounts []string `json:"nonDevAccounts"`

	// ExecReadOnlyClusters and ExecMutableClusters classify a `kubectl exec`
	// TARGET (the cluster/context name resolved from the invocation's
	// --context/--cluster flag — see the kubectl rule's execTarget) for
	// consumers whose dev-scope has no personal-workspace-NAME-PREFIX
	// convention to key DevWorkspacePrefix/NonDevAccounts off of (e.g. a
	// homelab whose clusters are named by role, not by owner). This is a
	// SEPARATE axis from the dev-workspace-scope check above: a command that
	// clears isDevWorkspaceScope (e.g. ZR's --ws d-* convention) recurses
	// regardless of these lists, and these lists are consulted only when it
	// does not.
	//
	// ExecReadOnlyClusters names targets safe to recurse `kubectl exec`'s inner
	// command through the full rule chain (evaluateExec). ExecMutableClusters
	// names targets classified mutable/production, where exec must produce a
	// real hookio.Ask rather than the blanket "defer to mode/settings" refusal
	// non-dev/unclassified exec gets. A target present in BOTH (a config error)
	// is treated as mutable — checked first, the fail-safe direction. A target
	// in NEITHER list — including a bare `kubectl exec` with no --context/
	// --cluster naming any target at all — is UNCLASSIFIED and MUST NOT be
	// treated as read-only; the kubectl rule keeps today's non-approving
	// refusal for it, so an empty/absent config (nobody has set either list) is
	// byte-identical to pre-existing behavior.
	ExecReadOnlyClusters []string `json:"execReadOnlyClusters"`
	ExecMutableClusters  []string `json:"execMutableClusters"`
}

// BuildtoolsConfig carries consumer-specific build tool / script approvals
// injected into the build-tools rule. Additive over the base generic tool set.
type BuildtoolsConfig struct {
	// ApprovedTools are command basenames approved unconditionally (like the base
	// generic tools go/gradle/bats/…), e.g. Perl runners prove/yath.
	ApprovedTools []string `json:"approvedTools"`
	// ApprovedScripts are project script basenames safe to run directly or via
	// `bash <script>` / `sh <script>`.
	ApprovedScripts []string `json:"approvedScripts"`
	// VerbScopedApprovals approve a tool only for a specific first subcommand
	// (like the base generic `cue vet` / `jar xf`).
	VerbScopedApprovals []VerbScopedApproval `json:"verbScopedApprovals"`
	// ValueFlags declares, per tool basename, the flags that CONSUME one or more
	// following tokens as their value (e.g. "just" -> ["-f","--justfile"]). Without
	// it the verb-scope matcher skips a dash-prefixed token but then takes that
	// flag's VALUE as the verb, so `just -f <justfile> lint-rules` can never match
	// a verbScopedApprovals entry.
	//
	// Each entry is a flag name, optionally suffixed with `:<n>` to declare that it
	// consumes n following tokens (default 1) — e.g. `--set:2` for
	// `just --set NAME VALUE`. The glued forms `--flag=value` / `-f=value` supply
	// the first value inline and therefore consume n-1 further tokens.
	//
	// Declaring a flag WIDENS what can resolve to an approved verb, so a flag whose
	// presence changes how the recipe/subcommand EXECUTES (e.g. `just --shell`,
	// `--shell-arg`, `-c/--command`, `--dotenv-path`) SHOULD be left undeclared: its
	// value then lands in the verb slot and the command Abstains, which is the
	// fail-safe outcome. An entry with a malformed `:<n>` suffix is DROPPED rather
	// than assumed to be 1 — over-skipping is the only direction that can
	// manufacture a wrong Approve.
	ValueFlags map[string][]string `json:"valueFlags"`
	// ApprovedScriptDirs are project-root-relative DIRECTORY prefixes (e.g.
	// ".claude/skills/silver-bullet/scripts") under which EVERY script is
	// approved regardless of basename or trailing arguments, run directly OR
	// via `bash <script>` / `sh <script>`. This is the directory-prefix
	// counterpart of ApprovedScripts, for a skill/tool whose helper scripts have
	// unbounded basenames (so a flat allowlist can't name them all) but a fixed
	// directory. A leading/trailing "/" is trimmed and exactly one trailing "/"
	// is added before matching, so a prefix can never cross a directory-name
	// boundary (".../scripts" must not match a sibling ".../scripts-evil").
	// The executable is resolved via the SAME project-root-relative
	// normalization the monorepo rule uses (cmdparse.NormalizeExecutable), so an
	// absolute path under the project root and the equivalent relative path
	// match identically. Empty by default — this field grants a broad, path-
	// shaped trust, so it MUST be declared explicitly per directory rather than
	// defaulting to any built-in pattern.
	ApprovedScriptDirs []string `json:"approvedScriptDirs"`
	// AllowedFlags declares, per tool basename, the flags KNOWN NOT to change how
	// the verb executes (e.g. "just" -> ["--quiet","--dry-run"]).
	//
	// THE PRESENCE OF A KEY — even with an empty list — switches that tool to
	// STRICT flag checking: while resolving the verb slot, any dash-prefixed token
	// whose name is neither in AllowedFlags nor in ValueFlags for that tool yields
	// NO verb, so the verb-scoped approval cannot fire and the command Abstains.
	// A tool with no key here is unchanged: unknown dash tokens are skipped, exactly
	// as before this field existed.
	//
	// This is the ALLOWLIST-INVERSION of ValueFlags and it is the field that fails
	// CLOSED. Leaving a dangerous flag out of ValueFlags only protects the SEPARATED
	// form (`--shell /bin/x <verb>`); the GLUED form (`--shell=/bin/x <verb>`) is one
	// dash-token and was skipped wholesale, so the verb still resolved and the
	// command Approved. Under strict checking the glued form, an attached short value
	// (`-EFILE`), a clustered short group (`-nq`) and the `--` separator are all
	// unrecognized names and therefore all Abstain. A DENY list cannot give that
	// guarantee: it is only ever as complete as the last time somebody read the
	// tool's `--help`.
	//
	// Mis-declaring here fails SAFE in both directions: naming a flag that does not
	// exist changes nothing, and naming a value-taking flag as if it were boolean
	// leaves its VALUE in the verb slot, which matches no approval and Abstains.
	// Entries are flag names only (no `:<n>` arity, no `=value`); an entry that is
	// not a flag name, or is bare `-` / `--`, is DROPPED — dropping narrows what is
	// allowed, which is again the safe direction.
	AllowedFlags map[string][]string `json:"allowedFlags"`
	// RecipeRunners declares recipe runners (e.g. "just") whose recipes an agent
	// may call unless the call carries the runner's human-only flag or would print
	// a secret. It feeds the recipe-human-only rule (the rejects) and is the data
	// for the default approval of the build-tools rule. Load drops an invalid
	// entry (see sanitizeRecipeRunners). Empty by default: no runner is known.
	RecipeRunners []RecipeRunner `json:"recipeRunners,omitempty"`
}

// RecipeRunner is one recipe runner's policy. Tool, Roots and HumanFlag are
// required.
type RecipeRunner struct {
	// Tool is the runner's command basename, e.g. "just".
	Tool string `json:"tool"`
	// Roots are the directories whose recipe files are trusted; a leading "~/"
	// is the user's home directory.
	Roots []string `json:"roots"`
	// Requires are conditions on the git repository that holds the recipe file.
	Requires []RecipeRequirement `json:"requires"`
	// HumanFlag is the flag only a person may pass, e.g. "--i-am-a-human".
	HumanFlag string `json:"humanFlag"`
	// ExcludedVerbs are recipe names that are never approved by default.
	ExcludedVerbs []string `json:"excludedVerbs"`
	// DisplayArgs are the recipe calls that print a secret value.
	DisplayArgs []RecipeDisplayArgs `json:"displayArgs"`
	// AllowedEnv are the only variables a call may set and still be approved.
	AllowedEnv []string `json:"allowedEnv"`
}

// RecipeRequirement holds when IfExists is absent or Exists is present. Both
// paths are relative to the root of the repository that holds the recipe file.
type RecipeRequirement struct {
	IfExists string `json:"ifExists"`
	Exists   string `json:"exists"`
}

// RecipeDisplayArgs names the recipes (Verbs) that pass their arguments on to a
// program, the argument Forms with which that program prints a secret value, and
// the Message that tells the caller what to do instead.
type RecipeDisplayArgs struct {
	Verbs   []string            `json:"verbs"`
	Forms   []RecipeDisplayForm `json:"forms"`
	Message string              `json:"message"`
}

// The non-flag values of RecipeDisplayForm.When.
const (
	RecipeDisplayAlways = "always"
	RecipeDisplayAnyArg = "any-arg"
)

// RecipeDisplayForm matches the subcommand words Command, after any options of
// the program, when When holds: RecipeDisplayAlways, RecipeDisplayAnyArg (at
// least one more argument follows) or a flag that appears after the command
// ("-x" and "--x" are the same flag).
type RecipeDisplayForm struct {
	Command []string `json:"command"`
	When    string   `json:"when"`
}

// sanitizeRecipeRunners drops every entry with an empty tool, roots or human
// flag, or a blank root. Such an entry approves nothing.
func sanitizeRecipeRunners(rs []RecipeRunner) []RecipeRunner {
	var out []RecipeRunner
	for _, r := range rs {
		if strings.TrimSpace(r.Tool) == "" || strings.TrimSpace(r.HumanFlag) == "" ||
			len(r.Roots) == 0 || hasBlank(r.Roots) {
			continue
		}
		out = append(out, r)
	}
	return out
}

// VerbScopedApproval approves Tool only when its first subcommand is Verb.
type VerbScopedApproval struct {
	Tool string `json:"tool"`
	Verb string `json:"verb"`
	// Dirs restricts this approval to an invocation whose resolved justfile/
	// working directory falls under one of these project-root-relative
	// directory prefixes — the directory that `just`'s -f/--justfile (the
	// justfile's parent dir) or -d/--working-directory names, falling back to
	// the leaf's own cwd when neither flag is present. Normalized the same way
	// BuildtoolsConfig.ApprovedScriptDirs is (a leading/trailing "/" trimmed,
	// exactly one trailing "/" appended), so a prefix can never cross a
	// directory-name boundary (".../k3s" must not match a sibling
	// ".../k3s-evil").
	//
	// Empty (the default) means NO directory has been vetted for this entry.
	// For most verbs (build, test, lint, …) that is harmless and this field
	// need not be set at all — those verbs stay approved from any target,
	// exactly as before this field existed. But for a TARGET-SENSITIVE verb
	// name (buildtools.targetSensitiveVerbs — deploy and its siblings,
	// terraform and its siblings) empty Dirs means the entry can NEVER
	// approve: tc-mgb6's operator ruling ("make it target-aware") is that a
	// deploy/terraform verb-name allowlist entry MUST be restricted to a
	// known-safe justfile/target, and one that has not been given an explicit
	// Dirs list MUST fall back to Abstain rather than auto-allow every
	// justfile that happens to name a recipe "deploy" or "terraform" — the
	// tc-mgb6 defect was exactly that bare declaration approving
	// infrastructure/machines/monorepod's own Proxmox-host-level `terraform
	// apply` identically to a routine k3s cluster app deploy
	// (infrastructure/k3s/kinfra/justfile). A consumer restores the routine
	// case by declaring Dirs explicitly, e.g.
	// `{"tool":"just","verb":"deploy","dirs":["infrastructure/k3s/"]}`.
	Dirs []string `json:"dirs"`
}

// DefaultPath returns the XDG rules.json location:
// $XDG_CONFIG_HOME/claude-extended-tool-approver/rules.json, falling back to
// ~/.config/... when XDG_CONFIG_HOME is unset.
func DefaultPath() string {
	xdgCfg := os.Getenv("XDG_CONFIG_HOME")
	if xdgCfg == "" {
		home, _ := os.UserHomeDir()
		xdgCfg = filepath.Join(home, ".config")
	}
	return filepath.Join(xdgCfg, "claude-extended-tool-approver", "rules.json")
}

// Load reads and parses the config file, returning the full *Config so callers
// (factory.go) can inject the structured sub-configs. On an absent or malformed
// file it returns a zero *Config (every field empty), which makes all rules
// fall back to their base generic behavior — safe to deploy without the file.
func Load(path string) *Config {
	data, err := os.ReadFile(path)
	if err != nil {
		return &Config{}
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return &Config{}
	}
	cfg.KubeContexts = sanitizeKubeContexts(cfg.KubeContexts)
	cfg.Buildtools.RecipeRunners = sanitizeRecipeRunners(cfg.Buildtools.RecipeRunners)
	return &cfg
}

// Rule approves/blocks commands from a config file. Thread-safe after construction.
// Absent or malformed file: all inputs abstain.
type Rule struct {
	approved map[string]bool
	blocked  map[string]bool
}

// New constructs a Rule from the default XDG location:
// $XDG_CONFIG_HOME/claude-extended-tool-approver/rules.json
// Falls back to ~/.config/... when XDG_CONFIG_HOME is unset.
func New() *Rule {
	return NewFromFile(DefaultPath())
}

// NewFromFile constructs a Rule from an explicit path. Absent/malformed → no-op rule.
func NewFromFile(path string) *Rule {
	return NewFromConfig(Load(path))
}

// NewFromConfig constructs a Rule from an already-loaded *Config. Used by
// factory.go, which loads the config once and shares it across the config-rules,
// kubectl, and build-tools rules.
func NewFromConfig(cfg *Config) *Rule {
	if cfg == nil {
		cfg = &Config{}
	}
	r := &Rule{
		approved: make(map[string]bool, len(cfg.ApprovedCommands)),
		blocked:  make(map[string]bool, len(cfg.BlockedCommands)),
	}
	for _, cmd := range cfg.ApprovedCommands {
		r.approved[cmd] = true
	}
	for _, cmd := range cfg.BlockedCommands {
		r.blocked[cmd] = true
	}
	return r
}

func (r *Rule) Name() string { return "config-rules" }

func (r *Rule) Evaluate(input *hookio.HookInput) (hookio.RuleResult, error) {
	if input.ToolName != "Bash" {
		return hookio.NotApplicable()
	}
	parsed, err := hookio.LeavesOf(input)
	if err != nil {
		return hookio.RuleResult{}, fmt.Errorf("config-rules: read bash command: %w", err)
	}
	// First pass: a blocked leaf ANYWHERE in the compound is the most-restrictive
	// outcome and MUST win, so scan every leaf for a block BEFORE considering an
	// Approve. Returning Approve on an earlier approved leaf without this pass would
	// miss a blocked leaf that follows it (e.g. `mytool && my-self-apply`). This is
	// defense-in-depth for the direct-call entrypoint; the EvaluateHook path already
	// folds per-leaf to most-restrictive independently (tc-0j90a).
	for _, pc := range parsed {
		base := filepath.Base(pc.Executable)
		if r.blocked[base] {
			return hookio.RuleResult{
				Decision: hookio.Reject,
				Reason:   "config-rules: " + base + " is in blocked list",
				Module:   r.Name(),
			}, nil
		}
	}
	// Second pass: no leaf is blocked, so an approved leaf may Approve (an approved
	// leaf carrying inline env vars Abstains, unchanged).
	for _, pc := range parsed {
		base := filepath.Base(pc.Executable)
		if r.approved[base] {
			if len(pc.EnvVars) > 0 {
				return hookio.NotApplicable()
			}
			return hookio.RuleResult{
				Decision: hookio.Approve,
				Reason:   "config-rules: " + base + " is in approved list",
				Module:   r.Name(),
			}, nil
		}
	}
	return hookio.NotApplicable()
}

// SanitizeRecipeRunners is the load-time filter of buildtools.recipeRunners for a
// caller that builds the entries itself (the golden corpus rows): it drops every
// entry that approves nothing.
func SanitizeRecipeRunners(rs []RecipeRunner) []RecipeRunner { return sanitizeRecipeRunners(rs) }
