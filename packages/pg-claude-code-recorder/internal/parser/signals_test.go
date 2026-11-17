package parser_test

import (
	"strings"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/parser"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/testkit"
)

func TestSignalSeriesAreRegisteredAtZeroBeforeAnyLine(t *testing.T) {
	k := testkit.New(t)
	k.Parse()
	counters, _, _ := k.Obs.Reg.Snapshot()
	var bad, unk int
	for key, v := range counters {
		switch {
		case strings.HasPrefix(key, parser.MBadLines+"{source="):
			bad++
			if v != 0 {
				t.Fatalf("%s = %v at start", key, v)
			}
		case strings.HasPrefix(key, parser.MUnknownKeys+"{"):
			unk++
			if !strings.Contains(key, "source=") || !strings.Contains(key, "type=") || v != 0 {
				t.Fatalf("%s = %v at start", key, v)
			}
		case key == parser.MBadLines || key == parser.MUnknownKeys:
			t.Fatalf("unlabelled series %s", key)
		}
	}
	if bad == 0 || unk != bad*(len(parser.KnownRecordTypes)+1) {
		t.Fatalf("registered %d bad_lines and %d unknown_keys series", bad, unk)
	}
}

func TestBadLinesAreCountedBySource(t *testing.T) {
	k := testkit.New(t)
	k.Add("example-proj", "example-session-1.jsonl", transcriptFixture)
	k.Parse()
	counters, _, _ := k.Obs.Reg.Snapshot()
	var total float64
	for key, v := range counters {
		if strings.HasPrefix(key, parser.MBadLines+"{source=") {
			total += v
		}
	}
	if total != 1 {
		t.Fatalf("bad_lines_total sums to %v, want 1 (counters %v)", total, counters)
	}
}
