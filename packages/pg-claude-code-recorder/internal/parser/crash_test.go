package parser_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/parser"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/sources"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/testkit"
)

func crashLine(f, r, i int) string {
	return fmt.Sprintf(`{"type":"assistant","uuid":"u%d-%d-%d","sessionId":"example-session-%d","timestamp":"2026-10-29T20:00:00Z","message":{"id":"m%d-%d-%d","model":"example-model-a","role":"assistant","usage":{"output_tokens":5},"content":[{"type":"text","text":"some words %d"}]}}`+"\n", f, r, i, f, f, r, i, r)
}

func TestCoalesceWaitsForTheBurstThenReturns(t *testing.T) {
	k := testkit.New(t)
	p := parser.New(parser.Config{Store: k.Store, GroupWindow: 60 * time.Millisecond, GroupMaxWait: 400 * time.Millisecond})
	start := time.Now()
	stop := make(chan struct{})
	done := make(chan bool)
	go func() { done <- p.Coalesce(stop) }()
	// A wake-up every 30 ms keeps the quiet window open until the burst ends.
	for i := 0; i < 5; i++ {
		// 30 ms is half the 60 ms quiet window, so each wake-up lands inside it.
		// Coalesce uses real timers (parser.Config has no clock for them), so
		// these windows are real time and are the spec of the bounds below;
		// left as is (0.66 s plain, 0.73 s -race measured).
		time.Sleep(30 * time.Millisecond)
		p.Notify(int64(i + 1))
	}
	if !<-done {
		t.Fatal("Coalesce reported a stop")
	}
	if el := time.Since(start); el < 150*time.Millisecond || el > 390*time.Millisecond {
		t.Fatalf("Coalesce returned after %v, want after the burst (about 150 ms + the 60 ms window)", el)
	}
	// An endless burst is cut at the maximum wait.
	go func() { done <- p.Coalesce(stop) }()
	start = time.Now()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for ok := false; !ok; {
		select {
		case ok = <-done:
		case <-tick.C:
			p.Notify(1)
		}
	}
	if el := time.Since(start); el < 380*time.Millisecond || el > 900*time.Millisecond {
		t.Fatalf("a burst that never ends was cut after %v, want about the 400 ms maximum", el)
	}
	// Stop wins.
	go func() { done <- p.Coalesce(stop) }()
	close(stop)
	if <-done {
		t.Fatal("Coalesce did not report the stop")
	}
}

func TestGroupCommitParsesManyFilesInOneTransactionAndBumpsParseSeqOnce(t *testing.T) {
	k := testkit.New(t)
	var ids []int64
	for f := 0; f < 10; f++ {
		ids = append(ids, k.Add("example-proj", fmt.Sprintf("example-session-%d.jsonl", f), strings.Repeat(crashLine(f, 0, 0), 3)))
	}
	wrote := 0
	k.Store.OnWrite(func() { wrote++ })
	seq := k.Count(`SELECT COALESCE((SELECT CAST(value AS INTEGER) FROM meta WHERE key='parse_seq'),0)`)
	for _, id := range ids {
		k.Parser.Notify(id)
	}
	if err := k.Parser.Drain(); err != nil {
		t.Fatal(err)
	}
	if wrote != 1 {
		t.Fatalf("a drain of 10 dirty files committed %d transactions, want 1", wrote)
	}
	if got := k.Count(`SELECT CAST(value AS INTEGER) FROM meta WHERE key='parse_seq'`); got != seq+1 {
		t.Fatalf("parse_seq moved %d -> %d, want one bump per batch", seq, got)
	}
	if n := k.Count(`SELECT COUNT(*) FROM records`); n != 60 {
		t.Fatalf("records = %d, want 60 (30 lines, 2 records each)", n)
	}
	// Nothing new: no transaction and no bump.
	for _, id := range ids {
		k.Parser.Notify(id)
	}
	if err := k.Parser.Drain(); err != nil {
		t.Fatal(err)
	}
	if wrote != 1 {
		t.Fatalf("a drain with nothing to parse committed (%d)", wrote)
	}
}

func TestGroupCommitIsBoundedByRecordsAndStillFinishes(t *testing.T) {
	k := testkit.New(t)
	var ids []int64
	for f := 0; f < 10; f++ {
		ids = append(ids, k.Add("example-proj", fmt.Sprintf("example-session-%d.jsonl", f), strings.Repeat(crashLine(f, 0, 0), 3)))
	}
	p := parser.New(parser.Config{Store: k.Store, Sources: sources.All(), ClaudeDir: testkit.ClaudeDir, BatchRecords: 5, ChunkBytes: 600})
	wrote := 0
	k.Store.OnWrite(func() { wrote++ })
	for _, id := range ids {
		p.Notify(id)
	}
	if err := p.Drain(); err != nil {
		t.Fatal(err)
	}
	if wrote < 3 || wrote > 30 {
		t.Fatalf("a record budget of 5 over 60 records committed %d transactions, want several but far fewer than one per line", wrote)
	}
	if n := k.Count(`SELECT COUNT(*) FROM records`); n != 60 {
		t.Fatalf("records = %d, want 60 (30 lines, 2 records each)", n)
	}
	if got := k.Count(`SELECT CAST(value AS INTEGER) FROM meta WHERE key='parse_seq'`); got != wrote {
		t.Fatalf("parse_seq = %d, want one bump per transaction (%d)", got, wrote)
	}
}
