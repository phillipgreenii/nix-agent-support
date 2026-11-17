package settle

import (
	"testing"
)

// The gauge refresh must not walk projects/ on every tick, yet must see a
// quarantine directory a removal creates.
func TestGaugeQuarantineDirsWalksRarelyAndAfterARemoval(t *testing.T) {
	s := &Settler{}
	walks := 0
	s.walkQuarantine = func() []string { walks++; return []string{"/q"} }
	for i := 0; i < quarantineRewalkTicks; i++ {
		s.gaugeQuarantineDirs()
	}
	if walks != 1 {
		t.Fatalf("walks = %d over %d calls, want 1", walks, quarantineRewalkTicks)
	}
	s.gaugeQuarantineDirs()
	if walks != 2 {
		t.Fatalf("walks = %d after the rewalk interval, want 2", walks)
	}
	s.invalidateQuarantineDirs()
	s.gaugeQuarantineDirs()
	if walks != 3 {
		t.Fatalf("walks = %d after an invalidation, want 3", walks)
	}
}
