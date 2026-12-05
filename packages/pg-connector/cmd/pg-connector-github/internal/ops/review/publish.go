package review

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/github"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/groups"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/metered"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/ratefeed"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/connectord/governor"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/connectord/router"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider/pr"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// PublishOpName is the wire name of the review_publish op, on the pr instance.
// review_submit stays pending-only; this is the second, separate step that
// publishes the acting identity's pending review.
const PublishOpName = "review_publish"

// PublishOps lists the ops PublishHandler provides.
var PublishOps = []string{PublishOpName}

// Publisher is the part of the GitHub Provider the publish run uses: its
// reads and its one write. *github.Provider satisfies it.
type Publisher interface {
	GetPendingReview(ctx context.Context, repo string, number int) (*github.PendingReviewData, error)
	ViewerLogin(ctx context.Context) (string, error)
	GetPRAuthor(ctx context.Context, repo string, number int) (string, error)
	PublishPendingReview(ctx context.Context, reviewID string) error
}

// PublishDeps are what the publish handler needs.
type PublishDeps struct {
	Engine   Engine
	Provider Publisher
	Clock    governor.Clock
}

// PublishHandler returns the handler of review_publish. The assembly registers
// it under instance pr.
//
// The run is under the PR's write lock (Engine.SerializeWrite) and reads origin
// for its preconditions, in this order: the pending review (none: no_pending,
// exit 0, nothing else read), then, unless any_author, the viewer and the PR
// author (a different author: not_own_pr), then, when a digest was given, the
// review's digest (different: digest_mismatch). A refusal writes nothing. The
// only write is submitPullRequestReview with event COMMENT. On success the
// pending and conversation groups are marked stale.
func PublishHandler(deps PublishDeps) scriptout.OpHandler {
	if deps.Clock == nil {
		deps.Clock = governor.SystemClock{}
	}
	h := &publishHandler{deps: deps}
	return scriptout.OpHandler{SchemaVersion: schema.PRSchemaVersion, Handle: h.handle}
}

type publishHandler struct{ deps PublishDeps }

func (h *publishHandler) handle(ctx context.Context, args json.RawMessage) (any, error) {
	var a pr.ReviewPublishRequest
	if err := scriptout.Decode(args, &a); err != nil {
		return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "decode review_publish args: "+err.Error())
	}
	if h.deps.Engine == nil || h.deps.Provider == nil {
		return nil, scriptout.WrapError(scriptout.ErrUnavailable, "review_publish: the daemon has no review publisher wired")
	}
	res, err := h.publish(ctx, a)
	router.Annotate(ctx, servedFromOrigin, false, 0, 0)
	return res, err
}

func (h *publishHandler) publish(ctx context.Context, req pr.ReviewPublishRequest) (pr.ReviewPublishResult, error) {
	repo, number, err := parsePRID(req.ID)
	if err != nil {
		return pr.ReviewPublishResult{}, scriptout.WrapError(scriptout.ErrInvalidArgument, err.Error())
	}
	ctx = metered.WithCall(ctx, ratefeed.Meta{
		Class: governor.ClassInvalidated, Purpose: governor.PurposeWrite, Group: groups.Pending,
	})
	var (
		res     pr.ReviewPublishResult
		runErr  error
		wrote   bool
		gh      = h.deps.Provider
		nowText = func() string { return h.deps.Clock.Now().UTC().Format("2006-01-02T15:04:05Z07:00") }
	)
	err = h.deps.Engine.SerializeWrite(ctx, req.ID, func(ctx context.Context) error {
		res, wrote, runErr = h.locked(ctx, gh, req, repo, number)
		res.AsOf = nowText()
		return nil
	})
	if err != nil {
		return pr.ReviewPublishResult{}, scriptout.WrapError(scriptout.ErrUnavailable,
			fmt.Sprintf("review_publish: could not start the write to %s: %v; nothing was written", req.ID, err))
	}
	if wrote {
		_ = h.deps.Engine.InvalidateAndQueue(context.WithoutCancel(ctx), req.ID, groups.Pending)
		_ = h.deps.Engine.InvalidateAndQueue(context.WithoutCancel(ctx), req.ID, groups.Conversation)
	}
	return res, runErr
}

// locked is the run under the write lock; wrote is true once the publish write
// was sent (even when its answer was an error, the host may have applied it).
func (h *publishHandler) locked(ctx context.Context, gh Publisher, req pr.ReviewPublishRequest, repo string, number int) (res pr.ReviewPublishResult, wrote bool, err error) {
	data, err := gh.GetPendingReview(ctx, repo, number)
	if err != nil {
		return res, false, classifyPublishError(err)
	}
	target := data.Lowest()
	if target == nil {
		res.Status = pr.PublishStatusNoPending
		return res, false, nil
	}
	res.ReviewID = target.ID
	res.ReviewDigest = reviewDigestOf(target)

	if !req.AnyAuthor {
		viewer, err := gh.ViewerLogin(ctx)
		if err != nil {
			return res, false, classifyPublishError(err)
		}
		author, err := gh.GetPRAuthor(ctx, repo, number)
		if err != nil {
			return res, false, classifyPublishError(err)
		}
		res.Viewer, res.PRAuthor = viewer, author
		if !strings.EqualFold(viewer, author) {
			res.Status = pr.PublishStatusNotOwnPR
			return res, false, nil
		}
	}
	if req.ReviewDigest != "" && req.ReviewDigest != res.ReviewDigest {
		res.Status = pr.PublishStatusDigestMismatch
		return res, false, nil
	}
	if err := gh.PublishPendingReview(ctx, target.ID); err != nil {
		return res, true, classifyPublishError(err)
	}
	res.Status = pr.PublishStatusPublished
	return res, true, nil
}

// classifyPublishError maps a host failure onto INV-ERR-1 (see
// classifyReviewSubmitError, whose rules it shares).
func classifyPublishError(err error) error {
	return classifyReviewSubmitError(err)
}
