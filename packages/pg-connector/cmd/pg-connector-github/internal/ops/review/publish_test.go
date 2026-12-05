package review

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/github"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/groups"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/connectord/governor"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider/pr"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

type publishFixture struct {
	t      *testing.T
	host   *fakeHost
	gh     *fakeGH
	eng    *fakeEngine
	handle scriptout.OpHandler
}

func newPublishFixture(t *testing.T) *publishFixture {
	t.Helper()
	f := &publishFixture{t: t, host: newFakeHost(headA), eng: &fakeEngine{}}
	f.host.viewer, f.host.author = "me", "me"
	f.gh = &fakeGH{host: f.host}
	f.handle = PublishHandler(PublishDeps{Engine: f.eng, Provider: f.gh})
	return f
}

func (f *publishFixture) publish(req pr.ReviewPublishRequest) (pr.ReviewPublishResult, error) {
	f.t.Helper()
	raw, _ := json.Marshal(req)
	out, err := f.handle.Handle(context.Background(), raw)
	res, _ := out.(pr.ReviewPublishResult)
	return res, err
}

func (f *publishFixture) mustPublish(req pr.ReviewPublishRequest) pr.ReviewPublishResult {
	f.t.Helper()
	res, err := f.publish(req)
	if err != nil {
		f.t.Fatalf("review_publish: %v", err)
	}
	return res
}

func (f *publishFixture) wroteNothing() {
	f.t.Helper()
	if len(f.host.publishes) != 0 || len(f.eng.invalidations()) != 0 || slices.Contains(f.gh.ops, "publish") {
		f.t.Fatalf("something was written: publishes %v invalidations %v ops %v", f.host.publishes, f.eng.invalidations(), f.gh.ops)
	}
}

func TestPublishOpIsRegisteredUnderItsOwnName(t *testing.T) {
	if PublishOpName != "review_publish" || len(PublishOps) != 1 || PublishOps[0] != "review_publish" {
		t.Fatalf("PublishOpName %q PublishOps %v", PublishOpName, PublishOps)
	}
	h := PublishHandler(PublishDeps{})
	if _, err := h.Handle(context.Background(), []byte(`{"id":`)); !errors.Is(err, scriptout.ErrInvalidArgument) {
		t.Errorf("malformed arguments: %v", err)
	}
	if _, err := h.Handle(context.Background(), []byte(`{"id":"foo/bar#1"}`)); !errors.Is(err, scriptout.ErrUnavailable) {
		t.Errorf("unwired handler: %v", err)
	}
	if _, err := newPublishFixture(t).publish(pr.ReviewPublishRequest{ID: "nonsense"}); !errors.Is(err, scriptout.ErrInvalidArgument) {
		t.Errorf("bad id: %v", err)
	}
}

func TestPublishPublishesOwnPRAndMarksGroupsStale(t *testing.T) {
	f := newPublishFixture(t)
	rev := f.host.addPending(headA, "body")
	res := f.mustPublish(pr.ReviewPublishRequest{ID: "foo/bar#42"})
	if res.Status != pr.PublishStatusPublished || res.ReviewID != rev.nodeID() || res.AsOf == "" {
		t.Fatalf("result = %+v", res)
	}
	if len(f.host.pending) != 0 || len(f.host.submitted) != 1 {
		t.Fatalf("pending %d submitted %d", len(f.host.pending), len(f.host.submitted))
	}
	if got := f.host.publishes; len(got) != 1 || got[0] != rev.nodeID() {
		t.Fatalf("publishes = %v", got)
	}
	want := []string{"foo/bar#42 " + string(groups.Pending), "foo/bar#42 " + string(groups.Conversation)}
	if got := f.eng.invalidations(); !slices.Equal(got, want) {
		t.Fatalf("invalidations = %v, want %v", got, want)
	}
	// Every origin call is a class 2 write.
	for i, m := range f.gh.metas {
		if m.Class != governor.ClassInvalidated || m.Purpose != governor.PurposeWrite {
			t.Errorf("call %q made as %+v", f.gh.ops[i], m)
		}
	}
}

func TestPublishRefusesAPRTheIdentityDidNotAuthor(t *testing.T) {
	f := newPublishFixture(t)
	f.host.author = "someone-else"
	f.host.addPending(headA, "body")
	res := f.mustPublish(pr.ReviewPublishRequest{ID: "foo/bar#42"})
	if res.Status != pr.PublishStatusNotOwnPR || res.Viewer != "me" || res.PRAuthor != "someone-else" {
		t.Fatalf("result = %+v", res)
	}
	f.wroteNothing()
	if len(f.host.pending) != 1 {
		t.Fatal("the pending review was touched")
	}
}

func TestPublishOwnershipIsCaseInsensitive(t *testing.T) {
	f := newPublishFixture(t)
	f.host.author = "ME"
	f.host.addPending(headA, "body")
	if res := f.mustPublish(pr.ReviewPublishRequest{ID: "foo/bar#42"}); res.Status != pr.PublishStatusPublished {
		t.Fatalf("result = %+v", res)
	}
}

func TestPublishAnyAuthorPublishesAndSkipsTheOwnershipReads(t *testing.T) {
	f := newPublishFixture(t)
	f.host.author = "someone-else"
	f.host.addPending(headA, "body")
	res := f.mustPublish(pr.ReviewPublishRequest{ID: "foo/bar#42", AnyAuthor: true})
	if res.Status != pr.PublishStatusPublished {
		t.Fatalf("result = %+v", res)
	}
	if slices.Contains(f.gh.ops, "viewer") || slices.Contains(f.gh.ops, "author") {
		t.Fatalf("ops = %v", f.gh.ops)
	}
}

func TestPublishRefusesAChangedReview(t *testing.T) {
	f := newPublishFixture(t)
	rev := f.host.addPending(headA, "body")
	digest := reviewDigestOf(ptrNode(f, rev))
	// The review changes after the caller read its digest.
	rev.body = "body edited by a person"
	res := f.mustPublish(pr.ReviewPublishRequest{ID: "foo/bar#42", ReviewDigest: digest})
	if res.Status != pr.PublishStatusDigestMismatch || res.ReviewDigest == digest || res.ReviewDigest == "" {
		t.Fatalf("result = %+v", res)
	}
	f.wroteNothing()
}

func TestPublishPublishesWhenTheDigestMatches(t *testing.T) {
	f := newPublishFixture(t)
	rev := f.host.addPending(headA, "body")
	digest := reviewDigestOf(ptrNode(f, rev))
	res := f.mustPublish(pr.ReviewPublishRequest{ID: "foo/bar#42", ReviewDigest: digest})
	if res.Status != pr.PublishStatusPublished || res.ReviewDigest != digest {
		t.Fatalf("result = %+v", res)
	}
}

func TestPublishWithNoPendingReviewIsNotAFailure(t *testing.T) {
	f := newPublishFixture(t)
	f.host.author = "someone-else" // ownership is not even consulted
	res, err := f.publish(pr.ReviewPublishRequest{ID: "foo/bar#42", ReviewDigest: "whatever"})
	if err != nil || res.Status != pr.PublishStatusNoPending || res.ReviewID != "" {
		t.Fatalf("result = %+v err %v", res, err)
	}
	f.wroteNothing()
}

func TestPublishFailureIsAnErrorAndStillInvalidates(t *testing.T) {
	f := newPublishFixture(t)
	f.host.addPending(headA, "body")
	f.host.publishErr = errors.New("boom")
	_, err := f.publish(pr.ReviewPublishRequest{ID: "foo/bar#42"})
	if !errors.Is(err, scriptout.ErrUnavailable) {
		t.Fatalf("err = %v, want unavailable", err)
	}
	// The host may have applied the write, so the groups are marked stale.
	if len(f.eng.invalidations()) != 2 {
		t.Fatalf("invalidations = %v", f.eng.invalidations())
	}
}

func ptrNode(f *publishFixture, r *hostReview) *github.PendingReviewNode {
	n := f.host.toNode(r)
	return &n
}
