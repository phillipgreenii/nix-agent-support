package main

import (
	"context"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/matter"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

// The `matters:` line of `pg-desk status` and the `matter:` block of
// `pg-desk doctor` (docs/behavior/pg-desk/matter.md, "`status` and `doctor`").
// Both read the store only, through the raw or read-pool handle status and
// doctor open, and need no configuration: the id counter is store-wide, so the
// line counts every matter the store holds.
//
// Telemetry: like every CLI verb but serve, they emit nothing over
// OpenTelemetry or Prometheus; they print the report text only.

// matterGateLinkRows is the failure name doctor records when a matter's link
// rows disagree with its facts.
const matterGateLinkRows = "matter link rows"

// matterLinkRowsRemedy is the remedy of a matter whose rows disagree.
const matterLinkRowsRemedy = "the next write that changes it, or an import (pg-desk matter export --output f, then pg-desk matter import f), rewrites them"

// matterStatusLine returns the `matters:` line for a store at schema version
// version (0 when it has no schema yet, which never held a matter).
func matterStatusLine(ctx context.Context, st *store.Store, version int) (string, error) {
	if version < store.NewSchemaVersion {
		return "matters: none, last id 0", nil
	}
	ms, err := st.ListAllMatters(ctx)
	if err != nil {
		return "", err
	}
	counter, err := st.MatterCounter(ctx)
	if err != nil {
		return "", err
	}
	if len(ms) == 0 && counter == 0 {
		return "matters: none, last id 0", nil
	}
	open := 0
	for _, e := range ms {
		if !e.Inactive {
			open++
		}
	}
	lastImport, found, err := st.LastMatterChangeAt(ctx, matterKindImported)
	if err != nil {
		return "", err
	}
	if !found {
		lastImport = "never"
	}
	line := fmt.Sprintf("matters: %d open, %d closed, last id %d, last import %s, ", open, len(ms)-open, counter, lastImport)
	exportAt, found, err := st.MatterExportedAt(ctx)
	if err != nil {
		return "", err
	}
	if !found {
		return line + fmt.Sprintf("last export never (%d not exported)", len(ms)), nil
	}
	changed := 0
	for _, e := range ms {
		if atOrAfter(e.AsOf, exportAt) {
			changed++
		}
	}
	return line + fmt.Sprintf("last export %s (%d changed since)", exportAt, changed), nil
}

// atOrAfter reports whether the RFC 3339 time a is at or after b. Times that
// do not parse compare as text, which orders the UTC form every writer uses.
func atOrAfter(a, b string) bool {
	ta, errA := time.Parse(time.RFC3339Nano, a)
	tb, errB := time.Parse(time.RFC3339Nano, b)
	if errA != nil || errB != nil {
		return a >= b
	}
	return !ta.Before(tb)
}

// matterRowsDisagree reports whether the stored rows leaving matter e differ
// from the rows its facts' links derive.
func matterRowsDisagree(ctx context.Context, st *store.Store, e store.Entity) (bool, error) {
	facts, err := matter.DecodeFacts([]byte(e.Facts))
	if err != nil {
		return false, fmt.Errorf("read matter:%s: %w", e.EntityID, err)
	}
	var want []string
	for _, l := range matter.LinkRows(facts) {
		want = append(want, l.Relation+" "+l.ToType+":"+l.ToID)
	}
	rows, err := st.ListXrefLinksFrom(ctx, e.Repo, store.EntityTypeMatter, e.EntityID)
	if err != nil {
		return false, fmt.Errorf("read the link rows of matter:%s: %w", e.EntityID, err)
	}
	var got []string
	for _, l := range rows {
		if l.Origin != store.MatterXrefOrigin {
			continue // a write replaces only derived rows: another origin is not this gate's
		}
		got = append(got, l.Relation+" "+l.ToType+":"+l.ToID)
	}
	slices.Sort(want)
	slices.Sort(got)
	return !slices.Equal(want, got), nil
}

// printMatterBlock prints doctor's `matter:` block for st: the link-row gate
// (each tripped matter's name is a failure) and the status line as a report.
func printMatterBlock(ctx context.Context, w io.Writer, st *store.Store, failures *[]string) {
	version, err := st.SchemaVersion(ctx)
	if err != nil {
		fmt.Fprintf(w, "matter: FAIL (read schema version: %v)\n", err)
		appendFailure(failures, matterGateLinkRows)
		return
	}
	if version == 0 {
		fmt.Fprintln(w, "matter: no data (the store has no schema yet)")
		return
	}
	if err := st.RequireNewSchema(ctx); err != nil {
		fmt.Fprintf(w, "matter: FAIL (%v)\n", err)
		appendFailure(failures, matterGateLinkRows)
		return
	}
	ms, err := st.ListAllMatters(ctx)
	if err != nil {
		fmt.Fprintf(w, "matter: FAIL (%v)\n", err)
		appendFailure(failures, matterGateLinkRows)
		return
	}
	var gates []string
	for _, e := range ms {
		bad, err := matterRowsDisagree(ctx, st, e)
		if err != nil {
			fmt.Fprintf(w, "matter: FAIL (%v)\n", err)
			appendFailure(failures, matterGateLinkRows)
			return
		}
		if bad {
			gates = append(gates, fmt.Sprintf("  [gate] link rows: FAIL matter:%s link rows disagree with its facts; remedy: %s", e.EntityID, matterLinkRowsRemedy))
		}
	}
	report, err := matterStatusLine(ctx, st, version)
	if err != nil {
		fmt.Fprintf(w, "matter: FAIL (%v)\n", err)
		appendFailure(failures, matterGateLinkRows)
		return
	}
	fmt.Fprintln(w, "matter:")
	if len(gates) == 0 {
		fmt.Fprintf(w, "  [gate] link rows: ok (%d matters)\n", len(ms))
	}
	for _, g := range gates {
		fmt.Fprintln(w, g)
	}
	if len(gates) > 0 {
		appendFailure(failures, matterGateLinkRows)
	}
	fmt.Fprintf(w, "  [report] %s\n", report)
}

// doctorMatter opens the store raw (a store with no schema yet is reported,
// never refused or created) and prints the `matter:` block.
func doctorMatter(ctx context.Context, w io.Writer, failures *[]string) {
	st, err := deskStoreOpenReadPool()
	if err != nil {
		fmt.Fprintf(w, "matter: FAIL (open store: %v)\n", err)
		*failures = append(*failures, matterGateLinkRows)
		return
	}
	defer func() { _ = st.Close() }()
	printMatterBlock(ctx, w, st, failures)
}
