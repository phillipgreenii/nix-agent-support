package changes

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/pipeline"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

var observeNow = time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

// seedObserve fills a new-schema store with a small, fully known change flow:
// three pr change_log records (seq 1-3), two active prs (one fresh, one due),
// two consumers at different cursors, and a hydration history for "pr".
func seedObserve(t *testing.T) *store.Store {
	t.Helper()
	st := store.OpenNewSchemaForTest(t)
	write := func(id string, expected int64, hydratedAt string, kinds []string, origin string) {
		t.Helper()
		e := store.Entity{Repo: "o/r", EntityType: "pr", EntityID: id, Facts: `{}`, AsOf: "x"}
		if _, err := st.WriteEntityStateWithLog(context.Background(), e, expected, hydratedAt, true, kinds, origin, "2026-10-01T10:00:00Z"); err != nil {
			t.Fatal(err)
		}
	}
	write("o/r#1", 0, "2026-10-01T11:00:00Z", []string{"created"}, "poll")
	write("o/r#2", 0, "2026-09-30T00:00:00Z", []string{"created", "labels"}, "poll")
	write("o/r#1", 1, "2026-10-01T11:00:00Z", []string{"reconcile"}, "sweep")

	for name, cursor := range map[string]int64{"alpha": 1, "beta": 3} {
		if err := st.RegisterConsumer(context.Background(), name, "pr", observeNow); err != nil {
			t.Fatal(err)
		}
		if err := st.AdvanceCursor(context.Background(), name, "pr", cursor); err != nil {
			t.Fatal(err)
		}
	}

	RecordHydration(context.Background(), st, "pr", "o/r#1", pipeline.EntityChangeResult{Retries: 2}, nil)
	RecordHydration(context.Background(), st, "pr", "o/r#2", pipeline.EntityChangeResult{Degraded: "ci"}, nil)
	RecordHydration(context.Background(), st, "pr", "o/r#2", pipeline.EntityChangeResult{}, errors.New("boom"))
	return st
}

func TestObserveReportsEveryChangeFlowFamily(t *testing.T) {
	st := seedObserve(t)
	flow, err := Observe(context.Background(), st, observeNow, 6*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if !flow.Migrated {
		t.Fatal("Migrated = false on a new-schema store")
	}

	var pr *TypeFlow
	for i := range flow.Types {
		if flow.Types[i].Type == "pr" {
			pr = &flow.Types[i]
		}
	}
	if pr == nil {
		t.Fatalf("no pr type in %+v", flow.Types)
	}
	wantRecords := []RecordCount{
		{Kind: "created", Origin: "poll", Count: 2},
		{Kind: "labels", Origin: "poll", Count: 1},
		{Kind: "reconcile", Origin: "sweep", Count: 1},
	}
	if !reflect.DeepEqual(pr.Records, wantRecords) {
		t.Errorf("Records = %+v, want %+v", pr.Records, wantRecords)
	}
	// One of the two active PRs is older than the max age, and still not due: a PR
	// has no due backlog (DueBacklog).
	if pr.MaxSeq != 3 || pr.Active != 2 || pr.Due != 0 {
		t.Errorf("MaxSeq/Active/Due = %d/%d/%d, want 3/2/0", pr.MaxSeq, pr.Active, pr.Due)
	}
	if pr.Stats.Hydrations != 3 || pr.Stats.Failures != 2 || pr.Stats.OCCRetries != 2 {
		t.Errorf("Stats = %+v, want 3 hydrations, 2 failures, 2 retries", pr.Stats)
	}
	if len(pr.Repeated) != 1 || pr.Repeated["o/r#2"].Count != 2 {
		t.Errorf("Repeated = %+v, want o/r#2 x2", pr.Repeated)
	}

	lag := map[string]int64{}
	for _, c := range flow.Consumers {
		lag[c.Name] = c.Lag
		if c.SeenAt == "" {
			t.Errorf("consumer %s has no seen_at", c.Name)
		}
	}
	if !reflect.DeepEqual(lag, map[string]int64{"alpha": 2, "beta": 0}) {
		t.Errorf("lag = %+v, want alpha 2 (3-1), beta 0 (3-3)", lag)
	}

	// The change-flow types are reported, empty when nothing is stored, plus
	// the stored pr type: pr is no longer a flow type (the daemon is the PR
	// feed), but its rows are still in the store and are reported as found.
	if len(flow.Types) != len(FlowEntityTypes)+1 {
		t.Errorf("types = %d, want %d (the flow types and the stored pr)", len(flow.Types), len(FlowEntityTypes)+1)
	}
	for _, ft := range FlowEntityTypes {
		if ft == "pr" {
			t.Errorf("FlowEntityTypes = %v, want no pr", FlowEntityTypes)
		}
	}
}

func TestObserveDegradesOnAnOldSchemaStore(t *testing.T) {
	st := store.OpenRetiredSchemaForTest(t) // schema 1: no change_log or consumer table
	flow, err := Observe(context.Background(), st, observeNow, 6*time.Hour)
	if err != nil {
		t.Fatalf("Observe on an old-schema store must degrade, not fail: %v", err)
	}
	if flow.Migrated || len(flow.Types) != 0 || len(flow.Consumers) != 0 {
		t.Errorf("flow = %+v, want zero", flow)
	}
}

func TestSweepInputsForTier(t *testing.T) {
	cfg := &config.Config{}
	tf := TypeFlow{Type: "pr", Active: 88}
	remote := SweepInputsForTier(cfg, tf, TierRemote)
	if want := SweepInputsFor(cfg, tf); remote != want {
		t.Errorf("remote = %+v, want SweepInputsFor %+v", remote, want)
	}
	if remote.MaxAge != 6*time.Hour || remote.MaxPerPoll != 20 || remote.ActiveCount != 88 {
		t.Errorf("remote defaults = %+v", remote)
	}
	local := SweepInputsForTier(cfg, tf, TierLocal)
	if local.MaxAge != 30*time.Minute || local.MaxPerPoll != 20 || local.ActiveCount != 88 {
		t.Errorf("local defaults = %+v, want 30m age, the shared cap 20, 88 active", local)
	}

	cfg.Sweep.ReconcileAge = "10m"
	cap := 7
	cfg.Sweep.MaxPerPoll = &cap
	cfg.Sweep.MaxAge = "2h"
	if got := SweepInputsForTier(cfg, tf, TierLocal); got.MaxAge != 10*time.Minute || got.MaxPerPoll != 7 {
		t.Errorf("lowered local = %+v", got)
	}
	if got := SweepInputsForTier(cfg, tf, "remote"); got.MaxAge != 2*time.Hour || got.MaxPerPoll != 7 {
		t.Errorf("remote with overrides = %+v", got)
	}
}

// TestSweepKeysAreStillReadForTheNonPRTypes is the packet P9a-2 decision test
// for the sweep.* keys: after the PR reconcile and the PR due backlog went,
// sweep.max_age, sweep.max_per_poll and sweep.reconcile_age are each still read
// by the change flow for a non-PR type (a thread), so none of them is removed.
// Setting a key changes the thread's sweep inputs; a key nothing read would not.
func TestSweepKeysAreStillReadForTheNonPRTypes(t *testing.T) {
	tf := TypeFlow{Type: "thread", Active: 5}
	base := &config.Config{}
	cap := 3
	cases := []struct {
		key  string
		set  func(c *config.Config)
		tier string
	}{
		{"sweep.max_age", func(c *config.Config) { c.Sweep.MaxAge = "90m" }, TierRemote},
		{"sweep.max_per_poll", func(c *config.Config) { c.Sweep.MaxPerPoll = &cap }, TierRemote},
		{"sweep.reconcile_age", func(c *config.Config) { c.Sweep.ReconcileAge = "7m" }, TierLocal},
	}
	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			cfg := &config.Config{}
			tc.set(cfg)
			if got, def := SweepInputsForTier(cfg, tf, tc.tier), SweepInputsForTier(base, tf, tc.tier); got == def {
				t.Fatalf("setting %s left the %q thread sweep inputs at the default %+v: nothing reads the key", tc.key, tc.tier, def)
			}
		})
	}
}

func TestObserveSeparatesFlaggedIngestFailuresFromTheRetryableBacklog(t *testing.T) {
	st := store.OpenNewSchemaForTest(t)
	for _, f := range []store.IngestFailure{
		{Instance: "b", EntityID: "i-1", Seq: 1, FirstFailedAt: "2026-10-01T10:00:00Z", FailureClass: "not_found", FlaggedAt: "2026-10-01T10:00:00Z"},
		{Instance: "b", EntityID: "i-2", Seq: 2, FirstFailedAt: "2026-10-01T10:00:00Z", FailureClass: "unavailable"},
	} {
		if err := st.RecordIngestFailure(context.Background(), f); err != nil {
			t.Fatal(err)
		}
	}
	flow, err := Observe(context.Background(), st, observeNow, 6*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if flow.IngestFailed != 2 || len(flow.IngestFlagged) != 1 || flow.IngestFlagged[0].EntityID != "i-1" {
		t.Fatalf("flow ingest = %d, %+v", flow.IngestFailed, flow.IngestFlagged)
	}
	for _, tf := range flow.Types {
		if tf.Type == EntityTypeIssue && tf.Due != 1 {
			t.Errorf("issue due backlog = %d, want 1 (the flagged entry owes no work)", tf.Due)
		}
	}
}

// A degraded run of an entity that was never stored (or whose row is gone) and
// has no pending ingest can never be cleared by a successful hydration, so it
// must not count as repeatedly degraded.
func TestObserveDropsRepeatedDegradedOfEntityNeverHydratedAgain(t *testing.T) {
	st := seedObserve(t)
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		RecordHydration(ctx, st, "pr", "o/r#999", pipeline.EntityChangeResult{Degraded: "issue show"}, nil)
	}
	flow, err := Observe(ctx, st, observeNow, 6*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, tf := range flow.Types {
		if tf.Type != "pr" {
			continue
		}
		if _, ok := tf.Repeated["o/r#999"]; ok {
			t.Errorf("Repeated = %+v, want the unstored entity o/r#999 dropped", tf.Repeated)
		}
		if tf.Repeated["o/r#2"].Count != 2 {
			t.Errorf("Repeated = %+v, want stored o/r#2 kept", tf.Repeated)
		}
	}
}

// A stored PR with no open anchor is never re-read by the age sweep, so once
// its degraded run is older than the sweep bound nothing can clear it: it
// leaves the reported view. A fresh run of such a PR stays reported.
func TestObserveDropsAgedRepeatedDegradedOfStoredPRWithoutAnchor(t *testing.T) {
	st := seedObserve(t)
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		RecordHydration(ctx, st, "pr", "o/r#1", pipeline.EntityChangeResult{Degraded: "issue show"}, nil)
	}
	for _, tc := range []struct {
		name   string
		now    time.Time
		maxAge time.Duration
		want   bool
	}{
		{"run within the sweep bound stays", time.Now(), 6 * time.Hour, true},
		{"run older than the sweep bound is dropped", time.Now().Add(7 * time.Hour), 6 * time.Hour, false},
	} {
		flow, err := Observe(ctx, st, tc.now, tc.maxAge)
		if err != nil {
			t.Fatal(err)
		}
		for _, tf := range flow.Types {
			if tf.Type != "pr" {
				continue
			}
			if _, ok := tf.Repeated["o/r#1"]; ok != tc.want {
				t.Errorf("%s: Repeated = %+v, want kept=%v", tc.name, tf.Repeated, tc.want)
			}
		}
	}
}
