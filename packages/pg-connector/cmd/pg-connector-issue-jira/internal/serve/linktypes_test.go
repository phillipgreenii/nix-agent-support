package serve_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	jira "github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-issue-jira/internal"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-issue-jira/internal/serve"
)

// fakePjiraLinkTypes answers link-types with three instance types, and every
// search with the issue of fakePjiraOK.
const fakePjiraLinkTypes = `#!/bin/sh
case "$1" in
link-types)
  printf '%s' '{"items":[{"id":"1","name":"Blocks","inward":"is blocked by","outward":"blocks"},{"id":"3","name":"Dependent","inward":"is depended on by","outward":"depends on"},{"id":"8","name":"Relates","inward":"relates to","outward":"relates to"}]}'
  ;;
*)
  echo "fake pjira: unexpected args $*" >&2
  exit 1
  ;;
esac
`

// startForLinkTypes starts the daemon with a near-immediate first link-types
// round and returns the channel each round's outcome arrives on.
func startForLinkTypes(t *testing.T, r *rig) (*daemonRun, chan error) {
	t.Helper()
	rounds := make(chan error, 4)
	d := r.startWith(serve.Hooks{LinkTypesDelay: time.Millisecond}, func(o *serve.Options) {
		o.OnLinkTypes = func(err error) { rounds <- err }
	})
	d.waitReady()
	return d, rounds
}

func awaitRound(t *testing.T, rounds chan error) error {
	t.Helper()
	select {
	case err := <-rounds:
		return err
	case <-time.After(30 * time.Second):
		t.Fatal("no link-types round within 30s")
	}
	return nil
}

func TestRunTheDaemonStartWritesTheLinkTypesFile(t *testing.T) {
	r := newRig(t, fakePjiraLinkTypes, "", nil)
	_, rounds := startForLinkTypes(t, r)
	if err := awaitRound(t, rounds); err != nil {
		t.Fatalf("the start round failed: %v", err)
	}
	path := filepath.Join(r.state, jira.LinkTypesFileName)
	if got := jira.CapabilityDependencyTypes(path); !slices.Equal(got, []string{"blocks", "Dependent", "Relates"}) {
		t.Fatalf("the cache file lists %v", got)
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("cache file: %v, %v", fi, err)
	}
	if !hasChange(r.daemonLog(), "link_types_refreshed") {
		t.Fatal("the daemon log must record the refresh")
	}
}

func TestRunAFailingStartFetchLeavesTheFileAndTheDaemonServing(t *testing.T) {
	const previous = `{"items":[{"id":"8","name":"Relates"}]}` + "\n"
	r := newRig(t, fakePjiraDown, "", func(r *rig) {
		if err := os.WriteFile(filepath.Join(r.state, jira.LinkTypesFileName), []byte(previous), 0o600); err != nil {
			t.Fatal(err)
		}
	})
	_, rounds := startForLinkTypes(t, r)
	if err := awaitRound(t, rounds); err == nil {
		t.Fatal("the start round must fail against a failing pjira")
	}
	raw, err := os.ReadFile(filepath.Join(r.state, jira.LinkTypesFileName))
	if err != nil || string(raw) != previous {
		t.Fatalf("a failed round must leave the file untouched: %q, %v", raw, err)
	}
	if !hasChange(r.daemonLog(), "link_types_refresh_failed") {
		t.Fatal("the daemon log must record the failed round")
	}
	if resp := r.mustCall(serve.Instance, "status", map[string]any{}); resp.Error != nil {
		t.Fatalf("the daemon must keep serving: %+v", resp.Error)
	}
}
