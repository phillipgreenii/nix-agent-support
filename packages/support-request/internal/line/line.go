// Package line builds the first line of a support-request subcommand's output
// (space-separated key=value pairs, outcome first) and the JSON object that
// follows it under --json.
package line

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
)

// Pair is one key and its string value.
type Pair = [2]string

// intKeys are the keys whose value is a decimal integer; under --json they are
// numbers.
var intKeys = map[string]bool{"count": true, "blockers": true, "priority": true}

// csvKeys are the keys whose value is a comma-joined id list; under --json they
// are arrays of strings.
var csvKeys = map[string]bool{
	"withdrawn": true, "unlinked": true, "kept": true, "stranded": true, "ids": true,
}

// KV joins the pairs as key=value, separated by single spaces. A value that
// holds a space, a quote, a backslash or a control character is written as a
// Go-quoted string, so a line stays one line and splits on spaces.
func KV(pairs ...Pair) string {
	parts := make([]string, 0, len(pairs))
	for _, p := range pairs {
		parts = append(parts, p[0]+"="+quoteIfNeeded(p[1]))
	}
	return strings.Join(parts, " ")
}

func quoteIfNeeded(v string) string {
	for _, r := range v {
		if r <= ' ' || r == '"' || r == '\\' || r == 0x7f {
			return strconv.Quote(v)
		}
	}
	return v
}

// Csv joins ids with commas and no spaces; an empty list is the empty string.
func Csv(ids []string) string { return strings.Join(ids, ",") }

// Itoa renders a decimal integer value.
func Itoa(n int) string { return strconv.Itoa(n) }

// Object renders the pairs as one JSON object, keys in the order given. An
// integer key is a number and a csv key an array of strings; every other value
// is a string. A listing passes its items under "items", each an object built
// the same way from the keys of the listing's line form.
func Object(pairs []Pair, items [][]Pair) ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	first := true
	add := func(key string, val []byte) {
		if !first {
			b.WriteByte(',')
		}
		first = false
		k, _ := json.Marshal(key)
		b.Write(k)
		b.WriteByte(':')
		b.Write(val)
	}
	for _, p := range pairs {
		v, err := value(p)
		if err != nil {
			return nil, err
		}
		add(p[0], v)
	}
	if items != nil {
		var ib bytes.Buffer
		ib.WriteByte('[')
		for i, it := range items {
			if i > 0 {
				ib.WriteByte(',')
			}
			o, err := Object(it, nil)
			if err != nil {
				return nil, err
			}
			ib.Write(o)
		}
		ib.WriteByte(']')
		add("items", ib.Bytes())
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

func value(p Pair) ([]byte, error) {
	switch {
	case intKeys[p[0]]:
		n, err := strconv.Atoi(p[1])
		if err != nil {
			return json.Marshal(p[1])
		}
		return json.Marshal(n)
	case csvKeys[p[0]]:
		ids := []string{}
		if p[1] != "" {
			ids = strings.Split(p[1], ",")
		}
		return json.Marshal(ids)
	}
	return json.Marshal(p[1])
}
