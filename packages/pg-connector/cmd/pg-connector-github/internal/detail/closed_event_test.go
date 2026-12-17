package detail

import (
	"context"
	"strings"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/groups"
)

// closedAnswer is a one-PR answer carrying the given raw closedEvents value
// ("" leaves the alias out) and a review-request timeline of n events.
func closedAnswer(closed string, n int) []byte {
	tl := make([]string, n)
	for i := range tl {
		tl[i] = ev("ReviewRequestedEvent", "2026-10-01T10:00:00Z", "alice")
	}
	ce := ""
	if closed != "" {
		ce = `,"closedEvents":` + closed
	}
	return []byte(`{"data":{"rateLimit":{"cost":1,"remaining":4900,"resetAt":"2026-10-12T10:00:00Z"},"nodes":[` +
		`{"id":"PR_1","mergeStateStatus":"CLEAN","merged":false,"additions":1,"deletions":1,"changedFiles":1,` +
		`"reviewRequests":{"nodes":[]}` + ce + `,"timelineItems":{"nodes":[` + strings.Join(tl, ",") + `]}}]}}`)
}

func fetchClosed(t *testing.T, answer []byte) Detail {
	t.Helper()
	gh := &countingGH{answer: func([]string) ([]byte, error) { return answer, nil }}
	f, _, _ := newFetcher(t, gh)
	got := f.Fetch(context.Background(), background, []groups.Target{{NodeID: "PR_1"}})
	if len(got) != 1 || got[0].Err != nil {
		t.Fatalf("outcome = %+v", got)
	}
	d, err := Decode(got[0].Content)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestClosedEvent(t *testing.T) {
	cases := []struct {
		name               string
		closed             string
		timelineLen        int
		by, at, id, absent string
	}{
		{
			// The verified real shape: an ordinary User account, no [bot] suffix.
			"user actor",
			`{"nodes":[{"id":"CE_1","createdAt":"2026-12-01T10:00:00Z","actor":{"login":"zr-cicd"}}]}`, 1,
			"zr-cicd", "2026-12-01T10:00:00Z", "CE_1", "",
		},
		{
			"null actor keeps the event but has no closer",
			`{"nodes":[{"id":"CE_2","createdAt":"2026-12-02T10:00:00Z","actor":null}]}`, 1,
			"", "2026-12-02T10:00:00Z", "CE_2", "closedBy",
		},
		{
			"newest of several close events wins",
			`{"nodes":[{"id":"CE_1","createdAt":"2026-12-01T10:00:00Z","actor":{"login":"a"}},` +
				`{"id":"CE_3","createdAt":"2026-12-03T10:00:00Z","actor":{"login":"b"}}]}`, 1,
			"b", "2026-12-03T10:00:00Z", "CE_3", "",
		},
		{
			// 150 review-request events do not push the close event out: it is read
			// through its own aliased connection.
			"timeline longer than 100 items",
			`{"nodes":[{"id":"CE_4","createdAt":"2026-12-04T10:00:00Z","actor":{"login":"zr-cicd"}}]}`, 150,
			"zr-cicd", "2026-12-04T10:00:00Z", "CE_4", "",
		},
		{"no close event", `{"nodes":[]}`, 1, "", "", "", "closedEventId"},
		{"alias null", `null`, 1, "", "", "", "closedEventId"},
		{"alias absent", ``, 1, "", "", "", "closedEventId"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := fetchClosed(t, closedAnswer(c.closed, c.timelineLen))
			if d.ClosedBy != c.by || d.ClosedAt != c.at || d.ClosedEventID != c.id {
				t.Errorf("closed = (%q, %q, %q), want (%q, %q, %q)", d.ClosedBy, d.ClosedAt, d.ClosedEventID, c.by, c.at, c.id)
			}
			b, _ := d.canonical()
			if c.absent != "" && strings.Contains(string(b), c.absent) {
				t.Errorf("%s must be omitted, content %s", c.absent, b)
			}
		})
	}
}

func TestClosedEvent_ChangesTheFingerprint(t *testing.T) {
	a := Detail{ClosedEventID: "CE_1", ClosedBy: "x"}
	b := Detail{ClosedEventID: "CE_2", ClosedBy: "x"}
	if Fingerprint(a) == Fingerprint(b) {
		t.Error("a new close event must change the fingerprint")
	}
}
