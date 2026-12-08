package cmddesc

import "testing"

// TestPgDiskReclaimerInterpretation pins the read-only schema: dry-run reclaim
// with explicit item ids, list and --help are sufficient; --apply in any
// position, a bare reclaim, go-cache helpers and auto stay insufficient.
func TestPgDiskReclaimerInterpretation(t *testing.T) {
	reg := DefaultRegistry()
	run := func(cmd string) Interpretation {
		l := leaf(t, cmd)
		schema, ok := reg.Lookup(l.Executable)
		if !ok {
			t.Fatalf("%q: executable %q not registered", cmd, l.Executable)
		}
		in, ok := LookupInterpreter(schema.Interpreter)
		if !ok {
			t.Fatalf("%q: no interpreter", cmd)
		}
		return in.Interpret(l, schema, Context{})
	}
	for _, cmd := range []string{
		"pg-disk-reclaimer reclaim --aggressiveness 1 claude-code-tmp",
		"pg-disk-reclaimer reclaim claude-code-tmp --aggressiveness 1 --verbose",
		"pg-disk-reclaimer list",
		"pg-disk-reclaimer list --aggressiveness 2 -v",
		"pg-disk-reclaimer --help",
		"pg-disk-reclaimer reclaim --help",
		"pg-disk-reclaimer list --help",
	} {
		if in := run(cmd); !in.Sufficient {
			t.Errorf("%q: want sufficient, got insufficient: %s", cmd, in.Insufficiency)
		}
	}
	for _, cmd := range []string{
		"pg-disk-reclaimer reclaim --apply --aggressiveness 1 claude-code-tmp",
		"pg-disk-reclaimer reclaim --aggressiveness 1 --apply claude-code-tmp",
		"pg-disk-reclaimer reclaim --aggressiveness 1 claude-code-tmp --apply",
		"pg-disk-reclaimer reclaim --aggressiveness 1 claude-code-tmp --apply --yes",
		"pg-disk-reclaimer reclaim --aggressiveness 1",
		"pg-disk-reclaimer reclaim --aggressiveness 1 -- --apply",
		"pg-disk-reclaimer go-cache-trim --cache /tmp/c --older-than-days 3",
		"pg-disk-reclaimer go-cache-wipe --cache /tmp/c",
		"pg-disk-reclaimer auto",
		"pg-disk-reclaimer auto --apply",
		"pg-disk-reclaimer",
	} {
		if in := run(cmd); in.Sufficient {
			t.Errorf("%q: want insufficient (abstain), got sufficient", cmd)
		}
	}
}
