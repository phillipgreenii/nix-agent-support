package drain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/phillipgreenii/pb/internal/run"
)

// Outcomes of VerifyLanded.
const (
	VerifiedLanded = "landed"
	VerifiedPR     = "pr"
	VerifiedNo     = "no"

	ReasonNotAncestor = "not-ancestor"
	ReasonUnknownSHA  = "unknown-sha"
	ReasonPRNotOpen   = "pr-not-open"
	ReasonPRNotDraft  = "pr-not-draft"
)

// ErrNotVerified: the landing is not verified (CLI exit 27).
var ErrNotVerified = errors.New("landing not verified")

// ErrPRNotDraft: the PR is open but not a draft (CLI exit 28).
var ErrPRNotDraft = errors.New("pull request is open but not a draft")

// ErrToolUnavailable: git or gh could not be run at all (CLI exit 3).
var ErrToolUnavailable = errors.New("tool unavailable")

var (
	shaRe  = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
	slugRe = regexp.MustCompile(`^[\w.-]+/[\w.-]+$`)
	// branchRe rejects a leading dash and shell-hostile characters; git's own
	// check-ref-format is the authority and runs on top of it.
	branchRe = regexp.MustCompile(`^[A-Za-z0-9._/][A-Za-z0-9._/+@-]*$`)
)

// ValidSHA, ValidSlug and ValidBranchShape are the flag validators of the
// newer drain verbs.
func ValidSHA(s string) bool         { return shaRe.MatchString(s) }
func ValidSlug(s string) bool        { return slugRe.MatchString(s) }
func ValidBranchShape(s string) bool { return branchRe.MatchString(s) }

// VerifyLandedParams configures VerifyLanded. SHA mode sets Repo and SHA; PR
// mode sets PR and Slug (Repo and Branch optional).
type VerifyLandedParams struct {
	Repo   string
	SHA    string
	PR     int
	Slug   string
	Branch string
}

// VerifyLandedResult is the outcome of VerifyLanded.
type VerifyLandedResult struct {
	Verified   string `json:"verified"` // landed | pr | no
	SHA        string `json:"sha,omitempty"`
	Primary    string `json:"primary,omitempty"`
	Number     int    `json:"number,omitempty"`
	State      string `json:"state,omitempty"`
	Draft      bool   `json:"draft"`
	Head       string `json:"head,omitempty"`
	BranchHead string `json:"branch_head,omitempty"`
	Reason     string `json:"reason,omitempty"`
	Next       string `json:"next,omitempty"`
}

// VerifyLanded checks, read-only, that a landing happened: SHA mode proves the
// commit is an ancestor of the primary branch (ancestry only, not content); PR
// mode proves the PR is open and a draft. A not-verified answer is both a
// result and an error (ErrNotVerified or ErrPRNotDraft).
func VerifyLanded(ctx context.Context, d Deps, p VerifyLandedParams) (VerifyLandedResult, error) {
	r := d.runner()
	if p.Slug != "" || p.PR != 0 {
		return verifyPR(ctx, r, p)
	}
	return verifySHA(ctx, r, p)
}

func toolErr(name string, err error) error {
	if errors.Is(err, run.ErrStart) {
		return fmt.Errorf("%w: %v", ErrToolUnavailable, err)
	}
	return fmt.Errorf("%s: %w", name, err)
}

func verifySHA(ctx context.Context, r run.Runner, p VerifyLandedParams) (VerifyLandedResult, error) {
	primary := primaryBranch(ctx, r, p.Repo)
	res := VerifyLandedResult{Verified: VerifiedNo, Primary: primary}
	full, err := r.Run(ctx, "git", []string{"-C", p.Repo, "rev-parse", "--verify", "--end-of-options", p.SHA + "^{commit}"}, run.Options{})
	if err != nil {
		if errors.Is(err, run.ErrStart) {
			return res, toolErr("git rev-parse", err)
		}
		res.Reason = ReasonUnknownSHA
		return res, ErrNotVerified
	}
	res.SHA = strings.TrimSpace(full.Stdout)
	_, err = r.Run(ctx, "git", []string{"-C", p.Repo, "merge-base", "--is-ancestor", "--end-of-options", res.SHA, primary}, run.Options{})
	switch {
	case err == nil:
		res.Verified = VerifiedLanded
		return res, nil
	case errors.Is(err, run.ErrStart):
		return res, toolErr("git merge-base", err)
	case runExit(err) == 1:
		res.Reason = ReasonNotAncestor
	default:
		res.Reason = ReasonUnknownSHA
	}
	return res, ErrNotVerified
}

// runExit extracts "exit N" from an adapter error; -1 when absent.
var exitRe = regexp.MustCompile(`: exit (\d+):`)

func runExit(err error) int {
	m := exitRe.FindStringSubmatch(err.Error())
	if m == nil {
		return -1
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

func verifyPR(ctx context.Context, r run.Runner, p VerifyLandedParams) (VerifyLandedResult, error) {
	res := VerifyLandedResult{Verified: VerifiedNo, Number: p.PR}
	out, err := r.Run(ctx, "gh", []string{"pr", "view", strconv.Itoa(p.PR), "-R", p.Slug, "--json", "state,isDraft,headRefOid"}, run.Options{})
	if err != nil {
		return res, toolErr("gh pr view", err)
	}
	var v struct {
		State      string `json:"state"`
		IsDraft    bool   `json:"isDraft"`
		HeadRefOid string `json:"headRefOid"`
	}
	if err := json.Unmarshal([]byte(out.Stdout), &v); err != nil {
		return res, fmt.Errorf("parse gh pr view output: %w", err)
	}
	res.State, res.Draft, res.Head = v.State, v.IsDraft, v.HeadRefOid
	if p.Repo != "" && p.Branch != "" {
		if bh, berr := r.Run(ctx, "git", []string{"-C", p.Repo, "rev-parse", "--verify", "--end-of-options", "refs/heads/" + p.Branch}, run.Options{}); berr == nil {
			res.BranchHead = strings.TrimSpace(bh.Stdout)
		}
	}
	switch {
	case v.State != "OPEN":
		res.Reason = ReasonPRNotOpen
		return res, ErrNotVerified
	case !v.IsDraft:
		res.Reason, res.Next = ReasonPRNotDraft, "convert-to-draft"
		return res, ErrPRNotDraft
	}
	res.Verified = VerifiedPR
	return res, nil
}
