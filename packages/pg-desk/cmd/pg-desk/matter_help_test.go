package main

import (
	"bytes"
	"context"
	"regexp"
	"strconv"
	"testing"
)

// matterHelp runs `pg-desk matter [verb] --help` and returns its output.
func matterHelp(t *testing.T, verb ...string) string {
	t.Helper()
	var out bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&out)
	rootCmd.SetArgs(append(append([]string{"matter"}, verb...), "--help"))
	t.Cleanup(func() {
		rootCmd.SetOut(nil)
		rootCmd.SetErr(nil)
		rootCmd.SetArgs(nil)
		resetFlags(rootCmd)
	})
	if err := rootCmd.ExecuteContext(context.Background()); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// INV-MATTER-52, INV-MATTER-53: the group and each verb's help list exactly
// the exit codes it can return, one line each, and an example.
func TestMatterHelpDocumentsExitCodes(t *testing.T) {
	cases := map[string][]int{
		"":         {0, 1, 2, 3, 4, 7, 9, 11},
		"create":   {0, 1, 2, 3, 4, 7, 9, 11},
		"update":   {0, 1, 2, 3, 4, 7, 9, 11},
		"add":      {0, 1, 2, 3, 4, 7, 9, 11},
		"remove":   {0, 1, 2, 3, 4, 7, 9, 11},
		"relate":   {0, 1, 2, 3, 4, 7, 9, 11},
		"unrelate": {0, 1, 2, 3, 4, 7, 9, 11},
		"close":    {0, 1, 2, 3, 4, 7, 9, 11},
		"reopen":   {0, 1, 2, 3, 4, 7, 9},
		"show":     {0, 1, 2, 3, 4, 7},
		"list":     {0, 1, 2, 3, 4, 7},
		"history":  {0, 1, 2, 3, 4, 7},
		"export":   {0, 1, 2, 3, 7},
		"import":   {0, 1, 2, 3, 4, 7, 9, 11},
	}
	for verb, want := range cases {
		var args []string
		if verb != "" {
			args = []string{verb}
		}
		text := matterHelp(t, args...)
		has := map[int]bool{}
		for _, c := range want {
			has[c] = true
		}
		for code := 0; code <= 63; code++ {
			listed := regexp.MustCompile(`(?m)^  ` + strconv.Itoa(code) + `  \S`).MatchString(text)
			if listed != has[code] {
				t.Errorf("matter %s --help: exit code %d listed=%v, want %v:\n%s", verb, code, listed, has[code], text)
			}
		}
		mustHaveAll(t, "matter "+verb+" --help", text, "Examples:", "pg-desk matter", "  1  an unexpected error", "  2  usage")
	}
}

// INV-MATTER-39, INV-MATTER-54: the verbs the matter group does not have are
// not registered under it, delete included.
func TestMatterVerbsAbsent(t *testing.T) {
	g, _, err := rootCmd.Find([]string{"matter"})
	if err != nil || g.Name() != "matter" {
		t.Fatalf("matter group: %v, %v", g, err)
	}
	for _, name := range []string{
		"link", "refresh", "open", "annotate", "annotation-items", "suppress", "unsuppress",
		"changes", "changes-ack", "consumer", "hide", "unhide", "wip", "delete",
	} {
		for _, c := range g.Commands() {
			if c.Name() == name || c.HasAlias(name) {
				t.Errorf("matter %s is registered", name)
			}
		}
	}
	for _, name := range []string{"show", "list", "history", "create", "update", "add", "remove", "relate", "unrelate", "close", "reopen", "export", "import"} {
		c, _, err := rootCmd.Find([]string{"matter", name})
		if err != nil || c.Name() != name || c.Parent() != g {
			t.Errorf("matter %s is not registered: %v", name, err)
		}
	}
}
