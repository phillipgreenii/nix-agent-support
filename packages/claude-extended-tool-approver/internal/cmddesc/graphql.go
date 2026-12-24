package cmddesc

import "strings"

// graphqlKind is how much a GraphQL executable document could be shown to be.
// The zero value is graphqlOpaque on purpose: a document nobody classified can
// never read as a read.
type graphqlKind int

const (
	// graphqlOpaque: the text did not scan as an executable document (an
	// unterminated string, unbalanced delimiters, a top-level word that is not
	// an operation keyword, no operation at all).
	graphqlOpaque graphqlKind = iota
	// graphqlRead: the document scanned and EVERY operation definition is a
	// query, written with the `query` keyword or as the `{ ... }` shorthand.
	graphqlRead
	// graphqlWrite: the document scanned and at least one operation definition
	// is a `mutation` or a `subscription` (a subscription reads, but gh api
	// cannot serve one over a single POST, so it is grouped with the writes).
	graphqlWrite
)

// classifyGraphQLDocument scans src, the document text as it appeared in argv
// (already unquoted by the shell parser), at DEFINITION level, never as a
// substring test: GraphQL's operation keyword is optional (`{ viewer { login } }`
// is a query) and the word `mutation` is an ordinary Name inside a selection
// set, a variable name, an operation name, a comment or a string literal, none
// of which is a write. Ported from the legacy gh rule's classifier
// (internal/rules/gh/graphql.go), which measured gh 2.97.0 sending
// `{ repository(owner:"o",name:"r") { mutation } }` as a plain query body.
// `operationName` is deliberately not modeled: any document that CONTAINS a
// mutation is a write, the safe direction.
//
// A document that names one of graphqlMutationRootFields as a Name token (not
// inside a string or comment) is a write even in query shape, as in the legacy
// rule: those fields exist only on GitHub's Mutation type, so such a "query" is
// either rejected by the server or an attempt to smuggle a mutation.
func classifyGraphQLDocument(src string) graphqlKind {
	s := &graphqlScanner{src: src, names: map[string]bool{}}
	kinds, ok := s.scanDefinitions()
	if !ok || len(kinds) == 0 {
		return graphqlOpaque
	}
	for f := range graphqlMutationRootFields {
		if s.names[f] {
			return graphqlWrite
		}
	}
	for _, k := range kinds {
		if k == graphqlWrite {
			return graphqlWrite
		}
	}
	return graphqlRead
}

// graphqlMutationRootFields are GitHub Mutation-type fields whose mere presence
// as a Name token marks a document a write: the pull-request create, merge and
// ready-for-review mutations the gh porcelain verbs gate separately.
var graphqlMutationRootFields = map[string]bool{
	"createPullRequest": true, "mergePullRequest": true, "markPullRequestReadyForReview": true,
}

type graphqlScanner struct {
	src   string
	i     int
	names map[string]bool
}

// scanDefinitions returns one kind per OPERATION definition, in order; ok is
// false as soon as anything does not scan.
func (s *graphqlScanner) scanDefinitions() (kinds []graphqlKind, ok bool) {
	for {
		s.skipTrivia()
		if s.i >= len(s.src) {
			return kinds, true
		}
		c := s.src[s.i]
		if c == '{' {
			if !s.skipBalanced() {
				return nil, false
			}
			kinds = append(kinds, graphqlRead)
			continue
		}
		if !isGraphQLNameStart(c) {
			return nil, false
		}
		var kind graphqlKind
		isOperation := true
		switch s.readName() {
		case "query":
			kind = graphqlRead
		case "mutation", "subscription":
			kind = graphqlWrite
		case "fragment":
			isOperation = false
		default:
			return nil, false
		}
		if !s.skipDefinitionHeader() || !s.skipBalanced() {
			return nil, false
		}
		if isOperation {
			kinds = append(kinds, kind)
		}
	}
}

// skipDefinitionHeader advances from just after a definition keyword to the
// `{` that opens its selection set, leaving the scanner ON that brace.
// Variable definitions and directive arguments are consumed as balanced groups
// so a default value's object literal is never mistaken for the selection set.
func (s *graphqlScanner) skipDefinitionHeader() bool {
	for {
		s.skipTrivia()
		if s.i >= len(s.src) {
			return false
		}
		c := s.src[s.i]
		switch {
		case c == '{':
			return true
		case c == '(' || c == '[':
			if !s.skipBalanced() {
				return false
			}
		case c == '"':
			if !s.skipString() {
				return false
			}
		case c == '}' || c == ')' || c == ']':
			return false
		case isGraphQLNameStart(c):
			s.names[s.readName()] = true
		default:
			s.i++
		}
	}
}

// skipBalanced consumes the delimiter group starting at the scanner (which
// MUST be on `{`, `(` or `[`) through its matching closer. One stack covers all
// three delimiters because an argument list may hold an input-object literal.
func (s *graphqlScanner) skipBalanced() bool {
	var stack []byte
	for s.i < len(s.src) {
		c := s.src[s.i]
		switch {
		case c == '#':
			s.skipComment()
		case c == '"':
			if !s.skipString() {
				return false
			}
		case c == '{' || c == '(' || c == '[':
			stack = append(stack, c)
			s.i++
		case c == '}' || c == ')' || c == ']':
			if len(stack) == 0 || graphqlCloser(stack[len(stack)-1]) != c {
				return false
			}
			stack = stack[:len(stack)-1]
			s.i++
			if len(stack) == 0 {
				return true
			}
		case isGraphQLNameStart(c):
			s.names[s.readName()] = true
		default:
			s.i++
		}
	}
	return false
}

// skipString consumes a block (`"""..."""`) or ordinary (`"..."`) string
// literal; false on an unterminated one. An ordinary string may not span lines.
func (s *graphqlScanner) skipString() bool {
	const block = `"""`
	if strings.HasPrefix(s.src[s.i:], block) {
		end := strings.Index(s.src[s.i+len(block):], block)
		if end < 0 {
			return false
		}
		s.i += len(block) + end + len(block)
		return true
	}
	s.i++
	for s.i < len(s.src) {
		switch s.src[s.i] {
		case '\\':
			s.i += 2
		case '"':
			s.i++
			return true
		case '\n':
			return false
		default:
			s.i++
		}
	}
	return false
}

func (s *graphqlScanner) skipComment() {
	for s.i < len(s.src) && s.src[s.i] != '\n' {
		s.i++
	}
}

func (s *graphqlScanner) skipTrivia() {
	const bom = "\xef\xbb\xbf"
	for s.i < len(s.src) {
		switch c := s.src[s.i]; {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == ',':
			s.i++
		case c == '#':
			s.skipComment()
		case strings.HasPrefix(s.src[s.i:], bom):
			s.i += len(bom)
		default:
			return
		}
	}
}

func (s *graphqlScanner) readName() string {
	start := s.i
	for s.i < len(s.src) && isGraphQLNameContinue(s.src[s.i]) {
		s.i++
	}
	return s.src[start:s.i]
}

func isGraphQLNameStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isGraphQLNameContinue(c byte) bool {
	return isGraphQLNameStart(c) || (c >= '0' && c <= '9')
}

func graphqlCloser(open byte) byte {
	switch open {
	case '{':
		return '}'
	case '(':
		return ')'
	case '[':
		return ']'
	}
	return 0
}
