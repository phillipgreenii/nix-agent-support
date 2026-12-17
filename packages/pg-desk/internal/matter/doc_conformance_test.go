package matter

// Behavior-doc conformance of the matter entity: every invariant id that
// docs/behavior/pg-desk/matter.md defines is cited by a test of this module
// (in a test comment, a Test or Fuzz function name, or a subtest name), and no
// test cites an id the doc does not define.
//
// The doc is resolved exactly as internal/focus resolves focus.md: from the
// working directory (go test runs in the package directory) up to this
// module's go.mod, then to the repository's docs, so the check is
// -trimpath-safe. The behavior docs live outside this Go module, so inside the
// nix build sandbox, which holds only the module's own source tree, they are
// not visible; that one case is an explicit skip, and a missing doc anywhere
// else is a failure.
//
// Telemetry: test code; it emits and logs nothing.

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// matterDocPath is matter.md relative to this module's root.
const matterDocPath = "../../docs/behavior/pg-desk/matter.md"

// minMatterDocBytes is the least a matter.md that was really read can weigh.
const minMatterDocBytes = 20000

// minMatterInvariants is the number of invariants the doc defined when this
// check landed; the doc only grows, so fewer means a truncated parse.
const minMatterInvariants = 59

var (
	// matterInvDefinition matches the definition of an invariant in matter.md.
	matterInvDefinition = regexp.MustCompile(`\*\*INV-MATTER-(\d+)\.\*\*`)
	// matterInvCitation matches a citation; the trailing boundary keeps
	// INV-MATTER-1 from tracing INV-MATTER-10.
	matterInvCitation = regexp.MustCompile(`INV-MATTER-(\d+)\b`)
	// matterInvFuncName matches the spelling a Go function name allows.
	matterInvFuncName = regexp.MustCompile(`(?i)INV_?MATTER_?(\d+)(?:_|$|[A-Z])`)
)

// inNixSandbox reports whether the process runs inside a nix build.
func inNixSandbox() bool { return os.Getenv("NIX_BUILD_TOP") != "" }

// moduleRootDir walks up from the working directory to this module's go.mod.
func moduleRootDir(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for dir := wd; ; dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		if filepath.Dir(dir) == dir {
			t.Fatalf("no go.mod found above %s: the module root walk MUST NOT skip", wd)
		}
	}
}

func readMatterDoc(t *testing.T) string {
	t.Helper()
	path := filepath.Join(moduleRootDir(t), matterDocPath)
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) && inNixSandbox() {
			t.Skipf("docs/behavior/pg-desk/matter.md is not visible from this build (%s): the nix build sandbox "+
				"holds only this Go module's source tree, so this check runs in the repository checkout", path)
		}
		t.Fatalf("read docs/behavior/pg-desk/matter.md (%s): %v", path, err)
	}
	if len(b) < minMatterDocBytes {
		t.Fatalf("matter.md is %d bytes, want at least %d: a vacuous read of the behavior doc", len(b), minMatterDocBytes)
	}
	return string(b)
}

// definedMatterInvariants returns the ids the doc defines, in order.
func definedMatterInvariants(doc string) []int {
	var ids []int
	for _, m := range matterInvDefinition.FindAllStringSubmatch(doc, -1) {
		n, _ := strconv.Atoi(m[1])
		ids = append(ids, n)
	}
	return ids
}

// citedMatterInvariants scans every *_test.go file under root (testdata, the
// vendor tree and the conformance files excepted) for an id in a comment, a
// Test or Fuzz function name, or the name argument of a Run call.
func citedMatterInvariants(root string) (map[int][]string, int, error) {
	cited := map[int][]string{}
	files := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" || d.Name() == "vendor" || strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") || d.Name() == "doc_conformance_test.go" {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ParseComments)
		if err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		files++
		rel, _ := filepath.Rel(root, path)
		note := func(text string, re *regexp.Regexp) {
			for _, m := range re.FindAllStringSubmatch(text, -1) {
				n, _ := strconv.Atoi(m[1])
				cited[n] = append(cited[n], rel)
			}
		}
		for _, cg := range f.Comments {
			note(cg.Text(), matterInvCitation)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.FuncDecl:
				if strings.HasPrefix(x.Name.Name, "Test") || strings.HasPrefix(x.Name.Name, "Fuzz") {
					note(x.Name.Name, matterInvFuncName)
				}
			case *ast.CallExpr:
				if sel, ok := x.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Run" && len(x.Args) > 0 {
					if lit, ok := x.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
						if s, err := strconv.Unquote(lit.Value); err == nil {
							note(s, matterInvCitation)
						}
					}
				}
			}
			return true
		})
		return nil
	})
	return cited, files, err
}

// untracedMatterInvariants returns the defined ids no test cites and the
// cited ids the doc does not define, each sorted.
func untracedMatterInvariants(defined []int, cited map[int][]string) (untraced, dangling []int) {
	def := map[int]bool{}
	for _, id := range defined {
		def[id] = true
		if len(cited[id]) == 0 {
			untraced = append(untraced, id)
		}
	}
	for id := range cited {
		if !def[id] {
			dangling = append(dangling, id)
		}
	}
	sort.Ints(untraced)
	sort.Ints(dangling)
	return untraced, dangling
}

// TestMatterInvariantsAreTraced fails naming each INV-MATTER-n id of
// docs/behavior/pg-desk/matter.md that no test name, subtest name or test
// comment in this module cites, and each citation of an id the doc does not
// define.
func TestMatterInvariantsAreTraced(t *testing.T) {
	defined := definedMatterInvariants(readMatterDoc(t))
	seen := map[int]bool{}
	for _, id := range defined {
		if seen[id] {
			t.Errorf("INV-MATTER-%d is defined twice in matter.md", id)
		}
		seen[id] = true
	}
	if len(seen) < minMatterInvariants {
		t.Fatalf("matter.md defines %d invariants, want at least %d: a vacuous or truncated parse", len(seen), minMatterInvariants)
	}
	for id := 1; id <= len(seen); id++ {
		if !seen[id] {
			t.Errorf("INV-MATTER-%d is missing: the ids must run 1..%d without a gap", id, len(seen))
		}
	}
	cited, files, err := citedMatterInvariants(moduleRootDir(t))
	if err != nil {
		t.Fatal(err)
	}
	if files < 20 {
		t.Fatalf("scanned only %d test files: a vacuous scan", files)
	}
	untraced, dangling := untracedMatterInvariants(defined, cited)
	for _, id := range untraced {
		t.Errorf("INV-MATTER-%d is cited by no test name or test comment in this module", id)
	}
	for _, id := range dangling {
		t.Errorf("INV-MATTER-%d is cited in %v but matter.md does not define it", id, cited[id])
	}
}

// A planted module: the scan reads a comment, a test name, a subtest name and
// a fuzz name, ignores a string that is not a name and anything under
// testdata, does not let INV-MATTER-1 trace INV-MATTER-10, and the check
// names exactly the gaps.
func TestMatterTraceabilityScanFindsPlantedGaps(t *testing.T) {
	dir := t.TempDir()
	src := `package x

import "testing"

// Traces INV-MATTER-1 and INV-MATTER-90.
func TestA(t *testing.T) {
	t.Run("INV-MATTER-2 subtest", func(t *testing.T) {})
	_ = "INV-MATTER-4 in a string that is not a name"
}

func TestInvMatter5Spelling(t *testing.T) {}

func FuzzINV_MATTER_6(f *testing.F) {}
`
	if err := os.WriteFile(filepath.Join(dir, "a_test.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "testdata"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "testdata", "ignored_test.go"), []byte("package x\n// INV-MATTER-7\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cited, files, err := citedMatterInvariants(dir)
	if err != nil || files != 1 {
		t.Fatalf("scan = %d files, err %v", files, err)
	}
	untraced, dangling := untracedMatterInvariants([]int{1, 2, 3, 4, 5, 6, 7, 10}, cited)
	if fmt.Sprint(untraced) != "[3 4 7 10]" {
		t.Errorf("untraced = %v, want [3 4 7 10] (4 is only in a string, 7 only under testdata, 10 only collides with 1)", untraced)
	}
	if fmt.Sprint(dangling) != "[90]" {
		t.Errorf("dangling = %v, want [90]", dangling)
	}
}

// The defined-id parse reads only definition lines, not citations in prose
// (the doc's story and journey lines cite ids in backticks).
func TestDefinedMatterInvariantsReadsDefinitionLinesOnly(t *testing.T) {
	doc := "- **INV-MATTER-1.** A rule.\nSee `INV-MATTER-9` above.\n- **INV-MATTER-2.** Another.\n"
	if got := fmt.Sprint(definedMatterInvariants(doc)); got != "[1 2]" {
		t.Errorf("defined = %s, want [1 2]", got)
	}
}

// TestMatterShowSketchMatchesGolden: the human-output sketch in matter.md,
// "Reading a matter", is byte-identical to the golden text the show test
// compares the real output with, so the doc and the verb cannot drift apart
// (INV-MATTER-32, INV-MATTER-38: the matters around it carry their status).
func TestMatterShowSketchMatchesGolden(t *testing.T) {
	doc := readMatterDoc(t)
	const open = "Human output:\n\n```text\n"
	_, rest, ok := strings.Cut(doc, open)
	if !ok {
		t.Fatalf("matter.md has no %q block", strings.TrimSpace(open))
	}
	sketch, _, ok := strings.Cut(rest, "```\n")
	if !ok {
		t.Fatal("matter.md: the human-output sketch block is not closed")
	}
	golden, err := os.ReadFile(filepath.Join(moduleRootDir(t), "cmd", "pg-desk", "testdata", "matter_show.golden.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if sketch != string(golden) {
		t.Errorf("the matter.md sketch and cmd/pg-desk/testdata/matter_show.golden.txt differ:\nsketch:\n%s\ngolden:\n%s", sketch, golden)
	}
	if !strings.Contains(sketch, `matter:4 "API reliability" (open)`) {
		t.Errorf("the sketch's parent line carries no status:\n%s", sketch)
	}
}
