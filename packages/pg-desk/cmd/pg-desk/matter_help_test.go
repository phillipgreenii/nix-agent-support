package main

import (
	"bytes"
	"context"
	"regexp"
	"strconv"
	"strings"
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

// INV-MATTER-50, INV-MATTER-52, INV-MATTER-67, INV-MATTER-71: each verb's
// exit-code lines name only the causes that verb can have: only create,
// close, add, relate and update mention --actor, relate's help no longer
// says a related link is stored once, import's 11 no longer names a pair
// stored on the higher id, the read
// verbs' and export's 3 names the missing store and only export's names its
// output, a read's 0 says nothing of adds, and list's 2 does not call a
// pull request outside the primary repository a usage problem.
func TestMatterHelpExitLinesPerVerb(t *testing.T) {
	exitBlock := func(text string) string {
		_, block, ok := strings.Cut(text, "Exit codes:\n")
		if !ok {
			t.Fatalf("no Exit codes block:\n%s", text)
		}
		block, _, _ = strings.Cut(block, "\n\n")
		return block
	}
	line := func(block string, code int) string {
		m := regexp.MustCompile(`(?m)^  ` + strconv.Itoa(code) + `  (.*)$`).FindStringSubmatch(block)
		if m == nil {
			return ""
		}
		return m[1]
	}
	for _, verb := range []string{"show", "list", "history", "create", "update", "add", "remove", "relate", "unrelate", "close", "reopen", "export", "import"} {
		block := exitBlock(matterHelp(t, verb))
		takesActor := verb == "create" || verb == "close" || verb == "add" || verb == "relate" || verb == "update"
		if got := strings.Contains(block, "--actor"); got != takesActor {
			t.Errorf("matter %s --help: exit lines mention --actor=%v, want %v:\n%s", verb, got, takesActor, block)
		}
		reads := verb == "show" || verb == "list" || verb == "history" || verb == "export"
		if three := line(block, 3); reads != strings.Contains(three, "does not exist yet") {
			t.Errorf("matter %s --help: exit 3 %q, want the missing store named=%v", verb, three, reads)
		}
		if three := line(block, 3); (verb == "export") != strings.Contains(three, "output") {
			t.Errorf("matter %s --help: exit 3 %q, want the export output named=%v", verb, three, verb == "export")
		}
		if reads && strings.Contains(line(block, 0), "add") {
			t.Errorf("matter %s --help: exit 0 %q speaks of adds", verb, line(block, 0))
		}
	}
	if h := matterHelp(t, "relate"); strings.Contains(h, "stored once") || strings.Contains(h, "lower id") {
		t.Errorf("matter relate --help still describes the stored-once rule:\n%s", h)
	}
	if eleven := line(exitBlock(matterHelp(t, "import")), 11); strings.Contains(eleven, "higher id") {
		t.Errorf("matter import --help: exit 11 %q names a pair stored on the higher id", eleven)
	}
	for _, verb := range []string{"relate", "unrelate", "update"} {
		if eleven := line(exitBlock(matterHelp(t, verb)), 11); strings.Contains(eleven, "closed side") {
			t.Errorf("matter %s --help: exit 11 %q names a closed side", verb, eleven)
		}
	}
	if two := line(exitBlock(matterHelp(t, "list")), 2); strings.Contains(two, "outside the primary") {
		t.Errorf("matter list --help: exit 2 %q, but --member takes a pull request of any configured repository", two)
	}
}

// INV-MATTER-49, INV-MATTER-51: the --json help of export and import names
// the document each prints.
func TestMatterHelpJSONContracts(t *testing.T) {
	mustHaveAll(t, "matter import --help", matterHelp(t, "import"), "--json", "pg-desk.matter-import/v1")
	export := matterHelp(t, "export")
	mustHaveAll(t, "matter export --help", export, "--json", "pg-desk.matter-export/v1")
	for _, verb := range []string{"import", "export"} {
		text := matterHelp(t, verb)
		for _, l := range strings.Split(text, "\n") {
			if strings.Contains(l, "--json") && strings.Contains(l, "pg-desk.matter/v1") {
				t.Errorf("matter %s --help: --json names the wrong contract: %q", verb, l)
			}
		}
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
