package gather

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestGather_StoresOnlyThePRsOwnWorkBeads pins that the stored work_beads fact
// carries the triggering PR's own beads and each source's name and status, and
// none of the other PRs' beads that the work-beads query also lists.
func TestGather_StoresOnlyThePRsOwnWorkBeads(t *testing.T) {
	list := `{"entities":[` +
		`{"id":"bd-z","title":"` + fixturePRKey + `: second","metadata":{}},` +
		`{"id":"bd-other","title":"someorg/other#9: not ours","metadata":{}},` +
		`{"id":"bd-a","title":"` + fixturePRKey + `: first","metadata":{}}],` +
		`"present_ids":["bd-z","bd-other","bd-a"],` +
		`"sources":[{"source":"issue-beads","status":"succeeded","count":3,"reason":"x"}]}`
	behavior := strings.Replace(reviewBehavior(pendingNone, 0), "issue list=0:"+reviewNoBeads, "issue list=0:"+list+"|issue deps=0:"+issueDepsFixture(), 1)

	f, _ := gatherReview(t, behavior)

	var got struct {
		Entities   []struct{ ID string } `json:"entities"`
		Sources    []map[string]any      `json:"sources"`
		PresentIDs []string              `json:"present_ids"`
	}
	if err := json.Unmarshal(f.WorkBeads, &got); err != nil {
		t.Fatalf("work_beads: %v (%s)", err, f.WorkBeads)
	}
	if len(got.Entities) != 2 || got.Entities[0].ID != "bd-a" || got.Entities[1].ID != "bd-z" {
		t.Errorf("entities = %+v, want the PR's own bd-a and bd-z", got.Entities)
	}
	if got.PresentIDs != nil {
		t.Errorf("present_ids stored: %v", got.PresentIDs)
	}
	if len(got.Sources) != 1 || got.Sources[0]["source"] != "issue-beads" || got.Sources[0]["status"] != "succeeded" || got.Sources[0]["count"] != nil {
		t.Errorf("sources = %v, want name and status only", got.Sources)
	}
	if strings.Contains(string(f.WorkBeads), "bd-other") {
		t.Errorf("another PR's bead was stored: %s", f.WorkBeads)
	}
}
