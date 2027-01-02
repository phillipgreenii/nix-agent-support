package beads

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"
)

// idPattern matches bd issue ids: alphanumerics plus `.`, `_`, `-` (hierarchical
// ids like pg2-abc.1 included). Non-bead item ids never match: a PR item's id
// is `owner/repo#N` (contains `/` and `#`) and a heartbeat/tick item's id is an
// RFC3339 timestamp (contains `:`).
var idPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// IsID reports whether id has the shape of a bd issue id. It is the cheap,
// local kind check for "could this item be a bead at all": bd itself only
// ever mints ids of this shape, so a false result proves the item is not a
// bead (PR, heartbeat, ...), while a true result only means a bd lookup is
// worth attempting. It also keeps an id from being read as a flag by bd.
func IsID(id string) bool { return idPattern.MatchString(id) }

// Issue is the subset of a bd issue pg-router reads. Metadata is left as a generic
// map (bd serializes merge-request fields like author/repo/pr_number into it).
type Issue struct {
	ID        string         `json:"id"`
	Title     string         `json:"title"`
	Status    string         `json:"status"`
	Type      string         `json:"issue_type"`
	Parent    string         `json:"parent"`
	Labels    []string       `json:"labels"`
	Metadata  map[string]any `json:"metadata"`
	CreatedBy string         `json:"created_by"` // bd attributes creation to BEADS_ACTOR; lets a dispatch claim only its own new beads
	// Assignee is the bd assignee (the claiming actor) on `bd show --json`; ""
	// when unassigned. The orphan reconcile unclaims only a bead still assigned to
	// the role's own actor (INV-CCH-18).
	Assignee string `json:"assignee"`
	// DeferUntil is bd's defer_until: an RFC3339 timestamp while the bead is
	// deferred until a date, "" when absent or null. Read it with
	// DeferredUntilAfter, which fails open on a value that does not parse.
	DeferUntil string `json:"defer_until"`
	// ClosedAt is bd's closed_at (RFC3339) and CloseReason its close_reason; both
	// "" on an open issue. The review pre-fetch reads them to find the most
	// recent review item that actually reviewed a head.
	ClosedAt    string `json:"closed_at"`
	CloseReason string `json:"close_reason"`
	// Priority is bd's priority (0 is the highest); a support-request is filed
	// at its work bead's. Description is the bead's body, which the repeat
	// check reads from an earlier support-request.
	Priority    int    `json:"priority"`
	Description string `json:"description"`
	// Dependencies is bd's dependencies array AS `bd show --json` shapes it
	// (full issues, each with its dependency_type). It is meaningful ONLY on an
	// Issue read through ShowObj: `bd ready`/`bd list` shape the same key as
	// edge records, which decode into this type with every field empty, so a
	// reader MUST NOT infer anything from Dependencies of an Issue that came
	// from Ready or List. Only the fields below are declared: any other field
	// of either shape (the edge records' metadata is a STRING, a show
	// dependency's is not) would make decodeMany fail for every list read.
	Dependencies []Dependency `json:"dependencies"`
}

// Dependency is the part of one bd dependency this module reads, as `bd show
// --json` shapes it: the depended-on issue's id and status, and the kind of
// edge. See Issue.Dependencies for why nothing else is declared.
type Dependency struct {
	ID             string `json:"id"`
	Status         string `json:"status"`
	DependencyType string `json:"dependency_type"`
}

// blocksType is bd's dependency_type for an ordering edge ("parent-child" and
// the other kinds never block).
const blocksType = "blocks"

// HasOpenBlocker reports whether the issue has a `blocks` dependency on an
// issue that is not closed. Only meaningful for an Issue read by ShowObj (see
// Issue.Dependencies).
func (i Issue) HasOpenBlocker() bool {
	for _, d := range i.Dependencies {
		if d.DependencyType == blocksType && d.ID != "" && d.Status != "closed" {
			return true
		}
	}
	return false
}

// DeferredUntilAfter reports whether defer_until is set and later than now. An
// absent value, or one that does not parse as RFC3339, is NOT deferred: every
// reader of this treats an unreadable value as "proceed" (fail open).
func (i Issue) DeferredUntilAfter(now time.Time) bool {
	if i.DeferUntil == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339, i.DeferUntil)
	return err == nil && t.After(now)
}

// HasLabel reports whether the issue carries the given label.
func (i Issue) HasLabel(label string) bool {
	return slices.Contains(i.Labels, label)
}

// ShowObj runs `bd show <id> --json` and normalizes bd's output: the
// `{"data":[<issue>]}` envelope as well as the legacy bare array/object forms.
func ShowObj(ctx context.Context, r Runner, id string) (Issue, error) {
	out, err := r.Run(ctx, "show", id, "--json")
	if err != nil {
		return Issue{}, err
	}
	return decodeOne([]byte(out))
}

// IsNotFound reports whether err is bd's answer that the issue does not exist
// ("Issue <id> not found", exit status non-zero), as opposed to a failure to
// reach or run bd, which says nothing about whether the bead exists.
func IsNotFound(err error) bool {
	var ee *ExitError
	return errors.As(err, &ee) && ee.Code != 0 && strings.Contains(strings.ToLower(ee.Stderr), "not found")
}

// Ready runs `bd ready <args...> --json --limit 0` and returns the issues.
// bd wraps the result in a `{"data":[...]}` envelope (see unwrapData); a null /
// empty / unparseable payload yields an empty slice.
func Ready(ctx context.Context, r Runner, args ...string) ([]Issue, error) {
	full := append(append([]string{"ready"}, args...), "--json", "--limit", "0")
	out, err := r.Run(ctx, full...)
	if err != nil {
		return nil, err
	}
	return decodeMany([]byte(out)), nil
}

// List runs `bd list <args...> --json --limit 0` and returns the issues. Used to
// snapshot the store before/after a dispatch; pass `--all` to include closed so a
// bead the worker created and then closed is still seen. Decodes the same
// `{"data":[...]}` envelope as Ready; a null / empty payload yields an empty slice.
func List(ctx context.Context, r Runner, args ...string) ([]Issue, error) {
	full := append(append([]string{"list"}, args...), "--json", "--limit", "0")
	out, err := r.Run(ctx, full...)
	if err != nil {
		return nil, err
	}
	return decodeMany([]byte(out)), nil
}

// Status returns the issue's current status ("" if unset).
func Status(ctx context.Context, r Runner, id string) (string, error) {
	iss, err := ShowObj(ctx, r, id)
	if err != nil {
		return "", err
	}
	return iss.Status, nil
}

// Unclaim returns a bead to the open pool: `bd update <id> --status=open --assignee=`.
func Unclaim(ctx context.Context, r Runner, id string) error {
	_, err := r.Run(ctx, "update", id, "--status=open", "--assignee=")
	if err != nil {
		return fmt.Errorf("unclaim %s: %w", id, err)
	}
	return nil
}

// guardStaleExit is the exit code bd update returns when every failure was a
// stale --if-assignee/--if-status guard: the precondition no longer held and
// nothing was written (another actor won the race).
const guardStaleExit = 13

// IsGuardStale reports whether err is bd's "guard no longer held" refusal (exit
// 13 from an update carrying --if-assignee/--if-status). It is NOT a failure of
// bd itself: the claim changed hands between the read and the write, so a retry
// of the same guard is pointless.
func IsGuardStale(err error) bool {
	var ee interface{ ExitCode() int } // *ExitError, or a raw *exec.ExitError
	return errors.As(err, &ee) && ee.ExitCode() == guardStaleExit
}

// heldGuard reads the bead and, when it is in_progress under a named assignee,
// returns the bd update guard flags that make a release of that exact claim
// pass bd's claim guard: bd 1.3.1 refuses an unguarded `--assignee=` overwrite
// of another actor's in_progress claim ("cannot reassign ... held by ...";
// pg2-qyc3h), and `bd reclaim` would also rob a live worker whose lease merely
// lapsed (pg2-7gtae), so the release is conditioned on the claim still being
// the observed one: `--if-assignee <holder> --if-status in_progress`. A bead
// that is not in_progress under a named assignee, or that cannot be read, gets
// no guard (the legacy unguarded update, which the claim guard does not refuse
// for an unassigned bead).
//
// A CLOSED bead is never released: the release writes --status=open, which
// would reopen a bead another agent closed after the dispatch (losing its close
// reason and closed_at). heldGuard reports that as closed=true and the caller
// writes nothing.
func heldGuard(ctx context.Context, r Runner, id string) (guard []string, closed bool) {
	iss, err := ShowObj(ctx, r, id)
	if err != nil {
		return nil, false
	}
	return guardOf(iss), isClosed(iss)
}

// isClosed reports whether a release (--status=open) must skip iss.
func isClosed(iss Issue) bool { return iss.Status == "closed" }

// guardOf is heldGuard for a bead the caller has already read: the guard flags
// of an in_progress bead under a named assignee, nil otherwise.
func guardOf(iss Issue) []string {
	if iss.Status != "in_progress" || iss.Assignee == "" {
		return nil
	}
	return []string{"--if-assignee", iss.Assignee, "--if-status", "in_progress"}
}

// UnclaimHeld is Unclaim for a bead whose holder may be another actor (the
// session that held it is gone): `bd update <id> --status=open --assignee=`
// plus the guard flags of heldGuard.
func UnclaimHeld(ctx context.Context, r Runner, id string) error {
	guard, closed := heldGuard(ctx, r, id)
	if closed {
		slog.Info("release skipped: the bead was closed meanwhile", "bead", id)
		return nil
	}
	args := append([]string{"update", id, "--status=open", "--assignee="}, guard...)
	if _, err := r.Run(ctx, args...); err != nil {
		slog.Error("release of a dead session's claim failed; the bead keeps its claim",
			"bead", id, "guard_stale", IsGuardStale(err), "err", err)
		return fmt.Errorf("unclaim %s: %w", id, err)
	}
	return nil
}

// minSessionIDPrefix is the shortest prefix of a Claude session id that still
// attributes a claim to that session: the first UUID group, which a session
// that shortens its own id keeps.
const minSessionIDPrefix = 8

// HeldBySession reports whether iss is an in_progress bead whose claim is
// provably the work of one session: its assignee is the role's own actor, or
// it is "<claude session id>-<suffix>" (the session derived its own actor from
// its id, as the beads-lifecycle rules tell it to), also with the id shortened
// to its first UUID group. An actor with no session id in it (review-<bead>,
// <bead>-feedback, a bare "-worker") proves nothing and reports false: the
// claim is then a peer's as far as the handler can tell.
func HeldBySession(iss Issue, roleActor, claudeSessionID string) bool {
	if iss.Status != "in_progress" || iss.Assignee == "" {
		return false
	}
	if roleActor != "" && iss.Assignee == roleActor {
		return true
	}
	sid := claudeSessionID
	if len(sid) < minSessionIDPrefix {
		return false
	}
	return strings.HasPrefix(iss.Assignee, sid+"-") || strings.HasPrefix(iss.Assignee, sid[:minSessionIDPrefix]+"-")
}

// UnclaimObserved is UnclaimHeld for a bead the caller has already read: the
// guard comes from iss (no second read), so the release only lands if the claim
// is still the one the caller observed. A stale guard (IsGuardStale) means the
// claim changed hands; nothing was written and the caller decides what that
// means.
func UnclaimObserved(ctx context.Context, r Runner, iss Issue) error {
	if isClosed(iss) {
		slog.Info("release skipped: the bead is closed", "bead", iss.ID)
		return nil
	}
	args := append([]string{"update", iss.ID, "--status=open", "--assignee="}, guardOf(iss)...)
	if _, err := r.Run(ctx, args...); err != nil {
		return fmt.Errorf("unclaim %s: %w", iss.ID, err)
	}
	return nil
}

// ReopenReview re-opens a closed review-pr bead and refreshes its review target:
// `bd update <id> --status=open --set-metadata head_sha=<new> --set-metadata
// branch=<new> --set-metadata ownership=<new> --assignee=`. Overwriting
// head_sha/branch is essential — the review worker checks out
// metadata.head_sha, so reopening WITHOUT refreshing it would re-review the
// same old commit forever (the ACL reopens only on head advance). Refreshing
// ownership matters too (pg2-ynhr.5): the review prompt's mine/co-owned vs.
// team branch reads this metadata, and an ownership transition (e.g. a team PR
// becoming co-owned between review cycles) must not leave a stale value behind
// — mirroring the legacy beadsbridge's EnsureDraftReviewMineLabel handling of
// the same transition. Clearing the assignee returns the bead to the pool for
// a fresh worker. --set-metadata is a per-key merge, so the numeric
// pr_number/repo keys are preserved, so the bead keeps identifying
// repo#number.
func ReopenReview(ctx context.Context, r Runner, id, headSHA, branch, ownership string) error {
	_, err := r.Run(ctx, "update", id, "--status=open",
		"--set-metadata", "head_sha="+headSHA,
		"--set-metadata", "branch="+branch,
		"--set-metadata", "ownership="+ownership,
		"--assignee=")
	if err != nil {
		return fmt.Errorf("reopen review-pr %s: %w", id, err)
	}
	return nil
}

// AddHuman flags a bead for a human: `bd update <id> --add-label human`.
func AddHuman(ctx context.Context, r Runner, id string) error {
	_, err := r.Run(ctx, "update", id, "--add-label", "human")
	if err != nil {
		return fmt.Errorf("add-human %s: %w", id, err)
	}
	return nil
}

// Label vocabulary (bead pg2-ikkpk; docs/guides/bead-label-vocabulary.md and ADR
// 0105 in nix-agent-support). The single WRITE label per role. A bead handed to
// the operator because automation could not resolve it carries the pair human +
// attention; the escalated marker is dropped in the SAME update.
const (
	LabelEscalated = "escalated"
	LabelAttention = "attention"
)

// HumanLabels is the HUMAN_LABELS set (docs/guides/bead-label-vocabulary.md, ADR
// 0105): every label that marks a bead as waiting on a person. A bead carrying
// any of them is excluded from the escalation handler's queue (LV-5).
var HumanLabels = []string{LabelAttention, "human-focus", "human-focus-required", LabelHuman}

// HandToHuman hands a bead to the operator: ONE
// `bd update <id> --add-label human --add-label attention --remove-label
// escalated [--remove-label <extra>]...` call. It is the Go form of the
// hand-to-human command (packages/hand-to-human) and MUST stay equivalent to
// it: the adds are in the SAME call as the removal, so the bead never carries
// neither the escalated nor the human labels (a bead with neither is visible to
// the normal work queues). Removing a label the bead does not carry is a no-op
// on bd's side. extraRemove lists further labels to drop in the same call (for
// example needs-split-review); human, attention and a repeated escalated are
// ignored.
func HandToHuman(ctx context.Context, r Runner, id string, extraRemove ...string) error {
	args := []string{"update", id, "--add-label", LabelHuman, "--add-label", LabelAttention, "--remove-label", LabelEscalated}
	seen := map[string]bool{LabelHuman: true, LabelAttention: true, LabelEscalated: true}
	for _, l := range extraRemove {
		if seen[l] {
			continue
		}
		seen[l] = true
		args = append(args, "--remove-label", l)
	}
	if _, err := r.Run(ctx, args...); err != nil {
		return fmt.Errorf("hand-to-human %s: %w", id, err)
	}
	return nil
}

// DefaultParkNote is the comment AddHumanAndUnclaim writes when its caller
// supplied none, so no park of a bead as human is ever silent.
const DefaultParkNote = "Handler park note: this bead was parked as human by the pg-router-ccpool-handler, not by a person; " +
	"no person-question was identified. This is resume-or-land work, not a decision."

// AddHumanAndUnclaim flags a bead for a human AND releases its claim in ONE
// write: `bd update <id> --add-label human --remove-label escalated --status=open --assignee=`
// (escalated goes in the SAME call, so the park never leaves a bead carrying both
// escalated and human: bead pg2-n7pufu). For a
// session that is gone: the human label keeps the bead out of every retry
// queue, and the cleared assignee keeps it from staying in_progress under a
// session that no longer exists (pg2-0fsuu). One call, so a bd hiccup cannot
// land the label without the release or the reverse.
//
// The park note (why the bead was parked, where its drain worktree is) is
// written first, through the same runner, as a bd comment, so the moment the
// label makes the bead visible to the human queue the explanation is already
// on it (bead pg2-78mxs). An empty note is replaced by DefaultParkNote: the
// park is never silent. A comment that fails is logged and does NOT stop the
// label-and-release update, which is the pg2-0fsuu invariant; a failed update
// is logged too and returned.
func AddHumanAndUnclaim(ctx context.Context, r Runner, id, note string) error {
	return addHumanAndUnclaim(ctx, r, id, note, nil)
}

// AddHumanAndUnclaimHeld is AddHumanAndUnclaim for a bead whose claim may be
// held by ANOTHER actor (the session that held it is gone): the release is
// guarded with `--if-assignee <holder> --if-status in_progress` (see
// heldGuard) so bd's claim guard accepts it. A guard that has gone stale (the
// claim changed hands since the read) writes nothing and is returned; see
// IsGuardStale.
func AddHumanAndUnclaimHeld(ctx context.Context, r Runner, id, note string) error {
	guard, closed := heldGuard(ctx, r, id)
	if closed {
		slog.Info("park skipped: the bead was closed meanwhile", "bead", id)
		return nil
	}
	return addHumanAndUnclaim(ctx, r, id, note, guard)
}

func addHumanAndUnclaim(ctx context.Context, r Runner, id, note string, guard []string) error {
	if strings.TrimSpace(note) == "" {
		note = DefaultParkNote
	}
	noteErr := Comment(ctx, r, id, note)
	if noteErr != nil {
		slog.Error("park note not written; parking the bead anyway", "bead", id, "err", noteErr)
	}
	args := append([]string{"update", id, "--add-label", "human", "--remove-label", "escalated", "--status=open", "--assignee="}, guard...)
	if _, err := r.Run(ctx, args...); err != nil {
		slog.Error("park: add human and release failed; the bead keeps its claim",
			"bead", id, "guarded", len(guard) > 0, "guard_stale", IsGuardStale(err), "err", err)
		return fmt.Errorf("add-human-and-unclaim %s: %w", id, err)
	}
	if noteErr != nil {
		// A bd store that was too slow for the first comment (the park is
		// usually written under load) is often back by the time the update
		// returned: one retry so a parked bead is not left without the note
		// that says why, which session left it and where its worktree is.
		if err := Comment(ctx, r, id, note); err != nil {
			slog.Error("park note not written after the park either; the bead carries no explanation", "bead", id, "err", err)
		}
	}
	return nil
}

// DefaultEscalateNote is the comment EscalateAndUnclaimHeld writes when its
// caller supplied none, so no escalation is ever silent.
const DefaultEscalateNote = "Handler findings: this bead was escalated by the pg-router-ccpool-handler because its session ended " +
	"before finishing it. No person-question was identified; the escalation-triager decides what happens next."

// EscalateAndUnclaimHeld hands a bead whose session is gone to the escalation
// path AND releases its claim in ONE write:
// `bd update <id> --add-label escalated --status=open --assignee=` plus the
// guard flags of heldGuard. It never adds `human`: only the escalation-triager
// hands a bead to a person. The findings comment is written first so the
// explanation is on the bead before the label makes it visible to the triager;
// an empty note is replaced by DefaultEscalateNote. A failed comment is logged
// and does not stop the update (retried once after it); a failed update is
// logged and returned.
func EscalateAndUnclaimHeld(ctx context.Context, r Runner, id, note string) error {
	guard, closed := heldGuard(ctx, r, id)
	if closed {
		slog.Info("escalation skipped: the bead was closed meanwhile", "bead", id)
		return nil
	}
	return escalateAndUnclaim(ctx, r, id, note, func() []string { return guard })
}

// EscalateAndUnclaim is EscalateAndUnclaimHeld for a bead whose claim the
// caller itself holds: the release is unguarded, like AddHumanAndUnclaim.
func EscalateAndUnclaim(ctx context.Context, r Runner, id, note string) error {
	return escalateAndUnclaim(ctx, r, id, note, func() []string { return nil })
}

func escalateAndUnclaim(ctx context.Context, r Runner, id, note string, guardFn func() []string) error {
	if strings.TrimSpace(note) == "" {
		note = DefaultEscalateNote
	}
	noteErr := Comment(ctx, r, id, note)
	if noteErr != nil {
		slog.Error("findings comment not written; escalating the bead anyway", "bead", id, "err", noteErr)
	}
	guard := guardFn()
	args := append([]string{"update", id, "--add-label", LabelEscalated, "--status=open", "--assignee="}, guard...)
	if _, err := r.Run(ctx, args...); err != nil {
		slog.Error("escalate: add escalated and release failed; the bead keeps its claim",
			"bead", id, "guarded", len(guard) > 0, "guard_stale", IsGuardStale(err), "err", err)
		return fmt.Errorf("escalate-and-unclaim %s: %w", id, err)
	}
	if noteErr != nil {
		if err := Comment(ctx, r, id, note); err != nil {
			slog.Error("findings comment not written after the escalation either; the bead carries no explanation", "bead", id, "err", err)
		}
	}
	return nil
}

// AddLabel adds an arbitrary label: `bd update <id> --add-label <label>`.
func AddLabel(ctx context.Context, r Runner, id, label string) error {
	_, err := r.Run(ctx, "update", id, "--add-label", label)
	if err != nil {
		return fmt.Errorf("add-label %s %s: %w", id, label, err)
	}
	return nil
}

// RemoveLabel removes an arbitrary label: `bd update <id> --remove-label <label>`.
// Removing a label the bead does not carry is a no-op on bd's side.
func RemoveLabel(ctx context.Context, r Runner, id, label string) error {
	_, err := r.Run(ctx, "update", id, "--remove-label", label)
	if err != nil {
		return fmt.Errorf("remove-label %s %s: %w", id, label, err)
	}
	return nil
}

// HasLabel reads the bead via `bd show <id> --json` and reports whether it
// carries the given label.
func HasLabel(ctx context.Context, r Runner, id, label string) (bool, error) {
	iss, err := ShowObj(ctx, r, id)
	if err != nil {
		return false, err
	}
	return iss.HasLabel(label), nil
}

// unwrapData peels bd's response envelope. bd >=1.0.x wraps every `--json`
// payload as `{"data": <array-or-object>, "schema_version": N}`; older bd (and
// the bash original this was ported from) emitted a bare top-level array/object.
// If b is an envelope carrying a "data" key, its raw value is returned;
// otherwise b is returned unchanged so the legacy bare shapes still decode.
// Decoupling this peel from the array/object decode keeps decodeMany/decodeOne
// tolerant of both the enveloped and bare forms (pg2-ygbt).
func unwrapData(b []byte) []byte {
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	// A bare top-level array fails to unmarshal into a struct (err != nil) and is
	// returned as-is. A bare object without a "data" key unmarshals fine but
	// leaves Data empty, so it too is returned unchanged.
	if err := json.Unmarshal(b, &env); err == nil && len(env.Data) > 0 {
		return env.Data
	}
	return b
}

func decodeOne(b []byte) (Issue, error) {
	b = unwrapData(b)
	var arr []Issue
	if err := json.Unmarshal(b, &arr); err == nil {
		if len(arr) > 0 {
			return arr[0], nil
		}
		return Issue{}, nil
	}
	var one Issue
	if err := json.Unmarshal(b, &one); err != nil {
		return Issue{}, fmt.Errorf("decode issue: %w", err)
	}
	return one, nil
}

// Comment adds a comment to a bead: `bd comment <id> <text>`.
func Comment(ctx context.Context, r Runner, id, text string) error {
	_, err := r.Run(ctx, "comment", id, text)
	if err != nil {
		return fmt.Errorf("comment %s: %w", id, err)
	}
	return nil
}

func decodeMany(b []byte) []Issue {
	b = unwrapData(b)
	var arr []Issue
	if err := json.Unmarshal(b, &arr); err == nil {
		return arr
	}
	return nil
}
