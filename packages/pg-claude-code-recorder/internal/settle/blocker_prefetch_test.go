package settle

import (
	"context"
	"fmt"
	"testing"
)

// uuidGroups renames the fixture's conversations to valid session ids.
func uuidGroups(e *csEnv, n int) map[string]*conv {
	out := map[string]*conv{}
	for k, c := range lastSeenFixture(e, n) {
		var i int
		_, _ = fmt.Sscanf(k, "s%d", &i)
		id := fmt.Sprintf("00000000-0000-4000-8000-%012d", i)
		c.session = id
		out[id] = c
	}
	return out
}

func sortedSessions(groups map[string]*conv) []string {
	var s []string
	for k := range groups {
		s = append(s, k)
	}
	return s
}

// The removal pass's per-Conversation blocker reads (registry and last-seen)
// cost ONE read transaction however many Conversations there are, answer what
// the per-call reads answer, and leave no cache behind.
func TestPrefetchBlockerReadsIsOneTransactionAndMatchesPerCall(t *testing.T) {
	ctx := context.Background()
	var begins [2]int64
	for i, n := range []int{4, 40} {
		e := newCSEnv(t)
		groups := uuidGroups(e, n)
		e.cnt.Reset()
		end := e.s.prefetchBlockerReads(ctx, sortedSessions(groups), groups)
		begins[i] = e.cnt.Begins()
		e.cnt.Reset()
		for _, c := range groups {
			for _, f := range c.files {
				if got, want := e.s.lastSeen(ctx, f), perFileLastSeen(e.st, f); !got.Equal(want) {
					t.Errorf("file %d: cached %v, per file %v", f.ID, got.UnixNano(), want.UnixNano())
				}
			}
			cached := e.s.registryNames(ctx, c.session)
			end2 := e.s.regNames
			e.s.regNames = nil
			if fresh := e.s.registryNames(ctx, c.session); fresh != cached {
				t.Errorf("registry %s: cached %v, fresh %v", c.session, cached, fresh)
			}
			e.s.regNames = end2
		}
		end()
		if e.s.seen != nil || e.s.regNames != nil {
			t.Fatal("caches left behind after the pass")
		}
	}
	if begins[0] != 1 || begins[1] != 1 {
		t.Fatalf("read transactions: %d for 4 conversations, %d for 40; want 1 each", begins[0], begins[1])
	}
}
