package main

import (
	"strings"
	"testing"
)

func notNowArgs(until string) []string {
	return []string{"not-now", "--actor", "me", "--request", "r-1", "--responder", "operator", "--until", until}
}

func TestNotNowDefersAndReadsDeferUntilBack(t *testing.T) {
	b := openRequest(t)
	r := runCLI(t, b, "", notNowArgs("2026-12-17T08:00:00Z")...)
	if r.code != 0 || r.firstLine() != "outcome=deferred id=r-1 until=2026-12-17T08:00:00Z" {
		t.Fatalf("exit %d line %q (%s)", r.code, r.firstLine(), r.stderr)
	}
	if len(b.updates) != 1 || !strings.Contains(b.updates[0], "--status open --defer 2026-12-17T08:00:00Z") {
		t.Fatalf("updates %v", b.updates)
	}
}

func TestNotNowRefusesARelativeTimeAndAPastTime(t *testing.T) {
	for until, reason := range map[string]string{
		"+40m":                      "relative-time",
		"tomorrow":                  "relative-time",
		"2026-12-17T08:00:00+01:00": "relative-time",
		"2026-12-17":                "relative-time",
		"2026-12-16T11:59:59Z":      "past-time",
		"2026-12-16T12:00:00Z":      "past-time",
	} {
		b := openRequest(t)
		r := runCLI(t, b, "", notNowArgs(until)...)
		if r.code != exitRefused || r.firstLine() != "outcome=refused reason="+reason {
			t.Fatalf("%s: exit %d line %q", until, r.code, r.firstLine())
		}
		if len(b.updates) != 0 {
			t.Fatalf("%s: a write was made", until)
		}
	}
}

func TestNotNowOnAClosedRequestIsRefused(t *testing.T) {
	b := openRequest(t)
	b.issues["r-1"].Status = "closed"
	r := runCLI(t, b, "", notNowArgs("2026-12-17T08:00:00Z")...)
	if r.code != exitRefused || r.firstLine() != "outcome=refused reason=already-closed" {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
}

func TestNotNowReadBackThatDisagreesIsAMismatch(t *testing.T) {
	// A bd that drops the write reads back no defer_until.
	b := openRequest(t)
	b.dropDefer = true
	r := runCLI(t, b, "", notNowArgs("2026-12-17T08:00:00Z")...)
	if r.code != exitNotFound || r.firstLine() != "outcome=mismatch stage=readback" {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
}

func TestNotNowRequiresAResponderInTheVocabulary(t *testing.T) {
	b := openRequest(t)
	r := runCLI(t, b, "", "not-now", "--actor", "me", "--request", "r-1", "--responder", "agent", "--until", "2026-12-17T08:00:00Z")
	if r.code != exitUsage || len(b.calls) != 0 {
		t.Fatalf("exit %d", r.code)
	}
}
