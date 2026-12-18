package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/connectord/store"
)

func seedConsumer(t *testing.T, seen time.Time) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "store.sqlite")
	st, _, err := store.Open(path, store.Options{Synchronous: "OFF"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutConsumer(context.Background(), store.ConsumerRow{Consumer: "old", View: "pr", AckedSeq: 3, SeenAt: seen}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func hasConsumer(t *testing.T, path, name string) bool {
	t.Helper()
	st, _, err := store.Open(path, store.Options{Synchronous: "OFF"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	_, ok, err := st.GetConsumer(context.Background(), name)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestConsumerRetire(t *testing.T) {
	now := time.Now()
	clock := func() time.Time { return now }
	cases := []struct {
		name     string
		seenAgo  time.Duration
		args     []string
		wantCode int
		wantGone bool
		wantErr  string
	}{
		{"idle cursor is dropped", 2 * time.Hour, []string{"old"}, 0, true, ""},
		{"recently polled cursor is refused", time.Minute, []string{"old"}, 11, false, "refusing"},
		{"force drops a recently polled cursor", time.Minute, []string{"--force", "old"}, 0, true, ""},
		{"flag after the name", time.Minute, []string{"old", "--force"}, 0, true, ""},
		{"idle window is tunable", time.Minute, []string{"--idle", "10s", "old"}, 0, true, ""},
		{"unknown consumer", 2 * time.Hour, []string{"nope"}, 4, false, "no consumer"},
		{"no name", 2 * time.Hour, nil, 2, false, "consumer name is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := seedConsumer(t, now.Add(-tc.seenAgo))
			var out, errb bytes.Buffer
			code := retireConsumer(tc.args, path, clock, &out, &errb)
			if code != tc.wantCode {
				t.Fatalf("code=%d want %d stderr=%q", code, tc.wantCode, errb.String())
			}
			if !strings.Contains(errb.String(), tc.wantErr) {
				t.Fatalf("stderr %q lacks %q", errb.String(), tc.wantErr)
			}
			if gone := !hasConsumer(t, path, "old"); gone != tc.wantGone {
				t.Fatalf("gone=%v want %v", gone, tc.wantGone)
			}
		})
	}
}
