package eventqueue

import (
	"path/filepath"
	"testing"
	"time"
)

// sleepyClock models a host that sleeps: wall (the queue clock) moves on for
// every advance, awake moves only for awakeAdvance. awakeSince is the injected
// sleep-excluding measure (WithAwakeSince).
type sleepyClock struct {
	wall  time.Time
	awake time.Duration
}

func newSleepyClock() *sleepyClock {
	return &sleepyClock{wall: time.Date(2026, 7, 24, 12, 0, 0, 0, time.UTC)}
}
func (c *sleepyClock) now() time.Time { return c.wall }

// awakeAdvance moves wall and awake time together.
func (c *sleepyClock) awakeAdvance(d time.Duration) { c.wall = c.wall.Add(d); c.awake += d }

// sleep moves wall time only.
func (c *sleepyClock) sleep(d time.Duration) { c.wall = c.wall.Add(d) }

// anchors maps each anchor instant (wall) to the awake counter when it was first
// seen, so awakeSince(anchor) = awake now - awake at anchor.
func (c *sleepyClock) option() (Option, func(t time.Time)) {
	seen := map[time.Time]time.Duration{}
	note := func(t time.Time) { seen[t] = c.awake }
	return WithAwakeSince(func(t time.Time) time.Duration { return c.awake - seen[t] }), note
}

func TestPendingAgeExcludesHostSleep(t *testing.T) {
	clk := newSleepyClock()
	opt, note := clk.option()
	q, err := New(NewMemStore(), WithClock(clk.now), opt)
	if err != nil {
		t.Fatal(err)
	}
	q.Register(newListener("h", "A"))
	// Stamp the event 10 min before it is enqueued: that part of the age counts.
	e := evt("a1", "A")
	e.At = clk.wall.Add(-10 * time.Minute)
	e.ExpiresAt = clk.wall.Add(100 * time.Hour)
	note(clk.wall)
	mustEnqueue(t, q, e)
	clk.sleep(20 * time.Hour)
	clk.awakeAdvance(time.Hour)
	want := 10*time.Minute + time.Hour
	if got := q.PendingByListener()["h"].OldestAge; got != want {
		t.Errorf("PendingByListener OldestAge = %v, want offset+awake = %v", got, want)
	}
	if got := q.OldestPendingAgeByType()["A"]; got != want {
		t.Errorf("OldestPendingAgeByType = %v, want %v", got, want)
	}
}

func TestPendingAgeWithoutSleepIsNowMinusStamp(t *testing.T) {
	clk := newClock()
	q := newQueue(t, clk)
	q.Register(newListener("h", "A"))
	e := evt("a1", "A")
	e.At = clk.t.Add(-5 * time.Minute)
	e.ExpiresAt = clk.in(100 * time.Hour)
	mustEnqueue(t, q, e)
	clk.advance(3 * time.Hour)
	want := clk.t.Sub(e.At)
	if got := q.PendingByListener()["h"].OldestAge; got != want {
		t.Errorf("OldestAge = %v, want now-At = %v", got, want)
	}
	if got := q.OldestPendingAgeByType()["A"]; got != want {
		t.Errorf("OldestPendingAgeByType = %v, want %v", got, want)
	}
}

// An entry rebuilt from the log is anchored at replay: its age is what the stamp
// says at replay, then grows with awake time only.
func TestPendingAgeAnchoredAtReplay(t *testing.T) {
	clk := newSleepyClock()
	path := filepath.Join(t.TempDir(), "q.log")
	q1, fs1 := newFileQueue(t, path, WithClock(clk.now))
	e := evt("a1", "A")
	e.At = clk.wall
	e.ExpiresAt = clk.wall.Add(100 * time.Hour)
	mustEnqueue(t, q1, e)
	_ = fs1.Close()

	clk.sleep(30 * time.Hour) // down and asleep across the restart
	opt, note := clk.option()
	note(clk.wall) // the replay anchor is q.now() at New
	q2, fs2 := newFileQueue(t, path, WithClock(clk.now), opt)
	defer func() { _ = fs2.Close() }()
	q2.Register(newListener("h", "A"))
	if got := q2.PendingByListener()["h"].OldestAge; got != 30*time.Hour {
		t.Errorf("age at replay = %v, want the stamp age 30h", got)
	}
	clk.sleep(10 * time.Hour)
	clk.awakeAdvance(time.Hour)
	if got := q2.PendingByListener()["h"].OldestAge; got != 31*time.Hour {
		t.Errorf("age after sleep + 1h awake = %v, want 31h", got)
	}
}
