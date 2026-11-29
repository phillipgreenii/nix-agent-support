package legacyextract

import (
	"fmt"
	"go/ast"
	"go/token"
	"strconv"
)

// Idiom C: a struct table whose row carries the ENTIRE tool input as a
// *hookio.HookInput cell built by a package-local helper (the secrets rule's
// TestRule table: `{"name", bashInput("cat .env"), hookio.Ask}`), rather than
// a string command field that a loop-body helper later wraps.

// hookInputField returns the name of the struct field typed *hookio.HookInput,
// or "".
func hookInputField(st *ast.StructType) string {
	for _, f := range st.Fields.List {
		if len(f.Names) != 1 {
			continue
		}
		star, ok := f.Type.(*ast.StarExpr)
		if !ok {
			continue
		}
		sel, ok := star.X.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "HookInput" {
			continue
		}
		if xid, ok := sel.X.(*ast.Ident); ok && xid.Name == "hookio" {
			return f.Names[0].Name
		}
	}
	return ""
}

// stringArgs unquotes every argument of call when there are exactly n and all
// are string literals.
func stringArgs(call *ast.CallExpr, n int) ([]string, bool) {
	if len(call.Args) != n {
		return nil, false
	}
	out := make([]string, n)
	for i, a := range call.Args {
		bl, ok := a.(*ast.BasicLit)
		if !ok || bl.Kind != token.STRING {
			return nil, false
		}
		v, err := strconv.Unquote(bl.Value)
		if err != nil {
			return nil, false
		}
		out[i] = v
	}
	return out, true
}

// resolveInputExpr statically resolves one table cell that builds a whole
// hookio.HookInput: the helpers bashInput(cmd), fileInput(tool, path),
// searchInput(tool, pattern, path), or an inline
// &hookio.HookInput{ToolName: "X"} literal with no tool_input.
func resolveInputExpr(e ast.Expr) (toolName string, toolInput map[string]any, ok bool) {
	switch x := e.(type) {
	case *ast.CallExpr:
		id, isID := x.Fun.(*ast.Ident)
		if !isID {
			return "", nil, false
		}
		switch id.Name {
		case "bashInput":
			if a, ok := stringArgs(x, 1); ok {
				return "Bash", map[string]any{"command": a[0]}, true
			}
		case "fileInput":
			if a, ok := stringArgs(x, 2); ok {
				return a[0], map[string]any{"file_path": a[1]}, true
			}
		case "searchInput":
			if a, ok := stringArgs(x, 3); ok {
				ti := map[string]any{"pattern": a[1]}
				if a[2] != "" {
					ti["path"] = a[2]
				}
				return a[0], ti, true
			}
		}
	case *ast.UnaryExpr:
		cl, isCL := x.X.(*ast.CompositeLit)
		if x.Op != token.AND || !isCL {
			return "", nil, false
		}
		for _, el := range cl.Elts {
			kv, isKV := el.(*ast.KeyValueExpr)
			if !isKV {
				return "", nil, false
			}
			k, isID := kv.Key.(*ast.Ident)
			bl, isBL := kv.Value.(*ast.BasicLit)
			if !isID || k.Name != "ToolName" || !isBL || bl.Kind != token.STRING {
				return "", nil, false
			}
			toolName, _ = strconv.Unquote(bl.Value)
		}
		if toolName != "" {
			return toolName, map[string]any{}, true
		}
	}
	return "", nil, false
}

func processIdiomC(relFile, funcName string, lit *ast.CompositeLit, structType *ast.StructType, inputField, decisionField, nameField string, res *Result, caseNames map[string]int) {
	var fieldOrder []string
	for _, f := range structType.Fields.List {
		if len(f.Names) != 1 {
			fieldOrder = append(fieldOrder, "")
			continue
		}
		fieldOrder = append(fieldOrder, f.Names[0].Name)
	}
	res.Stats.RecognisedTables++
	for i, elt := range lit.Elts {
		res.Stats.Denominator++
		unconvertible := func(reason string) {
			res.UnconvertibleRows = append(res.UnconvertibleRows, UnconvertibleRow{File: relFile, Func: funcName, Reason: reason})
		}
		cl, ok := elt.(*ast.CompositeLit)
		if !ok {
			unconvertible("table element is not a composite literal")
			continue
		}
		fields := map[string]ast.Expr{}
		for idx, e := range cl.Elts {
			if kv, ok := e.(*ast.KeyValueExpr); ok {
				if id, ok := kv.Key.(*ast.Ident); ok {
					fields[id.Name] = kv.Value
				}
			} else if idx < len(fieldOrder) && fieldOrder[idx] != "" {
				fields[fieldOrder[idx]] = e
			}
		}
		inExpr, hasIn := fields[inputField]
		decExpr, hasDec := fields[decisionField]
		if !hasIn || !hasDec {
			unconvertible("row missing input or decision field value")
			continue
		}
		constName := hookioConstName(decExpr)
		if constName == "" {
			unconvertible("decision field is not a literal hookio.<Const> selector")
			continue
		}
		toolName, toolInput, ok := resolveInputExpr(inExpr)
		if !ok {
			unconvertible("input field is not a statically-resolvable bashInput/fileInput/searchInput call")
			continue
		}
		name := ""
		if ne, ok := fields[nameField]; ok && nameField != "" {
			if nl, ok := ne.(*ast.BasicLit); ok && nl.Kind == token.STRING {
				name, _ = strconv.Unquote(nl.Value)
			}
		}
		row := buildRow(relFile, funcName, i, name, "", declToVerdict[constName], hookInputMatch{toolName: toolName, fixedKeys: map[string]string{}, ok: true})
		row.ToolInput.ToolInput = map[string]any{}
		for k, v := range toolInput {
			if sv, ok := v.(string); ok {
				v = stabilizeWorkspaceRoot(sv)
			}
			row.ToolInput.ToolInput[k] = v
		}
		cmd, _ := toolInput["command"].(string)
		row.CWDPathState.WorkspaceMarkers = workspaceMarkersFor(toolName, cmd)
		row.Case = uniqueCase(row.Case, caseNames)
		res.Rows = append(res.Rows, row)
		res.Stats.Extracted++
	}
}

var _ = fmt.Sprint
