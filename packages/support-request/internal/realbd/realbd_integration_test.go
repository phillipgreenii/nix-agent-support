//go:build integration

package realbd

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/support-request/internal/tracker"
)

func labelsOf(t *testing.T, rec map[string]json.RawMessage) []string {
	t.Helper()
	var l []string
	if raw, ok := rec["labels"]; ok {
		if err := json.Unmarshal(raw, &l); err != nil {
			t.Fatalf("labels is not a string array: %s", raw)
		}
	}
	return l
}

func TestRealBD_ARequestAndItsEdgeInOneCreate(t *testing.T) {
	fx := sharedFixture(t)
	bead := fx.create(t, "task", "work one")
	if !contains(fx.ids(t, "ready"), bead) {
		t.Fatalf("%s is not ready before a request blocks it", bead)
	}
	req := fx.fileRequest(t, bead)
	deps := records(t, fx.bd(t, "dep", "list", bead, "--type", "blocks", "--json"))
	if len(deps) != 1 || str(deps[0], "id") != req {
		t.Fatalf("bd dep list %s --type blocks = %v; want the request %s", bead, deps, req)
	}
	if contains(fx.ids(t, "ready"), bead) {
		t.Errorf("%s is still in bd ready while the request %s is open", bead, req)
	}
	if str(fx.show(t, req), "issue_type") != "support-request" {
		t.Errorf("the request is not a support-request")
	}
	// The edge is a plain blocks edge; the request is not a child.
	if _, ok := fx.show(t, req)["parent"]; ok {
		t.Errorf("the request has a parent")
	}
}

func TestRealBD_TheDependencyListings(t *testing.T) {
	fx := sharedFixture(t)
	// A label on the blocked bead, so that the second listing carries labels
	// too (bd leaves the key out of a record that has none).
	bead := fx.create(t, "task", "work two", "--labels", "pinned")
	req := fx.fileRequest(t, bead)

	assertKeys := func(name string, recs []map[string]json.RawMessage, wantID string) {
		t.Helper()
		if len(recs) != 1 || str(recs[0], "id") != wantID {
			t.Fatalf("%s: records = %v; want only %s", name, recs, wantID)
		}
		for _, key := range []string{"id", tracker.BlockerTypeKey, "status", "labels"} {
			if _, ok := recs[0][key]; !ok {
				t.Errorf("%s: record lacks key %q: %v", name, key, recs[0])
			}
		}
	}
	blockers := records(t, fx.bd(t, "dep", "list", bead, "--type", "blocks", "--json"))
	assertKeys("blockers of the bead", blockers, req)
	if got := str(blockers[0], tracker.BlockerTypeKey); got != "support-request" {
		t.Errorf("%s = %q; want support-request", tracker.BlockerTypeKey, got)
	}
	dependents := records(t, fx.bd(t, "dep", "list", req, "--type", "blocks", "--direction=up", "--json"))
	assertKeys("beads the request blocks", dependents, bead)
	if got := str(dependents[0], tracker.BlockerTypeKey); got != "task" {
		t.Errorf("%s = %q; want task", tracker.BlockerTypeKey, got)
	}

	// The tracker client decodes both, under either envelope.
	for name, env := range map[string]string{"bare": "", "object": "1"} {
		t.Run(name, func(t *testing.T) {
			if env != "" {
				t.Setenv("BD_JSON_ENVELOPE", env)
			}
			c := tracker.Client{Dir: fx.dir, Actor: "realbd-test"}
			got, err := c.Blockers(context.Background(), bead)
			if err != nil || len(got) != 1 || got[0].ID != req || got[0].Type != "support-request" ||
				got[0].Status != "open" || len(got[0].Labels) != 1 || got[0].Labels[0] != "escalated" {
				t.Errorf("Blockers = %+v, %v", got, err)
			}
			up, err := c.Dependents(context.Background(), req)
			if err != nil || len(up) != 1 || up[0].ID != bead || up[0].Type != "task" || len(up[0].Labels) != 1 || up[0].Labels[0] != "pinned" {
				t.Errorf("Dependents = %+v, %v", up, err)
			}
		})
	}

	// The list and ready queries carry labels and metadata on each record.
	var found bool
	for _, rec := range records(t, fx.bd(t, "list", "--type", "support-request", "--status", "open", "--limit", "0", "--json")) {
		if str(rec, "id") != req {
			continue
		}
		found = true
		var meta map[string]json.RawMessage
		if err := json.Unmarshal(rec["metadata"], &meta); err != nil || str(map[string]json.RawMessage(meta), "kind") != "question" {
			t.Errorf("bd list record lacks metadata.kind: %v", rec)
		}
		if l := labelsOf(t, rec); len(l) != 1 || l[0] != "escalated" {
			t.Errorf("bd list record labels = %v", l)
		}
	}
	if !found {
		t.Errorf("bd list --type support-request --status open lacks %s", req)
	}
}

func TestRealBD_WhichTypesARequestCanBlock(t *testing.T) {
	fx := sharedFixture(t)
	for _, typ := range []string{"task", "bug", "feature", "chore", "epic"} {
		t.Run(typ, func(t *testing.T) {
			bead := fx.create(t, typ, "blocked "+typ)
			req := fx.fileRequest(t, bead)
			deps := records(t, fx.bd(t, "dep", "list", bead, "--type", "blocks", "--json"))
			if len(deps) != 1 || str(deps[0], "id") != req {
				t.Errorf("blockers of the %s = %v", typ, deps)
			}
		})
	}
	t.Run("support-request", func(t *testing.T) {
		bead := fx.create(t, "task", "blocked by two levels")
		first := fx.fileRequest(t, bead)
		second := fx.fileRequest(t, first)
		deps := records(t, fx.bd(t, "dep", "list", first, "--type", "blocks", "--json"))
		if len(deps) != 1 || str(deps[0], "id") != second {
			t.Errorf("blockers of the request = %v; want %s", deps, second)
		}
	})
}

func TestRealBD_TheForcedClose(t *testing.T) {
	fx := sharedFixture(t)
	bead := fx.create(t, "task", "work three")
	req := fx.fileRequest(t, bead)
	if r := fx.bdRaw(t, []byte("because\n"), "close", bead, "--reason-file", "-", "--json"); r.Code == 0 {
		t.Fatalf("a plain close of a bead blocked by an open request succeeded:\n%s", r.Stdout)
	}
	if got := str(fx.show(t, bead), "status"); got == "closed" {
		t.Fatalf("the refused close closed the bead")
	}
	if r := fx.bdRaw(t, []byte("because\n"), "close", bead, "--reason-file", "-", "--force", "--json"); r.Code != 0 {
		t.Fatalf("bd close --force: exit %d\n%s%s", r.Code, r.Stdout, r.Stderr)
	}
	if got := str(fx.show(t, bead), "status"); got != "closed" {
		t.Errorf("bead status after the forced close = %q", got)
	}
	r := fx.show(t, req)
	if got := str(r, "status"); got != "open" {
		t.Errorf("the request status after the forced close = %q; it must be untouched", got)
	}
	var meta map[string]string
	_ = json.Unmarshal(r["metadata"], &meta)
	if len(meta) != 1 || meta["kind"] != "question" {
		t.Errorf("the request metadata after the forced close = %v", meta)
	}
}

func TestRealBD_ABlockedParentHidesItsChildren(t *testing.T) {
	fx := sharedFixture(t)
	parent := fx.create(t, "epic", "parent")
	c1 := fx.create(t, "task", "child one", "--parent", parent)
	c2 := fx.create(t, "task", "child two", "--parent", parent)
	ready := fx.ids(t, "ready")
	if !contains(ready, c1) || !contains(ready, c2) {
		t.Fatalf("children are not ready before the request: %v", ready)
	}
	req := fx.fileRequest(t, parent)
	ready = fx.ids(t, "ready")
	for _, id := range []string{parent, c1, c2} {
		if contains(ready, id) {
			t.Errorf("%s is in bd ready while the request on the parent is open", id)
		}
	}
	fx.respond(t, req, "go ahead")
	ready = fx.ids(t, "ready")
	for _, id := range []string{c1, c2} {
		if !contains(ready, id) {
			t.Errorf("child %s did not return to bd ready after the request closed", id)
		}
	}
}

func TestRealBD_ATypeFilterAcceptsAnUnregisteredType(t *testing.T) {
	other := newFixture(t, false)
	task := other.create(t, "task", "plain")
	r := other.bdRaw(t, nil, "list", "--exclude-type", "support-request", "--limit", "0", "--json")
	if r.Code != 0 {
		t.Fatalf("bd list --exclude-type support-request in a tracker without the type: exit %d\n%s%s", r.Code, r.Stdout, r.Stderr)
	}
	if got := other.ids(t, "list", "--exclude-type", "support-request"); !contains(got, task) {
		t.Errorf("the filtered list lacks %s: %v", task, got)
	}
	r = other.bdRaw(t, nil, "ready", "--exclude-type", "support-request", "--limit", "0", "--json")
	if r.Code != 0 {
		t.Errorf("bd ready --exclude-type support-request: exit %d\n%s%s", r.Code, r.Stdout, r.Stderr)
	}
}

func TestRealBD_TheFoldRecordRoundTrips(t *testing.T) {
	fx := sharedFixture(t)
	bead := fx.create(t, "task", "work four")
	req := fx.fileRequest(t, bead)
	fx.respond(t, req, "the answer")
	// Another key, written before the fold, must survive it.
	fx.bd(t, "update", bead, "--set-metadata", "keep=me", "--actor", "realbd-test", "--json")

	p, r := fx.helper(t, "pending", "--bead", bead)
	if r.Code != 0 || p["count"] != "1" {
		t.Fatalf("pending before the fold: exit %d\n%s%s", r.Code, r.Stdout, r.Stderr)
	}
	p, r = fx.helper(t, "fold", "--bead", bead, "--request", req)
	if r.Code != 0 || p["outcome"] != "folded" {
		t.Fatalf("fold: exit %d\n%s%s", r.Code, r.Stdout, r.Stderr)
	}
	var meta map[string]json.RawMessage
	if err := json.Unmarshal(fx.show(t, bead)["metadata"], &meta); err != nil {
		t.Fatal(err)
	}
	if got := str(meta, "keep"); got != "me" {
		t.Errorf("metadata key keep = %q after the fold; the fold overwrote another key", got)
	}
	raw, ok := meta["folded_requests"]
	if !ok {
		t.Fatalf("no folded_requests after the fold: %v", meta)
	}
	var ids []string
	var form string
	if json.Unmarshal(raw, &ids) == nil {
		form = tracker.FormJSONArray
	} else {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil || json.Unmarshal([]byte(s), &ids) != nil {
			t.Fatalf("folded_requests is neither an array nor a string holding one: %s", raw)
		}
		form = tracker.FormJSONString
	}
	if form != tracker.FoldedRequestsForm {
		t.Errorf("bd stored folded_requests as %q; tracker.FoldedRequestsForm says %q, which later readers copy", form, tracker.FoldedRequestsForm)
	}
	if len(ids) != 1 || ids[0] != req {
		t.Errorf("folded_requests = %v; want [%s]", ids, req)
	}
	p, r = fx.helper(t, "pending", "--bead", bead)
	if r.Code != 0 || p["count"] != "0" {
		t.Errorf("pending after the fold: exit %d\n%s%s", r.Code, r.Stdout, r.Stderr)
	}
	p, r = fx.helper(t, "fold", "--bead", bead, "--request", req)
	if r.Code != 0 || p["outcome"] != "already" {
		t.Errorf("a second fold: exit %d\n%s%s", r.Code, r.Stdout, r.Stderr)
	}
}

func TestRealBD_ALargeAndHostileResponseSurvivesTheRoundTrip(t *testing.T) {
	fx := sharedFixture(t)
	bead := fx.create(t, "task", "work five")
	req := fx.fileRequest(t, bead)
	var b strings.Builder
	for i := 0; b.Len() < 100*1024; i++ {
		b.WriteString("`id` $(echo hostile) \"q\" 'single' \\n \\\\ ; | & > < *\n")
		b.WriteString("line with unicode é中 and tabs\t\tend\n")
	}
	response := b.String()
	fx.respond(t, req, response)
	_, r := fx.helper(t, "pending", "--bead", bead, "--json")
	if r.Code != 0 {
		t.Fatalf("pending: exit %d\n%s", r.Code, r.Stderr)
	}
	_, obj, _ := strings.Cut(r.Stdout, "\n\n")
	var got struct {
		Items []struct {
			Response string `json:"response"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(obj), &got); err != nil || len(got.Items) != 1 {
		t.Fatalf("pending --json: %v\n%.300s", err, r.Stdout)
	}
	if got.Items[0].Response != response {
		t.Fatalf("the response did not round-trip byte for byte (%d bytes in, %d out)", len(response), len(got.Items[0].Response))
	}
	// And straight from bd: the close reason is the response.
	if reason := str(fx.show(t, req), "close_reason"); reason != response {
		t.Fatalf("bd's close_reason differs from the response (%d bytes in, %d out)", len(response), len(reason))
	}
}

func TestRealBD_TheCloseReasonIsTheResponse(t *testing.T) {
	fx := sharedFixture(t)
	bead := fx.create(t, "task", "work six")
	req := fx.fileRequest(t, bead)
	fx.respond(t, req, "Use the second option.")
	_, r := fx.helper(t, "pending", "--bead", bead, "--json")
	if r.Code != 0 || !strings.Contains(r.Stdout, `"response":"Use the second option."`) {
		t.Errorf("pending --json lacks the response: exit %d\n%s%s", r.Code, r.Stdout, r.Stderr)
	}
	if got := str(fx.show(t, req), "close_reason"); got != "Use the second option." {
		t.Errorf("close_reason = %q", got)
	}
}

func TestRealBD_NotNowHidesAndWakes(t *testing.T) {
	fx := sharedFixture(t)
	bead := fx.create(t, "task", "work seven")
	req := fx.fileRequest(t, bead)
	until := time.Now().UTC().Add(48 * time.Hour).Truncate(time.Second).Format(time.RFC3339)
	p, r := fx.helper(t, "not-now", "--request", req, "--responder", "operator", "--until", until)
	if r.Code != 0 || p["outcome"] != "deferred" {
		t.Fatalf("not-now: exit %d\n%s%s", r.Code, r.Stdout, r.Stderr)
	}
	got, err := time.Parse(time.RFC3339, str(fx.show(t, req), "defer_until"))
	if err != nil || !got.Equal(mustTime(t, until)) {
		t.Errorf("defer_until = %v, %v; want %s", got, err, until)
	}
	// The stored status is read before any bd ready call, because bd may wake a
	// deferred bead on that read and hide the defect: on the server-mode tracker
	// a bead stored as deferred never wakes, so not-now MUST store open.
	if got := str(fx.show(t, req), "status"); got != "open" {
		t.Errorf("stored status after not-now = %q, want open", got)
	}
	if contains(fx.ids(t, "ready", "--type", "support-request"), req) {
		t.Errorf("the deferred request is still in bd ready")
	}
	// Waking with no wake step: the date passing makes the still-open request
	// ready again. The request is moved to a past date with the same stored
	// shape not-now writes.
	fx.bd(t, "update", req, "--status", "open", "--defer", time.Now().UTC().Add(-time.Hour).Format(time.RFC3339), "--actor", "realbd-test", "--json")
	if got := str(fx.show(t, req), "status"); got != "open" {
		t.Errorf("stored status after the date passed = %q, want open", got)
	}
	if !contains(fx.ids(t, "ready", "--type", "support-request"), req) {
		t.Errorf("the request did not come back once its defer time passed")
	}
}

func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestRealBD_HandUpThroughTheRealHandToHuman(t *testing.T) {
	fx := sharedFixture(t)
	bead := fx.create(t, "task", "work eight")
	req := fx.fileRequest(t, bead)
	p, r := fx.helper(t, "hand-up", "--request", req, "--from", "triager",
		"--findings-file", fx.textFile(t, "findings", "Needs a person."))
	if r.Code != 0 || p["outcome"] != "handed-up" || p["rung"] != "human" {
		t.Fatalf("hand-up: exit %d\n%s%s", r.Code, r.Stdout, r.Stderr)
	}
	labels := labelsOf(t, fx.show(t, req))
	if !contains(labels, "human") || !contains(labels, "attention") || contains(labels, "escalated") {
		t.Errorf("labels after hand-up = %v; want human and attention, not escalated", labels)
	}
	if body := str(fx.show(t, req), "description"); !strings.Contains(body, "Needs a person.") {
		t.Errorf("the findings are not in the body:\n%s", body)
	}
}

func TestRealBD_AnUnregisteredTrackerIsRefused(t *testing.T) {
	other := newFixture(t, false)
	bead := other.create(t, "task", "plain")
	for _, verb := range [][]string{
		{"list", "--bead", bead},
		{"pending", "--bead", bead},
		{"open"},
	} {
		p, r := other.helper(t, verb...)
		if r.Code != 6 || p["outcome"] != "unregistered" || p["runbook"] != "docs/runbooks/beads-custom-issue-types.md" {
			t.Errorf("%v: exit %d, %v\n%s%s", verb, r.Code, p, r.Stdout, r.Stderr)
		}
	}
	p, r := other.helper(t, "file", "--blocks", bead, "--kind", "question",
		"--title-file", other.textFile(t, "t", "T"), "--ask-file", other.textFile(t, "a", "A"),
		"--context-file", other.textFile(t, "c", "C"))
	if r.Code != 6 || p["outcome"] != "unregistered" {
		t.Errorf("file: exit %d, %v\n%s%s", r.Code, p, r.Stdout, r.Stderr)
	}
	if n := len(other.ids(t, "list", "--exclude-type", "task")); n != 0 {
		t.Errorf("the refused file created %d beads", n)
	}
}

func TestRealBD_BdDirWinsOverAnInheritedBeadsDir(t *testing.T) {
	first := newFixture(t, true)
	second := newFixture(t, true)
	bead := first.create(t, "task", "in the first")
	// This is the one test that sets the variable the fixture otherwise scrubs.
	env := []string{"BEADS_DIR=" + second.dir + "/.beads"}
	p, r := first.helperEnv(t, env, "file", "--blocks", bead, "--kind", "question",
		"--title-file", first.textFile(t, "t", "T"), "--ask-file", first.textFile(t, "a", "A"),
		"--context-file", first.textFile(t, "c", "C"))
	if r.Code != 0 || p["outcome"] != "filed" {
		t.Fatalf("file --bd-dir with BEADS_DIR set: exit %d\n%s%s", r.Code, r.Stdout, r.Stderr)
	}
	if got := first.ids(t, "list", "--type", "support-request"); len(got) != 1 || got[0] != p["id"] {
		t.Errorf("the first tracker holds %v; want the request %s", got, p["id"])
	}
	if got := second.ids(t, "list", "--type", "support-request"); len(got) != 0 {
		t.Errorf("the second tracker holds requests %v", got)
	}
	if got := second.ids(t, "list", "--all"); len(got) != 0 {
		t.Errorf("the second tracker holds beads %v", got)
	}
}
