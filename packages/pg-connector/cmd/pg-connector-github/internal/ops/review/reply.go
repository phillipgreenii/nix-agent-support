package review

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/api"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/github"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/groups"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/metered"
	pgposted "github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/posted"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/ratefeed"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/connectord/governor"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/connectord/router"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider/pr"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// ReplyOpName is the wire name of the reply op, on the pr instance. A reply is
// posted IMMEDIATELY, outside the acting identity's pending review.
const ReplyOpName = "reply"

// ReplyOps lists the ops ReplyHandler provides.
var ReplyOps = []string{ReplyOpName}

// Replier is the part of the GitHub Provider the reply run uses.
// *github.Provider satisfies it.
type Replier interface {
	ViewerLogin(ctx context.Context) (string, error)
	ListComments(ctx context.Context, repo string, number int) ([]api.Comment, error)
	GetReplyTarget(ctx context.Context, nodeID string) (*github.ReplyTarget, error)
	PostReviewReply(ctx context.Context, repo string, number int, commentID int64, body string) error
	AddComment(ctx context.Context, repo string, number int, body string) (*api.Comment, error)
}

// ReplyDeps are what the reply handler needs.
type ReplyDeps struct {
	Engine   Engine
	Provider Replier
	Clock    governor.Clock
}

// ReplyHandler returns the handler of reply. The assembly registers it under
// instance pr.
//
// The run is under the PR's write lock. It resolves the target (a review
// thread for thread_id; an issue comment or a review for comment_id) and
// refuses one that is not on the PR. The reply's fingerprint is ReplyFingerprint
// over the target id and the body; when a comment of the acting identity on the
// PR already carries a pg-fp or pg-reply marker with that fingerprint the status
// is already_present and nothing is posted. Otherwise the body, then a blank
// line, then the pg-reply marker is posted: a thread reply through REST
// (which posts at once; it is refused while the identity holds a pending review
// on the PR, and that refusal is an invalid_argument error that posts nothing,
// never a fall back to the GraphQL reply, which would fold into the pending
// review), a comment reply as a new PR comment. On success only the
// conversation group is marked stale: the pending review is never touched.
func ReplyHandler(deps ReplyDeps) scriptout.OpHandler {
	if deps.Clock == nil {
		deps.Clock = governor.SystemClock{}
	}
	h := &replyHandler{deps: deps}
	return scriptout.OpHandler{SchemaVersion: schema.PRSchemaVersion, Handle: h.handle}
}

type replyHandler struct{ deps ReplyDeps }

func (h *replyHandler) handle(ctx context.Context, args json.RawMessage) (any, error) {
	var a pr.ReplyRequest
	if err := scriptout.Decode(args, &a); err != nil {
		return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "decode reply args: "+err.Error())
	}
	if h.deps.Engine == nil || h.deps.Provider == nil {
		return nil, scriptout.WrapError(scriptout.ErrUnavailable, "reply: the daemon has no reply writer wired")
	}
	res, err := h.reply(ctx, a)
	router.Annotate(ctx, servedFromOrigin, false, 0, 0)
	return res, err
}

func (h *replyHandler) reply(ctx context.Context, req pr.ReplyRequest) (pr.ReplyResult, error) {
	repo, number, err := parsePRID(req.ID)
	if err != nil {
		return pr.ReplyResult{}, scriptout.WrapError(scriptout.ErrInvalidArgument, err.Error())
	}
	thread, comment := strings.TrimSpace(req.ThreadID), strings.TrimSpace(req.CommentID)
	if (thread == "") == (comment == "") {
		return pr.ReplyResult{}, scriptout.WrapError(scriptout.ErrInvalidArgument,
			"reply: exactly one of thread_id and comment_id is required")
	}
	body := pgposted.NormalizeBody(req.Body)
	if body == "" {
		return pr.ReplyResult{}, scriptout.WrapError(scriptout.ErrInvalidArgument, "reply: body is empty")
	}
	nodeID := thread
	if nodeID == "" {
		nodeID = comment
	}
	ctx = metered.WithCall(ctx, ratefeed.Meta{
		Class: governor.ClassInvalidated, Purpose: governor.PurposeWrite, Group: groups.Conversation,
	})
	var (
		res    pr.ReplyResult
		runErr error
		wrote  bool
	)
	err = h.deps.Engine.SerializeWrite(ctx, req.ID, func(ctx context.Context) error {
		res, wrote, runErr = h.locked(ctx, repo, number, nodeID, thread != "", body)
		res.AsOf = h.deps.Clock.Now().UTC().Format("2006-01-02T15:04:05Z07:00")
		return nil
	})
	if err != nil {
		return pr.ReplyResult{}, scriptout.WrapError(scriptout.ErrUnavailable,
			fmt.Sprintf("reply: could not start the write to %s: %v; nothing was written", req.ID, err))
	}
	if wrote {
		_ = h.deps.Engine.InvalidateAndQueue(context.WithoutCancel(ctx), req.ID, groups.Conversation)
	}
	return res, runErr
}

// locked is the run under the write lock; wrote is true once the post was sent.
func (h *replyHandler) locked(ctx context.Context, repo string, number int, nodeID string, isThread bool, body string) (res pr.ReplyResult, wrote bool, err error) {
	gh := h.deps.Provider
	target, err := gh.GetReplyTarget(ctx, nodeID)
	if err != nil {
		return res, false, classifyReplyError(err)
	}
	if !strings.EqualFold(target.Repo, repo) || target.Number != number {
		return res, false, scriptout.WrapError(scriptout.ErrInvalidArgument,
			fmt.Sprintf("reply: %s is on %s#%d, not on %s#%d; nothing was written", nodeID, target.Repo, target.Number, repo, number))
	}
	switch {
	case isThread && target.Kind != github.ReplyTargetThread:
		return res, false, scriptout.WrapError(scriptout.ErrInvalidArgument,
			fmt.Sprintf("reply: %s is not a review thread (it is a %s); use comment_id for it", nodeID, target.Kind))
	case !isThread && target.Kind == github.ReplyTargetThread:
		return res, false, scriptout.WrapError(scriptout.ErrInvalidArgument,
			fmt.Sprintf("reply: %s is a review thread; use thread_id for it", nodeID))
	}
	fp := pgposted.ReplyFingerprint(nodeID, body)
	res.Fingerprint = fp

	viewer, err := gh.ViewerLogin(ctx)
	if err != nil {
		return res, false, classifyReplyError(err)
	}
	comments, err := gh.ListComments(ctx, repo, number)
	if err != nil {
		return res, false, classifyReplyError(err)
	}
	for _, c := range comments {
		if !strings.EqualFold(c.Author, viewer) {
			continue
		}
		for _, f := range pgposted.ExtractMarkedFingerprints(c.Body) {
			if f == fp {
				res.Status = pr.ReplyStatusAlreadyPresent
				return res, false, nil
			}
		}
	}

	text := body + "\n\n" + pgposted.ReplyMarker(fp)
	if isThread {
		err = gh.PostReviewReply(ctx, repo, number, target.FirstCommentID, text)
	} else {
		_, err = gh.AddComment(ctx, repo, number, text)
	}
	if err != nil {
		// The post may have reached the host even though the answer is an error.
		return res, !errors.Is(err, github.ErrReplyBlockedByPendingReview), classifyReplyError(err)
	}
	res.Status = pr.ReplyStatusPosted
	return res, true, nil
}

// classifyReplyError maps a host failure onto INV-ERR-1.
func classifyReplyError(err error) error {
	switch {
	case errors.Is(err, github.ErrReplyBlockedByPendingReview):
		return scriptout.WrapError(scriptout.ErrInvalidArgument,
			"reply: GitHub refuses an immediate reply while the acting identity holds a pending review on this PR "+
				"(HTTP 422, one pending review per pull request); nothing was posted. Publish the pending review "+
				"(pr review publish) or post the reply through pr review submit, then retry")
	case errors.Is(err, github.ErrReplyTargetNotFound):
		return scriptout.WrapError(scriptout.ErrNotFound, "reply: "+err.Error())
	}
	return classifyReviewSubmitError(err)
}
