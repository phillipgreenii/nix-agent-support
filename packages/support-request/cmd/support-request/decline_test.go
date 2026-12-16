package main

import "testing"

func declineArgs(responder string, extra ...string) []string {
	return append([]string{"decline", "--actor", "me", "--request", "r-1", "--responder", responder}, extra...)
}

func TestDeclineByTheOperatorClosesAsDeclined(t *testing.T) {
	b := openRequest(t)
	r := runCLI(t, b, "", declineArgs("operator", writeTexts(t, map[string]string{"reason-file": "no\n"})...)...)
	if r.code != 0 || r.firstLine() != "outcome=closed id=r-1 resolution=declined responder=operator" {
		t.Fatalf("exit %d line %q (%s)", r.code, r.firstLine(), r.stderr)
	}
	if len(b.updates) != 1 || b.issues["r-1"].CloseReason != "no\n" {
		t.Fatalf("updates %v reason %q", b.updates, b.issues["r-1"].CloseReason)
	}
}

func TestDeclineByAnyoneElseIsRefusedAndWritesNothing(t *testing.T) {
	for _, who := range []string{"triager", "agent"} {
		b := openRequest(t)
		r := runCLI(t, b, "", declineArgs(who, writeTexts(t, map[string]string{"reason-file": "no"})...)...)
		if r.code != exitRefused || r.firstLine() != "outcome=refused reason=decline-is-operator-only" {
			t.Fatalf("%s: exit %d line %q", who, r.code, r.firstLine())
		}
		if len(b.updates)+len(b.closes) != 0 {
			t.Fatalf("%s: a write was made", who)
		}
	}
}

func TestDeclineOnAClosedRequestIsRefused(t *testing.T) {
	b := openRequest(t)
	b.issues["r-1"].Status = "closed"
	r := runCLI(t, b, "", declineArgs("operator", writeTexts(t, map[string]string{"reason-file": "no"})...)...)
	if r.code != exitRefused || r.firstLine() != "outcome=refused reason=already-closed" {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
}
