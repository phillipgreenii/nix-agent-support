package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-gwm/internal/config"
	"github.com/phillipgreenii/pg-gwm/internal/metrics"
	"github.com/phillipgreenii/pg-gwm/internal/repo"
	"github.com/phillipgreenii/pg-gwm/internal/state"
)

var leasesT0 = time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)

// testClock is the injectable clock the collector and the /leases handler
// share; the poller goroutine reads it, so it is locked.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

// registerRepo registers the repository at dir and returns it.
func registerRepo(t *testing.T, c *cli, dir string) repo.Repo {
	t.Helper()
	rp, err := repo.Resolve(context.Background(), c.a.git, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := (state.Registry{Path: state.RegistryPath()}).Add(t.Context(), rp.Main); err != nil {
		t.Fatal(err)
	}
	return rp
}

// seedWorktrees writes wts as rp's state.json worktrees.
func seedWorktrees(t *testing.T, rp repo.Repo, wts ...state.Worktree) {
	t.Helper()
	lk, err := state.Open(rp.CommonDir).Lock(context.Background(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer lk.Unlock()
	lk.State().Worktrees = wts
	if err := lk.Commit(); err != nil {
		t.Fatal(err)
	}
}

// getLeases fetches /leases from a server over the app's real handler.
func getLeases(t *testing.T, h http.Handler) (int, string, string) {
	t.Helper()
	srv := httptest.NewServer(h)
	defer srv.Close()
	return get(t, srv.URL+"/leases")
}

func decodeAny(t *testing.T, s string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, s)
	}
	return v
}

func ptrTime(t time.Time) *time.Time { return &t }

// /leases answers every managed worktree of every registered repository at
// the injected clock: statuses, server-side order, nulls, the derived seconds
// (negative when overdue) and no head field.
func TestLeasesGolden(t *testing.T) {
	c := newCLI(t)
	clock := &testClock{t: leasesT0}
	c.a.now = clock.Now
	ra := registerRepo(t, c, c.repo.Dir)
	other := newBaseRepo(t)
	rb := registerRepo(t, c, other.Dir)

	created := leasesT0.Add(-2 * time.Hour)
	seedWorktrees(
		t, ra,
		state.Worktree{
			ID: "w-a1", Path: "/wt/a1", Branch: "feat-a1", Status: state.Leased, CreatedAt: created,
			Lease: &state.Lease{
				ID: "l-a1", Name: "alpha", Owner: "agent-1", TTL: config.Duration{D: time.Hour},
				Expiry: ptrTime(leasesT0.Add(10 * time.Minute)), Acquired: leasesT0.Add(-50 * time.Minute),
				Metadata: map[string]string{"bead": "x"},
			},
		},
		state.Worktree{ID: "w-a2", Path: "/wt/a2", Status: state.Available, CreatedAt: created},
		state.Worktree{ID: "w-a3", Path: "/wt/a3", Branch: "broken-a3", Status: state.Broken, CreatedAt: created},
	)
	seedWorktrees(
		t, rb,
		state.Worktree{
			ID: "w-b1", Path: "/wt/b1", Status: state.Leased, CreatedAt: created,
			Lease: &state.Lease{
				ID: "l-b1", Name: "beta", Owner: "agent-2", TTL: config.Duration{D: 30 * time.Minute},
				Expiry: ptrTime(leasesT0.Add(-90 * time.Second)), Acquired: leasesT0.Add(-30*time.Minute - 90*time.Second),
			},
		},
		state.Worktree{
			ID: "w-b2", Path: "/wt/b2", Status: state.Leased, CreatedAt: created,
			Lease: &state.Lease{ID: "l-b2", Name: "gamma", Owner: "agent-3", TTL: config.Duration{None: true}, Acquired: leasesT0.Add(-10 * time.Minute)},
		},
		state.Worktree{ID: "w-b3", Path: "/wt/b3", Status: state.Released, CreatedAt: created},
	)

	code, ctype, body := getLeases(t, c.a.metricsHandler(runPoller(t, c, time.Hour)))
	if code != 200 || ctype != "application/json" {
		t.Fatalf("GET /leases: %d %q\n%s", code, ctype, body)
	}
	const cr = "2026-12-04T08:00:00Z"
	leased := func(id, path, repo, owner, branch, status, leaseID, ttl, exp, name, meta, acq string, age, left int) string {
		return fmt.Sprintf(`{"id":%q,"worktree_path":%q,"repo":%q,"owner":%q,"branch":%s,"status":%q,"lease_id":%q,`+
			`"lease_ttl":%q,"lease_expiration":%s,"name":%q,"metadata":%s,"created_at":%q,"managed":true,`+
			`"lease_acquired":%q,"lease_age_seconds":%d,"expires_in_seconds":%s}`,
			id, path, repo, owner, branch, status, leaseID, ttl, exp, name, meta, cr, acq, age, intOrNull(left))
	}
	free := func(id, path, repo, branch, status string) string {
		return fmt.Sprintf(`{"id":%q,"worktree_path":%q,"repo":%q,"owner":null,"branch":%s,"status":%q,"lease_id":null,`+
			`"lease_ttl":null,"lease_expiration":null,"name":null,"metadata":{},"created_at":%q,"managed":true,`+
			`"lease_acquired":null,"lease_age_seconds":null,"expires_in_seconds":null}`, id, path, repo, branch, status, cr)
	}
	records := []string{
		leased("w-b1", "/wt/b1", rb.Label, "agent-2", "null", "lease-expired", "l-b1", "30m", `"2026-12-04T09:58:30Z"`,
			"beta", "{}", "2026-12-04T09:28:30Z", 1890, -90),
		free("w-a3", "/wt/a3", ra.Label, `"broken-a3"`, "broken"),
		leased("w-a1", "/wt/a1", ra.Label, "agent-1", `"feat-a1"`, "leased", "l-a1", "1h", `"2026-12-04T10:10:00Z"`,
			"alpha", `{"bead":"x"}`, "2026-12-04T09:10:00Z", 3000, 600),
		leased("w-b2", "/wt/b2", rb.Label, "agent-3", "null", "leased", "l-b2", "none", "null",
			"gamma", "{}", "2026-12-04T09:50:00Z", 600, noExpiry),
		free("w-b3", "/wt/b3", rb.Label, "null", "released"),
		free("w-a2", "/wt/a2", ra.Label, "null", "available"),
	}
	golden := fmt.Sprintf(`{"schema_version":1,"collected_at":"2026-12-04T10:00:00Z","records":[%s],"repo_errors":[]}`,
		strings.Join(records, ","))
	if got, want := decodeAny(t, body), decodeAny(t, golden); !reflect.DeepEqual(got, want) {
		t.Errorf("/leases body\n got: %s\nwant: %s", body, golden)
	}
	if strings.Contains(body, `"head"`) {
		t.Errorf("/leases carries a head field: %s", body)
	}
}

// noExpiry is the intOrNull sentinel for a null expires_in_seconds.
const noExpiry = int(^uint(0) >> 1)

func intOrNull(n int) string {
	if n == noExpiry {
		return "null"
	}
	return fmt.Sprint(n)
}

// Status and the derived seconds are computed at request time from the
// snapshot: a lease that expires after the collection reads lease-expired
// without a new collection, and nothing on the request path reads the state
// files (they are gone by then).
func TestLeasesStatusIsComputedAtRequestTime(t *testing.T) {
	c := newCLI(t)
	clock := &testClock{t: leasesT0}
	c.a.now = clock.Now
	rp := registerRepo(t, c, c.repo.Dir)
	seedWorktrees(t, rp, state.Worktree{
		ID: "w-1", Path: "/wt/1", Status: state.Leased, CreatedAt: leasesT0,
		Lease: &state.Lease{ID: "l-1", Expiry: ptrTime(leasesT0.Add(30 * time.Second)), Acquired: leasesT0.Add(-time.Minute)},
	})
	h := c.a.metricsHandler(runPoller(t, c, time.Hour))
	if err := os.RemoveAll(filepath.Join(rp.CommonDir, "pg-gwm")); err != nil {
		t.Fatal(err)
	}
	clock.Set(leasesT0.Add(time.Minute))
	code, _, body := getLeases(t, h)
	if code != 200 {
		t.Fatalf("GET /leases: %d %s", code, body)
	}
	var got struct {
		CollectedAt string `json:"collected_at"`
		Records     []struct {
			Status    string `json:"status"`
			ExpiresIn *int   `json:"expires_in_seconds"`
			Age       *int   `json:"lease_age_seconds"`
		} `json:"records"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	if got.CollectedAt != "2026-12-04T10:00:00Z" {
		t.Errorf("collected_at %q: a new collection ran", got.CollectedAt)
	}
	if len(got.Records) != 1 {
		t.Fatalf("records %d, want 1 (the request path read the state files?): %s", len(got.Records), body)
	}
	r := got.Records[0]
	if r.Status != "lease-expired" || r.ExpiresIn == nil || *r.ExpiresIn != -30 || r.Age == nil || *r.Age != 120 {
		t.Errorf("record at request time: %s", body)
	}
}

// A registered repository with no worktrees answers empty arrays, never null.
func TestLeasesEmptyArrays(t *testing.T) {
	c := newCLI(t)
	registerRepo(t, c, c.repo.Dir)
	code, _, body := getLeases(t, c.a.metricsHandler(runPoller(t, c, time.Hour)))
	if code != 200 {
		t.Fatalf("GET /leases: %d %s", code, body)
	}
	for _, w := range []string{`"records":[]`, `"repo_errors":[]`, `"schema_version":1`} {
		if !strings.Contains(body, w) {
			t.Errorf("missing %s in %s", w, body)
		}
	}
}

// An unreachable repository and one whose state.json cannot be read are each
// listed in repo_errors; the other repositories' records are still returned.
func TestLeasesRepoErrors(t *testing.T) {
	c := newCLI(t)
	ok := registerRepo(t, c, c.repo.Dir)
	seedWorktrees(t, ok, state.Worktree{ID: "w-ok", Path: "/wt/ok", Status: state.Available, CreatedAt: leasesT0})
	corrupt := registerRepo(t, c, newBaseRepo(t).Dir)
	if err := os.MkdirAll(filepath.Join(corrupt.CommonDir, "pg-gwm"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(corrupt.CommonDir, "pg-gwm", "state.json"), []byte("{nope"), 0o644); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(t.TempDir(), "gone")
	if err := (state.Registry{Path: state.RegistryPath()}).Add(t.Context(), gone); err != nil {
		t.Fatal(err)
	}
	code, _, body := getLeases(t, c.a.metricsHandler(runPoller(t, c, time.Hour)))
	if code != 200 {
		t.Fatalf("GET /leases: %d %s", code, body)
	}
	var got struct {
		Records []struct {
			ID   string `json:"id"`
			Repo string `json:"repo"`
		} `json:"records"`
		RepoErrors []map[string]string `json:"repo_errors"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Records) != 1 || got.Records[0].ID != "w-ok" || got.Records[0].Repo != ok.Label {
		t.Errorf("records: %s", body)
	}
	wantErrs := map[string]string{repo.PathLabel(gone): "unreachable", corrupt.Label: "state-unreadable"}
	gotErrs := map[string]string{}
	for _, e := range got.RepoErrors {
		gotErrs[e["repo"]] = e["kind"]
	}
	if !reflect.DeepEqual(gotErrs, wantErrs) || len(got.RepoErrors) != 2 {
		t.Errorf("repo_errors %v, want %v", got.RepoErrors, wantErrs)
	}
}

// Before the first snapshot /leases answers 503 with a JSON error; a method
// other than GET answers 405.
func TestLeasesBeforeFirstSnapshotAndMethod(t *testing.T) {
	c := newCLI(t)
	p := c.a.snapshotPoller(time.Hour, time.Second, time.Second) // never run
	srv := httptest.NewServer(c.a.metricsHandler(p))
	defer srv.Close()
	code, ctype, body := get(t, srv.URL+"/leases")
	if code != http.StatusServiceUnavailable || ctype != "application/json" {
		t.Fatalf("before first snapshot: %d %q", code, ctype)
	}
	if got, want := decodeAny(t, body), decodeAny(t, `{"error":"no snapshot yet"}`); !reflect.DeepEqual(got, want) {
		t.Errorf("503 body %s", body)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/leases", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST /leases: %d, want 405", resp.StatusCode)
	}
}

// Every status the exporter knows has a sort rank, so a new status cannot
// silently sort wrong.
func TestLeasesStatusRankCoversEveryStatus(t *testing.T) {
	seen := map[int]string{}
	for _, s := range metrics.Statuses {
		r, ok := statusRank[state.Status(s)]
		if !ok {
			t.Errorf("status %q has no /leases sort rank", s)
			continue
		}
		if prev, dup := seen[r]; dup {
			t.Errorf("statuses %q and %q share rank %d", prev, s, r)
		}
		seen[r] = s
	}
	if len(statusRank) != len(metrics.Statuses) {
		t.Errorf("statusRank has %d entries, metrics.Statuses %d", len(statusRank), len(metrics.Statuses))
	}
}

// Each /leases record equals the pg-gwm list --json record once the fields
// only one of them carries are removed, so the two serializers cannot drift.
// Only clock-independent worktrees (a no-expiry lease, a released one) are
// compared: list uses the real clock, the handler the injected one.
func TestLeasesRecordMatchesList(t *testing.T) {
	c := newCLI(t)
	if code, _, e := c.run("lease", "--name", "one", "--ttl", "none", "--owner", "me", "--metadata", "k=v", "--detach"); code != 0 {
		t.Fatalf("lease one: %d %s", code, e)
	}
	if code, _, e := c.run("lease", "--name", "two", "--ttl", "none", "--detach"); code != 0 {
		t.Fatalf("lease two: %d %s", code, e)
	}
	if code, _, e := c.run("release", "--name", "two"); code != 0 {
		t.Fatalf("release two: %d %s", code, e)
	}
	registerRepo(t, c, c.repo.Dir)
	code, out, e := c.run("list", "--json")
	if code != 0 {
		t.Fatalf("list: %d %s", code, e)
	}
	var listed []map[string]any
	if err := json.Unmarshal([]byte(out), &listed); err != nil {
		t.Fatalf("list --json: %v\n%s", err, out)
	}
	code, _, body := getLeases(t, c.a.metricsHandler(runPoller(t, c, time.Hour)))
	if code != 200 {
		t.Fatalf("GET /leases: %d %s", code, body)
	}
	var served struct {
		Records []map[string]any `json:"records"`
	}
	if err := json.Unmarshal([]byte(body), &served); err != nil {
		t.Fatal(err)
	}
	if len(listed) != 2 || len(served.Records) != 2 {
		t.Fatalf("list %d records, /leases %d:\n%s\n%s", len(listed), len(served.Records), out, body)
	}
	byID := map[string]map[string]any{}
	for _, r := range listed {
		delete(r, "head")
		byID[r["id"].(string)] = r
	}
	for _, r := range served.Records {
		for _, k := range []string{"lease_acquired", "lease_age_seconds", "expires_in_seconds"} {
			if _, ok := r[k]; !ok {
				t.Errorf("/leases record lacks %s: %v", k, r)
			}
			delete(r, k)
		}
		if want := byID[r["id"].(string)]; !reflect.DeepEqual(r, want) {
			t.Errorf("/leases record\n got: %v\nwant: %v", r, want)
		}
	}
}
