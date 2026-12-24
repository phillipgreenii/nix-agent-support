package cmddesc

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"
)

// ghAPIFieldFlags are the spellings that add a request parameter (`gh api
// --help`: -f/--raw-field a static string, -F/--field a typed value or
// `@file`). Their PRESENCE switches gh's default method from GET to POST.
var (
	ghAPIRawFieldFlags = []string{"-f", "--raw-field"}
	ghAPITypedFlags    = []string{"-F", "--field"}
	ghAPIMethodFlags   = []string{"-X", "--method"}
)

// ghAPIInterpreter classifies a `gh api` request as a READ or a WRITE of the
// github resource and emits ONE remote effect for it (the schema declares no
// implicit effect: the operation depends on the argv).
//
// Facts (gh api --help, gh 2.108.0): "The default HTTP request method is GET
// normally and POST if any parameters were added. Override the method with
// --method."; `--input` supplies a request body; the endpoint `graphql`
// reaches the v4 API, where every request is a POST whose `query` field holds
// the document. Rules:
//   - REST: a read only when the effective method is GET or HEAD. The method is
//     the last -X/--method (case-insensitive), else POST when any -f/-F/--field/
//     --raw-field or --input is present, else GET. An explicit GET keeps its
//     fields as a query string (a read); --input with any method is a write.
//   - graphql: a read only when there is exactly one `query` field, its text is
//     an executable document whose every operation is a query (see
//     classifyGraphQLDocument), no --input body and no method other than
//     POST/GET. A `query=@file` value cannot be inspected: insufficient.
//   - -F key=@path reads that file (a path-read effect); `@-` reads stdin and
//     is insufficient.
//
// A write is the "mutate" operation, which RemoteMutation leaves to consent
// (abstain): this interpreter never approves a write.
type ghAPIInterpreter struct{}

// Interpret implements Interpreter.
func (ghAPIInterpreter) Interpret(leaf cmdparse.ParsedCommand, schema CommandSchema, ctx Context) Interpretation {
	st := scan(leaf, schema, ctx)
	st.finish()
	if !st.scanned {
		return st.result()
	}
	pos := st.positionals()
	if len(pos) != 1 {
		st.fail("gh api takes exactly one endpoint, got %d", len(pos))
		return st.result()
	}
	if st.leaf.ArgIsLiveExpansion(pos[0].idx) {
		st.fail("endpoint at arg %d is a runtime expansion", pos[0].idx)
		return st.result()
	}
	graphql := pos[0].tok == "graphql"

	method := ""
	if vals := st.flagValues(ghAPIMethodFlags...); len(vals) > 0 {
		last := vals[len(vals)-1]
		if st.leaf.ArgIsLiveExpansion(last.idx) {
			st.fail("request method at arg %d is a runtime expansion", last.idx)
			return st.result()
		}
		method = strings.ToUpper(strings.TrimSpace(unwrapEmbeddedQuote(last.tok)))
	}

	raw := st.flagValues(ghAPIRawFieldFlags...)
	typed := st.flagValues(ghAPITypedFlags...)
	fields := append(append([]pendingOp(nil), raw...), typed...)
	hasInput := st.anyFlagSeen("--input")
	for _, f := range fields {
		if st.leaf.ArgIsLiveExpansion(f.idx) {
			st.fail("field at arg %d is a runtime expansion", f.idx)
			return st.result()
		}
	}
	for _, f := range typed {
		_, val, _ := strings.Cut(f.tok, "=")
		if !strings.HasPrefix(val, "@") {
			continue
		}
		if val == "@-" {
			st.fail("field at arg %d reads standard input", f.idx)
			continue
		}
		st.effects = append(st.effects, Effect{Kind: EffectPath, Path: val[1:], Access: AccessRead, Source: fmt.Sprintf("arg %d", f.idx), Detail: "gh api -F @file"})
	}

	read := false
	switch {
	case graphql:
		read = ghAPIGraphQLIsRead(st, method, hasInput, raw, typed)
	case method != "":
		read = !hasInput && (method == "GET" || method == "HEAD")
	default:
		read = !hasInput && len(fields) == 0
	}
	op := "mutate"
	if read {
		op = "read"
	} else if !graphql {
		op = ghAPIWriteOperation(unwrapEmbeddedQuote(pos[0].tok), method, hasInput, fields)
	}
	st.effects = append(st.effects, Effect{Kind: EffectRemote, Resource: "github", Operation: op, Source: "implicit"})
	return st.result()
}

var (
	// ghAPIMergeEndpoint is the REST merge endpoint `PUT /repos/{o}/{r}/pulls/{n}/merge`
	// (GitHub REST docs, "Merge a pull request").
	ghAPIMergeEndpoint = regexp.MustCompile(`(?i)^/?repos/[^/]+/[^/]+/pulls/[^/]+/merge/?$`)
	// ghAPIPullsEndpoint is the REST collection `POST /repos/{o}/{r}/pulls`
	// (GitHub REST docs, "Create a pull request").
	ghAPIPullsEndpoint = regexp.MustCompile(`(?i)^/?repos/[^/]+/[^/]+/pulls/?$`)
)

// ghAPIWriteOperation names the remote operation of a REST `gh api` WRITE.
// Two known-unsafe writes get their own operation, which RemoteMutation
// Forbids: the pull-request merge endpoint (the same immediate merge `gh pr
// merge` is rejected for) and a pull-request create that does not set
// `draft=true` (the same non-draft create `gh pr create` is rejected for).
// Every other write, and a create with a request body file (its content cannot
// be inspected) or an explicit draft=true, stays "mutate" (abstain).
func ghAPIWriteOperation(endpoint, method string, hasInput bool, fields []pendingOp) string {
	if i := strings.IndexAny(endpoint, "?#"); i >= 0 {
		endpoint = endpoint[:i]
	}
	if ghAPIMergeEndpoint.MatchString(endpoint) {
		return "pr-merge"
	}
	if ghAPIPullsEndpoint.MatchString(endpoint) && !hasInput && (method == "" || method == "POST") {
		for _, f := range fields {
			if key, val, _ := strings.Cut(unwrapEmbeddedQuote(f.tok), "="); key == "draft" && val == "true" {
				return "mutate"
			}
		}
		return "pr-create"
	}
	return "mutate"
}

// ghAPIGraphQLIsRead reports whether a `gh api graphql` request provably only
// reads. Any doubt (zero or several query fields, an unreadable document, a
// body file, an unusual method) is a write, and an uninspectable `@file` query
// also fails the interpretation.
func ghAPIGraphQLIsRead(st *interpState, method string, hasInput bool, raw, typed []pendingOp) bool {
	if hasInput || (method != "" && method != "POST" && method != "GET") {
		return false
	}
	var queries []string
	for _, f := range append(append([]pendingOp(nil), raw...), typed...) {
		key, val, ok := strings.Cut(f.tok, "=")
		if !ok || key != "query" {
			continue
		}
		if f.flag == "-F" || f.flag == "--field" {
			if strings.HasPrefix(val, "@") {
				st.fail("graphql query at arg %d is read from a file or stdin", f.idx)
				return false
			}
		}
		queries = append(queries, unwrapEmbeddedQuote(val))
	}
	if len(queries) != 1 {
		return false
	}
	return classifyGraphQLDocument(queries[0]) == graphqlRead
}

// unwrapEmbeddedQuote removes ONE wrapping quote pair from a flag value the
// shell parser left quoted: cmdparse unquotes only a WHOLLY quoted word, so
// `query='{ viewer { login } }'` and `--method='GET'` reach an interpreter with
// the quote characters still around the value. Only the unambiguous shape is
// handled: the same quote character first and last, with no further quote of
// that kind, no backslash, and (inside double quotes) no `$` or backtick in the
// body. Anything else is returned unchanged, so it fails to scan or to match a
// method and stays a write.
func unwrapEmbeddedQuote(v string) string {
	if len(v) < 2 || (v[0] != '\'' && v[0] != '"') || v[len(v)-1] != v[0] {
		return v
	}
	body := v[1 : len(v)-1]
	if strings.IndexByte(body, v[0]) >= 0 || strings.IndexByte(body, '\\') >= 0 {
		return v
	}
	if v[0] == '"' && strings.ContainsAny(body, "$`") {
		return v
	}
	return body
}

// ghRunRerunInterpreter requires `gh run rerun` to name exactly one numeric run
// id: without one gh prompts interactively for a run, and a non-numeric
// operand is not a run id. The effect is the schema's implicit "run-rerun".
type ghRunRerunInterpreter struct{}

// Interpret implements Interpreter.
func (ghRunRerunInterpreter) Interpret(leaf cmdparse.ParsedCommand, schema CommandSchema, ctx Context) Interpretation {
	st := scan(leaf, schema, ctx)
	st.finish()
	if !st.scanned {
		return st.result()
	}
	pos := st.positionals()
	if len(pos) != 1 {
		st.fail("gh run rerun takes exactly one run id, got %d", len(pos))
		return st.result()
	}
	id := pos[0].tok
	if id == "" || strings.Trim(id, "0123456789") != "" || st.leaf.ArgIsLiveExpansion(pos[0].idx) {
		st.fail("run id at arg %d is not a literal number", pos[0].idx)
	}
	return st.result()
}
