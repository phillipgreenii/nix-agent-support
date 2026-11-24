package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "f.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPrintsUidsInFileOrderForBothFormats(t *testing.T) {
	grafana := writeFile(t, "apiVersion: 1\ngroups:\n  - name: g\n    rules:\n      - uid: b\n      - uid: a\n")
	native := writeFile(t, "groups:\n  - name: g\n    rules:\n      - alert: B\n        expr: x\n        labels: {rule_uid: b}\n      - alert: A\n        expr: y\n        labels: {rule_uid: a}\n")
	for name, p := range map[string]string{"grafana": grafana, "native": native} {
		var out, errb bytes.Buffer
		if code := run([]string{p}, &out, &errb); code != 0 || out.String() != "b\na\n" {
			t.Errorf("%s: code %d, out %q, err %q", name, code, out.String(), errb.String())
		}
	}
}

func TestDeleteAndErrors(t *testing.T) {
	del := writeFile(t, "apiVersion: 1\ndeleteRules:\n  - orgId: 1\n    uid: gone\n")
	var out, errb bytes.Buffer
	if code := run([]string{"--delete", del}, &out, &errb); code != 0 || out.String() != "gone\n" {
		t.Errorf("--delete: code %d, out %q", code, out.String())
	}
	out.Reset()
	if code := run([]string{del}, &out, &errb); code != 2 {
		t.Errorf("a delete file without --delete: code %d, want 2", code)
	}
	if code := run(nil, &out, &errb); code != 2 {
		t.Errorf("no args: code %d, want 2", code)
	}
}
