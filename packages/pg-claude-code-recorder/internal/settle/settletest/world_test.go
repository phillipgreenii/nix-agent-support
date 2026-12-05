package settletest

import "testing"

func TestEffectLogSnapshotIsACopyInAppendOrder(t *testing.T) {
	var l EffectLog
	l.Append(Call{Port: "a", Method: "one"})
	l.Append(Call{Port: "b", Method: "two"})
	got := l.Snapshot()
	if len(got) != 2 || got[0].Method != "one" || got[1].Method != "two" {
		t.Fatalf("snapshot %+v", got)
	}
	got[0].Method = "changed"
	l.Append(Call{Port: "c", Method: "three"})
	again := l.Snapshot()
	if len(again) != 3 || again[0].Method != "one" {
		t.Fatalf("log changed through a snapshot: %+v", again)
	}
}
