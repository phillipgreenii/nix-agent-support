package interpret

import "testing"

// Interpretation.ReviewRequestedAt carries the connector's review-request
// time for the operator's own login, and only while the waiting-on reason is
// review-requested.

func requestTimeOf(t *testing.T, extra map[string]any) string {
	t.Helper()
	pr := map[string]any{"head_sha": "new", "merge_state_status": "BLOCKED"}
	for k, v := range extra {
		pr[k] = v
	}
	interp, err := Interpret(teamPRFacts(t, pr, nil), wiringClock, wiringConfig())
	if err != nil {
		t.Fatal(err)
	}
	return interp.ReviewRequestedAt
}

func TestInterpret_ReviewRequestedAt_SelfRequest(t *testing.T) {
	got := requestTimeOf(t, map[string]any{
		"review_requests":     []string{"me"},
		"review_requested_at": map[string]string{"me": "2026-09-30T08:00:00Z"},
	})
	if got != "2026-09-30T08:00:00Z" {
		t.Fatalf("ReviewRequestedAt = %q, want the self request time", got)
	}
}

func TestInterpret_ReviewRequestedAt_NormalizedToUTC(t *testing.T) {
	got := requestTimeOf(t, map[string]any{
		"review_requests":     []string{"me"},
		"review_requested_at": map[string]string{"me": "2026-09-30T04:00:00-04:00"},
	})
	if got != "2026-09-30T08:00:00Z" {
		t.Fatalf("ReviewRequestedAt = %q, want UTC form", got)
	}
}

func TestInterpret_ReviewRequestedAt_FieldAbsent(t *testing.T) {
	if got := requestTimeOf(t, map[string]any{"review_requests": []string{"me"}}); got != "" {
		t.Fatalf("ReviewRequestedAt = %q, want empty", got)
	}
}

func TestInterpret_ReviewRequestedAt_ForSomeoneElse(t *testing.T) {
	got := requestTimeOf(t, map[string]any{
		"review_requests":     []string{"me", "bob"},
		"review_requested_at": map[string]string{"bob": "2026-09-30T08:00:00Z"},
	})
	if got != "" {
		t.Fatalf("ReviewRequestedAt = %q, want empty for another login's time", got)
	}
}

func TestInterpret_ReviewRequestedAt_MalformedTimeIgnored(t *testing.T) {
	got := requestTimeOf(t, map[string]any{
		"review_requests":     []string{"me"},
		"review_requested_at": map[string]string{"me": "yesterday"},
	})
	if got != "" {
		t.Fatalf("ReviewRequestedAt = %q, want empty", got)
	}
}

func TestInterpret_ReviewRequestedAt_OtherReasonUnaffected(t *testing.T) {
	// Self is not requested (a team is), so the reason is not review-requested.
	got := requestTimeOf(t, map[string]any{
		"review_requests":     []string{"some-team"},
		"review_requested_at": map[string]string{"me": "2026-09-30T08:00:00Z"},
	})
	if got != "" {
		t.Fatalf("ReviewRequestedAt = %q, want empty when the reason is not review-requested", got)
	}
}
