package review

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/api"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/github"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/groups"
	pgposted "github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/posted"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider/pr"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// fakeReplyGH is the Replier over an in-memory PR: every post is appended to
// comments, as the host would show it.
type fakeReplyGH struct {
	viewer   string
	targets  map[string]*github.ReplyTarget
	comments []api.Comment
	posted   []string // "thread:<db id>" or "comment"
	postErr  error
	listErr  error
}

var _ Replier = (*fakeReplyGH)(nil)

func (f *fakeReplyGH) ViewerLogin(context.Context) (string, error) { return f.viewer, nil }

func (f *fakeReplyGH) ListComments(context.Context, string, int) ([]api.Comment, error) {
	return f.comments, f.listErr
}

func (f *fakeReplyGH) GetReplyTarget(_ context.Context, id string) (*github.ReplyTarget, error) {
	if t, ok := f.targets[id]; ok {
		return t, nil
	}
	return nil, errors.Join(github.ErrReplyTargetNotFound, errors.New(id))
}

func (f *fakeReplyGH) PostReviewReply(_ context.Context, _ string, _ int, id int64, body string) error {
	if f.postErr != nil {
		return f.postErr
	}
	f.posted = append(f.posted, "thread:"+string(rune('0'+id%10)))
	f.comments = append(f.comments, api.Comment{Author: f.viewer, Body: body})
	return nil
}

func (f *fakeReplyGH) AddComment(_ context.Context, _ string, _ int, body string) (*api.Comment, error) {
	if f.postErr != nil {
		return nil, f.postErr
	}
	f.posted = append(f.posted, "comment")
	f.comments = append(f.comments, api.Comment{Author: f.viewer, Body: body})
	return &api.Comment{Body: body}, nil
}

type replyFixture struct {
	t      *testing.T
	gh     *fakeReplyGH
	eng    *fakeEngine
	handle scriptout.OpHandler
}

func newReplyFixture(t *testing.T) *replyFixture {
	t.Helper()
	gh := &fakeReplyGH{viewer: "me", targets: map[string]*github.ReplyTarget{
		"PRRT_1": {Kind: github.ReplyTargetThread, Repo: "foo/bar", Number: 42, FirstCommentID: 55},
		"IC_1":   {Kind: github.ReplyTargetIssueComment, Repo: "Foo/Bar", Number: 42},
		"PRR_1":  {Kind: github.ReplyTargetReview, Repo: "foo/bar", Number: 42},
		"OTHER":  {Kind: github.ReplyTargetThread, Repo: "foo/bar", Number: 43, FirstCommentID: 1},
	}}
	eng := &fakeEngine{}
	return &replyFixture{t: t, gh: gh, eng: eng, handle: ReplyHandler(ReplyDeps{Engine: eng, Provider: gh})}
}

func (f *replyFixture) reply(req pr.ReplyRequest) (pr.ReplyResult, error) {
	f.t.Helper()
	raw, _ := json.Marshal(req)
	out, err := f.handle.Handle(context.Background(), raw)
	res, _ := out.(pr.ReplyResult)
	return res, err
}

func TestReplyOpIsRegisteredUnderItsOwnName(t *testing.T) {
	if ReplyOpName != "reply" || len(ReplyOps) != 1 || ReplyOps[0] != "reply" {
		t.Fatalf("ReplyOpName %q ReplyOps %v", ReplyOpName, ReplyOps)
	}
	h := ReplyHandler(ReplyDeps{})
	if _, err := h.Handle(context.Background(), []byte(`{"id":`)); !errors.Is(err, scriptout.ErrInvalidArgument) {
		t.Errorf("malformed arguments: %v", err)
	}
	if _, err := h.Handle(context.Background(), []byte(`{"id":"foo/bar#1"}`)); !errors.Is(err, scriptout.ErrUnavailable) {
		t.Errorf("unwired handler: %v", err)
	}
}

func TestReplyThreadPostsOnceStampedThenIsAlreadyPresent(t *testing.T) {
	f := newReplyFixture(t)
	req := pr.ReplyRequest{ID: "foo/bar#42", ThreadID: "PRRT_1", Body: "Agreed.\r\n"}
	res, err := f.reply(req)
	wantFP := pgposted.ReplyFingerprint("PRRT_1", "Agreed.\r\n")
	if err != nil || res.Status != pr.ReplyStatusPosted || res.Fingerprint != wantFP || res.AsOf == "" {
		t.Fatalf("first: %+v, %v", res, err)
	}
	if len(f.gh.posted) != 1 || f.gh.posted[0] != "thread:5" {
		t.Fatalf("posted = %v", f.gh.posted)
	}
	body := f.gh.comments[0].Body
	if body != "Agreed.\n\n"+pgposted.ReplyMarker(wantFP) {
		t.Fatalf("body = %q", body)
	}
	res, err = f.reply(req)
	if err != nil || res.Status != pr.ReplyStatusAlreadyPresent || res.Fingerprint != wantFP {
		t.Fatalf("retry: %+v, %v", res, err)
	}
	if len(f.gh.posted) != 1 {
		t.Fatalf("a retry posted again: %v", f.gh.posted)
	}
	if got := f.eng.invalidations(); len(got) != 1 || got[0] != "foo/bar#42 "+groups.Conversation {
		t.Fatalf("invalidations = %v, want only the conversation group, once", got)
	}
}

func TestReplyThreadFingerprintMatchesASubmitThreadReply(t *testing.T) {
	f := newReplyFixture(t)
	// A thread reply that review_submit wrote with tool_reply, as the host holds it.
	fp := pgposted.ReplyFingerprint("PRRT_1", "same text")
	f.gh.comments = []api.Comment{{Author: "ME", Body: "same text\n\n*Posted by pg-connector at abcdef0.*\n" + pgposted.ReplyMarker(fp)}}
	res, err := f.reply(pr.ReplyRequest{ID: "foo/bar#42", ThreadID: "PRRT_1", Body: "same text"})
	if err != nil || res.Status != pr.ReplyStatusAlreadyPresent || len(f.gh.posted) != 0 {
		t.Fatalf("%+v, %v, posted %v", res, err, f.gh.posted)
	}
}

func TestReplyIgnoresAMarkerAnotherAuthorWrote(t *testing.T) {
	f := newReplyFixture(t)
	fp := pgposted.ReplyFingerprint("PRRT_1", "x")
	f.gh.comments = []api.Comment{{Author: "someone-else", Body: "x " + pgposted.ReplyMarker(fp)}}
	res, err := f.reply(pr.ReplyRequest{ID: "foo/bar#42", ThreadID: "PRRT_1", Body: "x"})
	if err != nil || res.Status != pr.ReplyStatusPosted {
		t.Fatalf("%+v, %v", res, err)
	}
}

func TestReplyCommentPostsANewPRCommentForAnIssueCommentAndAReview(t *testing.T) {
	for _, id := range []string{"IC_1", "PRR_1"} {
		f := newReplyFixture(t)
		req := pr.ReplyRequest{ID: "foo/bar#42", CommentID: id, Body: "thanks"}
		res, err := f.reply(req)
		if err != nil || res.Status != pr.ReplyStatusPosted || res.Fingerprint != pgposted.ReplyFingerprint(id, "thanks") {
			t.Fatalf("%s: %+v, %v", id, res, err)
		}
		if len(f.gh.posted) != 1 || f.gh.posted[0] != "comment" || !strings.HasSuffix(f.gh.comments[0].Body, pgposted.ReplyMarker(res.Fingerprint)) {
			t.Fatalf("%s: posted %v, comments %+v", id, f.gh.posted, f.gh.comments)
		}
		if res, err = f.reply(req); err != nil || res.Status != pr.ReplyStatusAlreadyPresent || len(f.gh.posted) != 1 {
			t.Fatalf("%s retry: %+v, %v, posted %v", id, res, err, f.gh.posted)
		}
	}
}

func TestReplyRefusesBadRequestsWritingNothing(t *testing.T) {
	cases := map[string]pr.ReplyRequest{
		"no target":         {ID: "foo/bar#42", Body: "b"},
		"both targets":      {ID: "foo/bar#42", ThreadID: "PRRT_1", CommentID: "IC_1", Body: "b"},
		"empty body":        {ID: "foo/bar#42", ThreadID: "PRRT_1", Body: " \n"},
		"bad id":            {ID: "nonsense", ThreadID: "PRRT_1", Body: "b"},
		"other PR":          {ID: "foo/bar#42", ThreadID: "OTHER", Body: "b"},
		"thread as comment": {ID: "foo/bar#42", CommentID: "PRRT_1", Body: "b"},
		"comment as thread": {ID: "foo/bar#42", ThreadID: "IC_1", Body: "b"},
	}
	for name, req := range cases {
		f := newReplyFixture(t)
		if _, err := f.reply(req); !errors.Is(err, scriptout.ErrInvalidArgument) {
			t.Errorf("%s: err = %v, want invalid_argument", name, err)
		}
		if len(f.gh.posted) != 0 || len(f.eng.invalidations()) != 0 {
			t.Errorf("%s: wrote something: %v %v", name, f.gh.posted, f.eng.invalidations())
		}
	}
	f := newReplyFixture(t)
	if _, err := f.reply(pr.ReplyRequest{ID: "foo/bar#42", ThreadID: "MISSING", Body: "b"}); !errors.Is(err, scriptout.ErrNotFound) {
		t.Errorf("unknown target: %v, want not_found", err)
	}
}

func TestReplyBlockedByAPendingReviewIsAClearErrorAndWritesNothing(t *testing.T) {
	f := newReplyFixture(t)
	f.gh.postErr = errors.Join(github.ErrReplyBlockedByPendingReview, errors.New("HTTP 422"))
	res, err := f.reply(pr.ReplyRequest{ID: "foo/bar#42", ThreadID: "PRRT_1", Body: "b"})
	if !errors.Is(err, scriptout.ErrInvalidArgument) || !strings.Contains(err.Error(), "pending review") || !strings.Contains(err.Error(), "nothing was posted") {
		t.Fatalf("err = %v", err)
	}
	if res.Status != "" || len(f.gh.comments) != 0 || len(f.eng.invalidations()) != 0 {
		t.Fatalf("res %+v comments %v invalidations %v", res, f.gh.comments, f.eng.invalidations())
	}
}

func TestReplyOtherPostFailureStillMarksTheConversationStale(t *testing.T) {
	f := newReplyFixture(t)
	f.gh.postErr = errors.New("connection reset")
	if _, err := f.reply(pr.ReplyRequest{ID: "foo/bar#42", ThreadID: "PRRT_1", Body: "b"}); !errors.Is(err, scriptout.ErrUnavailable) {
		t.Fatalf("err = %v, want unavailable", err)
	}
	if got := f.eng.invalidations(); len(got) != 1 || !strings.HasSuffix(got[0], groups.Conversation) {
		t.Fatalf("invalidations = %v", got)
	}
}
