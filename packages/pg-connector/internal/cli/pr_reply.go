package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/registry"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider/pr"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// newPrReplyCmd is "pr reply <id> (--thread T | --comment C) --from-file F": an
// id-keyed targeted write (dispatchWrite) that posts a reply IMMEDIATELY,
// outside the acting identity's pending review, stamped with the hidden
// pg-reply marker. A retry of the same reply is already_present. Both statuses
// exit 0; a reply that could not be posted is an error and exits non-zero.
func newPrReplyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "reply <id> (--thread <review_thread_id> | --comment <comment id>) --from-file <absolute path>",
		Short: "Post a reply IMMEDIATELY (outside the pending review), stamped with the pg-reply marker; the output's status is posted or already_present",
		Long: "Post a reply on a PR IMMEDIATELY (right away, outside the pending review). Unlike \"pr review submit\", which only ever writes to the PENDING review, " +
			"a reply posted here is published at once.\n\n" +
			"--thread takes the review_thread_id that \"pr show\" reports and replies in that review thread. --comment takes " +
			"the id of an issue comment or a review that \"pr show\" reports and posts the reply as a new comment on the PR. " +
			"Give exactly one. --from-file is the absolute path of a file holding the reply text (opened by this command, so " +
			"it may live outside the working directory).\n\n" +
			"The reply is stamped with the hidden marker <!-- pg-reply:<fingerprint> -->, which identifies the tool as the " +
			"author and carries no decision. The fingerprint covers the thread or comment id and the text, so repeating the " +
			"same reply posts nothing and answers already_present; so does a \"pr review submit\" thread reply with " +
			"tool_reply of the same thread and text. Both statuses exit 0; this command has no author check.\n\n" +
			"GitHub refuses an immediate thread reply while the acting identity holds a pending review on the PR (HTTP " +
			"422, one pending review per pull request). That is an invalid_argument error with a non-zero exit, and nothing " +
			"is posted: publish the pending review (pr review publish), or post the reply with \"pr review submit\" " +
			"(a thread reply with tool_reply), then retry.",
		Args: cobra.ExactArgs(1),
	}
	backendFlag := addBackendFlag(cmd, "pin to exactly this backend, skipping the multi-instance try-each resolution policy")
	thread := cmd.Flags().String("thread", "", "the review_thread_id of the review thread to reply in")
	comment := cmd.Flags().String("comment", "", "the id of the issue comment or review to reply to (posted as a new PR comment)")
	fromFile := cmd.Flags().String("from-file", "", "the absolute path of the file holding the reply text (required)")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		wireArgs, err := buildReplyArgs(args[0], *thread, *comment, *fromFile)
		if err != nil {
			return reportPrTargetedOutcome(cmd, nil, scriptout.WrapError(scriptout.ErrInvalidArgument, err.Error()), humanizeReply)
		}
		reg, err := registry.LoadRegistry()
		if err != nil {
			return reportPrTargetedOutcome(cmd, nil, err, humanizeReply)
		}
		resp, dispatchErr := dispatchWrite(cmd.Context(), reg, "pr", "reply", args[0], wireArgs, *backendFlag)
		return reportPrTargetedOutcome(cmd, resp, dispatchErr, humanizeReply)
	}
	return cmd
}

// buildReplyArgs builds the op args {"id", "thread_id"|"comment_id", "body"}.
func buildReplyArgs(id, thread, comment, fromFile string) (map[string]any, error) {
	if (thread == "") == (comment == "") {
		return nil, fmt.Errorf("give exactly one of --thread and --comment")
	}
	if fromFile == "" {
		return nil, fmt.Errorf("--from-file is required")
	}
	if !filepath.IsAbs(fromFile) {
		return nil, fmt.Errorf("--from-file must be an absolute path, got %q", fromFile)
	}
	raw, err := os.ReadFile(fromFile)
	if err != nil {
		return nil, fmt.Errorf("read reply from --from-file: %w", err)
	}
	args := map[string]any{"id": id, "body": string(raw)}
	if thread != "" {
		args["thread_id"] = thread
	} else {
		args["comment_id"] = comment
	}
	return args, nil
}

// humanizeReply formats a reply result for human display.
func humanizeReply(raw json.RawMessage) (string, error) {
	var r pr.ReplyResult
	if err := scriptout.Decode(raw, &r); err != nil {
		return "", err
	}
	switch r.Status {
	case pr.ReplyStatusPosted:
		return fmt.Sprintf("posted: reply %s (as of %s)", r.Fingerprint, r.AsOf), nil
	case pr.ReplyStatusAlreadyPresent:
		return fmt.Sprintf("already_present: reply %s was posted before; nothing was written (as of %s)", r.Fingerprint, r.AsOf), nil
	}
	return fmt.Sprintf("%s: reply %s (as of %s)", r.Status, r.Fingerprint, r.AsOf), nil
}
