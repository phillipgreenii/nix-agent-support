package beads

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
)

// Split-triage labels (bead pg2-47rsh). LabelNeedsSplitReview lives in
// budgetstop.go; these are the outcome markers the split-triage role writes.
const (
	LabelWasSplit        = "was-split"
	LabelSplitFromPrefix = "split-from:"
	LabelHuman           = "human"
)

// SplitChild is one self-contained child of a split. Every field arrives from
// the triage session as DATA (JSON on the split subcommand's stdin) and is
// handed to bd as a single argv element -- never through a shell -- so bead
// text cannot inject commands.
type SplitChild struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Acceptance  string `json:"acceptance"`
	Priority    string `json:"priority,omitempty"` // bd -p value; "" keeps bd's default
	Type        string `json:"type,omitempty"`     // bd --type value; "" => task
}

// UnmarshalJSON accepts priority as a JSON number (4) or a string ("4", "P4"),
// normalising it to the string form bd -p takes. An unusable priority fails
// the decode, so a bad plan is refused before any child is created.
func (c *SplitChild) UnmarshalJSON(b []byte) error {
	type plain SplitChild
	aux := struct {
		*plain
		Priority json.RawMessage `json:"priority"`
	}{plain: (*plain)(c)}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	c.Priority = ""
	raw := strings.TrimSpace(string(aux.Priority))
	if raw == "" || raw == "null" {
		return nil
	}
	var s string
	if strings.HasPrefix(raw, `"`) {
		if err := json.Unmarshal(aux.Priority, &s); err != nil {
			return fmt.Errorf("child priority: %w", err)
		}
	} else {
		s = raw // a JSON number; checked below
	}
	c.Priority = s
	return checkPriority(c.Priority)
}

// checkPriority accepts "" (bd's default) or a bd -p value: 0-4 or P0-P4.
func checkPriority(p string) error {
	switch p {
	case "", "0", "1", "2", "3", "4", "P0", "P1", "P2", "P3", "P4":
		return nil
	}
	return fmt.Errorf("invalid child priority %q: want a number 0-4 or a string 0-4/P0-P4", p)
}

// SplitPlan is the triage session's decomposition decision.
type SplitPlan struct {
	Rationale string       `json:"rationale"`
	Children  []SplitChild `json:"children"`
}

// Validate rejects a plan that is not a real decomposition: fewer than two
// children, or a child that is not self-contained (title, description and
// acceptance criteria all required).
func (p SplitPlan) Validate() error {
	if len(p.Children) < 2 {
		return fmt.Errorf("a split needs at least 2 children, got %d", len(p.Children))
	}
	for i, c := range p.Children {
		if err := checkPriority(c.Priority); err != nil {
			return fmt.Errorf("child %d (%s): %w", i+1, c.Title, err)
		}
		switch {
		case strings.TrimSpace(c.Title) == "":
			return fmt.Errorf("child %d: title is required", i+1)
		case strings.TrimSpace(c.Description) == "":
			return fmt.Errorf("child %d (%s): description is required (children must be self-contained)", i+1, c.Title)
		case strings.TrimSpace(c.Acceptance) == "":
			return fmt.Errorf("child %d (%s): acceptance criteria are required", i+1, c.Title)
		}
	}
	return nil
}

// childLabels derives a child's labels from its parent: the parent's labels
// minus everything that is the PARENT's own state (stop history, split-review
// and outcome markers, every HUMAN_LABELS member and escalated (docs/guides/bead-label-vocabulary.md), an earlier split-from), plus
// split-from:<parent>. Dropping the budget-stop:* labels is what keeps a child
// from inheriting the parent's stop count.
func childLabels(parent Issue) []string {
	var out []string
	for _, l := range parent.Labels {
		switch {
		case strings.HasPrefix(l, BudgetStopLabelPrefix),
			strings.HasPrefix(l, LabelSplitFromPrefix),
			l == LabelNeedsSplitReview, l == LabelWasSplit, l == LabelEscalated,
			slices.Contains(HumanLabels, l):
			continue
		}
		out = append(out, l)
	}
	return append(out, LabelSplitFromPrefix+parent.ID)
}

// releaseIfClaimed returns a still-claimed parent to the pool in ONE bd update
// (status open + assignee cleared); a parent that is not in_progress is left
// alone. The split runs as the split-triager's actor while the claim belongs to
// the drain worker's, which bd 1.3.1 refuses to overwrite unguarded (pg2-qyc3h),
// so the update carries the guard of the claim already read. A stale guard means
// the claim changed hands after that read: nothing is released and that is not a
// failure.
func releaseIfClaimed(ctx context.Context, r Runner, iss Issue) error {
	if iss.Status != "in_progress" {
		return nil
	}
	err := UnclaimObserved(ctx, r, iss)
	if IsGuardStale(err) {
		slog.Info("split-triage: the parent's claim changed hands; release skipped", "bead", iss.ID)
		return nil
	}
	return err
}

// ApplySplit executes a SPLITTABLE decision on parentID and returns the new
// child ids. Order matters: the needs-split-review label is removed LAST,
// because its removal is the split-triage completion signal (complete.Tracker)
// and the session may be torn down the moment it is seen.
//
//  1. refuse a closed parent, one already split, or one that is itself a split
//     child (no second round);
//  2. create each child (labels per childLabels, so no stop-count inheritance);
//  3. wire parent blocked-by child -- `bd dep add <parent> <child>`, blocked id
//     first, default blocks type -- and verify with `bd dep list <parent>`;
//  4. mark the parent was-split, comment the decomposition, release a held
//     claim, then remove needs-split-review.
//
// If anything fails after children were created, the parent is failed safe to
// a human (human added, needs-split-review removed, comment naming the created
// children) so the session never loops back into the split path.
func ApplySplit(ctx context.Context, r Runner, parentID string, plan SplitPlan) ([]string, error) {
	return ApplySplitFiling(ctx, r, parentID, plan, nil)
}

// ApplySplitFiling is ApplySplit whose failure after children were created files
// a support-request (cause split-failed, operator rung) through FileStop when f
// is not nil, instead of writing the labels of before: the failed-safe parent is
// blocked by the request, its claim released after the read-back and
// needs-split-review removed last. A nil f is ApplySplit.
func ApplySplitFiling(ctx context.Context, r Runner, parentID string, plan SplitPlan, f *SplitFiling) ([]string, error) {
	if err := plan.Validate(); err != nil {
		return nil, err
	}
	parent, err := ShowObj(ctx, r, parentID)
	if err != nil {
		return nil, fmt.Errorf("read parent %s: %w", parentID, err)
	}
	if parent.ID == "" {
		parent.ID = parentID
	}
	if reason := splitRefusal(parent); reason != "" {
		return nil, fmt.Errorf("refusing to split %s: %s", parentID, reason)
	}
	labels := childLabels(parent)
	var ids []string
	fail := func(err error) ([]string, error) {
		labelWrite := func(ctx context.Context) error {
			msg := fmt.Sprintf("split-triage failed after creating children [%s]: %v; escalated to human", strings.Join(ids, ", "), err)
			_ = HandToHuman(ctx, r, parentID)
			_ = Comment(ctx, r, parentID, msg)
			if rerr := releaseIfClaimed(ctx, r, parent); rerr != nil {
				slog.Error("split-triage: release of the failed-safe parent's claim failed", "bead", parentID, "err", rerr)
			}
			_ = RemoveLabel(ctx, r, parentID, LabelNeedsSplitReview)
			return nil
		}
		if f == nil {
			_ = labelWrite(ctx)
			return ids, fmt.Errorf("%w (parent %s failed safe to human)", err, parentID)
		}
		out, ferr := FileStop(ctx, r, f.stopInput(r, parentID, CauseSplitFailed, splitFailedContent(plan, ids, err), labelWrite,
			"split-triage failed after creating children: "+Bound(err.Error())))
		switch {
		case ferr != nil:
			slog.Error("split-triage: could not file the split-failed request", "bead", parentID, "err", ferr)
			return ids, fmt.Errorf("%w (parent %s: %v)", err, parentID, ferr)
		case out.Reported() && out.ClaimErr != nil:
			return ids, fmt.Errorf("%w (parent %s blocked by %s; its release failed: %v)", err, parentID, out.Request, out.ClaimErr)
		case out.Reported():
			return ids, fmt.Errorf("%w (parent %s blocked by support-request %s)", err, parentID, out.Request)
		}
		return ids, fmt.Errorf("%w (parent %s failed safe to human)", err, parentID)
	}
	for _, c := range plan.Children {
		typ := c.Type
		if typ == "" {
			typ = "task"
		}
		args := []string{
			"create", "--title=" + c.Title, "--description=" + c.Description,
			"--acceptance=" + c.Acceptance, "--labels=" + strings.Join(labels, ","),
			"--type=" + typ, "--silent",
		}
		if c.Priority != "" {
			args = append(args, "--priority="+c.Priority)
		}
		out, err := r.Run(ctx, args...)
		if err != nil {
			return fail(fmt.Errorf("create child %q: %w", c.Title, err))
		}
		id := strings.TrimSpace(out)
		if id == "" {
			return fail(fmt.Errorf("create child %q returned no id", c.Title))
		}
		ids = append(ids, id)
	}
	for _, id := range ids {
		if _, err := r.Run(ctx, "dep", "add", parentID, id); err != nil {
			return fail(fmt.Errorf("wire %s blocked-by %s: %w", parentID, id, err))
		}
	}
	if err := verifyBlockedBy(ctx, r, parentID, ids); err != nil {
		return fail(err)
	}
	if err := AddLabel(ctx, r, parentID, LabelWasSplit); err != nil {
		return fail(err)
	}
	if err := Comment(ctx, r, parentID, splitComment(plan, ids)); err != nil {
		return fail(err)
	}
	if err := releaseIfClaimed(ctx, r, parent); err != nil {
		return fail(err)
	}
	if err := RemoveLabel(ctx, r, parentID, LabelNeedsSplitReview); err != nil {
		return ids, err
	}
	return ids, nil
}

// MarkUnsplittable executes a NOT-splittable decision: handed to the operator
// (human + attention in one call, bead pg2-ikkpk), a summary
// comment (the triage session's reason plus the deterministic stop history),
// a held claim released, and needs-split-review removed last.
func MarkUnsplittable(ctx context.Context, r Runner, parentID, reason string) error {
	return MarkUnsplittableFiling(ctx, r, parentID, reason, nil)
}

// MarkUnsplittableFiling is MarkUnsplittable that files a support-request
// (cause split-unsplittable, kind question, operator rung) through FileStop when
// f is not nil, instead of writing the labels of before: the bead is blocked by
// the request, its held claim released after the read-back and needs-split-review
// removed last, with no outcome comment on the bead. A nil f is MarkUnsplittable.
func MarkUnsplittableFiling(ctx context.Context, r Runner, parentID, reason string, f *SplitFiling) error {
	if strings.TrimSpace(reason) == "" {
		return errors.New("a reason is required to mark a bead not splittable")
	}
	parent, err := ShowObj(ctx, r, parentID)
	if err != nil {
		return fmt.Errorf("read parent %s: %w", parentID, err)
	}
	if parent.ID == "" {
		parent.ID = parentID
	}
	labelWrite := func(ctx context.Context) error {
		if err := HandToHuman(ctx, r, parentID); err != nil {
			return err
		}
		comment := fmt.Sprintf("split-triage: not splittable; escalated to human. reason: %s. budget stops: %d (sessions: %s)",
			strings.TrimSpace(reason), BudgetStopCount(parent), strings.Join(BudgetStopSessions(parent), ", "))
		if err := Comment(ctx, r, parentID, comment); err != nil {
			return err
		}
		if err := releaseIfClaimed(ctx, r, parent); err != nil {
			return err
		}
		return RemoveLabel(ctx, r, parentID, LabelNeedsSplitReview)
	}
	if f == nil {
		return labelWrite(ctx)
	}
	out, err := FileStop(ctx, r, f.stopInput(r, parentID, CauseSplitUnsplittable, unsplittableContent(parent, reason), labelWrite,
		"split-triage: not splittable. reason: "+Bound(reason)))
	switch {
	case err != nil:
		return err
	case out.LabelErr != nil:
		return out.LabelErr
	case out.ClaimErr != nil:
		return out.ClaimErr
	}
	return nil
}

// SplitFiling configures the support-request a split outcome files: the split
// role's name, the pool session's external id (the request's stop_session), the
// role's request_labels and the event-log writer (nil writes no record).
type SplitFiling struct {
	Role, Session string
	RequestLabels []string
	Log           EventLog
}

// stopInput builds the StopInput of a split outcome. The split role is a triage
// role (its stop starts on the operator rung). The claim step releases a held
// claim from the read-back (a stale guard is not a failure) and then removes
// needs-split-review LAST, the completion signal, whether or not a claim was
// held.
func (f *SplitFiling) stopInput(r Runner, bead string, cause StopCause, content StopContent, labelWrite func(context.Context) error, record string) StopInput {
	return StopInput{
		Role: f.Role, Bead: bead, Session: f.Session, Cause: cause, TriageRole: true,
		RequestLabels: f.RequestLabels, Content: content, Record: record, Log: f.Log,
		LabelWrite: labelWrite,
		ClaimStep: func(ctx context.Context, v Verified) error {
			if err := releaseIfClaimed(ctx, r, v.Bead); err != nil {
				return err
			}
			return RemoveLabel(ctx, r, bead, LabelNeedsSplitReview)
		},
	}
}

// unsplittableContent is the body of a split-unsplittable question: the
// triager's self-contained reason, the stop history and the options with a pro
// and a con each, with no recommendation.
func unsplittableContent(parent Issue, reason string) StopContent {
	var b strings.Builder
	b.WriteString("The split triager's reason (bounded):\n\n" + Bound(reason) + "\n\n")
	fmt.Fprintf(&b, "Stop history: %d budget stop(s), sessions: %s.\n\n", BudgetStopCount(parent), orNone(strings.Join(BudgetStopSessions(parent), ", ")))
	b.WriteString("Options:\n\n")
	b.WriteString("- Divide it by hand. Pro: the work gets smaller pieces a session can finish. Con: it takes a person's time to find the seams the triager could not.\n")
	b.WriteString("- Rewrite the bead with a clearer or narrower scope and let it resume. Pro: keeps one bead and its history. Con: the same scope may exhaust the budget again.\n")
	b.WriteString("- Raise the budget or work it interactively. Pro: finishes the bead as written. Con: spends more than one session's budget on one bead.\n")
	return StopContent{
		Ask:     "The bead cannot be split by the split triager; choose how to proceed.",
		Options: b.String(),
	}
}

// splitFailedContent is the body of a split-failed fault: the error text and
// each created child's id, title and intended edge.
func splitFailedContent(plan SplitPlan, ids []string, cause error) StopContent {
	var ev, work strings.Builder
	ev.WriteString("- error: " + Bound(cause.Error()) + "\n")
	fmt.Fprintf(&ev, "- children created before the failure: %d of %d planned\n", len(ids), len(plan.Children))
	if len(ids) == 0 {
		work.WriteString("- no child was created\n")
	}
	for i, id := range ids {
		title := ""
		if i < len(plan.Children) {
			title = oneLine(plan.Children[i].Title)
		}
		work.WriteString("- child " + id + " (" + Bound(title) + "): intended edge: the stopped bead is blocked by it; the edge may be missing\n")
	}
	return StopContent{
		Ask:      "A split of the bead failed after creating children; repair the children and edges and let the bead resume.",
		Evidence: ev.String(),
		Work:     work.String(),
	}
}

func orNone(s string) string {
	if strings.TrimSpace(s) == "" {
		return "none"
	}
	return s
}

func splitRefusal(iss Issue) string {
	if iss.Status == "closed" {
		return "bead is closed"
	}
	if iss.HasLabel(LabelWasSplit) {
		return "already split"
	}
	for _, l := range iss.Labels {
		if strings.HasPrefix(l, LabelSplitFromPrefix) {
			return "bead is itself a split child"
		}
	}
	return ""
}

func splitComment(p SplitPlan, ids []string) string {
	titles := make([]string, len(ids))
	for i, id := range ids {
		titles[i] = id + " " + p.Children[i].Title
	}
	return fmt.Sprintf("split-triage: split into %d children, parent blocked-by each: %s. rationale: %s",
		len(ids), strings.Join(titles, "; "), strings.TrimSpace(p.Rationale))
}

// verifyBlockedBy reads `bd dep list <parent> --json` (dependencies of the
// parent, i.e. what blocks it) and requires every child id to appear. A
// reversed edge would show the children under --direction=up instead, so they
// would be missing here.
func verifyBlockedBy(ctx context.Context, r Runner, parentID string, childIDs []string) error {
	out, err := r.Run(ctx, "dep", "list", parentID, "--json")
	if err != nil {
		return fmt.Errorf("verify edges of %s: %w", parentID, err)
	}
	have := map[string]bool{}
	for _, d := range decodeMany([]byte(out)) {
		have[d.ID] = true
	}
	var missing []string
	for _, id := range childIDs {
		if !have[id] {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("dep list %s lacks blocked-by edge(s) to %s", parentID, strings.Join(missing, ", "))
	}
	return nil
}

// DecodeSplitPlan decodes the JSON plan the triage session supplies.
func DecodeSplitPlan(b []byte) (SplitPlan, error) {
	var p SplitPlan
	if err := json.Unmarshal(b, &p); err != nil {
		return SplitPlan{}, fmt.Errorf("decode split plan: %w", err)
	}
	return p, nil
}
