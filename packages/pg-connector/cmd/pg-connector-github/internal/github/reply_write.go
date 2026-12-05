package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// This file holds the primitives the reply op is built from: one read that
// resolves a node id (a review thread, an issue comment or a review) to the PR
// it belongs to, and the one write that posts a reply to a review thread
// IMMEDIATELY. Neither goes through the review_submit machinery: a reply posted
// here is never part of a pending review.
//
// The immediate thread reply is REST POST
// /repos/{o}/{r}/pulls/{n}/comments/{id}/replies. It is the only call that
// posts at once: GraphQL addPullRequestReviewThreadReply with no review id
// folds the reply into the acting identity's pending review, where nobody can
// see it. While the identity holds ANY pending review on the PR GitHub refuses
// the REST call with HTTP 422 ("user_id can only have one pending review per
// pull request"); that refusal is reported as ErrReplyBlockedByPendingReview
// and nothing is posted, and the write is never retried through GraphQL.

// ErrReplyTargetNotFound is returned by GetReplyTarget when the node id names
// nothing, or something that cannot be replied to.
var ErrReplyTargetNotFound = errors.New("github: reply target not found")

// ErrReplyBlockedByPendingReview is returned by PostReviewReply when GitHub
// refuses the reply because the acting identity holds a pending review on the
// PR (HTTP 422).
var ErrReplyBlockedByPendingReview = errors.New("github: a pending review blocks an immediate reply")

// Reply target kinds (ReplyTarget.Kind).
const (
	ReplyTargetThread       = "thread"
	ReplyTargetIssueComment = "issue_comment"
	ReplyTargetReview       = "review"
)

// ReplyTarget is what a node id resolves to. Repo is the owner/name of the
// repository the PR is in, Number the PR number. FirstCommentID is the REST
// database id of the FIRST comment of a review thread (the one the REST reply
// call takes) and is zero for the other kinds.
type ReplyTarget struct {
	Kind           string
	Repo           string
	Number         int
	FirstCommentID int64
}

const replyTargetQuery = `
query($id: ID!) {
  node(id: $id) {
    __typename
    ... on PullRequestReviewThread {
      pullRequest { number repository { nameWithOwner } }
      comments(first: 1) { nodes { databaseId } }
    }
    ... on IssueComment {
      pullRequest { number repository { nameWithOwner } }
    }
    ... on PullRequestReview {
      pullRequest { number repository { nameWithOwner } }
    }
  }
}
`

// GetReplyTarget resolves nodeID (a review-thread, issue-comment or review
// node id) to the PR it belongs to. An id that names nothing, or an object
// that is not one of the three kinds or is not on a pull request, wraps
// ErrReplyTargetNotFound.
func (p *Provider) GetReplyTarget(ctx context.Context, nodeID string) (*ReplyTarget, error) {
	if strings.TrimSpace(nodeID) == "" {
		return nil, errors.New("github: node id is required")
	}
	raw, err := p.runRead(ctx, readOpts{}, "api", "graphql", "-f", "query="+replyTargetQuery, "-f", "id="+nodeID)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Data struct {
			Node *struct {
				Typename    string `json:"__typename"`
				PullRequest *struct {
					Number     int `json:"number"`
					Repository struct {
						NameWithOwner string `json:"nameWithOwner"`
					} `json:"repository"`
				} `json:"pullRequest"`
				Comments struct {
					Nodes []struct {
						DatabaseID int64 `json:"databaseId"`
					} `json:"nodes"`
				} `json:"comments"`
			} `json:"node"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("github: parse reply target response: %w", err)
	}
	n := resp.Data.Node
	if n == nil || n.PullRequest == nil {
		return nil, fmt.Errorf("%w: %s is not a review thread, issue comment or review on a pull request", ErrReplyTargetNotFound, nodeID)
	}
	t := &ReplyTarget{Repo: n.PullRequest.Repository.NameWithOwner, Number: n.PullRequest.Number}
	switch n.Typename {
	case "PullRequestReviewThread":
		t.Kind = ReplyTargetThread
		if len(n.Comments.Nodes) == 0 || n.Comments.Nodes[0].DatabaseID == 0 {
			return nil, fmt.Errorf("%w: thread %s has no comment to reply to", ErrReplyTargetNotFound, nodeID)
		}
		t.FirstCommentID = n.Comments.Nodes[0].DatabaseID
	case "IssueComment":
		t.Kind = ReplyTargetIssueComment
	case "PullRequestReview":
		t.Kind = ReplyTargetReview
	default:
		return nil, fmt.Errorf("%w: %s is a %s", ErrReplyTargetNotFound, nodeID, n.Typename)
	}
	return t, nil
}

// PostReviewReply posts body as a reply to the review-thread comment
// commentID (its REST database id; the first comment of the thread) through
// REST, which posts immediately, outside any pending review. When the acting
// identity holds a pending review on the PR GitHub answers HTTP 422 and the
// error wraps ErrReplyBlockedByPendingReview; nothing was posted. The write is
// not retried.
func (p *Provider) PostReviewReply(ctx context.Context, repo string, number int, commentID int64, body string) error {
	if err := validateRepo(repo); err != nil {
		return err
	}
	if number <= 0 {
		return fmt.Errorf("github: invalid PR number %d", number)
	}
	if commentID <= 0 {
		return errors.New("github: comment id is required")
	}
	payload, err := json.Marshal(map[string]any{"body": body})
	if err != nil {
		return fmt.Errorf("github: marshal reply payload: %w", err)
	}
	raw, err := p.gh.RunStdin(
		ctx, payload,
		"api",
		fmt.Sprintf("repos/%s/pulls/%d/comments/%d/replies", repo, number, commentID),
		"--method", "POST",
		"--input", "-",
	)
	if err != nil {
		lower := ghFailureText(err, raw)
		if strings.Contains(lower, "one pending review") {
			return fmt.Errorf("github: post reply: %w: %w", ErrReplyBlockedByPendingReview, err)
		}
		return fmt.Errorf("github: post reply: %w", err)
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		var resp struct {
			ID int64 `json:"id"`
		}
		if err := json.Unmarshal(raw, &resp); err == nil && resp.ID == 0 {
			return errors.New("github: post reply: the host answered without a comment")
		}
	}
	return nil
}
