package embeddedspecs

import (
	"strings"
	"testing"
)

func TestCollapseScalarArrays(t *testing.T) {
	long := `"` + strings.Repeat("x", 70) + `"`
	cases := []struct{ name, in, want string }{
		{"short scalar array collapses", "{\n  \"a\": [\n    \"-h\",\n    \"--help\"\n  ],\n  \"b\": 1\n}\n", "{\n  \"a\": [\"-h\", \"--help\"],\n  \"b\": 1\n}\n"},
		{"too long stays expanded", "{\n  \"a\": [\n    " + long + ",\n    " + long + "\n  ]\n}\n", "{\n  \"a\": [\n    " + long + ",\n    " + long + "\n  ]\n}\n"},
		{"array of objects stays expanded", "{\n  \"a\": [\n    {\n      \"k\": 1\n    }\n  ]\n}\n", "{\n  \"a\": [\n    {\n      \"k\": 1\n    }\n  ]\n}\n"},
		{"empty array untouched", "{\n  \"a\": []\n}\n", "{\n  \"a\": []\n}\n"},
	}
	for _, c := range cases {
		if got := string(collapseScalarArrays([]byte(c.in))); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}
