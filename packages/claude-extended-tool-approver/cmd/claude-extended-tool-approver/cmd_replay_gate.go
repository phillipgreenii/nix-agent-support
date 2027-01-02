package main

import (
	"fmt"
	"io"
	"sort"
	"strings"
)

// Coverage gate (operator ruling, Phillip, 2027-01-01, reply "1 a 2 a 3 b",
// answer 1a, replacing the 95% shape-coverage criterion):
//
//	(i)   every non-state-dependent shape where the old and new engines differ
//	      is dispositioned (golden, excluded as old-was-a-hole, or engine
//	      fixed: a fixed shape no longer differs);
//	(ii)  every state-dependent shape has a fixture golden or is listed exempt;
//	(iii) agreeing rows are checked by replay parity plus the audit of 20
//	      shapes per family (all of a smaller family);
//	(iv)  a shape golden is kept for every shape with 5 or more rows.
//
// A shape is dispositioned as golden when a corpus row carries the tag
// shape:<shape_key>; the same row also carrying the tag old-was-a-hole makes it
// an exclusion. The gate only reads the replay and the corpus.

const (
	oldWasAHoleTag = "old-was-a-hole"
	// goldenMinRows is the row count from which a shape keeps a golden.
	goldenMinRows = 5
)

// corpusClaims are the shape dispositions recorded in the golden corpus.
type corpusClaims struct {
	golden map[string]bool // any row tagged shape:<key>
	hole   map[string]bool // such a row also tagged old-was-a-hole
}

// readCorpusShapeClaims reads the shape tags of the corpus at path. An unreadable
// corpus is reported on stderr and claims nothing (every condition then fails
// honestly rather than passing on missing evidence).
func readCorpusShapeClaims(path string, stderr io.Writer) corpusClaims {
	c := corpusClaims{golden: map[string]bool{}, hole: map[string]bool{}}
	if path == "" {
		path = defaultReplayCorpus
	}
	rows, err := loadCorpusRows([]string{path})
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "coverage gate: %v\n", err)
		return c
	}
	for _, r := range rows {
		isHole := false
		var keys []string
		for _, tag := range r.Tags {
			if tag == oldWasAHoleTag {
				isHole = true
			} else if k, ok := strings.CutPrefix(tag, "shape:"); ok {
				keys = append(keys, k)
			}
		}
		for _, k := range keys {
			c.golden[k] = true
			if isHole {
				c.hole[k] = true
			}
		}
	}
	return c
}

// gateCond is one gate condition's measurement.
type gateCond struct {
	id, name         string
	pass             bool
	num, den         int // shapes
	rowsNum, rowsDen int
	detail           []string
}

// differs reports whether the old and new engines disagree on a recorded
// shape. An unrecorded old decision never disagrees; old ask counts as abstain.
func differs(e replayEntry) bool {
	if e.OldDecision == decisionUnrecorded {
		return false
	}
	return normOld(e.OldDecision) != e.NewDecision
}

// computeGate measures the four conditions. audited names the shapes whose
// all-agree audit the operator has recorded (in addition to golden shapes).
func computeGate(entries []replayEntry, claims corpusClaims, fixtureCovered, audited map[string]bool) []gateCond {
	exempt := map[string]bool{}
	for _, u := range uncoveredShapes(entries) {
		exempt[u.ShapeKey] = true
	}

	i := gateCond{id: "i", name: "differing non-state-dependent shapes dispositioned"}
	ii := gateCond{id: "ii", name: "state-dependent shapes have a fixture golden or are exempt"}
	iii := gateCond{id: "iii", name: "agreeing rows: replay parity plus 20-shape audit per family"}
	iv := gateCond{id: "iv", name: "shape golden kept for every shape with 5 or more rows"}

	unreadable, holes := 0, 0
	type famAgg struct{ agreeing, audited int }
	fams := map[string]*famAgg{}
	var agreeRows int
	for _, e := range entries {
		if e.unreadable {
			unreadable++
		}
		switch {
		case e.StateDependent:
			ii.den++
			ii.rowsDen += e.Rows
			if fixtureCovered[e.ShapeKey] || exempt[e.ShapeKey] {
				ii.num++
				ii.rowsNum += e.Rows
			}
		case differs(e):
			i.den++
			i.rowsDen += e.Rows
			if claims.golden[e.ShapeKey] {
				i.num++
				i.rowsNum += e.Rows
				if claims.hole[e.ShapeKey] {
					holes++
				}
			}
		case e.OldDecision != decisionUnrecorded:
			f := fams[e.Family]
			if f == nil {
				f = &famAgg{}
				fams[e.Family] = f
			}
			f.agreeing++
			agreeRows += e.Rows
			if claims.golden[e.ShapeKey] || audited[e.ShapeKey] {
				f.audited++
			}
		}
		if e.Rows >= goldenMinRows && !exempt[e.ShapeKey] {
			iv.den++
			iv.rowsDen += e.Rows
			if claims.golden[e.ShapeKey] {
				iv.num++
				iv.rowsNum += e.Rows
			}
		}
	}
	i.pass = i.num == i.den
	ii.pass = ii.num == ii.den
	iv.pass = iv.num == iv.den
	i.detail = []string{fmt.Sprintf("of the dispositioned, %d excluded as old-was-a-hole", holes)}

	names := make([]string, 0, len(fams))
	for n := range fams {
		names = append(names, n)
	}
	sort.Strings(names)
	need, have, short := 0, 0, 0
	for _, n := range names {
		f := fams[n]
		req := min(auditSamplePerFamily, f.agreeing)
		got := min(f.audited, req)
		need += req
		have += got
		if got < req {
			short++
			iii.detail = append(iii.detail, fmt.Sprintf("family %q audited %d of %d required (agreeing shapes %d)", n, got, req, f.agreeing))
		}
	}
	iii.num, iii.den = have, need
	iii.rowsNum = agreeRows
	iii.pass = unreadable == 0 && short == 0
	iii.detail = append([]string{fmt.Sprintf("replay parity: %d unreadable shapes; %d agreeing rows replayed; %d families short of the audit", unreadable, agreeRows, short)}, iii.detail...)
	return []gateCond{i, ii, iii, iv}
}

// writeGateReport prints each condition with PASS or FAIL and its counts,
// then the overall result. It returns whether every condition passed.
func writeGateReport(w io.Writer, entries []replayEntry, claims corpusClaims, fixtureCovered, audited map[string]bool) bool {
	conds := computeGate(entries, claims, fixtureCovered, audited)
	_, _ = fmt.Fprintln(w, "## Coverage gate (parity plus disposition)")
	all := true
	for _, c := range conds {
		verdict := "PASS"
		if !c.pass {
			verdict = "FAIL"
			all = false
		}
		if c.id == "iii" {
			_, _ = fmt.Fprintf(w, "gate (%s) %s %s: audit shapes=%d of %d\n", c.id, verdict, c.name, c.num, c.den)
		} else {
			_, _ = fmt.Fprintf(w, "gate (%s) %s %s: shapes=%d of %d rows=%d of %d\n", c.id, verdict, c.name, c.num, c.den, c.rowsNum, c.rowsDen)
		}
		for _, d := range c.detail {
			_, _ = fmt.Fprintf(w, "  %s\n", d)
		}
	}
	if all {
		_, _ = fmt.Fprintln(w, "gate overall PASS")
	} else {
		_, _ = fmt.Fprintln(w, "gate overall FAIL")
	}
	return all
}
