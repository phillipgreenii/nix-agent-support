package alertrules

import (
	"strings"
	"testing"

	alertrules "github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/alert-rules"
)

// The host-load backoff gate and its alert were removed. Removing a rule from the native rule file
// does not remove a copy Grafana already holds, so the uid must stay in the Grafana deleteRules file
// while no rule carries it, and no remaining rule may read the removed gauges.
func TestHostLoadGateAlertIsRemovedAndDeleteEntryKept(t *testing.T) {
	const uid = "pg-router-producer-load-backoff"
	uids, err := alertrules.ReadDeleteFile(deleteFilePath)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, u := range uids {
		found = found || u == uid
	}
	if !found {
		t.Errorf("the Grafana delete file lacks %s; a deployed copy would stay live: %v", uid, uids)
	}
	if _, ok := alertrules.Find(loadRules(t), uid); ok {
		t.Errorf("%s is both deleted and still a native rule", uid)
	}
	for _, gauge := range []string{"pg_router_producer_load_backoff", "pg_router_producer_ticks_skipped"} {
		if strings.Contains(string(renderAll(t)), gauge) {
			t.Errorf("a rule still reads the removed metric %s", gauge)
		}
	}
}
