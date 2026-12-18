package cmddesc

import (
	"reflect"
	"testing"
)

func pgDeskMatterSchema(t *testing.T) CommandSchema {
	t.Helper()
	s, ok := DefaultRegistry().Lookup("pg-desk")
	if !ok {
		t.Fatal("pg-desk not registered")
	}
	return s
}

// TestPgDeskMatterReadVerbsHaveNoPathEffect: show, list and history only read
// the pg-desk store, so they carry no path effect and stdout is content.
func TestPgDeskMatterReadVerbsHaveNoPathEffect(t *testing.T) {
	s := pgDeskMatterSchema(t)
	for _, cmd := range []string{
		"pg-desk matter show 1",
		"pg-desk matter show MATTER:1 --depth 0 --json",
		"pg-desk matter list --status all --member pr:acme/api#123 --json",
		"pg-desk matter history 1 --limit 5",
	} {
		got := GenericInterpreter{}.Interpret(leaf(t, cmd), s, Context{})
		if !got.Sufficient {
			t.Errorf("%q: not sufficient: %+v", cmd, got)
		}
		for _, e := range got.Effects {
			if e.Kind == EffectPath {
				t.Errorf("%q: unexpected path effect %+v", cmd, e)
			}
		}
	}
}

// TestPgDeskMatterExportOutputIsPathTruncate: export --output FILE truncates
// FILE; bare export writes only to standard output.
func TestPgDeskMatterExportOutputIsPathTruncate(t *testing.T) {
	s := pgDeskMatterSchema(t)
	got := GenericInterpreter{}.Interpret(leaf(t, "pg-desk matter export --output /tmp/x"), s, Context{})
	want := []Effect{
		{Kind: EffectPath, Path: "/tmp/x", Access: AccessTruncate, Source: "arg 1"},
		{Kind: EffectStdio, Stream: StreamStdout, Metadata: false},
	}
	if !got.Sufficient || len(got.Effects) < 1 || !reflect.DeepEqual(got.Effects[0], want[0]) {
		t.Errorf("export --output: got %+v, want first effect %+v", got, want[0])
	}
	bare := GenericInterpreter{}.Interpret(leaf(t, "pg-desk matter export"), s, Context{})
	for _, e := range bare.Effects {
		if e.Kind == EffectPath {
			t.Errorf("bare export: unexpected path effect %+v", e)
		}
	}
}

// TestPgDeskMatterImportReadsItsFile: import FILE reads FILE.
func TestPgDeskMatterImportReadsItsFile(t *testing.T) {
	s := pgDeskMatterSchema(t)
	got := GenericInterpreter{}.Interpret(leaf(t, "pg-desk matter import f --dry-run"), s, Context{})
	if !got.Sufficient {
		t.Fatalf("not sufficient: %+v", got)
	}
	found := false
	for _, e := range got.Effects {
		if e.Kind == EffectPath {
			found = true
			if e.Path != "f" || e.Access != AccessRead {
				t.Errorf("import effect = %+v, want read of f", e)
			}
		}
	}
	if !found {
		t.Errorf("import: no path effect in %+v", got.Effects)
	}
}

// TestPgDeskMatterWriteVerbsAreModeled: every writing verb parses with its
// flags (own-store writes, no path effect) and an unknown flag is insufficient.
func TestPgDeskMatterWriteVerbsAreModeled(t *testing.T) {
	s := pgDeskMatterSchema(t)
	for _, cmd := range []string{
		"pg-desk matter create --title T --description D --add-tag x --parent 2 --add pr:123 --add-ref https://example.com/a?b=c= --actor example-actor",
		"pg-desk matter update 1 --title T --remove-tag x --no-parent --remove-ref https://example.com",
		"pg-desk matter add 1 pr:123 issue:ABC-9",
		"pg-desk matter remove 1 pr:123",
		"pg-desk matter relate 1 2",
		"pg-desk matter unrelate 1 2",
		"pg-desk matter close 1 --reason done --actor example-actor",
		"pg-desk matter reopen 1",
		"pg-desk matter add 17 pr:123 --note x --actor s1",
		"pg-desk matter add 17 pr:123 --clear-note",
		"pg-desk matter relate 17 21 --note x --actor s1",
		"pg-desk matter update 17 --add-ref https://example.com/d --clear-note",
		"pg-desk matter update 17 --parent 4 --note x --actor s1",
	} {
		got := GenericInterpreter{}.Interpret(leaf(t, cmd), s, Context{})
		if !got.Sufficient {
			t.Errorf("%q: not sufficient: %+v", cmd, got)
		}
	}
	bad := GenericInterpreter{}.Interpret(leaf(t, "pg-desk matter add 1 pr:123 --bogus"), s, Context{})
	if bad.Sufficient {
		t.Errorf("unknown flag: sufficient, want insufficient")
	}
}

// TestPgDeskMatterNoteFlagsHaveNoPathEffect: the note flags on add, relate and
// update write only the pg-desk store, so the calls are modeled writes with no
// path effect; the flags stay off the verbs that do not carry them.
func TestPgDeskMatterNoteFlagsHaveNoPathEffect(t *testing.T) {
	s := pgDeskMatterSchema(t)
	for _, cmd := range []string{
		"pg-desk matter add 17 pr:123 --note x --actor s1",
		"pg-desk matter update 17 --add-ref https://example.com/d --clear-note",
		"pg-desk matter relate 17 21 --note x",
	} {
		got := GenericInterpreter{}.Interpret(leaf(t, cmd), s, Context{})
		if !got.Sufficient {
			t.Errorf("%q: not sufficient: %+v", cmd, got)
		}
		for _, e := range got.Effects {
			if e.Kind == EffectPath {
				t.Errorf("%q: unexpected path effect %+v", cmd, e)
			}
		}
	}
	for _, cmd := range []string{
		"pg-desk matter remove 17 pr:123 --note x",
		"pg-desk matter unrelate 17 21 --clear-note",
		"pg-desk matter reopen 17 --actor s1",
	} {
		got := GenericInterpreter{}.Interpret(leaf(t, cmd), s, Context{})
		if got.Sufficient {
			t.Errorf("%q: sufficient, want insufficient (flag not on this verb)", cmd)
		}
	}
}
