package cmddesc

import "testing"

func hasMutate(in Interpretation) bool {
	for _, e := range in.Effects {
		if e.Kind == EffectRemote && e.Operation == "mutate" {
			return true
		}
	}
	return false
}

func interpretRecorder(t *testing.T, cmd string) Interpretation {
	t.Helper()
	l := leaf(t, cmd)
	schema, ok := DefaultRegistry().Lookup(l.Executable)
	if !ok {
		t.Fatalf("%q: not registered", cmd)
	}
	in, ok := LookupInterpreter(schema.Interpreter)
	if !ok {
		t.Fatalf("%q: no interpreter", cmd)
	}
	return in.Interpret(l, schema, Context{})
}

// TestRecorderSubcommandsFromHelp pins the pg-claude-code-recorder verbs recorded from the
// installed tool's --help: coverage, query, search and doctor read; remove and sweep mutate.
func TestRecorderSubcommandsFromHelp(t *testing.T) {
	reads := []string{
		"pg-claude-code-recorder coverage",
		"pg-claude-code-recorder coverage --view files --json --wait-caught-up --allow-partial",
		"pg-claude-code-recorder query --limit 5 --jsonl",
		"pg-claude-code-recorder query --request /tmp/req.json --json",
		"pg-claude-code-recorder search --limit 5",
		"pg-claude-code-recorder doctor",
		"pg-claude-code-recorder doctor --json",
	}
	for _, c := range reads {
		in := interpretRecorder(t, c)
		if !in.Sufficient {
			t.Errorf("%q: want sufficient: %s", c, in.Insufficiency)
		}
		if hasMutate(in) {
			t.Errorf("%q: read verb carries a mutate effect", c)
		}
	}
	muts := []string{
		"pg-claude-code-recorder remove",
		"pg-claude-code-recorder remove sess-1 --dry-run --json",
		"pg-claude-code-recorder remove --all-eligible --yes",
		"pg-claude-code-recorder sweep --force",
		"pg-claude-code-recorder sweep --force --wait --json",
	}
	for _, c := range muts {
		in := interpretRecorder(t, c)
		if !in.Sufficient || !hasMutate(in) {
			t.Errorf("%q: want sufficient with a mutate effect (sufficient=%v)", c, in.Sufficient)
		}
	}
	for _, c := range []string{
		"pg-claude-code-recorder coverage --view",
		"pg-claude-code-recorder doctor --frobnicate",
		"pg-claude-code-recorder query --socket /tmp/x.sock",
		"pg-claude-code-recorder sweep --bogus",
	} {
		if interpretRecorder(t, c).Sufficient {
			t.Errorf("%q: want insufficient", c)
		}
	}
}
