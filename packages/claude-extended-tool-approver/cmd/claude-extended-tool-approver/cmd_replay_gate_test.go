package main

import (
	"bytes"
	"strings"
	"testing"
)

func gEntry(key, family string, rows int, old, new string, sd bool, consulted ...string) replayEntry {
	return replayEntry{
		shapeEntry:  shapeEntry{ShapeKey: key, Family: family, Rows: rows},
		OldDecision: old, NewDecision: new, StateDependent: sd, StateConsulted: consulted,
	}
}

func gateByID(t *testing.T, cs []gateCond, id string) gateCond {
	t.Helper()
	for _, c := range cs {
		if c.id == id {
			return c
		}
	}
	t.Fatalf("no condition %s", id)
	return gateCond{}
}

func claims(golden []string, holes ...string) corpusClaims {
	c := corpusClaims{golden: map[string]bool{}, hole: map[string]bool{}}
	for _, k := range golden {
		c.golden[k] = true
	}
	for _, k := range holes {
		c.golden[k] = true
		c.hole[k] = true
	}
	return c
}

func TestGateConditionI(t *testing.T) {
	es := []replayEntry{
		gEntry("d1", "f", 3, "approve", "abstain", false),
		gEntry("d2", "f", 2, "ask", "abstain", false), // ask counts as abstain: agrees
		gEntry("d3", "f", 1, "unrecorded", "approve", false),
		gEntry("d4", "f", 4, "reject", "abstain", false),
	}
	pass := gateByID(t, computeGate(es, claims([]string{"d1"}, "d4"), nil, nil), "i")
	if !pass.pass || pass.num != 2 || pass.den != 2 || pass.rowsNum != 7 {
		t.Errorf("pass case = %+v", pass)
	}
	fail := gateByID(t, computeGate(es, claims([]string{"d1"}), nil, nil), "i")
	if fail.pass || fail.num != 1 || fail.den != 2 || fail.rowsDen != 7 {
		t.Errorf("fail case = %+v", fail)
	}
}

func TestGateConditionII(t *testing.T) {
	es := []replayEntry{
		gEntry("s1", "f", 2, "approve", "approve", true, "filesystem"),
		gEntry("s2", "f", 1, "approve", "approve", true, "config"),
	}
	pass := gateByID(t, computeGate(es, claims(nil), map[string]bool{"s1": true}, nil), "ii")
	if !pass.pass || pass.num != 2 || pass.den != 2 {
		t.Errorf("pass case (s1 fixture, s2 exempt) = %+v", pass)
	}
	fail := gateByID(t, computeGate(es, claims(nil), nil, nil), "ii")
	if fail.pass || fail.num != 1 || fail.den != 2 {
		t.Errorf("fail case (s1 uncovered) = %+v", fail)
	}
}

func TestGateConditionIII(t *testing.T) {
	var es []replayEntry
	for _, k := range []string{"a1", "a2", "a3"} {
		es = append(es, gEntry(k, "fam", 1, "approve", "approve", false))
	}
	aud := map[string]bool{"a1": true, "a2": true, "a3": true}
	pass := gateByID(t, computeGate(es, claims(nil), nil, aud), "iii")
	if !pass.pass || pass.num != 3 || pass.den != 3 {
		t.Errorf("pass case = %+v", pass)
	}
	// Golden-tagged agreeing shapes count as audited.
	if c := gateByID(t, computeGate(es, claims([]string{"a1", "a2", "a3"}), nil, nil), "iii"); !c.pass {
		t.Errorf("golden audit = %+v", c)
	}
	short := gateByID(t, computeGate(es, claims(nil), nil, map[string]bool{"a1": true}), "iii")
	if short.pass || short.num != 1 || short.den != 3 {
		t.Errorf("short audit = %+v", short)
	}
	// Sample caps at 20 per family.
	var big []replayEntry
	for i := 0; i < 25; i++ {
		big = append(big, gEntry("b"+string(rune('a'+i)), "big", 1, "approve", "approve", false))
	}
	if c := gateByID(t, computeGate(big, claims(nil), nil, nil), "iii"); c.den != 20 || c.pass {
		t.Errorf("big family = %+v", c)
	}
	// An unreadable representative row fails parity.
	un := append([]replayEntry{}, es...)
	un[0].unreadable = true
	if c := gateByID(t, computeGate(un, claims(nil), nil, aud), "iii"); c.pass {
		t.Errorf("unreadable should fail parity: %+v", c)
	}
}

func TestGateConditionIV(t *testing.T) {
	es := []replayEntry{
		gEntry("big", "f", 5, "approve", "approve", false),
		gEntry("small", "f", 4, "approve", "approve", false),
		gEntry("exempt", "f", 9, "approve", "approve", true, "env"),
	}
	fail := gateByID(t, computeGate(es, claims(nil), nil, nil), "iv")
	if fail.pass || fail.num != 0 || fail.den != 1 {
		t.Errorf("fail case = %+v", fail)
	}
	pass := gateByID(t, computeGate(es, claims([]string{"big"}), nil, nil), "iv")
	if !pass.pass || pass.num != 1 || pass.den != 1 {
		t.Errorf("pass case = %+v", pass)
	}
}

func TestGateReportPrintsEachCondition(t *testing.T) {
	es := []replayEntry{gEntry("d1", "f", 3, "approve", "abstain", false)}
	var out bytes.Buffer
	if writeGateReport(&out, es, claims(nil), nil, nil) {
		t.Error("expected overall failure")
	}
	for _, want := range []string{
		"gate (i) FAIL", "gate (ii) PASS", "gate (iii) PASS", "gate (iv) PASS", "gate overall FAIL",
		"shapes=0 of 1 rows=0 of 3",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("report lacks %q:\n%s", want, out.String())
		}
	}
	out.Reset()
	if !writeGateReport(&out, es, claims([]string{"d1"}), nil, nil) || !strings.Contains(out.String(), "gate overall PASS") {
		t.Errorf("expected pass:\n%s", out.String())
	}
}
