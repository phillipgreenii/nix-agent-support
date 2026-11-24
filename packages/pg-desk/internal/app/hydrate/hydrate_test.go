package hydrate

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/client"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/changes"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/gather"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/pipeline"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

func TestRefreshWithoutConfigFails(t *testing.T) {
	s := New(Deps{})
	if _, err := s.Refresh(context.Background(), "pr", "x", false); err == nil {
		t.Fatal("Refresh with no config: want error")
	}
}

func TestNewDefaults(t *testing.T) {
	s := New(Deps{})
	if s.d.Clock == nil {
		t.Fatalf("New must default Clock: %+v", s.d)
	}
}

type call struct {
	entityType, entityID string
	change               gather.ChangeKind
	opts                 pipeline.EntityChangeOptions
}

type fakeHydrator struct {
	onRun func()
	calls []call
	res   pipeline.EntityChangeResult
	err   error
}

func (f *fakeHydrator) RunEntityChange(_ context.Context, et, id string, ch gather.ChangeKind, o pipeline.EntityChangeOptions) (pipeline.EntityChangeResult, error) {
	f.calls = append(f.calls, call{et, id, ch, o})
	if f.onRun != nil {
		f.onRun()
	}
	return f.res, f.err
}

// fakeConnector is the connector port: it answers the owning-backend probe
// (an `issue show --backend <inst>` read) from holder and err.
type fakeConnector struct {
	h      *fakeHydrator
	holder string // the owning instance that holds the issue ("" = none)
	err    error
	probes int
}

func (f *fakeConnector) factory([]string) gather.Client { return f }

func (f *fakeConnector) Targeted(context.Context, ...string) (json.RawMessage, error) {
	return nil, errors.New("unexpected targeted call")
}

func (f *fakeConnector) FanOutStdout(_ context.Context, args ...string) (json.RawMessage, error) {
	f.probes++
	if f.err != nil {
		return nil, f.err
	}
	if args[len(args)-1] == f.holder {
		return json.RawMessage(`{}`), nil
	}
	return nil, &client.Error{Args: args, ExitCode: client.ExitNotFound}
}

func testCfg() *config.Config {
	cfg := &config.Config{
		Repos:               []config.RepoConfig{{Remote: "o/r"}},
		TicketPatterns:      []string{`[A-Z]+-\d+`},
		AgentTrackerBackend: "tracker-a",
	}
	cfg.Watch.Issue.Queries = []string{"mine", "tracked"}
	cfg.Watch.Issue.Backends = map[string]config.WatchBackend{
		"mine":    {Instance: "tracker-a"},
		"tracked": {Instance: "owner-a", OwnsChanges: true},
	}
	return cfg
}

func newSvc(t *testing.T, cfg *config.Config, c *fakeConnector) *Service {
	t.Helper()
	return New(Deps{
		Config:      cfg,
		Store:       store.OpenNewSchemaForTest(t),
		Connector:   c.factory,
		NewHydrator: func(*config.Config, *store.Store) changes.Hydrator { return c.h },
	})
}

func TestResolveBackendProbeHolds(t *testing.T) {
	c := &fakeConnector{h: &fakeHydrator{}, holder: "owner-a"}
	got, err := newSvc(t, testCfg(), c).ResolveBackend(context.Background(), "PROJ-1")
	if err != nil || got != "owner-a" {
		t.Fatalf("ResolveBackend = %q, %v; want owner-a, nil", got, err)
	}
}

func TestResolveBackendFallsBackToAgentTracker(t *testing.T) {
	c := &fakeConnector{h: &fakeHydrator{}}
	got, err := newSvc(t, testCfg(), c).ResolveBackend(context.Background(), "bd-9")
	if err != nil || got != "tracker-a" {
		t.Fatalf("ResolveBackend = %q, %v; want tracker-a, nil", got, err)
	}
}

func TestResolveBackendProbeError(t *testing.T) {
	boom := errors.New("daemon down")
	c := &fakeConnector{h: &fakeHydrator{}, err: boom}
	if _, err := newSvc(t, testCfg(), c).ResolveBackend(context.Background(), "bd-9"); !errors.Is(err, boom) {
		t.Fatalf("ResolveBackend err = %v, want %v", err, boom)
	}
}

func TestRefreshNonIssuePassesNoBackend(t *testing.T) {
	h := &fakeHydrator{}
	c := &fakeConnector{h: h}
	if _, err := newSvc(t, testCfg(), c).Refresh(context.Background(), "pr", "o/r#1", true); err != nil {
		t.Fatal(err)
	}
	if len(h.calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(h.calls))
	}
	got := h.calls[0]
	if got.change != RefreshChangeKind || got.opts.Origin != RefreshOrigin || got.opts.Backend != "" || got.opts.Watch {
		t.Fatalf("unexpected call: %+v", got)
	}
	if c.probes != 0 {
		t.Fatalf("probes = %d, want 0 for a non-issue", c.probes)
	}
}

func TestRefreshIssueWatchPinsOwningBackend(t *testing.T) {
	h := &fakeHydrator{}
	c := &fakeConnector{h: h, holder: "owner-a"}
	if _, err := newSvc(t, testCfg(), c).Refresh(context.Background(), "issue", "PROJ-1", true); err != nil {
		t.Fatal(err)
	}
	got := h.calls[0].opts
	if got.Backend != "owner-a" || !got.Watch || got.WatchLocal || !got.SkipUnchangedWrite {
		t.Fatalf("opts = %+v, want owner-a watched on the backend", got)
	}
}

func TestRefreshIssueWatchNonOwningMarksLocal(t *testing.T) {
	h := &fakeHydrator{}
	c := &fakeConnector{h: h}
	if _, err := newSvc(t, testCfg(), c).Refresh(context.Background(), "issue", "bd-9", true); err != nil {
		t.Fatal(err)
	}
	got := h.calls[0].opts
	if got.Backend != "" || got.Watch || !got.WatchLocal {
		t.Fatalf("opts = %+v, want an unpinned local watch", got)
	}
}

func TestRefreshProbeErrorStopsBeforeRead(t *testing.T) {
	boom := errors.New("daemon down")
	h := &fakeHydrator{}
	c := &fakeConnector{h: h, err: boom}
	if _, err := newSvc(t, testCfg(), c).Refresh(context.Background(), "issue", "bd-9", true); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
	if len(h.calls) != 0 {
		t.Fatalf("hydrator called %d times after probe error", len(h.calls))
	}
}

func TestHydrateIssueNoWatchQueriesIsNoOp(t *testing.T) {
	cfg := testCfg()
	cfg.Watch.Issue.Queries = nil
	h := &fakeHydrator{}
	s := newSvc(t, cfg, &fakeConnector{h: h})
	if err := s.HydrateIssue(context.Background(), h, "PROJ-1", gather.ChangeChanged); err != nil {
		t.Fatal(err)
	}
	if len(h.calls) != 0 {
		t.Fatalf("hydrator called: %+v", h.calls)
	}
}

func TestHydrateIssueRemovedUnknownIsNoOp(t *testing.T) {
	h := &fakeHydrator{}
	s := newSvc(t, testCfg(), &fakeConnector{h: h})
	if err := s.HydrateIssue(context.Background(), h, "PROJ-1", gather.ChangeRemoved); err != nil {
		t.Fatal(err)
	}
	if len(h.calls) != 0 {
		t.Fatalf("hydrator called: %+v", h.calls)
	}
}

func TestHydrateIssuePinsResolvedOwningBackend(t *testing.T) {
	h := &fakeHydrator{}
	c := &fakeConnector{h: h, holder: "owner-a"}
	if err := newSvc(t, testCfg(), c).HydrateIssue(context.Background(), h, "PROJ-1", gather.ChangeChanged); err != nil {
		t.Fatal(err)
	}
	if len(h.calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(h.calls))
	}
	o := h.calls[0].opts
	if o.Backend != "owner-a" || !o.SnapshotOnly || o.KeepActive {
		t.Fatalf("opts = %+v, want pinned owner-a snapshot", o)
	}
}

func TestHydrateIssueDegradedReadIsAnError(t *testing.T) {
	h := &fakeHydrator{res: pipeline.EntityChangeResult{Degraded: "timeout"}}
	c := &fakeConnector{h: h, holder: "owner-a"}
	err := newSvc(t, testCfg(), c).HydrateIssue(context.Background(), h, "PROJ-1", gather.ChangeChanged)
	if err == nil || !strings.Contains(err.Error(), "degraded") {
		t.Fatalf("err = %v, want degraded error", err)
	}
}

func TestHydrateIssueNonOwningBackendSnapshotKeepsActive(t *testing.T) {
	h := &fakeHydrator{}
	c := &fakeConnector{h: h} // no owner holds it -> agent tracker backend
	s := newSvc(t, testCfg(), c)
	// A real snapshot stores the entity; the service then writes its backend column.
	h.onRun = func() {
		_, err := s.d.Store.WriteEntityWithLog(context.Background(),
			store.Entity{Repo: "o/r", EntityType: "issue", EntityID: "bd-9", Facts: `{}`, AsOf: "2026-09-29T00:00:00Z"},
			0, []string{"created"}, "sync", "2026-09-29T10:00:00Z")
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := s.HydrateIssue(context.Background(), h, "bd-9", gather.ChangeChanged); err != nil {
		t.Fatal(err)
	}
	o := h.calls[0].opts
	if o.Backend != "" || !o.SnapshotOnly || !o.KeepActive {
		t.Fatalf("opts = %+v, want unpinned keep-active snapshot", o)
	}
}
