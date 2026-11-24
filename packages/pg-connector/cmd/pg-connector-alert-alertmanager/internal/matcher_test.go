package internal

import "testing"

func TestParseMatcherSet_Evaluates(t *testing.T) {
	labels := map[string]string{"severity": "critical", "alertname": "DiskFull"}
	tests := []struct {
		name    string
		in      string
		want    bool
		wantErr bool
	}{
		{name: "empty is everything", in: "", want: true},
		{name: "empty braces", in: "{}", want: true},
		{name: "equals hit", in: `{severity="critical"}`, want: true},
		{name: "equals miss", in: `{severity="info"}`},
		{name: "not equals", in: `{severity!="info"}`, want: true},
		{name: "regex anchored", in: `{alertname=~"Disk.*"}`, want: true},
		{name: "regex anchored no partial", in: `{alertname=~"Disk"}`},
		{name: "regex not", in: `{alertname!~"Test.*"}`, want: true},
		{name: "anded", in: `{severity="critical", alertname=~"Disk.*"}`, want: true},
		{name: "anded miss", in: `{severity="critical", alertname="X"}`},
		{name: "missing label reads empty", in: `{zone=""}`, want: true},
		{name: "unquoted value", in: `{severity=critical}`, want: true},
		{name: "comma in quoted value", in: `{severity=~"critical,x|critical"}`, want: true},
		{name: "unbalanced brace", in: `{a="b"`, wantErr: true},
		{name: "no operator", in: `{severity}`, wantErr: true},
		{name: "unterminated quote", in: `{a="x}`, wantErr: true},
		{name: "stray quote", in: `{a=x"y}`, wantErr: true},
		{name: "bad operator", in: `{a~"x"}`, wantErr: true},
		{name: "bad regex", in: `{a=~"("}`, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			set, err := parseMatcherSet(tc.in)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if err == nil && matchesAll(set, labels) != tc.want {
				t.Fatalf("matchesAll = %v, want %v", !tc.want, tc.want)
			}
		})
	}
}
