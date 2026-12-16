package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/pipeline"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

// deskConfigLoad and deskStoreOpen are the shared config/store seams for
// every command this packet implements (open, hide, unhide, wip, feedback,
// show, status, doctor, heartbeat, heartbeat-item) — mirroring run.go's own
// runConfigLoad/runStoreOpen convention (packet 6's own injectable-seam
// pattern), but declared once here rather than duplicated per file, since
// every command below needs the identical seam and this packet authors all
// of them together. Tests override these to inject a fixture config/store
// without touching the real $PG_DESK_CONFIG / $XDG_STATE_HOME/pg-desk/store.db.
var deskConfigLoad = func(ctx context.Context) (*config.Config, error) { return loadConfigForRepo(ctx) }

var deskStoreOpen = func() (*store.Store, error) { return store.Open(store.DefaultPath()) }

// deskStoreOpenReadPool is the store seam for the commands that must work on a
// store that has no schema yet: `status` and `doctor` (which report on it).
// It opens the existing store through the read-only pool (store.OpenReadPool,
// the same 3-connection pool serve reads /metrics through), so a status or
// doctor run never queues behind the writer's single connection, creates no
// schema and has no schema-version gate. It is deliberately a SEPARATE seam
// from deskStoreOpen: deskStoreOpen is shared by hide, wip, feedback, show,
// open, heartbeat and others, which open through store.Open (it creates a new
// store at schema 2 and refuses a retired one).
//
// A store file that does not exist yet is the one case that stays on
// store.OpenRaw: a read-only open refuses a missing file, while status and
// doctor report a never-run store as uninitialized (and OpenRaw has always
// created the empty file there). Every store that exists is read-only.
var deskStoreOpenReadPool = func() (*store.Store, error) {
	path := store.DefaultPath()
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return store.OpenRaw(path)
	}
	return store.OpenReadPool(path, 3)
}

// deskStoreOpenReadOnly is the store seam for the read-only verbs (`links`):
// it opens the existing store file without creating or writing
// anything, in any schema state. Deliberately separate from deskStoreOpen,
// whose store.Open creates the file and runs the migration ladder.
var deskStoreOpenReadOnly = func() (*store.Store, error) { return store.OpenReadOnly(store.DefaultPath()) }

// deskStoreOpenExisting is the store seam for a write that MUST NOT create the
// store: it opens the existing store file for writing (store.OpenExisting)
// and fails when the file is gone. The time stamp of `matter export` uses it,
// so a store moved aside between the export's read and its stamp is not
// recreated empty.
var deskStoreOpenExisting = func() (*store.Store, error) { return store.OpenExisting(store.DefaultPath()) }

// entityTypePR is the one entity type every command in this packet operates
// on — Phase 9 supports PR entities only (docs/behavior/pg-desk/README.md's
// "Scope" section); issue/thread commands are later phases.
const entityTypePR = "pr"

// Panel name constants, redeclared locally rather than imported from
// internal/interpret — mirroring internal/httpapi/server.go's own identical
// redeclaration (see that file's comment): this packet's Contract pins
// internal/store and internal/pipeline as Consumes, not internal/interpret,
// so the panel and ownership STRING VALUES a stored interpretation row
// carries are compared here as plain strings rather than importing
// packet 5's Go API. Values pinned verbatim from the 2026-09-25
// awaiting-owner/team/me taxonomy redesign.
const (
	panelTeamAwaitingOwner = "team_awaiting_owner"
	panelTeamAwaitingTeam  = "team_awaiting_team"
	panelTeamAwaitingMe    = "team_awaiting_me"
	panelMineAwaitingMe    = "mine_awaiting_me"
	panelMineAwaitingTeam  = "mine_awaiting_team"

	panelOtherAwaitingOwner = "other_awaiting_owner"
	panelOtherAwaitingTeam  = "other_awaiting_team"
	panelOtherAwaitingMe    = "other_awaiting_me"
)

// isNeedsAttentionPanel reports whether a non-mine PR's panel means the
// operator owes the next step: team_awaiting_me or other_awaiting_me.
func isNeedsAttentionPanel(panel string) bool {
	return panel == panelTeamAwaitingMe || panel == panelOtherAwaitingMe
}

// isTeamHalfPanel reports whether a panel belongs to the non-mine half of
// `open`: the team panels and the other panels.
func isTeamHalfPanel(panel string) bool {
	switch panel {
	case panelTeamAwaitingMe, panelTeamAwaitingTeam, panelTeamAwaitingOwner,
		panelOtherAwaitingMe, panelOtherAwaitingTeam, panelOtherAwaitingOwner:
		return true
	}
	return false
}

// ownershipMine and ownershipCoOwned mirror internal/interpret.Ownership's
// "acts as mine" values (see that package's Ownership.ActsAsMine) — again
// as plain strings, per this file's panel-constant comment above.
const (
	ownershipMine    = "mine"
	ownershipCoOwned = "co-owned"
)

// actsAsMine reports whether a stored interpretation row's Ownership value
// should be treated like the operator's own PR.
func actsAsMine(ownership string) bool {
	return ownership == ownershipMine || ownership == ownershipCoOwned
}

// Feedback disposition verdicts, redeclared locally for the same reason as
// the panel constants above — mirrors internal/interpret's
// DispositionOpen/DispositionWillFix/DispositionWontFix/DispositionNoAction
// (docs/behavior/pg-desk/feedback.md's pinned vocabulary).
const (
	dispositionOpen     = "open"
	dispositionWillFix  = "will-fix"
	dispositionWontFix  = "wont-fix"
	dispositionNoAction = "no-action"
)

func validDisposition(v string) bool {
	switch v {
	case dispositionOpen, dispositionWillFix, dispositionWontFix, dispositionNoAction:
		return true
	default:
		return false
	}
}

// outputEnvVar is pg-desk's own output-mode override [design "Human views
// and operator commands": "The PG_DESK_OUTPUT=json environment variable
// overrides the default text rendering"], mirroring the retired PR tool's PGPR_OUTPUT
// (the retired PR tool's internal/output.EnvVar).
const outputEnvVar = "PG_DESK_OUTPUT"

// resolveJSONOutput reports whether JSON output is selected: either the
// command's own --json flag, or outputEnvVar=json with no flag passed.
func resolveJSONOutput(flag bool) bool {
	if flag {
		return true
	}
	return strings.EqualFold(os.Getenv(outputEnvVar), "json")
}

// prURLNumberRE matches a PR URL's trailing /pull/<N> (with an optional
// trailing slash) — the GitHub PR-URL shape named by hide-unhide-wip.md's
// "<pr> MUST accept OWNER/REPO#N, a PR URL, or a bare number".
var prURLNumberRE = regexp.MustCompile(`/pull/(\d+)/?$`)

// parsePRNumber extracts the bare PR number from any of the three accepted
// forms: a bare number ("123"), "OWNER/REPO#123", or a PR URL ending
// "/pull/123". Phase 9 supports exactly one configured repository
// (docs/behavior/pg-desk/README.md's "Scope"), so the owner/repo portion of
// the first two forms is not used here — resolvePRRef below always
// resolves against the configured repository the reference names (the
// primary one when it names none), and rejects an unconfigured one.
func parsePRNumber(ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", fmt.Errorf("empty PR reference")
	}
	if n, err := strconv.Atoi(ref); err == nil && n > 0 {
		return strconv.Itoa(n), nil
	}
	if i := strings.LastIndexByte(ref, '#'); i >= 0 {
		if n, err := strconv.Atoi(ref[i+1:]); err == nil && n > 0 {
			return strconv.Itoa(n), nil
		}
	}
	if m := prURLNumberRE.FindStringSubmatch(ref); m != nil {
		return m[1], nil
	}
	return "", fmt.Errorf("cannot parse PR reference %q (want OWNER/REPO#N, a PR URL, or a bare number)", ref)
}

// prURLRepoRE matches the OWNER/REPO that immediately precedes a PR URL's
// trailing /pull/<N>.
var prURLRepoRE = regexp.MustCompile(`([^/]+)/([^/]+)/pull/\d+/?$`)

// namedPRRepo returns the "OWNER/REPO" a PR reference explicitly names, or ""
// when it names none (a bare number, or a "#N" with no owner/repo prefix).
// Only the "OWNER/REPO#N" and PR-URL forms name a repository.
func namedPRRepo(ref string) string {
	ref = strings.TrimSpace(ref)
	if m := prURLRepoRE.FindStringSubmatch(ref); m != nil {
		return m[1] + "/" + m[2]
	}
	if i := strings.LastIndexByte(ref, '#'); i > 0 {
		return strings.TrimSpace(ref[:i])
	}
	return ""
}

// resolvePRRef resolves a <pr> command-line argument to (repo, entityID).
// repo is the configured repository the
// reference names, else cfg.PrimaryRepo() (which --repo selects); resolving against the current working directory when
// no repo is configured at all (hide-unhide-wip.md's "or the current
// working directory resolves one") is out of scope for this phase, since a
// config with zero repos fails config.Load's own finalize() validation
// before any command here would even run.
//
// entityID is reconstructed as the FULL "<repo>#<n>" form, not the bare
// number parsePRNumber extracts — matching what the real gather pipeline
// actually writes into the entity/interpretation tables:
// internal/gather/gather.go's Gather takes entityID verbatim from
// pg-desk run's own CLI argument and passes it straight through to
// pg-connector's `pr show <entityID>`, and pg-connector's own PR-reference
// CLI convention requires the qualified owner/repo#N form (confirmed
// empirically against the live store — pg2-276sg). The writer side is
// authoritative here since gather/pg-connector's convention is fixed by a
// dependency this package does not control; this reader-side helper is
// the one that must match it, regardless of which of the three documented
// input forms (bare number / OWNER/REPO#N / URL) the caller passed — the
// owner/repo portion of the OWNER/REPO#N form is still not otherwise
// consulted for resolution (see parsePRNumber's doc comment): resolvePRRef
// always rebuilds the qualified id from cfg.PrimaryRepo() — but an
// explicit owner/repo that differs from the configured repository is
// rejected with an explicit error, never silently remapped (pg2-5eus1).
func resolvePRRef(cfg *config.Config, ref string) (repo, entityID string, err error) {
	if cfg == nil || len(cfg.Repos) == 0 {
		return "", "", fmt.Errorf("no repository configured")
	}
	n, err := parsePRNumber(ref)
	if err != nil {
		return "", "", err
	}
	repo = cfg.PrimaryRepo()
	// An explicit OWNER/REPO (from OWNER/REPO#N or a PR URL) resolves against
	// that repository when it is configured and MUST be rejected when it is
	// not, rather than silently resolved against the primary one (that would
	// read, and may hydrate into the real store, a DIFFERENT repo's PR with
	// the same number). GitHub owner/repo names are case-insensitive.
	if named := namedPRRepo(ref); named != "" {
		configured, ok := cfg.ConfiguredRepo(named)
		if !ok {
			return "", "", fmt.Errorf("PR reference %q names repository %q, which is not configured (configured: %s)", ref, named, strings.Join(cfg.RepoRemotes(), ", "))
		}
		repo = configured
	}
	return repo, repo + "#" + n, nil
}

// installIssueGate installs the delivery gate (INV-ICD-16) on st: every issue
// entity appends no change_log row until it is watched. Every production
// store-open path calls it (directly, or through openDeskStore, openRunStore
// and openGatedStore), so no write reaches change_log around the gate.
func installIssueGate(st *store.Store, cfg *config.Config) {
	pipeline.InstallIssueGate(st, cfg)
}

// openGatedStore opens through open and installs the gate. The gate's scope
// no longer depends on the configuration, so it is installed even when the
// configuration cannot be loaded; a verb that needs the config fails on its
// own.
func openGatedStore(open func() (*store.Store, error)) (*store.Store, error) {
	st, err := open()
	if err != nil {
		return nil, err
	}
	installIssueGate(st, nil)
	return st, nil
}

// openDeskStore is deskStoreOpen plus the delivery gate; every desk verb that
// can append a change_log row opens through it.
func openDeskStore() (*store.Store, error) { return openGatedStore(deskStoreOpen) }

// openRunStore is runStoreOpen plus the delivery gate, for a command that has
// already loaded cfg.
func openRunStore(cfg *config.Config) (*store.Store, error) {
	st, err := runStoreOpen()
	if err != nil {
		return nil, err
	}
	installIssueGate(st, cfg)
	return st, nil
}
