package beads

import (
	"context"
	"strings"
	"testing"
)

func TestRecordHandback_writesSessionLabel(t *testing.T) {
	var got []string
	r := fnRunner(func(a ...string) (string, error) { got = a; return "", nil })
	if err := RecordHandback(context.Background(), r, "zr-1", "sess-a"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, " ") != "update zr-1 --add-label handback:sess-a" {
		t.Errorf("got %v", got)
	}
	if err := RecordHandback(context.Background(), r, "zr-1", ""); err == nil {
		t.Error("empty session id must error")
	}
}

func TestHandbackCountAndSessions(t *testing.T) {
	iss := Issue{Labels: []string{"x", "handback:b", "handback:a", "handback:a", "budget-stop:c"}}
	if n := HandbackCount(iss); n != 2 {
		t.Errorf("HandbackCount = %d, want 2", n)
	}
	if got := strings.Join(HandbackSessions(iss), ","); got != "a,b" {
		t.Errorf("HandbackSessions = %q, want a,b", got)
	}
}

func TestAppendHandbackSigKeepsTheNewest(t *testing.T) {
	s := ""
	for _, g := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"} {
		s = AppendHandbackSig(s, g)
	}
	if s != "c,d,e,f,g,h,i,j" {
		t.Errorf("got %q", s)
	}
}

func TestResetHandbacks(t *testing.T) {
	run := func(iss Issue, head string) []string {
		var calls []string
		r := fnRunner(func(a ...string) (string, error) { calls = append(calls, strings.Join(a, " ")); return "", nil })
		if err := ResetHandbacks(context.Background(), r, "zr-1", iss, head); err != nil {
			t.Fatal(err)
		}
		return calls
	}
	if calls := run(Issue{Labels: []string{"keep"}}, ""); len(calls) != 0 {
		t.Errorf("nothing to clear: wrote %v", calls)
	}
	calls := run(Issue{Labels: []string{"keep", "handback:a", "handback:b"}}, "")
	want := "update zr-1 --remove-label handback:a --remove-label handback:b --set-metadata handback_sigs="
	if len(calls) != 1 || calls[0] != want {
		t.Errorf("close reset = %v, want [%s]", calls, want)
	}
	calls = run(Issue{Labels: []string{"handback:a"}}, "abc123")
	want = "update zr-1 --remove-label handback:a --set-metadata handback_sigs= --set-metadata handback_head=abc123"
	if len(calls) != 1 || calls[0] != want {
		t.Errorf("advance reset = %v, want [%s]", calls, want)
	}
}

func TestLatestComment(t *testing.T) {
	r := fnRunner(func(a ...string) (string, error) {
		if strings.Join(a, " ") != "comments zr-1 --json" {
			t.Fatalf("args %v", a)
		}
		return `{"data":[{"text":"old","created_at":"2026-12-16T01:00:00Z"},{"text":"HANDBACK reason=git-auth: x","created_at":"2026-12-16T02:00:00Z"}]}`, nil
	})
	got, err := LatestComment(context.Background(), r, "zr-1")
	if err != nil || got != "HANDBACK reason=git-auth: x" {
		t.Fatalf("got %q err %v", got, err)
	}
	empty := fnRunner(func(a ...string) (string, error) { return "", nil })
	if got, err := LatestComment(context.Background(), empty, "zr-1"); err != nil || got != "" {
		t.Fatalf("empty: got %q err %v", got, err)
	}
	none := fnRunner(func(a ...string) (string, error) { return `{"data":[]}`, nil })
	if got, err := LatestComment(context.Background(), none, "zr-1"); err != nil || got != "" {
		t.Fatalf("none: got %q err %v", got, err)
	}
}
