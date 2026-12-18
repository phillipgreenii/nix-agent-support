package main

import (
	"context"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/matter"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

// Tests of the matters line of `status` and the matter: block of `doctor`
// (docs/behavior/pg-desk/matter.md, "`status` and `doctor`"). They drive
// rootCmd and so run serially.

// withMatterHealthSeams points the seams status and doctor read (the read
// pool and the configuration) at the fixture's store and configuration.
func (f *matterFixture) withMatterHealthSeams() {
	f.t.Helper()
	origPool, origLoad := deskStoreOpenReadPool, deskConfigLoad
	f.t.Cleanup(func() { deskStoreOpenReadPool, deskConfigLoad = origPool, origLoad })
	path := f.seed.Path()
	deskStoreOpenReadPool = func() (*store.Store, error) { return store.OpenReadPool(path, 3) }
	deskConfigLoad = func(context.Context) (*config.Config, error) { return f.cfg, nil }
}

// status runs `pg-desk status`, which must succeed, and returns its stdout.
// It runs the command directly (runStatusCmd), as the other status tests do,
// because they set the subcommand's own output stream.
func (f *matterFixture) status() string {
	f.t.Helper()
	f.withMatterHealthSeams()
	out, err := runStatusCmd(f.t)
	if err != nil {
		f.t.Fatalf("status: %v", err)
	}
	return out
}

// lineWithPrefix returns the one line of out that starts with prefix.
func lineWithPrefix(t *testing.T, out, prefix string) string {
	t.Helper()
	var found []string
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, prefix) {
			found = append(found, l)
		}
	}
	if len(found) != 1 {
		t.Fatalf("want exactly one %q line, got %q in:\n%s", prefix, found, out)
	}
	return found[0]
}

// matterBlockOf returns the matter: block of doctor's output: the header and
// its indented lines, or the single no-data line.
func matterBlockOf(t *testing.T, out string) string {
	t.Helper()
	lines := strings.Split(out, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "matter: ") {
			return l
		}
		if l != "matter:" {
			continue
		}
		block := []string{l}
		for _, m := range lines[i+1:] {
			if !strings.HasPrefix(m, "  ") {
				break
			}
			block = append(block, m)
		}
		return strings.Join(block, "\n")
	}
	t.Fatalf("no matter: block in:\n%s", out)
	return ""
}

func closedFacts(title string) matter.Facts {
	f := mfacts(title)
	f.Status, f.ClosedAt, f.ClosedBy = matter.StatusClosed, "2026-12-02T10:00:00Z", "example-actor"
	return f
}

// INV-MATTER-55, JOURNEY-MATTER-MOVE-ASIDE: status prints `matters: none,
// last id 0` for a store that never held a matter; after an import and no
// export every matter is not exported; after an export a later write counts
// as changed since; and the entity total still counts the matters.
func TestStatusMatterLine(t *testing.T) {
	f := newMatterFixture(t)
	if got := lineWithPrefix(t, f.status(), "matters:"); got != "matters: none, last id 0" {
		t.Errorf("empty store: %q, want `matters: none, last id 0`", got)
	}

	matterNow = func() string { return "2026-12-16T09:00:00Z" }
	file := jsonl(header(3), mline(t, 1, 2, mfacts("One")), mline(t, 2, 1, mfacts("Two")), mline(t, 3, 4, closedFacts("Three")))
	if ans, errOut, code := f.importText(file); code != 0 {
		t.Fatalf("import: exit %d, %+v, stderr %q", code, ans, errOut)
	}
	out := f.status()
	if got, want := lineWithPrefix(t, out, "matters:"), "matters: 2 open, 1 closed, last id 3, last import 2026-12-16T09:00:00Z, last export never (3 not exported)"; got != want {
		t.Errorf("after an import:\n got %q\nwant %q", got, want)
	}
	if got := lineWithPrefix(t, out, "entities:"); got != "entities: 3" {
		t.Errorf("%q, want the matters counted in the entity total (entities: 3)", got)
	}

	matterNow = func() string { return "2026-12-16T10:00:00Z" }
	f.exportTo(filepath.Join(t.TempDir(), "m.jsonl"))
	if got, want := lineWithPrefix(t, f.status(), "matters:"), "matters: 2 open, 1 closed, last id 3, last import 2026-12-16T09:00:00Z, last export 2026-12-16T10:00:00Z (0 changed since)"; got != want {
		t.Errorf("after an export:\n got %q\nwant %q", got, want)
	}

	matterNow = func() string { return "2026-12-16T11:00:00Z" }
	f.ok("update", "2", "--title", "Two, renamed")
	if got, want := lineWithPrefix(t, f.status(), "matters:"), "matters: 2 open, 1 closed, last id 3, last import 2026-12-16T09:00:00Z, last export 2026-12-16T10:00:00Z (1 changed since)"; got != want {
		t.Errorf("after a later write:\n got %q\nwant %q", got, want)
	}

	// A write at exactly the export time counts as changed since.
	matterNow = func() string { return "2026-12-16T10:00:00Z" }
	f.ok("update", "1", "--title", "One, at the export time")
	if got := lineWithPrefix(t, f.status(), "matters:"); !strings.HasSuffix(got, "(2 changed since)") {
		t.Errorf("a write at the export time is not changed since: %q", got)
	}
}

// INV-MATTER-55: on a store with no schema yet status prints the never-held
// form and still exits 0.
func TestStatusMatterLineNoSchema(t *testing.T) {
	withRawStoreAt(t, storeAtVersion(t, "empty"))
	stdout, err := runStatusCmd(t)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if got := lineWithPrefix(t, stdout, "matters:"); got != "matters: none, last id 0" {
		t.Errorf("%q, want `matters: none, last id 0`", got)
	}
}

// runMatterDoctor runs doctor over the fixture's store with the external
// checks stubbed, and returns its stdout and error.
func (f *matterFixture) runMatterDoctor() (string, error) {
	f.t.Helper()
	f.withMatterHealthSeams()
	stubDoctorSeams(f.t, nil, nil, nil)
	return runDoctorCmd(f.t)
}

// INV-MATTER-56, INV-MATTER-12, JOURNEY-MATTER-MOVE-ASIDE: doctor's matter:
// block is `ok (<n> matters)` when every matter's rows equal its links, and
// names each matter whose rows disagree (a row missing or a row added) with
// the remedy, failing doctor like any tripped gate; its report line is the
// status line, which never fails.
func TestDoctorMatterBlock(t *testing.T) {
	f := newMatterFixture(t)
	f.seedMatter(1, mfacts("One", includesLinks("pr:acme/api#5")...))
	f.seedMatter(2, mfacts("Two", includesLinks("issue:ABC-9", "pr:acme/api#6")...))
	f.seedMatter(3, closedFacts("Three"))
	status := lineWithPrefix(t, f.status(), "matters:")

	out, err := f.runMatterDoctor()
	block := matterBlockOf(t, out)
	want := "matter:\n  [gate] link rows: ok (3 matters)\n  [report] " + status
	if block != want {
		t.Errorf("clean block:\n%s\nwant\n%s", block, want)
	}
	if err != nil {
		t.Errorf("a clean store failed doctor: %v", err)
	}

	ctx := context.Background()
	// Matter 2 loses a row; matter 3 gains one its facts do not hold.
	if err := f.seed.ReplaceDerivedXrefs(ctx, mwRepo, store.EntityTypeMatter, "2", []store.XrefLink{{
		Repo: mwRepo, FromType: store.EntityTypeMatter, FromID: "2", ToType: "issue", ToID: "ABC-9",
		Relation: string(matter.RelIncludes), Origin: "derived:matter", FirstSeen: mwAt, LastConfirmed: mwAt,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := f.seed.ReplaceDerivedXrefs(ctx, mwRepo, store.EntityTypeMatter, "3", []store.XrefLink{{
		Repo: mwRepo, FromType: store.EntityTypeMatter, FromID: "3", ToType: "pr", ToID: "acme/api#7",
		Relation: string(matter.RelIncludes), Origin: "derived:matter", FirstSeen: mwAt, LastConfirmed: mwAt,
	}}); err != nil {
		t.Fatal(err)
	}
	out, err = f.runMatterDoctor()
	block = matterBlockOf(t, out)
	want = "matter:\n" +
		"  [gate] link rows: FAIL matter:2 link rows disagree with its facts; remedy: " + matterLinkRowsRemedy + "\n" +
		"  [gate] link rows: FAIL matter:3 link rows disagree with its facts; remedy: " + matterLinkRowsRemedy + "\n" +
		"  [report] " + status
	if block != want {
		t.Errorf("tampered block:\n%s\nwant\n%s", block, want)
	}
	if err == nil || !strings.Contains(err.Error(), matterGateLinkRows) {
		t.Errorf("doctor error = %v, want the tripped gate %q listed", err, matterGateLinkRows)
	}

	// The next write to matter 2 rewrites its rows; matter 3 still fails.
	f.ok("update", "2", "--title", "Two, rewritten")
	out, err = f.runMatterDoctor()
	if block := matterBlockOf(t, out); strings.Contains(block, "matter:2 ") || !strings.Contains(block, "matter:3 ") {
		t.Errorf("after a write to matter 2:\n%s", block)
	}
	if err == nil {
		t.Error("doctor passed with matter 3's rows still tampered")
	}
}

// INV-MATTER-56: on a store with no schema yet doctor's matter: block is the
// single no-data line and is not a failure.
func TestDoctorMatterBlockNoSchema(t *testing.T) {
	withRawStoreAt(t, storeAtVersion(t, "empty"))
	stubDoctorSeams(t, nil, nil, nil)
	stdout, err := runDoctorCmd(t)
	if got := matterBlockOf(t, stdout); got != "matter: no data (the store has no schema yet)" {
		t.Errorf("block = %q", got)
	}
	if err != nil {
		t.Errorf("an empty store failed doctor: %v", err)
	}
}

// INV-MATTER-57: the matter verbs emit nothing over OpenTelemetry or
// Prometheus. Statically, no source file of the verbs, the model or the read
// imports a telemetry package or the metrics package: that scan is the real
// guard. The dynamic half (every matter verb run under a global meter
// provider records nothing on it) guards only the global-provider path:
// pg-desk reads no global meter provider today, so a verb emitting through
// the metrics package would not show there.
func TestMatterVerbsEmitNoTelemetry(t *testing.T) {
	var files []string
	for _, pattern := range []string{"matter*.go", "../../internal/matter/*.go", "../../internal/matterview/*.go"} {
		m, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range m {
			if !strings.HasSuffix(p, "_test.go") {
				files = append(files, p)
			}
		}
	}
	if len(files) < 10 {
		t.Fatalf("found only %d source files of the matter verbs: a vacuous scan (%v)", len(files), files)
	}
	forbidden := []string{
		"go.opentelemetry.io/", "github.com/prometheus/", "github.com/phillipgreenii/x/otelsetup",
		"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/metrics",
	}
	for _, p := range files {
		af, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range af.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			for _, bad := range forbidden {
				if strings.HasPrefix(path, bad) {
					t.Errorf("%s imports %s", p, path)
				}
			}
		}
	}

	reader := sdkmetric.NewManualReader()
	orig := otel.GetMeterProvider()
	t.Cleanup(func() { otel.SetMeterProvider(orig) })
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	f := newMatterFixture(t)
	f.ok("create", "--title", "One")
	f.ok("create", "--title", "Two")
	f.ok("add", "1", "pr:5")
	f.ok("relate", "1", "2")
	f.ok("update", "1", "--title", "One, renamed")
	f.ok("remove", "1", "pr:5")
	f.ok("unrelate", "1", "2")
	f.ok("close", "2")
	f.ok("reopen", "2")
	for _, args := range [][]string{{"show", "1"}, {"list"}, {"history", "1"}} {
		if _, errOut, code := f.run(append([]string{"matter"}, args...)...); code != 0 {
			t.Fatalf("matter %v: exit %d, stderr %q", args, code, errOut)
		}
	}
	data := f.exportTo(filepath.Join(t.TempDir(), "m.jsonl"))
	if _, errOut, code := f.importText(string(data)); code != 0 {
		t.Fatalf("import: exit %d, stderr %q", code, errOut)
	}
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			t.Errorf("a matter verb recorded the metric %s (scope %s)", m.Name, sm.Scope.Name)
		}
	}
}
