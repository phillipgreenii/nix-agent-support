// pr_review.go: the "pg-connector pr review" verb group. submit puts content
// into the acting identity's PENDING (unsubmitted) review through the targeted
// review_submit wire op, creating the review when there is none and appending
// to it otherwise (contract 9.1 of the entity-change-flow design); pending
// reads the acting identity's pending review back as a structured record
// through the targeted review_pending wire op (contract 9.1a); publish
// publishes that pending review through the targeted review_publish wire op.
package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/registry"
	"github.com/phillipgreenii/x/exitcode"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider/pr"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
	"github.com/spf13/cobra"
)

func newPrReviewCmd() *cobra.Command {
	reviewCmd := &cobra.Command{
		Use:   "review",
		Short: "PR review commands",
	}
	reviewCmd.AddCommand(newPrReviewSubmitCmd())
	reviewCmd.AddCommand(newPrReviewPendingCmd())
	reviewCmd.AddCommand(newPrReviewPublishCmd())
	return reviewCmd
}

// newPrReviewSubmitCmd is "pr review submit <id>": an id-keyed targeted
// write (DispatchTargeted, never Dispatch, so INV-REG-2's try-each policy
// and --backend pinning apply). The 9.1 request body is JSON, read from stdin
// or, with --from-file, from the named file (the two are mutually exclusive);
// the exit code follows INV-EXIT-1's Targeted scheme (0/4/8/3/2/1) via
// writeTargetedResult. Every status the op reports (posted, append, no_change)
// is a well-formed result and so exits 0: a caller MUST read the output's
// status, never infer what was written from the exit code. A run in which some
// comments did not land is an error and exits 1.
func newPrReviewSubmitCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use: "submit <id>",
		Short: "Add content to the acting identity's PENDING review, creating it when there is none " +
			"(JSON request on stdin or --from-file: head_sha, body, comments); the output's status says what happened",
		Long: "Add content to the acting identity's PENDING review on a PR. A pending review that already exists " +
			"is appended to and one is created when there is none; nothing is ever deleted, replaced or submitted.\n\n" +
			"The request is a JSON object {head_sha, body, comments} read from stdin, or from the file given " +
			"with --from-file (an absolute path; the file is opened by this command, so it may live outside the " +
			"working directory). Giving both, or a missing or unreadable file, is an invalid_argument error. " +
			"A comment is a new point {path, line, side?, body} or a reply {thread_id, body, tool_reply?}; " +
			"tool_reply (replies only) stamps the reply as the tool's own (the pg-reply marker instead of the pg-fp marker).\n\n" +
			"The output's status is posted (a review was created), append (content was added to an existing " +
			"review) or no_change (nothing needed writing); all three exit 0. The output's review_digest hashes the " +
			"whole pending review (body and every comment) as the run last read it; it is empty when there is no " +
			"pending review. This command never submits the review.",
		Args: cobra.ExactArgs(1),
	}
	backendFlag := addBackendFlag(cmd, "pin to exactly this backend, skipping the multi-instance try-each resolution policy")
	fromFile := cmd.Flags().String("from-file", "", "read the request JSON from this absolute file path instead of stdin")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		wireArgs, err := readReviewSubmitArgs(cmd.InOrStdin(), args[0], *fromFile)
		if err != nil {
			return reportPrTargetedOutcome(cmd, nil, scriptout.WrapError(scriptout.ErrInvalidArgument, err.Error()), humanizeReviewSubmit)
		}
		reg, err := registry.LoadRegistry()
		if err != nil {
			return reportPrTargetedOutcome(cmd, nil, err, humanizeReviewSubmit)
		}
		resp, dispatchErr := dispatchWrite(cmd.Context(), reg, "pr", "review_submit", args[0], wireArgs, *backendFlag)
		return reportPrTargetedOutcome(cmd, resp, dispatchErr, humanizeReviewSubmit)
	}
	return cmd
}

// stdinInputWait bounds how long --from-file waits to learn whether stdin also
// carries a request: stdin that is idle (no data and not closed) is treated as
// not given, so a caller that leaves a pipe open cannot hang the command.
const stdinInputWait = 250 * time.Millisecond

// stdinHasInput reports whether in carries any non-whitespace bytes. A
// terminal or /dev/null never does. It reads at most one chunk and never
// blocks longer than stdinInputWait.
func stdinHasInput(in io.Reader) bool {
	if f, ok := in.(*os.File); ok {
		if info, err := f.Stat(); err != nil || info.Mode()&os.ModeCharDevice != 0 {
			return false
		}
	}
	got := make(chan bool, 1)
	go func() {
		buf := make([]byte, 4096)
		n, _ := in.Read(buf)
		got <- strings.TrimSpace(string(buf[:n])) != ""
	}()
	select {
	case v := <-got:
		return v
	case <-time.After(stdinInputWait):
		return false
	}
}

// readReviewSubmitArgs builds the op args {"id": id, ...request JSON fields}.
// The request is read from fromFile when it is set, else from in. With
// fromFile set, stdin input too is an error (the sources are mutually
// exclusive), as is a path that is not absolute, missing or unreadable. The
// positional id always wins over an "id" field in the request object.
func readReviewSubmitArgs(in io.Reader, id, fromFile string) (map[string]any, error) {
	var raw []byte
	var err error
	source := "stdin"
	if fromFile != "" {
		if !filepath.IsAbs(fromFile) {
			return nil, fmt.Errorf("--from-file must be an absolute path, got %q", fromFile)
		}
		if stdinHasInput(in) {
			return nil, fmt.Errorf("--from-file and stdin input are mutually exclusive; give the request one way")
		}
		source = "--from-file " + fromFile
		if raw, err = os.ReadFile(fromFile); err != nil {
			return nil, fmt.Errorf("read request from --from-file: %w", err)
		}
	} else if raw, err = io.ReadAll(in); err != nil {
		return nil, fmt.Errorf("read request from stdin: %w", err)
	}
	fields := map[string]any{}
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, fmt.Errorf("%s must be a JSON object: %w", source, err)
	}
	fields["id"] = id
	return fields, nil
}

// humanizeReviewSubmit formats a review_submit result for human display. The
// status is authoritative.
func humanizeReviewSubmit(raw json.RawMessage) (string, error) {
	var r pr.ReviewSubmitResult
	if err := scriptout.Decode(raw, &r); err != nil {
		return "", err
	}
	var s string
	switch {
	case r.State == pr.StateNone || r.ReviewID == "":
		s = fmt.Sprintf("%s: no pending review at %s and none created (as of %s)", r.Status, r.HeadSHA, r.AsOf)
	default:
		s = fmt.Sprintf("%s: review %s [%s] at %s (as of %s)", r.Status, r.ReviewID, r.State, r.HeadSHA, r.AsOf)
	}
	s += fmt.Sprintf("\n  comments: %d added, %d already present, %d dismissed  body: %s  extra pending reviews: %d",
		r.Added, r.AlreadyPresent, r.Dismissed, r.Body, r.ExtraPendingReviews)
	if r.HeadMoved {
		s += fmt.Sprintf("\n  saved at an earlier head %s (the PR head is %s)", r.HeadSHA, r.LiveHeadSHA)
	}
	if r.URL != "" {
		s += "\n  review: " + r.URL
	}
	if r.ReviewDigest != "" {
		s += "\n  review digest: " + r.ReviewDigest
	}
	if la := r.LastAppend; la != nil {
		s += fmt.Sprintf("\n  last append: %s (+%d at %s)", la.At, la.Added, la.Head)
	}
	return s, nil
}

// newPrReviewPendingCmd is "pr review pending <id>": an id-keyed targeted
// READ (DispatchTargeted, so INV-REG-2's try-each policy and --backend pinning
// apply). It takes no stdin. The default (JSON) output is the wire envelope:
// a result that is either the structured record or the explicit none result
// ("pending": false), or an error. Exit codes follow INV-EXIT-1's Targeted
// scheme (0/4/8/3/2/1) via writeTargetedResult: "no pending review" exits 0 (a
// well-formed answer), a failed lookup exits non-zero with an error.
func newPrReviewPendingCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "pending <id>",
		Short: "Show the acting identity's PENDING review on a PR as a structured record (or an explicit none result)",
		Args:  cobra.ExactArgs(1),
	}
	backendFlag := addBackendFlag(cmd, "pin to exactly this backend, skipping the multi-instance try-each resolution policy")
	freshFlag := addFreshReadFlag(cmd)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		reg, err := registry.LoadRegistry()
		if err != nil {
			return reportPrTargetedOutcome(cmd, nil, err, humanizeReviewPending)
		}
		resp, dispatchErr := dispatchTargetedFresh(cmd.Context(), reg, "pr", "review_pending", map[string]any{"id": args[0]}, *backendFlag, *freshFlag)
		return reportPrTargetedOutcome(cmd, resp, dispatchErr, humanizeReviewPending)
	}
	return cmd
}

// humanizeReviewPending formats a review_pending result for human display.
func humanizeReviewPending(raw json.RawMessage) (string, error) {
	var r pr.PendingReviewResult
	if err := scriptout.Decode(raw, &r); err != nil {
		return "", err
	}
	if !r.Pending || r.Review == nil {
		return fmt.Sprintf("no pending review (head %s, as of %s)", r.HeadSHA, r.AsOf), nil
	}
	rv := r.Review
	staleness := "current"
	if rv.Stale {
		staleness = "STALE"
	}
	s := fmt.Sprintf("pending review %s (database id %d) at %s, head %s [%s], as of %s\n  comments: %d total, %d at head  reviewed head: %t  extra pending reviews: %d",
		rv.ReviewID, rv.DatabaseID, rv.CommitSHA, r.HeadSHA, staleness, r.AsOf, rv.CommentsTotal, rv.CommentsAtHead, rv.ReviewedHead, rv.ExtraPendingReviews)
	if la := rv.LastAppend; la != nil {
		s += fmt.Sprintf("  last append: %s (+%d at %s)", la.At, la.Added, la.Head)
	}
	s += fmt.Sprintf("\n  tool owned: %t (body tool generated: %t)  review digest: %s", rv.ToolOwned, rv.BodyToolGenerated, rv.ReviewDigest)
	for _, c := range rv.Comments {
		s += fmt.Sprintf("\n    - %s:%d at %s", c.Path, c.Line, c.OriginalCommit)
		if c.ToolGenerated {
			s += " (tool)"
		}
	}
	return s, nil
}

// Exit codes of "pr review publish" refusals. Both are in the application
// range (exitcode.AppMin and up; AppMin itself is the unknown-op code), and
// both mean nothing was written.
const (
	// exitPublishNotOwnPR: the PR was not authored by the acting identity.
	exitPublishNotOwnPR = exitcode.AppMin + 1
	// exitPublishDigestMismatch: the review changed since --review-digest.
	exitPublishDigestMismatch = exitcode.AppMin + 2
)

// newPrReviewPublishCmd is "pr review publish <id>": an id-keyed targeted write
// (dispatchWrite) that publishes the acting identity's pending review. It is
// the second step after "pr review submit", which never publishes.
func newPrReviewPublishCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use: "publish <id> [--review-digest D] [--any-author]",
		Short: "Publish the acting identity's PENDING review (with its threads) on a PR; refuses a PR the identity did not author " +
			"unless --any-author is given",
		Long: "Publish the acting identity's pending review on a PR with a COMMENT review event (never an approval or a " +
			"change request), which makes the review and every thread in it published. \"pr review submit\" only ever " +
			"writes to the PENDING review; this command is the separate second step that publishes it.\n\n" +
			"A published review is visible to everyone; it cannot be taken back to pending. Only PRs are \"draft\": a review " +
			"is either pending or published.\n\n" +
			"Refusals write nothing and exit with a distinct code: not_own_pr (exit 21) when the PR was not authored by the " +
			"acting identity and --any-author was not given, and digest_mismatch (exit 22) when --review-digest is given " +
			"and the pending review's review_digest is now different (the review changed since it was read). " +
			"Having no pending review is not a failure: the output's status is no_pending and the exit code is 0. " +
			"On success the status is published and the exit code is 0.\n\n" +
			"An agent MUST NOT pass --any-author without the operator's explicit approval.",
		Args: cobra.ExactArgs(1),
	}
	backendFlag := addBackendFlag(cmd, "pin to exactly this backend, skipping the multi-instance try-each resolution policy")
	digest := cmd.Flags().String("review-digest", "", "refuse (digest_mismatch) unless the pending review's review_digest is exactly this")
	anyAuthor := cmd.Flags().Bool("any-author", false,
		"publish even when the acting identity did not author the PR; an agent MUST NOT pass this without the operator's explicit approval")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		reg, err := registry.LoadRegistry()
		if err != nil {
			return reportPrTargetedOutcome(cmd, nil, err, humanizeReviewPublish)
		}
		wireArgs := map[string]any{"id": args[0]}
		if *digest != "" {
			wireArgs["review_digest"] = *digest
		}
		if *anyAuthor {
			wireArgs["any_author"] = true
		}
		resp, dispatchErr := dispatchWrite(cmd.Context(), reg, "pr", "review_publish", args[0], wireArgs, *backendFlag)
		if err := reportPrTargetedOutcome(cmd, resp, dispatchErr, humanizeReviewPublish); err != nil {
			return err
		}
		if resp != nil && dispatchErr == nil {
			var r pr.ReviewPublishResult
			if scriptout.Decode(resp.Result, &r) == nil {
				switch r.Status {
				case pr.PublishStatusNotOwnPR:
					return &exitError{code: exitPublishNotOwnPR}
				case pr.PublishStatusDigestMismatch:
					return &exitError{code: exitPublishDigestMismatch}
				}
			}
		}
		return nil
	}
	return cmd
}

// humanizeReviewPublish formats a review_publish result for human display. The
// status is authoritative.
func humanizeReviewPublish(raw json.RawMessage) (string, error) {
	var r pr.ReviewPublishResult
	if err := scriptout.Decode(raw, &r); err != nil {
		return "", err
	}
	switch r.Status {
	case pr.PublishStatusPublished:
		return fmt.Sprintf("published: review %s (as of %s)", r.ReviewID, r.AsOf), nil
	case pr.PublishStatusNoPending:
		return fmt.Sprintf("no_pending: there is no pending review to publish (as of %s)", r.AsOf), nil
	case pr.PublishStatusNotOwnPR:
		return fmt.Sprintf("not_own_pr: the PR was authored by %s, not by %s; nothing was written (as of %s)", r.PRAuthor, r.Viewer, r.AsOf), nil
	case pr.PublishStatusDigestMismatch:
		return fmt.Sprintf("digest_mismatch: review %s changed since the given digest (now %s); nothing was written (as of %s)", r.ReviewID, r.ReviewDigest, r.AsOf), nil
	}
	return fmt.Sprintf("%s: review %s (as of %s)", r.Status, r.ReviewID, r.AsOf), nil
}
