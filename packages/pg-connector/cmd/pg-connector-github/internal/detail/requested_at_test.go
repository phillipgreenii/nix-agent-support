package detail

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/groups"
)

// nodeAnswer is a one-PR answer with the given requested logins and a raw
// timelineItems value ("" leaves the field out of the answer).
func nodeAnswer(requested []string, timeline string) []byte {
	var rr []string
	for _, l := range requested {
		rr = append(rr, `{"requestedReviewer":{"login":"`+l+`"}}`)
	}
	tl := ""
	if timeline != "" {
		tl = `,"timelineItems":` + timeline
	}
	return []byte(`{"data":{"rateLimit":{"cost":1,"remaining":4900,"resetAt":"2026-10-12T10:00:00Z"},"nodes":[` +
		`{"id":"PR_1","mergeStateStatus":"CLEAN","merged":false,"additions":1,"deletions":1,"changedFiles":1,` +
		`"reviewRequests":{"nodes":[` + strings.Join(rr, ",") + `]}` + tl + `}]}}`)
}

func ev(kind, at, login string) string {
	return `{"__typename":"` + kind + `","createdAt":"` + at + `","requestedReviewer":{"login":"` + login + `"}}`
}

func fetchRequestedAt(t *testing.T, requested []string, timeline string) (Detail, []byte) {
	t.Helper()
	gh := &countingGH{answer: func([]string) ([]byte, error) { return nodeAnswer(requested, timeline), nil }}
	f, _, _ := newFetcher(t, gh)
	got := f.Fetch(context.Background(), background, []groups.Target{{NodeID: "PR_1"}})
	if len(got) != 1 || got[0].Err != nil {
		t.Fatalf("outcome = %+v", got)
	}
	d, err := Decode(got[0].Content)
	if err != nil {
		t.Fatal(err)
	}
	return d, got[0].Content
}

func TestRequestedAt(t *testing.T) {
	const req, rem = "ReviewRequestedEvent", "ReviewRequestRemovedEvent"
	cases := []struct {
		name      string
		requested []string
		timeline  string
		want      map[string]string
	}{
		{
			"single request",
			[]string{"alice"},
			`{"nodes":[` + ev(req, "2026-10-01T10:00:00Z", "alice") + `]}`,
			map[string]string{"alice": "2026-10-01T10:00:00Z"},
		},
		{
			"re-request: the latest wins",
			[]string{"alice"},
			`{"nodes":[` + ev(req, "2026-10-01T10:00:00Z", "alice") + `,` + ev(rem, "2026-10-02T10:00:00Z", "alice") + `,` +
				ev(req, "2026-10-03T10:00:00Z", "alice") + `]}`,
			map[string]string{"alice": "2026-10-03T10:00:00Z"},
		},
		{
			"removed request has no time",
			[]string{"bob"},
			`{"nodes":[` + ev(req, "2026-10-01T10:00:00Z", "alice") + `,` + ev(rem, "2026-10-02T10:00:00Z", "alice") + `,` +
				ev(req, "2026-10-01T11:00:00Z", "bob") + `]}`,
			map[string]string{"bob": "2026-10-01T11:00:00Z"},
		},
		{
			"removed and still listed as requested",
			[]string{"alice"},
			`{"nodes":[` + ev(req, "2026-10-01T10:00:00Z", "alice") + `,` + ev(rem, "2026-10-02T10:00:00Z", "alice") + `]}`,
			nil,
		},
		{"timeline null", []string{"alice"}, `null`, nil},
		{"timeline absent", []string{"alice"}, ``, nil},
		{
			"event for a login that is no longer requested is dropped",
			[]string{"bob"},
			`{"nodes":[` + ev(req, "2026-10-01T10:00:00Z", "alice") + `]}`, nil,
		},
		{
			"null requested reviewer is skipped",
			[]string{"alice"},
			`{"nodes":[{"__typename":"ReviewRequestedEvent","createdAt":"2026-10-01T10:00:00Z","requestedReviewer":null}]}`, nil,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, content := fetchRequestedAt(t, c.requested, c.timeline)
			if !reflect.DeepEqual(d.ReviewRequestedAt, c.want) {
				t.Errorf("ReviewRequestedAt = %v, want %v", d.ReviewRequestedAt, c.want)
			}
			if c.want == nil && strings.Contains(string(content), "reviewRequestedAt") {
				t.Errorf("an empty map must be omitted, content %s", content)
			}
			if got := strings.Join(d.ReviewRequests, ","); got != strings.Join(c.requested, ",") {
				t.Errorf("ReviewRequests = %q, want %q", got, c.requested)
			}
		})
	}
}

func TestRequestedAt_ChangesTheFingerprint(t *testing.T) {
	a := Detail{ReviewRequests: []string{"alice"}, ReviewRequestedAt: map[string]string{"alice": "2026-10-01T10:00:00Z"}}
	b := Detail{ReviewRequests: []string{"alice"}, ReviewRequestedAt: map[string]string{"alice": "2026-10-03T10:00:00Z"}}
	if Fingerprint(a) == Fingerprint(b) {
		t.Error("a re-request must change the fingerprint")
	}
	var round Detail
	raw, _ := a.canonical()
	if err := json.Unmarshal(raw, &round); err != nil || !reflect.DeepEqual(round, a) {
		t.Errorf("round trip = %+v (%v)", round, err)
	}
}
