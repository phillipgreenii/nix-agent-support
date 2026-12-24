package cmddesc

import "testing"

func TestClassifyGraphQLDocument(t *testing.T) {
	cases := []struct {
		name, doc string
		want      graphqlKind
	}{
		{"shorthand query", `{ viewer { login } }`, graphqlRead},
		{"query keyword", `query Q($n: Int = 5) { a(first: $n) { b } }`, graphqlRead},
		{"default value object literal", `query Q($f: F = {a: 1}) { a }`, graphqlRead},
		{"query then fragment", `query { a } fragment F on T { b }`, graphqlRead},
		{"directive before selection", `query @skip(if: false) { a }`, graphqlRead},
		{"mutation as field name", `{ repository(owner:"o",name:"r") { mutation } }`, graphqlRead},
		{"mutation in comment", "# mutation { x }\n{ a }", graphqlRead},
		{"mutation in string", `{ search(query: "mutation { x }") { n } }`, graphqlRead},
		{"mutation in block string", "{ search(query: \"\"\"mutation { x }\"\"\") { n } }", graphqlRead},
		{"mutation as variable", `query($mutation: String) { search(query: $mutation) { n } }`, graphqlRead},
		{"query named mutation", `query mutation { a }`, graphqlRead},
		{"mutation root field in query shape", `{ createPullRequest { number } }`, graphqlWrite},
		{"merge root field in query shape", `query { mergePullRequest(input: {}) { x } }`, graphqlWrite},
		{"root field name only in a string", `{ search(query: "createPullRequest") { n } }`, graphqlRead},
		{"mutation keyword", `mutation { a }`, graphqlWrite},
		{"named mutation", `mutation M($i: I!) { a(input: $i) { b } }`, graphqlWrite},
		{"mutation after query", `query { a } mutation { b }`, graphqlWrite},
		{"subscription", `subscription { a }`, graphqlWrite},
		{"empty", ``, graphqlOpaque},
		{"only fragments", `fragment F on T { a }`, graphqlOpaque},
		{"type system", `type T { a: Int }`, graphqlOpaque},
		{"unbalanced", `{ a { b }`, graphqlOpaque},
		{"wrong closer", `{ a ) }`, graphqlOpaque},
		{"unterminated string", `{ a(x: "y) }`, graphqlOpaque},
		{"stray at", `@file`, graphqlOpaque},
		{"header never opens", `query Q`, graphqlOpaque},
	}
	for _, c := range cases {
		if got := classifyGraphQLDocument(c.doc); got != c.want {
			t.Errorf("%s: classify(%q) = %d, want %d", c.name, c.doc, got, c.want)
		}
	}
}

func TestUnwrapEmbeddedQuote(t *testing.T) {
	cases := map[string]string{
		`'GET'`:       "GET",
		`"GET"`:       "GET",
		`GET`:         "GET",
		`'a'b'`:       `'a'b'`,
		`'a"`:         `'a"`,
		`"a\"b"`:      `"a\"b"`,
		`"$X"`:        `"$X"`,
		"\"`x`\"":     "\"`x`\"",
		`'$X'`:        "$X",
		`'`:           `'`,
		`''`:          "",
		`'{ a "b" }'`: `{ a "b" }`,
	}
	for in, want := range cases {
		if got := unwrapEmbeddedQuote(in); got != want {
			t.Errorf("unwrapEmbeddedQuote(%q) = %q, want %q", in, got, want)
		}
	}
}
