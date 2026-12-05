package settletest

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/settle"
)

func TestQuietRecorderLogsEachCallAndReturnsCannedValues(t *testing.T) {
	at := time.Unix(1_000, 0)
	q := &QuietRecorder{Log: &EffectLog{}, NewestAt: at, Size: 77, SizeOK: true, Tail: true}
	f := settle.FileRow{ID: 9}

	if got := q.Newest(context.Background(), []settle.FileRow{f, {ID: 10}}); !got.Equal(at) {
		t.Fatalf("Newest = %v, want %v", got, at)
	}
	if n, ok := q.OriginalSize(f); n != 77 || !ok {
		t.Fatalf("OriginalSize = %d, %v", n, ok)
	}
	if !q.TailMatches(f, 500) {
		t.Fatal("TailMatches = false, want the canned true")
	}
	want := []Call{
		{Port: "QuietFacts", Method: "Newest", Detail: "files=2"},
		{Port: "QuietFacts", Method: "OriginalSize", Detail: "file=9"},
		{Port: "QuietFacts", Method: "TailMatches", Detail: "file=9 offset=500"},
	}
	if got := q.Log.Snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("log = %+v\nwant %+v", got, want)
	}
}
