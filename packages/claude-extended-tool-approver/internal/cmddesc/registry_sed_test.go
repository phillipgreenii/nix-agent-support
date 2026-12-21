package cmddesc

import (
	"reflect"
	"testing"
)

// TestSedSpellings pins how sedSchema reads every in-place spelling, the
// abbreviated long options and the program side effects, against GNU sed
// 4.10's behaviour (checked by running the real sed): an in-place form is a
// modify of its file operands, never a read; `-in` is -i with the glued
// suffix "n"; an abbreviated `--in-pl` still edits the file; a program that
// writes, reads or runs a command is classified by the sed dialect; and a
// form the schema cannot judge is insufficient (abstains).
func TestSedSpellings(t *testing.T) {
	type want struct {
		sufficient bool
		reads      []string
		modifies   []string
	}
	mod := func(p ...string) want { return want{true, nil, p} }
	rd := func(p ...string) want { return want{true, p, nil} }
	cases := []struct {
		name string
		cmd  string
		want want
	}{
		// Checklist 1: in-place spellings.
		{"-i", `sed -i p f`, mod("f")},
		{"-i.bak", `sed -i.bak p f`, mod("f")},
		{"-ni is -n then -i", `sed -ni p f`, mod("f")},
		{"-in is -i with suffix n", `sed -in p f`, mod("f")},
		{"-Ei", `sed -Ei p f`, mod("f")},
		{"-s -i", `sed -s -i p f`, mod("f")},
		{"-i -e PROG FILE", `sed -i -e p f`, mod("f")},
		{"--in-place", `sed --in-place p f`, mod("f")},
		{"--in-place=.bak", `sed --in-place=.bak p f`, mod("f")},
		{"-i after the file operand", `sed p f -i`, mod("f")},
		{"-i between operands", `sed p f -i g`, mod("f", "g")},
		{"file named -i after --", `sed -n -- p -i`, rd("-i")},
		{"no in-place is a read", `sed p f`, rd("f")},
		// Checklist 2: abbreviated long options.
		{"--in-pl abbreviation edits", `sed --in-pl p f`, mod("f")},
		{"--in-pl=.b abbreviation edits", `sed --in-pl=.b p f`, mod("f")},
		{"--i abbreviation edits", `sed --i p f`, mod("f")},
		{"--qui is --quiet, read only", `sed --qui p f`, rd("f")},
		{"--expr takes a program", `sed --expr=p f`, rd("f")},
		{"--s is ambiguous", `sed --s p f`, want{sufficient: false}},
		{"--sa is --sandbox", `sed --sa p f`, rd("f")},
		{"--he is unmodeled --help", `sed --he p f`, want{sufficient: false}},
		{"--bogus is unknown", `sed --bogus p f`, want{sufficient: false}},
		// Checklist 3: program side effects.
		{"-f script abstains", `sed -f s.sed f`, want{sufficient: false}},
		{"--fi abbreviation of --file abstains", `sed --fi=s.sed f`, want{sufficient: false}},
		{"--f is ambiguous", `sed --f p f`, want{sufficient: false}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := interpretDefault(t, tc.cmd)
			if got.Sufficient != tc.want.sufficient {
				t.Fatalf("Sufficient = %v (%s), want %v", got.Sufficient, got.Insufficiency, tc.want.sufficient)
			}
			if !tc.want.sufficient {
				return
			}
			if m := effectPaths(got.Effects, AccessModify); !reflect.DeepEqual(m, tc.want.modifies) {
				t.Errorf("modifies = %v, want %v", m, tc.want.modifies)
			}
			if tc.want.modifies == nil {
				if r := effectPaths(got.Effects, AccessRead); !reflect.DeepEqual(r, tc.want.reads) {
					t.Errorf("reads = %v, want %v", r, tc.want.reads)
				}
			}
		})
	}
}
