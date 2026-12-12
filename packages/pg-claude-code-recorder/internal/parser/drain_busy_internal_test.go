package parser

import (
	"errors"
	"testing"
)

func pendingSet(p *Parser) map[int64]bool {
	p.pmu.Lock()
	defer p.pmu.Unlock()
	out := map[int64]bool{}
	for id := range p.pending {
		out[id] = true
	}
	return out
}

// A drain that failed because the database was busy keeps its files pending, so
// the next wake-up re-parses a quiet file's tail; a drain that failed for any
// other reason drops them, so a permanently failing file is not retried.
func TestDrainUntilRestoresPendingOnlyForBusy(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"busy", errors.New("parse: database is locked (5) (SQLITE_BUSY)"), 2},
		{"other", errors.New("parse: disk full"), 0},
		{"ok", nil, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := &Parser{pending: map[int64]bool{}, wake: make(chan struct{}, 1)}
			p.parseFilesHook = func([]int64, <-chan struct{}) (int, error) { return 0, c.err }
			p.Notify(1)
			p.Notify(2)
			if err := p.DrainUntil(nil); !errors.Is(err, c.err) {
				t.Fatalf("err = %v, want %v", err, c.err)
			}
			if got := len(pendingSet(p)); got != c.want {
				t.Fatalf("pending after %s drain = %d files, want %d", c.name, got, c.want)
			}
		})
	}
}
