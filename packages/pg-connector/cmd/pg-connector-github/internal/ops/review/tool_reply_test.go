package review

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/pending"
	pgposted "github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/posted"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider/pr"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// toolReplyFixture is a PR with one submitted thread the tool can answer.
func toolReplyFixture(t *testing.T) *submitFixture {
	t.Helper()
	f := newSubmitFixture(t)
	f.host.addSubmitted("old", hostComment{id: "C_s", threadID: "PRRT_sub", path: "main.go", line: 3, body: "earlier"})
	return f
}

func toolReply(thread, body string) pr.ReviewComment {
	return pr.ReviewComment{ThreadID: thread, Body: body, ToolReply: true}
}

func TestSubmitToolReplyIsStampedWithThePgReplyMarker(t *testing.T) {
	f := toolReplyFixture(t)
	res := f.mustSubmit(req("", toolReply("PRRT_sub", "decision: fixing it")))
	if res.Status != pr.StatusPosted || res.Added != 1 {
		t.Fatalf("result = %+v", res)
	}
	fp := pgposted.ReplyFingerprint("PRRT_sub", "decision: fixing it")
	if len(f.host.writes) != 1 || len(f.host.writes[0].items) != 1 {
		t.Fatalf("writes = %+v", f.host.writes)
	}
	body := f.host.writes[0].items[0].Body
	if !strings.Contains(body, pgposted.ReplyMarker(fp)) {
		t.Errorf("the reply must carry the pg-reply marker with the reply fingerprint: %q", body)
	}
	if strings.Contains(body, "pg-fp:") {
		t.Errorf("a tool reply must not carry the pg-fp marker: %q", body)
	}
	if !f.sidecar().Has(fp) {
		t.Errorf("the reply fingerprint must be recorded in the sidecar: %+v", f.sidecar())
	}
}

func TestSubmitPlainReplyKeepsThePgFpMarker(t *testing.T) {
	f := toolReplyFixture(t)
	f.mustSubmit(req("", pr.ReviewComment{ThreadID: "PRRT_sub", Body: "plain"}))
	body := f.host.writes[0].items[0].Body
	if !strings.Contains(body, pgposted.Marker(pgposted.ReplyFingerprint("PRRT_sub", "plain"))) || strings.Contains(body, "pg-reply:") {
		t.Errorf("a plain reply carries only pg-fp: %q", body)
	}
}

// A decision reply reconciles as landed, is recorded, and a replay is
// already_present without a second write.
func TestSubmitToolReplyReplayIsAlreadyPresent(t *testing.T) {
	f := toolReplyFixture(t)
	request := req("", toolReply("PRRT_sub", "decision"))
	f.mustSubmit(request)
	writes := len(f.host.writes)
	res := f.mustSubmit(request)
	if res.Status != pr.StatusNoChange || res.AlreadyPresent != 1 || res.Added != 0 {
		t.Fatalf("replay = %+v", res)
	}
	if len(f.host.writes) != writes {
		t.Errorf("a replay wrote again: %d writes", len(f.host.writes))
	}
}

// A comment the host holds with the pg-reply marker for the same thread and
// body, as a pr reply posts it (outside the pending review), counts as present
// for submit, for a tool reply and for a plain one.
func TestSubmitHostPgReplyCommentCountsAsPresent(t *testing.T) {
	for _, toolFlag := range []bool{true, false} {
		f := newSubmitFixture(t)
		fp := pgposted.ReplyFingerprint("PRRT_sub", "decision")
		f.host.addSubmitted("old", hostComment{
			id: "C_s", threadID: "PRRT_sub", path: "main.go", line: 3,
			body: "decision\n\n" + attribution(headA) + "\n" + pgposted.ReplyMarker(fp),
		})
		res := f.mustSubmit(req("", pr.ReviewComment{ThreadID: "PRRT_sub", Body: "decision", ToolReply: toolFlag}))
		if res.Status != pr.StatusNoChange || res.AlreadyPresent != 1 {
			t.Fatalf("tool_reply=%t: result = %+v", toolFlag, res)
		}
		f.untouched()
	}
}

func TestSubmitToolReplyRejectsBadRequests(t *testing.T) {
	cases := map[string][]pr.ReviewComment{
		"tool_reply on a new point": {{Path: "a.go", Line: 1, Body: "x", ToolReply: true}},
		"same reply, different tool_reply": {
			{ThreadID: "PRRT_sub", Body: "same"},
			{ThreadID: "PRRT_sub", Body: "same", ToolReply: true},
		},
		"same reply, different tool_reply, other order": {
			{ThreadID: "PRRT_sub", Body: "same", ToolReply: true},
			{ThreadID: "PRRT_sub", Body: "same"},
		},
	}
	for name, cs := range cases {
		t.Run(name, func(t *testing.T) {
			f := toolReplyFixture(t)
			_, err := f.submit(req("", cs...))
			isCode(t, err, scriptout.ErrInvalidArgument)
			f.untouched()
		})
	}
	// The same reply twice with the same flag still merges into one item.
	f := toolReplyFixture(t)
	res := f.mustSubmit(req("", toolReply("PRRT_sub", "same"), toolReply("PRRT_sub", "same")))
	if res.Added != 1 {
		t.Errorf("identical tool replies must merge: %+v", res)
	}
}

func TestSubmitMarksConversationStaleOnlyWhenAReplyWasWritten(t *testing.T) {
	f := toolReplyFixture(t)
	f.mustSubmit(req("", point("a.go", 1, "finding")))
	if got := f.eng.invalidations(); !slices.Equal(got, []string{"foo/bar#42 pending"}) {
		t.Fatalf("a point alone invalidates only pending: %v", got)
	}

	for _, c := range []pr.ReviewComment{
		toolReply("PRRT_sub", "decision"),
		{ThreadID: "PRRT_sub", Body: "plain reply"},
	} {
		g := toolReplyFixture(t)
		g.mustSubmit(req("", c))
		got := g.eng.invalidations()
		if !slices.Contains(got, "foo/bar#42 pending") || !slices.Contains(got, "foo/bar#42 conversation") {
			t.Errorf("a written reply (tool_reply=%t) must invalidate pending and conversation: %v", c.ToolReply, got)
		}
	}

	// A replayed reply wrote nothing: nothing is invalidated.
	g := toolReplyFixture(t)
	g.mustSubmit(req("", toolReply("PRRT_sub", "decision")))
	n := len(g.eng.invalidations())
	g.mustSubmit(req("", toolReply("PRRT_sub", "decision")))
	if len(g.eng.invalidations()) != n {
		t.Errorf("a replay invalidated: %v", g.eng.invalidations())
	}
}

func TestSubmitReviewDigestInEveryStatus(t *testing.T) {
	f := newSubmitFixture(t)
	none := f.mustSubmit(req(""))
	if none.Status != pr.StatusNoChange || none.State != pr.StateNone || none.ReviewDigest != "" {
		t.Fatalf("no pending review: %+v", none)
	}

	posted := f.mustSubmit(req("summary", point("a.go", 1, "one")))
	if posted.Status != pr.StatusPosted || posted.ReviewDigest == "" {
		t.Fatalf("posted: %+v", posted)
	}
	appended := f.mustSubmit(req("summary", point("a.go", 2, "two")))
	if appended.Status != pr.StatusAppend || appended.ReviewDigest == "" || appended.ReviewDigest == posted.ReviewDigest {
		t.Fatalf("append must carry a new digest: %+v vs %+v", appended, posted)
	}
	noChange := f.mustSubmit(req("summary", point("a.go", 2, "two")))
	if noChange.Status != pr.StatusNoChange || noChange.ReviewDigest != appended.ReviewDigest {
		t.Fatalf("no_change must carry the digest of the unchanged review: %+v vs %+v", noChange, appended)
	}
}

func TestSubmitReviewDigestChangesOnAnyEditToTheReview(t *testing.T) {
	f := newSubmitFixture(t)
	f.mustSubmit(req("summary", point("a.go", 1, "one")))
	same := req("summary", point("a.go", 1, "one"))
	base := f.mustSubmit(same).ReviewDigest
	rev := f.host.pending[0]

	rev.body += "\n\nan edit by hand"
	afterBody := f.mustSubmit(same).ReviewDigest
	if afterBody == base {
		t.Error("an edit to the review body did not change the digest")
	}
	rev.comments[0].body += " (edited)"
	afterComment := f.mustSubmit(same).ReviewDigest
	if afterComment == afterBody {
		t.Error("an edit to a comment did not change the digest")
	}
	rev.comments = append(rev.comments, hostComment{id: "C_new", threadID: "T_new", path: "b.go", line: 1, body: "by hand", commit: headA})
	if f.mustSubmit(same).ReviewDigest == afterComment {
		t.Error("an added comment did not change the digest")
	}
}

// The digest review_submit returns and the one review_pending reports are one
// function over the same review, so a caller can compare them.
func TestSubmitDigestEqualsThePendingRecordsDigest(t *testing.T) {
	f := newSubmitFixture(t)
	res := f.mustSubmit(req("summary", point("a.go", 1, "one")))
	data, err := f.host.snapshot()
	if err != nil {
		t.Fatal(err)
	}
	got, err := pending.Compute(data, "", "foo/bar", 42, time.Now(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Review == nil || got.Review.ReviewDigest != res.ReviewDigest {
		t.Fatalf("pending digest = %+v, submit digest = %q", got.Review, res.ReviewDigest)
	}
	// What submit wrote is the tool's alone.
	if !got.Review.ToolOwned || !got.Review.BodyToolGenerated || !got.Review.Comments[0].ToolGenerated {
		t.Errorf("a review written only by submit must be tool owned: %+v", got.Review)
	}
}
