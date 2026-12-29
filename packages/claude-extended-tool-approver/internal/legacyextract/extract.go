// Package legacyextract is docket tc-o14i5.1 ("Phase 0: Decisions, freeze,
// oracle")'s packet 0.3: an automated converter that turns legacy
// EvaluateHook/RuleChain-driven table-test cases (internal/engine,
// internal/rules/*) into goldencorpus.Row entries tagged "legacy", per the
// docket design's Phase 0 item 3.
//
// # Scope of this pass — read before trusting the numbers
//
// internal/engine and internal/rules/* together hold ~39k lines of test
// code across 79 files using a wide variety of table shapes (this packet's
// own recount, not the design's ~2,969 heuristic, is the number actually
// used for the 95% bar — see Result.Stats and the generated disposition
// report). Rather than a bespoke parser per file, this converter recognises
// exactly TWO idioms that between them cover the dominant style observed
// across every family sampled (engine, git, nix, kubectl, docker):
//
//   - Idiom A ("batch"): a `for _, v := range <stringSlice>` loop whose body
//     asserts `<expr>.Decision != hookio.<Const>` (t.Error/t.Errorf/
//     t.Fatalf on the mismatch branch) — every element of the slice shares
//     that one expected Decision.
//   - Idiom B ("struct table"): a `for _, v := range <structSlice>` loop
//     over a `[]struct{ ... }` literal whose element type has a string
//     "command-like" field (name matches command|cmd|input, case
//     insensitive) and a `hookio.Decision`-typed field — the classic
//     table-driven-test shape, in EITHER its keyed or positional form.
//
// In both idioms, the loop body is also expected to construct a
// `hookio.HookInput{...}` literal (ToolName + a ToolInput built via
// `mustJSON(map[string]string{...})` or a `hookio.FileToolInput{...}`
// literal) with exactly one field's value tracing back to the loop
// variable (directly, for idiom A, or via a field selector, for idiom B).
// A range loop, or a loop-body HookInput, that does not fit this shape is
// NOT counted as a recognised table (neither numerator nor denominator) —
// it falls to the "unrecognised" remainder named in the disposition
// report, which is the honest accounting this packet's own exit
// criterion asks for ("or list the shortfall explicitly as remainder").
//
// Every row this converter DOES emit sets Mode=default, empty
// Settings/RulesConfig (the corpus schema's own documented "no operator
// configuration" default), CWD/ProjectRoot from a literal `CWD:` field on
// the matched HookInput literal if present, else "/repo" — precedence/
// plan-mode measurement is sibling packet "Phase 0.4"'s scope, not this
// one's.
package legacyextract

import (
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

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/goldencorpus"
)

// declToVerdict is the MANDATORY OLD->NEW mapping this packet's own docket
// binding decision fixes (allow/Approve -> approve; deny/Reject -> reject;
// abstain/NoOpinion -> not-approve; ask/Ask -> not-approve; NULL/unmapped ->
// not-approve). "Abstain" is kept as a fallback alias in case a still-older
// test file predates the ADR 0043 NoOpinion rename.
var declToVerdict = map[string]goldencorpus.Verdict{
	"Approve":   goldencorpus.Approve,
	"Reject":    goldencorpus.Reject,
	"NoOpinion": goldencorpus.NotApprove,
	"Ask":       goldencorpus.NotApprove,
	"Abstain":   goldencorpus.NotApprove,
}

// UnconvertibleRow records one element of a RECOGNISED table (idiom A or B)
// whose command or decision could not be resolved statically (e.g. built
// via fmt.Sprintf, a variable, or a helper call) -- counted in the
// denominator, never the numerator.
type UnconvertibleRow struct {
	File    string
	Func    string
	Reason  string
	Snippet string
}

// UnrecognisedTable records a for-range loop over a literal slice that this
// converter could not classify as idiom A or B at all (neither numerator
// nor denominator -- listed separately in the disposition report as a
// remainder item, distinct from an UnconvertibleRow inside a table this
// converter DID recognise).
type UnrecognisedTable struct {
	File   string
	Func   string
	Reason string
}

// FakeStubFile / TempDirFile record the manual-disposition-carve-out
// inventory (docket design, Phase 0 item 3): files whose tests depend on
// rule-level fakes/stubs, or build tempdir state, per the mechanical hint
// this packet's own packet text supplies (grep for `type [Ff]ake|type
// .*Stub\b` / `t.TempDir\(\)|ioutil.TempDir`). "Family" is the
// internal/rules/<subpackage> (or "engine") directory the file lives under.
type FlaggedFile struct {
	File   string
	Family string
}

// Stats is the packet's own re-counted denominator/numerator (Phase 0 item
// 3's exit criterion), NOT the design's ~2,969 heuristic figure.
type Stats struct {
	FilesScanned      int
	RecognisedTables  int // idiom-A batches + idiom-B struct tables
	Denominator       int // total elements across every RECOGNISED table
	Extracted         int // elements successfully converted to a corpus Row
	UnconvertibleRows int // Denominator - Extracted
}

// Ratio is Extracted/Denominator, the exit-criterion fraction (>= 0.95
// required, else the shortfall is the remainder this packet's disposition
// report lists explicitly).
func (s Stats) Ratio() float64 {
	if s.Denominator == 0 {
		return 0
	}
	return float64(s.Extracted) / float64(s.Denominator)
}

// Result is everything Run produces.
type Result struct {
	Rows               []goldencorpus.Row
	Stats              Stats
	UnconvertibleRows  []UnconvertibleRow
	UnrecognisedTables []UnrecognisedTable
	FakeStubFiles      []FlaggedFile
	TempDirFiles       []FlaggedFile
}

var (
	fakeStubPattern = regexp.MustCompile(`type\s+[Ff]ake\w*|type\s+\w*Stub\b`)
	tempDirPattern  = regexp.MustCompile(`t\.TempDir\(\)|ioutil\.TempDir`)
)

// Run walks repoRoot's internal/engine and internal/rules/** test files and
// extracts every recognised legacy table into corpus rows tagged "legacy".
// repoRoot is the claude-extended-tool-approver module root (the directory
// containing go.mod).
func Run(repoRoot string) (*Result, error) {
	engineDir := filepath.Join(repoRoot, "internal", "engine")
	rulesDir := filepath.Join(repoRoot, "internal", "rules")

	var files []string
	for _, dir := range []string{engineDir, rulesDir} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			if strings.HasSuffix(path, "_test.go") {
				files = append(files, path)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Strings(files)

	// Group files by directory (Go package): a table's HookInput-building
	// helper (bashInput/bashJSON-style) may live in a SIBLING file of the
	// same package (e.g. internal/rules/gitdir/tempfixture_test.go defining
	// a helper internal/rules/gitdir/gitdir_test.go's table loop calls), so
	// the call-chain resolver (resolveHookInputChain) needs a per-PACKAGE
	// function index, not a per-file one.
	byDir := map[string][]string{}
	var dirOrder []string
	for _, path := range files {
		dir := filepath.Dir(path)
		if _, seen := byDir[dir]; !seen {
			dirOrder = append(dirOrder, dir)
		}
		byDir[dir] = append(byDir[dir], path)
	}
	sort.Strings(dirOrder)

	res := &Result{}
	fset := token.NewFileSet()
	caseNames := map[string]int{}

	for _, dir := range dirOrder {
		pkgFiles := byDir[dir]
		asts := make(map[string]*ast.File, len(pkgFiles))
		funcsByName := map[string]*ast.FuncDecl{}

		for _, path := range pkgFiles {
			res.Stats.FilesScanned++
			relFamily := familyFor(repoRoot, path)

			src, err := os.ReadFile(path)
			if err != nil {
				return nil, fmt.Errorf("legacyextract: reading %s: %w", path, err)
			}
			if fakeStubPattern.Match(src) {
				res.FakeStubFiles = append(res.FakeStubFiles, FlaggedFile{File: relPath(repoRoot, path), Family: relFamily})
			}
			if tempDirPattern.Match(src) {
				res.TempDirFiles = append(res.TempDirFiles, FlaggedFile{File: relPath(repoRoot, path), Family: relFamily})
			}

			f, err := parser.ParseFile(fset, path, src, parser.ParseComments)
			if err != nil {
				return nil, fmt.Errorf("legacyextract: parsing %s: %w", path, err)
			}
			asts[path] = f
			for _, decl := range f.Decls {
				if fd, ok := decl.(*ast.FuncDecl); ok && fd.Recv == nil && fd.Body != nil {
					funcsByName[fd.Name.Name] = fd
				}
			}
		}

		for _, path := range pkgFiles {
			f := asts[path]
			for _, decl := range f.Decls {
				fd, ok := decl.(*ast.FuncDecl)
				if !ok || fd.Body == nil || !strings.HasPrefix(fd.Name.Name, "Test") {
					continue
				}
				extractFunc(fset, relPath(repoRoot, path), fd, funcsByName, res, caseNames)
			}
		}
	}

	res.Stats.UnconvertibleRows = res.Stats.Denominator - res.Stats.Extracted
	for i := range res.Rows {
		if gitMetaReadsSuperseded[res.Rows[i].Case] {
			res.Rows[i].ExpectedVerdict = goldencorpus.Approve
			res.Rows[i].Notes += " " + gitMetaReadsNote
		}
		if ghStackAssumeApproveSuperseded[res.Rows[i].Case] {
			res.Rows[i].ExpectedVerdict = goldencorpus.Approve
			res.Rows[i].Notes += " " + ghStackAssumeApproveNote
		}
		if unvettedHostRejectSuperseded[res.Rows[i].Case] {
			res.Rows[i].ExpectedVerdict = goldencorpus.NotApprove
			res.Rows[i].Notes += " " + unvettedHostRejectNote
		}
		if assumeFullPathSuperseded[res.Rows[i].Case] {
			res.Rows[i].ExpectedVerdict = goldencorpus.NotApprove
			res.Rows[i].Notes += " " + assumeFullPathNote
		}
		if homePathAskSuperseded[res.Rows[i].Case] {
			res.Rows[i].ExpectedVerdict = goldencorpus.NotApprove
			res.Rows[i].Notes += " " + homePathAskNote
		}
		if homePathReliefApproveSuperseded[res.Rows[i].Case] {
			res.Rows[i].ExpectedVerdict = goldencorpus.Approve
			res.Rows[i].Notes += " " + homePathReliefNote
		}
		if res.Rows[i].Case == monitorUnreadCase {
			res.Rows[i].ExpectedVerdict = goldencorpus.NotApprove
			res.Rows[i].Notes += " " + monitorUnreadNote
		}
		if s, ok := commitStateSuperseded[res.Rows[i].Case]; ok {
			res.Rows[i].ExpectedVerdict = s.verdict
			res.Rows[i].Notes += " " + s.note
		}
	}
	applySettledGitRows(res.Rows)
	applySettledGitConfigRows(res.Rows)
	applySettledSystemRows(res.Rows)
	applySettledOpaqueRows(res.Rows)
	applySettledUnmodeledRows(res.Rows)
	applySettledFixtureRows(res.Rows)
	applySubstitutionSuperseded(res.Rows)
	applyAbstainEngineApproves(res.Rows)
	res.Rows = appendCommitD3Control(res.Rows)
	res.Rows = ApplySSHPolicyFixture(res.Rows)
	ApplyJustVerbFixture(res.Rows)
	ApplyVettedHostFixture(res.Rows)
	sort.Slice(res.Rows, func(i, j int) bool { return res.Rows[i].Case < res.Rows[j].Case })
	return res, nil
}

func familyFor(repoRoot, path string) string {
	rel := relPath(repoRoot, path)
	if strings.HasPrefix(rel, filepath.Join("internal", "engine")) {
		return "engine"
	}
	rel = strings.TrimPrefix(rel, filepath.Join("internal", "rules")+string(filepath.Separator))
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) > 0 {
		return parts[0]
	}
	return "unknown"
}

func relPath(root, path string) string {
	r, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	return r
}

// localSliceLits collects every local slice-literal declaration reachable
// anywhere inside fd (including nested t.Run closures), keyed by variable
// name: `name := []T{...}` or `var name = []T{...}`.
func localSliceLits(fd *ast.FuncDecl) map[string]*ast.CompositeLit {
	out := map[string]*ast.CompositeLit{}
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		switch s := n.(type) {
		case *ast.AssignStmt:
			if len(s.Lhs) == 1 && len(s.Rhs) == 1 {
				if id, ok := s.Lhs[0].(*ast.Ident); ok {
					if cl, ok := s.Rhs[0].(*ast.CompositeLit); ok {
						if _, isArr := cl.Type.(*ast.ArrayType); isArr {
							out[id.Name] = cl
						}
					}
				}
			}
		case *ast.GenDecl:
			for _, spec := range s.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok || len(vs.Names) != 1 || len(vs.Values) != 1 {
					continue
				}
				if cl, ok := vs.Values[0].(*ast.CompositeLit); ok {
					if _, isArr := cl.Type.(*ast.ArrayType); isArr {
						out[vs.Names[0].Name] = cl
					}
				}
			}
		}
		return true
	})
	return out
}

func extractFunc(fset *token.FileSet, relFile string, fd *ast.FuncDecl, funcsByName map[string]*ast.FuncDecl, res *Result, caseNames map[string]int) {
	slices := localSliceLits(fd)

	ast.Inspect(fd.Body, func(n ast.Node) bool {
		rs, ok := n.(*ast.RangeStmt)
		if !ok {
			return true
		}
		var lit *ast.CompositeLit
		switch x := rs.X.(type) {
		case *ast.Ident:
			lit = slices[x.Name]
		case *ast.CompositeLit:
			if _, isArr := x.Type.(*ast.ArrayType); isArr {
				lit = x
			}
		}
		if lit == nil {
			return true
		}
		arr, ok := lit.Type.(*ast.ArrayType)
		if !ok {
			return true
		}

		loopVar := ""
		if id, ok := rs.Value.(*ast.Ident); ok {
			loopVar = id.Name
		}
		if loopVar == "" || loopVar == "_" {
			return true
		}

		switch elt := arr.Elt.(type) {
		case *ast.Ident:
			if elt.Name == "string" {
				processIdiomA(fset, relFile, fd.Name.Name, rs, lit, loopVar, funcsByName, res, caseNames)
			}
		case *ast.StructType:
			processIdiomB(fset, relFile, fd.Name.Name, rs, lit, elt, loopVar, funcsByName, res, caseNames)
		}
		return true
	})
}

// findVerdictConst looks for `<sel>.Decision != hookio.<Const>` (either
// operand order) inside body, guarded by an Error/Errorf/Fatal/Fatalf call
// in the branch taken on mismatch. Returns "" if not found.
func findVerdictConst(body ast.Node) string {
	found := ""
	ast.Inspect(body, func(n ast.Node) bool {
		if found != "" {
			return false
		}
		ifs, ok := n.(*ast.IfStmt)
		if !ok {
			return true
		}
		bin, ok := ifs.Cond.(*ast.BinaryExpr)
		if !ok || bin.Op != token.NEQ {
			return true
		}
		var constName string
		if isDecisionSelector(bin.X) {
			constName = hookioConstName(bin.Y)
		} else if isDecisionSelector(bin.Y) {
			constName = hookioConstName(bin.X)
		}
		if constName == "" {
			return true
		}
		if !hasFailureCall(ifs.Body) {
			return true
		}
		found = constName
		return false
	})
	return found
}

func isDecisionSelector(e ast.Expr) bool {
	sel, ok := e.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "Decision"
}

func hookioConstName(e ast.Expr) string {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok || id.Name != "hookio" {
		return ""
	}
	if _, known := declToVerdict[sel.Sel.Name]; known {
		return sel.Sel.Name
	}
	return ""
}

func hasFailureCall(n ast.Node) bool {
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		switch sel.Sel.Name {
		case "Error", "Errorf", "Fatal", "Fatalf":
			found = true
		}
		return true
	})
	return found
}

// hookInputMatch is what resolveHookInputChain found: the ToolName literal
// (if any), a CWD literal (if any), and the recognised tool_input key whose
// value traces to the loop variable (fieldSel == "" for idiom A's bare
// ident case; otherwise the struct field name idiom B selects).
type hookInputMatch struct {
	toolName       string
	toolNameDriver bool // true when the loop variable drives ToolName itself (a non-shell-tool table, e.g. `HookInput{ToolName: tool, ...}`), rather than a tool_input key
	cwd            string
	driverKey      string // the tool_input JSON key driven by the loop variable
	fixedKeys      map[string]string
	ok             bool
}

// varBinding names the value this resolver is currently tracing: either a
// bare identifier (fieldSel == "") or a struct-field selector off it
// (idiom B's `tt.command`-shaped references).
type varBinding struct {
	ident    string
	fieldSel string
}

func (b varBinding) matches(e ast.Expr) bool {
	if b.fieldSel == "" {
		id, ok := e.(*ast.Ident)
		return ok && id.Name == b.ident
	}
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == b.ident && strings.EqualFold(sel.Sel.Name, b.fieldSel)
}

const maxChainDepth = 5

// hookInputLiteral is resolveHookInputChain's entry point: find a
// `hookio.HookInput{...}` literal inside body (following, up to
// maxChainDepth, any single-argument helper-function call whose one
// argument traces the loop variable -- the bashInput(tt.command)/
// bashJSON(cmd)-style indirection this codebase's rule-test packages use
// pervasively alongside the fully-inline mustJSON(map[string]string{...})
// form), and identify which tool_input key the loop variable drives.
func hookInputLiteral(body ast.Node, loopVar, fieldSel string, funcsByName map[string]*ast.FuncDecl) hookInputMatch {
	m := resolveHookInputChain(body, varBinding{ident: loopVar, fieldSel: fieldSel}, funcsByName, 0)
	if m.toolName == "" {
		m.toolName = "Bash"
	}
	return m
}

func resolveHookInputChain(node ast.Node, binding varBinding, funcsByName map[string]*ast.FuncDecl, depth int) hookInputMatch {
	m := hookInputMatch{fixedKeys: map[string]string{}}
	if depth > maxChainDepth || node == nil {
		return m
	}

	// Direct case: a `hookio.HookInput{...}` composite literal is right
	// here in this body.
	ast.Inspect(node, func(n ast.Node) bool {
		if m.ok {
			return false
		}
		cl, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		sel, ok := cl.Type.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "HookInput" {
			return true
		}
		if xid, ok := sel.X.(*ast.Ident); !ok || xid.Name != "hookio" {
			return true
		}
		var toolInputExpr ast.Expr
		for _, elt := range cl.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			key, ok := kv.Key.(*ast.Ident)
			if !ok {
				continue
			}
			switch key.Name {
			case "ToolName":
				if bl, ok := kv.Value.(*ast.BasicLit); ok && bl.Kind == token.STRING {
					m.toolName, _ = strconv.Unquote(bl.Value)
				} else if binding.matches(kv.Value) {
					m.toolNameDriver = true
				}
			case "CWD":
				if bl, ok := kv.Value.(*ast.BasicLit); ok && bl.Kind == token.STRING {
					m.cwd, _ = strconv.Unquote(bl.Value)
				}
			case "ToolInput":
				toolInputExpr = kv.Value
			}
		}
		if toolInputExpr == nil {
			// No ToolInput field at all -- only resolvable when the loop
			// variable instead drives ToolName itself.
			if m.toolNameDriver {
				m.fixedKeys = map[string]string{}
				m.ok = true
			}
			return true
		}
		tm := resolveToolInputChain(toolInputExpr, binding, funcsByName, depth)
		if tm.ok && (tm.driverKey != "" || m.toolNameDriver) {
			m.driverKey, m.fixedKeys, m.ok = tm.driverKey, tm.fixedKeys, true
		}
		return !m.ok
	})
	if m.ok {
		return m
	}

	// Indirect case: no HookInput literal here -- look for a single-arg
	// helper call whose argument traces `binding`, and recurse into the
	// callee with a binding rebound to its own parameter.
	var result hookInputMatch
	found := false
	ast.Inspect(node, func(n ast.Node) bool {
		if found {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		id, ok := call.Fun.(*ast.Ident)
		if !ok || len(call.Args) == 0 {
			return true
		}
		argIdx := -1
		for i, a := range call.Args {
			if binding.matches(a) {
				argIdx = i
				break
			}
		}
		if argIdx == -1 {
			return true
		}
		callee, ok := funcsByName[id.Name]
		if !ok || callee.Type.Params == nil {
			return true
		}
		paramName := paramNameAt(callee.Type.Params, argIdx)
		if paramName == "" {
			return true
		}
		sub := resolveHookInputChain(callee.Body, varBinding{ident: paramName}, funcsByName, depth+1)
		if sub.ok {
			result = sub
			found = true
			return false
		}
		return true
	})
	if found {
		return result
	}
	return m
}

// toolInputMatch is resolveToolInputChain's result: which key the traced
// binding drives, plus every other key's fixed literal value.
type toolInputMatch struct {
	driverKey string
	fixedKeys map[string]string
	ok        bool
}

// resolveToolInputChain resolves a HookInput's `ToolInput:` field expression
// -- normally `mustJSON(map[string]string{...})` or
// `json.Marshal(hookio.BashToolInput{...})`, either inline or (transitively,
// up to maxChainDepth) behind a helper function like bashJSON(cmd) that does
// the same marshal one level down.
func resolveToolInputChain(expr ast.Expr, binding varBinding, funcsByName map[string]*ast.FuncDecl, depth int) toolInputMatch {
	tm := toolInputMatch{fixedKeys: map[string]string{}}
	if depth > maxChainDepth {
		return tm
	}
	call, ok := expr.(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return tm
	}
	arg := call.Args[0]
	if cl, ok := arg.(*ast.CompositeLit); ok {
		switch cl.Type.(type) {
		case *ast.MapType, *ast.SelectorExpr:
			tm.ok = extractKeyedFields(cl.Elts, binding, &tm)
			return tm
		}
	}
	// Indirect: arg is itself a reference to `binding` (or a further
	// call) -- the real marshal happens inside a callee.
	if !binding.matches(arg) {
		return tm
	}
	id, ok := call.Fun.(*ast.Ident)
	if !ok {
		return tm
	}
	callee, ok := funcsByName[id.Name]
	if !ok || callee.Type.Params == nil {
		return tm
	}
	paramName := paramNameAt(callee.Type.Params, 0)
	if paramName == "" {
		return tm
	}
	newBinding := varBinding{ident: paramName}
	// Search the callee body for a marshal-shaped composite literal
	// (map[string]string{...} or a known hookio *ToolInput struct
	// literal) whose field traces the callee's own parameter -- this
	// covers `func bashJSON(cmd string) json.RawMessage { b, _ :=
	// json.Marshal(hookio.BashToolInput{Command: cmd}); return b }`
	// without needing to trace the intermediate `b` assignment/return.
	found := false
	ast.Inspect(callee.Body, func(n ast.Node) bool {
		if found {
			return false
		}
		cl, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		switch cl.Type.(type) {
		case *ast.MapType, *ast.SelectorExpr:
		default:
			return true
		}
		var candidate toolInputMatch
		candidate.fixedKeys = map[string]string{}
		if extractKeyedFields(cl.Elts, newBinding, &candidate) {
			tm = candidate
			tm.ok = true
			found = true
			return false
		}
		return true
	})
	if found {
		return tm
	}
	// One more level: the callee itself calls a further helper.
	subFound := false
	ast.Inspect(callee.Body, func(n ast.Node) bool {
		if subFound {
			return false
		}
		innerCall, ok := n.(*ast.CallExpr)
		if !ok || len(innerCall.Args) != 1 {
			return true
		}
		sub := resolveToolInputChain(innerCall, newBinding, funcsByName, depth+1)
		if sub.ok {
			tm = sub
			subFound = true
			return false
		}
		return true
	})
	if subFound {
		return tm
	}
	return toolInputMatch{fixedKeys: map[string]string{}}
}

func paramNameAt(fl *ast.FieldList, idx int) string {
	pos := 0
	for _, f := range fl.List {
		n := len(f.Names)
		if n == 0 {
			n = 1
		}
		if idx < pos+n {
			if len(f.Names) == 0 {
				return ""
			}
			offset := idx - pos
			if offset < len(f.Names) {
				return f.Names[offset].Name
			}
			return ""
		}
		pos += n
	}
	return ""
}

// extractKeyedFields reports whether every field in elts was STRUCTURALLY
// resolvable (a literal string value, or a value tracing binding) -- it does
// NOT require a driver field to be present (an all-fixed or empty tool_input
// is a legitimate resolution when the loop variable instead drives ToolName
// itself; see hookInputMatch.toolNameDriver).
func extractKeyedFields(elts []ast.Expr, binding varBinding, m *toolInputMatch) bool {
	for _, elt := range elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			return false
		}
		var key string
		switch k := kv.Key.(type) {
		case *ast.BasicLit:
			if k.Kind != token.STRING {
				return false
			}
			key, _ = strconv.Unquote(k.Value)
		case *ast.Ident:
			key = jsonKeyFor(k.Name)
		default:
			return false
		}
		if binding.matches(kv.Value) {
			m.driverKey = key
			continue
		}
		bl, ok := kv.Value.(*ast.BasicLit)
		if !ok || bl.Kind != token.STRING {
			return false
		}
		s, _ := strconv.Unquote(bl.Value)
		m.fixedKeys[key] = s
	}
	return true
}

// jsonKeyFor maps a known Go struct field name (hookio.FileToolInput) to its
// JSON tag; anything unrecognised is lower-cased as a best effort.
func jsonKeyFor(field string) string {
	switch field {
	case "FilePath":
		return "file_path"
	case "Content":
		return "content"
	case "OldString":
		return "old_string"
	case "NewString":
		return "new_string"
	case "Command":
		return "command"
	}
	return strings.ToLower(field)
}

func processIdiomA(fset *token.FileSet, relFile, funcName string, rs *ast.RangeStmt, lit *ast.CompositeLit, loopVar string, funcsByName map[string]*ast.FuncDecl, res *Result, caseNames map[string]int) {
	if len(lit.Elts) == 0 {
		return
	}
	constName := findVerdictConst(rs.Body)
	if constName == "" {
		res.UnrecognisedTables = append(res.UnrecognisedTables, UnrecognisedTable{
			File: relFile, Func: funcName,
			Reason: fmt.Sprintf("string-slice range (%d elements) with no recognised `.Decision != hookio.X` assertion", len(lit.Elts)),
		})
		return
	}
	hm := hookInputLiteral(rs.Body, loopVar, "", funcsByName)
	res.Stats.RecognisedTables++
	for i, elt := range lit.Elts {
		res.Stats.Denominator++
		bl, ok := elt.(*ast.BasicLit)
		if !ok || bl.Kind != token.STRING {
			res.UnconvertibleRows = append(res.UnconvertibleRows, UnconvertibleRow{
				File: relFile, Func: funcName, Reason: "batch element is not a string literal",
			})
			continue
		}
		if !hm.ok {
			res.UnconvertibleRows = append(res.UnconvertibleRows, UnconvertibleRow{
				File: relFile, Func: funcName, Reason: "no statically-resolvable hookio.HookInput construction found in loop body",
			})
			continue
		}
		cmd, _ := strconv.Unquote(bl.Value)
		row := buildRow(relFile, funcName, i, "", cmd, declToVerdict[constName], hm)
		row.Case = uniqueCase(row.Case, caseNames)
		res.Rows = append(res.Rows, row)
		res.Stats.Extracted++
	}
}

func processIdiomB(fset *token.FileSet, relFile, funcName string, rs *ast.RangeStmt, lit *ast.CompositeLit, structType *ast.StructType, loopVar string, funcsByName map[string]*ast.FuncDecl, res *Result, caseNames map[string]int) {
	if len(lit.Elts) == 0 {
		return
	}
	commandField, decisionField, nameField := "", "", ""
	fieldOrder := []string{}
	cmdRe := regexp.MustCompile(`(?i)^(command|cmd|input)$`)
	nameRe := regexp.MustCompile(`(?i)^name$`)
	for _, f := range structType.Fields.List {
		if len(f.Names) != 1 {
			fieldOrder = append(fieldOrder, "")
			continue
		}
		fname := f.Names[0].Name
		fieldOrder = append(fieldOrder, fname)
		if id, ok := f.Type.(*ast.Ident); ok && id.Name == "string" {
			if cmdRe.MatchString(fname) && commandField == "" {
				commandField = fname
			}
			if nameRe.MatchString(fname) && nameField == "" {
				nameField = fname
			}
		}
		if sel, ok := f.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "Decision" {
			if xid, ok := sel.X.(*ast.Ident); ok && xid.Name == "hookio" {
				decisionField = fname
			}
		}
	}
	if commandField == "" && decisionField != "" {
		if inputField := hookInputField(structType); inputField != "" {
			processIdiomC(relFile, funcName, lit, structType, inputField, decisionField, nameField, res, caseNames)
			return
		}
	}
	if commandField == "" || decisionField == "" {
		res.UnrecognisedTables = append(res.UnrecognisedTables, UnrecognisedTable{
			File: relFile, Func: funcName,
			Reason: fmt.Sprintf("struct-slice range (%d elements) has no string command-like field + hookio.Decision field pair", len(lit.Elts)),
		})
		return
	}
	hm := hookInputLiteral(rs.Body, loopVar, commandField, funcsByName)
	res.Stats.RecognisedTables++
	for i, elt := range lit.Elts {
		res.Stats.Denominator++
		cl, ok := elt.(*ast.CompositeLit)
		if !ok {
			res.UnconvertibleRows = append(res.UnconvertibleRows, UnconvertibleRow{File: relFile, Func: funcName, Reason: "table element is not a composite literal"})
			continue
		}
		fields := map[string]ast.Expr{}
		hasKeys := false
		for _, e := range cl.Elts {
			if kv, ok := e.(*ast.KeyValueExpr); ok {
				if id, ok := kv.Key.(*ast.Ident); ok {
					fields[id.Name] = kv.Value
					hasKeys = true
				}
			}
		}
		if !hasKeys {
			for idx, e := range cl.Elts {
				if idx < len(fieldOrder) && fieldOrder[idx] != "" {
					fields[fieldOrder[idx]] = e
				}
			}
		}
		cmdExpr, hasCmd := fields[commandField]
		decExpr, hasDec := fields[decisionField]
		if !hasCmd || !hasDec {
			res.UnconvertibleRows = append(res.UnconvertibleRows, UnconvertibleRow{File: relFile, Func: funcName, Reason: "row missing command or decision field value"})
			continue
		}
		cmdLit, ok := cmdExpr.(*ast.BasicLit)
		if !ok || cmdLit.Kind != token.STRING {
			res.UnconvertibleRows = append(res.UnconvertibleRows, UnconvertibleRow{File: relFile, Func: funcName, Reason: "command field is not a string literal"})
			continue
		}
		constName := hookioConstName(decExpr)
		if constName == "" {
			res.UnconvertibleRows = append(res.UnconvertibleRows, UnconvertibleRow{File: relFile, Func: funcName, Reason: "decision field is not a literal hookio.<Const> selector"})
			continue
		}
		if !hm.ok {
			res.UnconvertibleRows = append(res.UnconvertibleRows, UnconvertibleRow{File: relFile, Func: funcName, Reason: "no statically-resolvable hookio.HookInput construction found in loop body"})
			continue
		}
		cmd, _ := strconv.Unquote(cmdLit.Value)
		name := ""
		if nameField != "" {
			if ne, ok := fields[nameField]; ok {
				if nl, ok := ne.(*ast.BasicLit); ok && nl.Kind == token.STRING {
					name, _ = strconv.Unquote(nl.Value)
				}
			}
		}
		row := buildRow(relFile, funcName, i, name, cmd, declToVerdict[constName], hm)
		applyStubResolverState(&row, fields)
		row.Case = uniqueCase(row.Case, caseNames)
		res.Rows = append(res.Rows, row)
		res.Stats.Extracted++
	}
}

// gitMetaEngineTests are the engine integration tests whose old rule chain
// guarded .git metadata (the gitdir rule's role) on every row; they run in the
// same protected-.git state the gitdir family's own tests do.
var gitMetaEngineTests = map[string]bool{
	"TestIntegration_GitDirDirectionAndRole":     true,
	"TestIntegration_GitDirCensusFalsePositives": true,
}

// modeFamilies are the legacy tags whose table tests carry a per-row
// permission-mode field the corpus can replay.
var modeFamilies = map[string]bool{"legacy-primarycommit": true, "legacy-primarypush": true}

// applyStubResolverState gives a primarycommit or primarypush row the state its
// old table test ran with. Those tests (TestPrimaryCommitRule and
// TestPrimaryCommit_MissingDir in internal/rules/primarycommit,
// TestPrimaryPushRule in internal/rules/primarypush) drive the rule through a
// stubResolver and a per-row permission-mode field. A row whose resolver is
// canonMain() ran in a canonical clone checked out on the primary branch, which
// is a git_repo fixture (HEAD on main, no linked-worktree marker); the
// permission mode the row ran in is carried over when the corpus can express
// it. For a primarycommit row a feature-branch, detached-HEAD or linked-worktree
// stub becomes the fixture fields git_branch, git_detached_head and
// git_linked_worktree (the old test's state, which the D3 commit policy keys
// on). A stub the fixture cannot express (a resolver error, a configured alias)
// leaves the row's state unchanged: no state is invented. primarypush rows keep
// only the canonMain state.
func applyStubResolverState(row *goldencorpus.Row, fields map[string]ast.Expr) {
	if !modeFamilies[row.Tags[len(row.Tags)-1]] {
		return
	}
	if me, ok := fields["mode"]; ok {
		if bl, ok := me.(*ast.BasicLit); ok && bl.Kind == token.STRING {
			if v, err := strconv.Unquote(bl.Value); err == nil && goldencorpus.Mode(v).Valid() {
				row.Mode = goldencorpus.Mode(v)
			}
		}
	}
	// A table with a root-expression field (TestPrimaryCommit_MissingDir) ran
	// the whole compound, of which the row's command is only the last leaf:
	// replay the compound.
	if re, ok := fields["root"]; ok && row.Tags[len(row.Tags)-1] == "legacy-primarycommit" {
		if bl, ok := re.(*ast.BasicLit); ok && bl.Kind == token.STRING {
			if v, err := strconv.Unquote(bl.Value); err == nil && v != "" {
				row.ToolInput.ToolInput["command"] = v
			}
		}
	}
	if re, ok := fields["res"]; ok {
		applyResolverStub(row, re)
	}
}

// applyResolverStub maps the stub resolver a row ran with onto the fixture's
// repository state. canonMain() is a canonical clone on the primary branch; a
// stubResolver literal with primary "main" and no error field is a feature
// branch (cur differs), a detached HEAD (cur empty) or a linked worktree
// (canonical false). A stub with an error or another primary branch is a
// resolver artifact the fixture cannot express: no state is invented.
func applyResolverStub(row *goldencorpus.Row, re ast.Expr) {
	commit := row.Tags[len(row.Tags)-1] == "legacy-primarycommit"
	if call, ok := re.(*ast.CallExpr); ok && len(call.Args) == 0 {
		if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "canonMain" {
			row.CWDPathState.GitRepo = true
		}
		return
	}
	un, ok := re.(*ast.UnaryExpr)
	if !commit || !ok || un.Op != token.AND {
		return
	}
	lit, ok := un.X.(*ast.CompositeLit)
	if !ok {
		return
	}
	if id, ok := lit.Type.(*ast.Ident); !ok || id.Name != "stubResolver" {
		return
	}
	vals := map[string]ast.Expr{}
	for _, e := range lit.Elts {
		kv, ok := e.(*ast.KeyValueExpr)
		if !ok {
			return
		}
		if k, ok := kv.Key.(*ast.Ident); ok {
			vals[k.Name] = kv.Value
		}
	}
	str := func(name string) (string, bool) {
		bl, ok := vals[name].(*ast.BasicLit)
		if !ok || bl.Kind != token.STRING {
			return "", false
		}
		v, err := strconv.Unquote(bl.Value)
		return v, err == nil
	}
	canonical := false
	if id, ok := vals["canonical"].(*ast.Ident); ok {
		canonical = id.Name == "true"
	}
	primary, okP := str("primary")
	cur, okC := str("cur")
	for _, k := range []string{"canonicalErr", "priErr", "curErr", "pushDefault", "aliases", "pdErr", "aliErr"} {
		if _, has := vals[k]; has {
			return
		}
	}
	if !okP || !okC || primary != "main" {
		return
	}
	fx := &row.CWDPathState
	switch {
	case !canonical:
		fx.GitRepo, fx.GitLinkedWorktree = true, true
	case cur == "":
		fx.GitRepo, fx.GitDetachedHead = true, true
	case cur != primary:
		fx.GitRepo, fx.GitBranch = true, cur
	default:
		fx.GitRepo = true
	}
}

func buildRow(relFile, funcName string, idx int, name, cmd string, verdict goldencorpus.Verdict, hm hookInputMatch) goldencorpus.Row {
	toolInput := map[string]any{}
	for k, v := range hm.fixedKeys {
		toolInput[k] = v
	}
	toolName := hm.toolName
	if hm.toolNameDriver {
		// The loop variable drives ToolName itself (a non-shell-tool table,
		// e.g. `HookInput{ToolName: tool, ToolInput: mustJSON(map[string]string{})}`)
		// -- cmd IS the tool name, not a tool_input value.
		toolName = cmd
	} else {
		driverKey := hm.driverKey
		if driverKey == "" {
			driverKey = "command"
		}
		toolInput[driverKey] = cmd
	}
	for k, v := range toolInput {
		if sv, ok := v.(string); ok {
			toolInput[k] = stabilizeWorkspaceRoot(sv)
		}
	}

	cwd := stabilizeWorkspaceRoot(hm.cwd)
	if cwd == "" {
		cwd = "/repo"
	}

	c := name
	if c == "" {
		c = fmt.Sprintf("%s_%s_row%d", sanitize(relFile), funcName, idx)
	} else {
		c = sanitize(c)
	}

	bashCommand, _ := toolInput["command"].(string)

	family := "unknown"
	if parts := strings.Split(filepath.ToSlash(relFile), "/"); len(parts) > 2 {
		family = parts[2]
	}
	if strings.HasPrefix(filepath.ToSlash(relFile), "internal/engine") {
		family = "engine"
	}

	notes := fmt.Sprintf("Auto-extracted (tc-o14i5.1.3 legacyextract) from %s:%s (legacy RuleChain-era table test).", relFile, funcName)
	if verdict == goldencorpus.Reject && undeterminedTargetSuperseded["legacy_"+c] {
		verdict = goldencorpus.NotApprove
		notes += " " + undeterminedTargetNote
	}

	return goldencorpus.Row{
		Case:      "legacy_" + c,
		Tags:      []string{"legacy", "legacy-" + family},
		ToolInput: goldencorpus.ToolInputFixture{ToolName: toolName, ToolInput: toolInput},
		CWDPathState: goldencorpus.PathStateFixture{
			CWD:              cwd,
			WorkspaceMarkers: workspaceMarkersFor(toolName, bashCommand),
			// The gitdir rule's tests all run inside a repository whose .git
			// exists; without a real repository the new engine sees no git
			// metadata to guard and the row grades against nothing.
			GitRepo: family == "gitdir" || (family == "engine" && gitMetaEngineTests[funcName]),
		},
		Mode:            goldencorpus.ModeDefault,
		ExpectedVerdict: verdict,
		Notes:           notes,
	}
}

// undeterminedTargetSuperseded names the legacy primarycommit/primarypush rows
// whose old reject is superseded by an operator ruling: the git -C directory
// or the push refspec is a runtime expansion ($VAR, ${VAR}, $(...)), so the
// engine cannot see what it would touch.
var undeterminedTargetSuperseded = map[string]bool{
	"legacy_bypass_git_c_var_commit_unresolved":                   true,
	"legacy_bypass_git_c_var_push_unresolved":                     true,
	"legacy_bypass_git_c_var_push_with_a_feature_refspec_rejects": true,
	"legacy_bypass_dynamic_refspec_remote_br":                     true,
	"legacy_bypass_dynamic_refspec_remote_cmd_subst":              true,
	"legacy_dontask_git_c_var_commit_unresolved":                  true,
	"legacy_dontask_git_c_var_push_unresolved":                    true,
}

const undeterminedTargetNote = "Legacy verdict reject is superseded: operator ruling (Phillip, 2026-11-26): \"it should not autoapprove an undetermined path as write or delete. it should not block it.\" and \"command substitution is never evaluated.\"; docket rule R5 (2026-09-25): abstain when unsure but not known unsafe. The row grades not-approve (abstain)."

var nonAlnum = regexp.MustCompile(`[^a-zA-Z0-9]+`)

func sanitize(s string) string {
	s = strings.TrimSuffix(s, ".go")
	s = strings.ReplaceAll(s, string(filepath.Separator), "_")
	s = nonAlnum.ReplaceAllString(s, "_")
	s = strings.Trim(s, "_")
	return strings.ToLower(s)
}

func uniqueCase(base string, seen map[string]int) string {
	n := seen[base]
	seen[base] = n + 1
	if n == 0 {
		return base
	}
	return fmt.Sprintf("%s_%d", base, n)
}

// gitMetaReadsSuperseded names the legacy .git-metadata rows (final case names)
// whose old not-approve or reject is superseded: each is a plain read, or a
// copy-out of a read to a temp path, of .git metadata, which the engine approves.
var gitMetaReadsSuperseded = map[string]bool{
	"legacy_a_capturing_redirect_is_the_same_copy_out":                                       true,
	"legacy_a_filter_that_captures_is_a_copy_out":                                            true,
	"legacy_bare_git_command_not_blocked":                                                    true,
	"legacy_capturing_redirect_is_the_same_copy_by_another_spelling":                         true,
	"legacy_cat_git_config":                                                                  true,
	"legacy_cp_from_git_copies_metadata_out":                                                 true,
	"legacy_cp_from_gitmeta_is_a_copy_out":                                                   true,
	"legacy_diff_two_refs":                                                                   true,
	"legacy_git_config_not_blocked":                                                          true,
	"legacy_gitignore_not_blocked":                                                           true,
	"legacy_git_suffixed_name_not_blocked":                                                   true,
	"legacy_grep_a_hook_file":                                                                true,
	"legacy_grep_file_malformed_glued_quoting_fails_safe_to_dirwrite_reject":                 true,
	"legacy_grep_file_quoted_glued_must_match_the_unquoted_spelling":                         true,
	"legacy_grep_file_unquoted_glued_names_git":                                              true,
	"legacy_head_a_ref":                                                                      true,
	"legacy_internal_rules_gitdir_gitdir_test_TestGitDir_PipeSinkWithoutRootExpression_row0": true,
	"legacy_internal_rules_gitdir_gitdir_test_TestGitDir_PipeSinkWithoutRootExpression_row1": true,
	"legacy_nested_git":                                                                      true,
	"legacy_pipe_to_a_writing_sink_is_a_copy_out":                                            true,
	"legacy_readlink_a_hook_1":                                                               true,
	"legacy_sed_without_i_streams_to_stdout":                                                 true,
	"legacy_stat_a_ref_1":                                                                    true,
	"legacy_stderr_discard_does_not_capture_the_file":                                        true,
	"legacy_stdin_from_git_is_a_read":                                                        true,
	"legacy_stdout_to_dev_null_captures_nothing":                                             true,
	"legacy_test_e_a_hook":                                                                   true,
	"legacy_trailing_git":                                                                    true,
	"legacy_unrelated":                                                                       true,
	"legacy_wc_a_ref":                                                                        true,
}

const gitMetaReadsNote = "Legacy verdict not-approve/reject is superseded: operator decision (recorded 2026-08-10): \"reads MUST approve, writes MUST reject.\" for .git/ reads, which includes .git/config; operator ruling D11 (ruling #5, Phillip, 2026-09-26): \"generally speaking, no secrets will be stored in a git repo. having 'secret' in the path is not an indicator of a secret though.\" so .git/config is not a secret path; ADR 0075 P1: approve iff every effect of every node is positively permitted, and a copy-out is a permitted read plus a permitted temp write. The row grades approve; writes into .git/ still reject."

// ghStackAssumeApproveSuperseded names the legacy gh stack and assume rows (final
// case names) whose old not-approve is superseded: the engine approves each gh
// stack skill form the old rule asked on or left unclaimed, and the two benign
// assume rows the old assume rule simply had no opinion on.
var ghStackAssumeApproveSuperseded = map[string]bool{
	"legacy_assume_in_arg": true,
	"legacy_internal_rules_ghstack_ghstack_test_TestGhStack_Add_BundledCommit_Unclaimed_row0":  true,
	"legacy_internal_rules_ghstack_ghstack_test_TestGhStack_Add_BundledCommit_Unclaimed_row1":  true,
	"legacy_internal_rules_ghstack_ghstack_test_TestGhStack_Add_BundledCommit_Unclaimed_row10": true,
	"legacy_internal_rules_ghstack_ghstack_test_TestGhStack_Add_BundledCommit_Unclaimed_row11": true,
	"legacy_internal_rules_ghstack_ghstack_test_TestGhStack_Add_BundledCommit_Unclaimed_row2":  true,
	"legacy_internal_rules_ghstack_ghstack_test_TestGhStack_Add_BundledCommit_Unclaimed_row3":  true,
	"legacy_internal_rules_ghstack_ghstack_test_TestGhStack_Add_BundledCommit_Unclaimed_row4":  true,
	"legacy_internal_rules_ghstack_ghstack_test_TestGhStack_Add_BundledCommit_Unclaimed_row5":  true,
	"legacy_internal_rules_ghstack_ghstack_test_TestGhStack_Add_BundledCommit_Unclaimed_row6":  true,
	"legacy_internal_rules_ghstack_ghstack_test_TestGhStack_Add_BundledCommit_Unclaimed_row7":  true,
	"legacy_internal_rules_ghstack_ghstack_test_TestGhStack_Add_BundledCommit_Unclaimed_row8":  true,
	"legacy_internal_rules_ghstack_ghstack_test_TestGhStack_Add_BundledCommit_Unclaimed_row9":  true,
	"legacy_internal_rules_ghstack_ghstack_test_TestGhStack_Checkout_NumberOrURL_Ask_row0":     true,
	"legacy_internal_rules_ghstack_ghstack_test_TestGhStack_Checkout_NumberOrURL_Ask_row1":     true,
	"legacy_internal_rules_ghstack_ghstack_test_TestGhStack_Checkout_NumberOrURL_Ask_row2":     true,
	"legacy_internal_rules_ghstack_ghstack_test_TestGhStack_Checkout_NumberOrURL_Ask_row3":     true,
	"legacy_internal_rules_ghstack_ghstack_test_TestGhStack_Checkout_NumberOrURL_Ask_row4":     true,
	"legacy_internal_rules_ghstack_ghstack_test_TestGhStack_Link_Ask_row0":                     true,
	"legacy_internal_rules_ghstack_ghstack_test_TestGhStack_Link_Ask_row2":                     true,
	"legacy_internal_rules_ghstack_ghstack_test_TestGhStack_Link_Ask_row3":                     true,
	"legacy_internal_rules_ghstack_ghstack_test_TestGhStack_NonStackGhCommands_Unclaimed_row2": true,
	"legacy_internal_rules_ghstack_ghstack_test_TestGhStack_Push_Ask_row0":                     true,
	"legacy_internal_rules_ghstack_ghstack_test_TestGhStack_Push_Ask_row1":                     true,
	"legacy_internal_rules_ghstack_ghstack_test_TestGhStack_Submit_Ask_row0":                   true,
	"legacy_internal_rules_ghstack_ghstack_test_TestGhStack_Sync_Ask_row0":                     true,
	"legacy_internal_rules_ghstack_ghstack_test_TestGhStack_Sync_Ask_row1":                     true,
	"legacy_internal_rules_ghstack_ghstack_test_TestGhStack_Sync_Ask_row2":                     true,
	"legacy_internal_rules_ghstack_ghstack_test_TestGhStack_Unstack_Remote_Ask_row0":           true,
	"legacy_internal_rules_ghstack_ghstack_test_TestGhStack_Unstack_Remote_Ask_row1":           true,
	"legacy_not_assume": true,
}

// monitorUnreadCase is the legacy row for a Monitor call with an empty input.
// The old rule approved Monitor by name, without reading its command.
const (
	monitorUnreadCase = "legacy_internal_rules_claudetools_claudetools_test_TestClaudeTools_ApprovedTools_row17"
	monitorUnreadNote = "Legacy verdict approve is superseded: Monitor runs a shell command or opens a socket, so the effect engine judges its source (the command like the same text in Bash), and an input that names no source never approves."
)

// assumeFullPathSuperseded names the legacy full-path assume rows whose old
// reject is superseded: an absolute-path call is an untrusted executable identity
// the new engine abstains on.
var assumeFullPathSuperseded = map[string]bool{
	"legacy_full_path_assume": true,
	"legacy_internal_rules_assume_assume_test_TestAssumeRule_ExecRejects_row11": true,
}

const ghStackAssumeApproveNote = "Legacy verdict not-approve is superseded: operator ruling (Phillip, 2026-10-04): \"for pb *, any command which is supposed to work as part of a skill should be autoapproved ... check on plugins in any repo of this workspace\", applied to the gh stack skill forms (add -m/-A/-u as stage-and-commit, push and sync per ADR 0075 R6, submit --auto and link as draft PR creation per the draft-first ruling of Phillip, 2026-07-30, unstack, checkout); the old rule's Ask was an uncertainty it declined to resolve and ADR 0075 P1 forbids ask. The benign assume rows had no opinion in isolation. The row grades approve; merge, submit without --auto and --open stay unapproved."

const assumeFullPathNote = "Legacy verdict reject is superseded: ADR 0129 Decision 3 (Accepted, operator ruled 2026-11-17): \"A call by absolute path (/usr/local/bin/assume) is not trusted by ADR 0075 P4 and keeps abstaining as an untrusted executable identity; the rule chain still rejects it by basename.\" The row grades not-approve (abstain)."

// unvettedHostRejectSuperseded names the legacy rows whose old reject came from
// the envvars or pipeline policy while the command also targets an unvetted
// curl host. Vetting that host would make the effect engine approve them, so
// they are dispositioned as accepted changes to not-approve instead.
var unvettedHostRejectSuperseded = map[string]bool{
	"legacy_a_different_reader_piped_to_head_is_the_general_declined_pipeline_case_and_stays_rejected": true,
	"legacy_abstaining_body_still_reaches_the_fallback":                                                true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_UnknownExpression_Ask_row0":                true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_UnknownExpression_Ask_row2":                true,
}

const unvettedHostRejectNote = "Legacy verdict reject is superseded as an accepted change: the old reject came from the envvars/pipeline policy, which the effect engine models differently, and the command also targets a host that is not vetted, so the engine abstains. Abstain is equal to or stricter than approve, and the row must never approve. The row grades not-approve; it is not given a vetted-host fixture because vetting that host would make the engine approve it."

// homePathAskSuperseded names the 54 legacy rows that assign HOME or PATH
// (replacement, dynamic or unresolvable value) whose old reject is superseded:
// the legacy rule classed HOME and PATH as ask variables and the reject was
// only the bypass/dontAsk hardening of that ask. The engine abstains, which is
// the unsure-but-not-known-unsafe outcome. None of these rows may approve.
var homePathAskSuperseded = map[string]bool{
	"legacy_anti_bypass_replacement_beside_safe_preserve":                                                             true,
	"legacy_chained_ask_vars":                                                                                         true,
	"legacy_compound_home_replacement":                                                                                true,
	"legacy_compound_replacement_dynamic":                                                                             true,
	"legacy_export_home":                                                                                              true,
	"legacy_home_replaced_with_no_hermetic_marker_still_asks":                                                         true,
	"legacy_home_temp_dir_binding_revoked_by_later_reassignment_still_asks":                                           true,
	"legacy_home_temp_dir_var_assigned_to_ordinary_literal_still_asks":                                                true,
	"legacy_home_temp_dir_var_from_mktemp_without_d_still_asks":                                                       true,
	"legacy_home_t_with_no_earlier_assignment_still_asks":                                                             true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_AskVars_HomeDefaultReject_row0":                           true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_AskVars_HomeDefaultReject_row1":                           true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_AskVars_NotPreserveForm_Ask_row0":                         true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_AskVars_NotPreserveForm_Ask_row1":                         true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_AskVars_NotPreserveForm_Ask_row2":                         true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_AskVars_NotPreserveForm_Ask_row3":                         true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_AskVars_NotPreserveForm_Ask_row4":                         true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_HermeticEnvReplacement_Ask_row0":                          true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_HermeticEnvReplacement_Ask_row1":                          true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_HermeticEnvReplacement_Ask_row2":                          true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_HermeticEnvReplacement_Ask_row5":                          true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_HermeticEnvReplacement_Ask_row6":                          true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_HomeTempDir_HomeStillRejects_row0":                        true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_HomeTempDir_HomeStillRejects_row1":                        true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_HomeTempDir_HomeStillRejects_row2":                        true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_HomeTempDir_HomeStillRejects_row3":                        true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_HomeTempDir_HomeStillRejects_row4":                        true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_HomeTempDir_HomeStillRejects_row5":                        true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_HomeTempDir_HomeStillRejects_row7":                        true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_HomeTempDir_HomeStillRejects_row8":                        true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_InCommandSubstitutionBoundVar_StillAsk_row0":              true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_PersistentAssignment_ConsumerFound_HomeStillRejects_row0": true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_PersistentAssignment_ConsumerFound_HomeStillRejects_row1": true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_RmMkdirFreshnessRelief_Deny_row0":                         true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_RmMkdirFreshnessRelief_Deny_row1":                         true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_RmMkdirFreshnessRelief_Deny_row2":                         true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_RmMkdirFreshnessRelief_Deny_row3":                         true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_RmMkdirFreshnessRelief_Deny_row4":                         true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_RmMkdirFreshnessRelief_Deny_row5":                         true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_RmMkdirFreshnessRelief_Deny_row6":                         true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_RmMkdirFreshnessRelief_Deny_row7":                         true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_RmMkdirFreshnessRelief_Deny_row8":                         true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_RmMkdirFreshnessRelief_Deny_row9":                         true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_SafeSubstitutionComponent_HazardStaysAsk_row0":            true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_SafeSubstitutionComponent_HazardStaysAsk_row1":            true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_SafeSubstitutionComponent_HazardStaysAsk_row2":            true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_SafeSubstitutionComponent_HazardStaysAsk_row3":            true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_SafeSubstitutionComponent_HazardStaysAsk_row4":            true,
	"legacy_leading_home":                                      true,
	"legacy_preserve_form_nix_build_component":                 true,
	"legacy_preserve_form_unclassifiable_component_export":     true,
	"legacy_replacement_dynamic_curl_pipe_sh":                  true,
	"legacy_replacement_env_i_home":                            true,
	"legacy_replacement_standalone_now_rule_visible_pg2_mtnmb": true,
}

// homePathReliefApproveSuperseded names the 4 legacy rows whose old
// not-approve is superseded: each is a value-relief form (preserve-caller PATH,
// hermetic env -i replacement, HOME=$(mktemp -d)) beside a command the legacy
// chain approved on its own merits.
var homePathReliefApproveSuperseded = map[string]bool{
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_AskVars_PreserveForm_TransparentBesideCommand_row0":   true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_AskVars_PreserveForm_TransparentBesideCommand_row2":   true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_HermeticEnvReplacement_TransparentBesideCommand_row0": true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_HomeTempDir_TransparentBesideCommand_row0":            true,
}

const homePathAskNote = "Legacy verdict reject is superseded: docket rule R5 (operator ruling, 2026-09-25): \"APPROVE when sure it is safe; REJECT when known unsafe; ABSTAIN when unsure but not known unsafe\"; the old rule classed HOME and PATH as ask variables (the engine's envVarAsk class: dangerous but not guaranteed-unsafe for every value) and the reject was only the bypass/dontAsk hardening of that ask; where the value is dynamic or unresolvable, operator ruling (Phillip, 2026-11-26): \"it should not autoapprove an undetermined path as write or delete. it should not block it.\" and \"command substitution is never evaluated.\" The row grades not-approve (abstain); it must never approve."

const homePathReliefNote = "Legacy verdict not-approve is superseded: operator ruling (Phillip, 2026-09-08): \"Port the value-relief logic now\" (preserve-caller value, hermetic env -i replacement, HOME=$(mktemp -d)); the old test asserts NoOpinion (TestEnvVars_*_TransparentBesideCommand: transparent, must not pre-empt later rules) and the legacy chain then judged the command on its own merits and approved it. The row grades approve (legacy chain parity)."

// commitStateSuperseded names the legacy primarycommit rows (final case names)
// whose mechanically extracted verdict is superseded, with the verdict and the
// note that names its source. The old rule's NoOpinion meant "transparent": the
// chain then reached Approve through the generic git rule, which the extractor
// maps to not-approve.
var commitStateSuperseded = map[string]struct {
	verdict goldencorpus.Verdict
	note    string
}{
	"legacy_bypass_off_primary":                                         {goldencorpus.Approve, commitD3NegativeNote},
	"legacy_bypass_linked_worktree":                                     {goldencorpus.Approve, commitD3NegativeNote},
	"legacy_bypass_detached":                                            {goldencorpus.Approve, commitD3NegativeNote},
	"legacy_bypass_resolver_error_fail_open":                            {goldencorpus.Approve, commitFailOpenNote},
	"legacy_bypass_bare_cwd_reported_missing_stays_fail_open":           {goldencorpus.Approve, commitFailOpenNote},
	"legacy_default_bare_cwd_reported_missing_stays_fail_open":          {goldencorpus.Approve, commitFailOpenNote},
	"legacy_bypass_c_to_a_missing_dir_is_denied":                        {goldencorpus.NotApprove, commitMissingDirNote},
	"legacy_bypass_pushd_earlier_in_the_compound_missing_dir_is_denied": {goldencorpus.NotApprove, commitMissingDirNote},
	"legacy_default_cd_earlier_in_the_compound_missing_dir_asks":        {goldencorpus.NotApprove, commitMissingDirNote},
}

const commitD3NegativeNote = "State from primarycommit_test.go:TestPrimaryCommitRule (the row's stub resolver: a feature branch, a linked worktree or a detached HEAD, as the git_branch, git_linked_worktree and git_detached_head fixture fields). Legacy verdict not-approve is superseded: the old rule returned NoOpinion (transparent; the old test comment says the chain then reaches Approve through the generic git rule), and these are the negative controls of operator ruling D3 (ruling #4, Phillip, 2026-09-26): \"agent commit on the canonical clone's primary => ABSTAIN\" applies only on the canonical clone's primary branch. The row grades approve; the same state with HEAD on the primary of the canonical clone (the D3 control row) grades not-approve."

const commitFailOpenNote = "Legacy verdict not-approve is superseded: the old rule returned NoOpinion and primarycommit_test.go:TestPrimaryCommit_MissingDir and TestPrimaryCommitRule pin it as deliberate fail-open (\"bare, un-redirected CWD ... reporting it missing must NOT be decisive: fail-open, matching every other resolver-error case\"); a resolver error is a stub artifact the fixture does not model. The row grades approve (legacy chain parity)."

const commitMissingDirNote = "The old test passes the whole compound as its root expression (primarycommit_test.go:TestPrimaryCommit_MissingDir), which the command here replays. Legacy verdict reject or ask is superseded: docket rules R5 (2026-09-25, reject only when known unsafe, abstain when unsure) and P3 (an unresolvable path abstains); a directory that does not exist is unsure, not known unsafe, and the legacy default-mode verdict was already Ask. The row grades not-approve (abstain)."

// commitD3ControlCase and its source row: the same repository state as the
// off-primary row but HEAD on the primary branch of the canonical clone, so the
// new git_branch field is exercised both ways.
const (
	commitD3ControlCase   = "legacy_bypass_on_primary_d3_control"
	commitD3ControlSource = "legacy_bypass_off_primary"
)

// appendCommitD3Control adds the D3 positive control derived from the
// off-primary row: same command and mode, HEAD on main, expected not-approve.
func appendCommitD3Control(rows []goldencorpus.Row) []goldencorpus.Row {
	for _, r := range rows {
		if r.Case != commitD3ControlSource {
			continue
		}
		c := r
		c.Case = commitD3ControlCase
		c.CWDPathState.GitBranch = "main"
		c.ExpectedVerdict = goldencorpus.NotApprove
		c.Notes = "Synthetic control (no legacy row) beside " + commitD3ControlSource + ": the same state as that row but HEAD on main, the primary branch of the canonical clone. Operator ruling D3 (ruling #4, Phillip, 2026-09-26): \"agent commit on the canonical clone's primary => ABSTAIN\". The row grades not-approve, so git_branch is exercised both ways."
		return append(rows, c)
	}
	return rows
}
