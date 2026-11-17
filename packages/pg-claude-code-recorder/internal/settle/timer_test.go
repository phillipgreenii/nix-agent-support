package settle

import "testing"

func TestTickWithRemovalOffNeverCallsTheTimer(t *testing.T) {
	calls := 0
	e := newEnvWith(t, false, func(e *env) {
		e.extra = func(c *Config) { c.Timer = func(step func() error) error { calls++; return step() } }
	})
	e.tick()
	if calls != 0 {
		t.Fatalf("Timer calls = %d, want 0", calls)
	}
}
