package drain

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

// queuesJSON is the marketplace mirror of the queue definitions. The nix
// go-tests gate builds from ./packages/pb alone, where it is absent; the
// in-tree run (the commit-time run-unit-tests hook) still enforces the check.
// The markdown marker blocks are tied to the same file by the pb-queues-mirror
// check, so this test closes the third leg: the Go constant.
const queuesJSON = "../../../../claude-marketplace/pb/queues.json"

// queueExcludeLabels returns the --exclude-label list of the named queue.
func queueExcludeLabels(raw []byte, name string) ([]string, bool) {
	var queues []struct {
		Name string   `json:"name"`
		Args []string `json:"args"`
	}
	if err := json.Unmarshal(raw, &queues); err != nil {
		return nil, false
	}
	for _, q := range queues {
		if q.Name != name {
			continue
		}
		i := slices.Index(q.Args, "--exclude-label")
		if i < 0 || i+1 >= len(q.Args) {
			return nil, false
		}
		return strings.Split(q.Args[i+1], ","), true
	}
	return nil, false
}

func TestDefaultExcludeLabels_matchesQueuesJSON(t *testing.T) {
	raw, err := os.ReadFile(queuesJSON)
	if os.IsNotExist(err) {
		t.Skip("claude-marketplace/pb is not in this source tree (nix sandbox)")
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"drain-claim", "drain-termination"} {
		got, ok := queueExcludeLabels(raw, name)
		if !ok {
			t.Fatalf("queue %q has no --exclude-label in queues.json", name)
		}
		if !slices.Equal(got, DefaultExcludeLabels) {
			t.Errorf("queues.json %q exclude labels %v differ from DefaultExcludeLabels %v", name, got, DefaultExcludeLabels)
		}
	}
}

// TestQueueExcludeLabels_detectsDrift is the negative control: a drifted
// queues.json (label dropped, added or reordered) must not equal the Go list.
func TestQueueExcludeLabels_detectsDrift(t *testing.T) {
	mk := func(labels string) []byte {
		return []byte(`[{"name":"drain-claim","args":["--exclude-label","` + labels + `"]}]`)
	}
	want := strings.Join(DefaultExcludeLabels, ",")
	reversed := slices.Clone(DefaultExcludeLabels)
	slices.Reverse(reversed)
	cases := []struct {
		name   string
		labels string
		same   bool
	}{
		{"identical", want, true},
		{"dropped", strings.Join(DefaultExcludeLabels[1:], ","), false},
		{"added", want + ",extra", false},
		{"reordered", strings.Join(reversed, ","), false},
	}
	for _, c := range cases {
		got, ok := queueExcludeLabels(mk(c.labels), "drain-claim")
		if !ok {
			t.Fatalf("%s: parse failed", c.name)
		}
		if same := slices.Equal(got, DefaultExcludeLabels); same != c.same {
			t.Errorf("%s: equal=%v, want %v", c.name, same, c.same)
		}
	}
}
