package corpus

import (
	"encoding/json"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/closekind"
)

// The closed-PR fixtures classify as their names say under the corpus
// configuration; only the auto-timeout one reads as auto-closed.
func TestClosedFixturesCloseKind(t *testing.T) {
	want := map[string]string{
		"pr-closed-auto-timeout": closekind.KindAutoTimeout,
		"pr-closed-operator":     closekind.KindOperator,
		"pr-closed-merged":       closekind.KindMerged,
		"pr-closed-unknown":      closekind.KindUnknown,
	}
	fxs, err := Fixtures()
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, fx := range fxs {
		kind, ok := want[fx.Name]
		if !ok {
			continue
		}
		seen++
		var f struct {
			PRShow json.RawMessage `json:"pr_show"`
		}
		if err := json.Unmarshal(fx.Payload, &f); err != nil {
			t.Fatal(err)
		}
		if got := closekind.Of(f.PRShow, Config().AutoCloseBotRules).Kind; got != kind {
			t.Errorf("%s: close kind %q, want %q", fx.Name, got, kind)
		}
	}
	if seen != len(want) {
		t.Errorf("found %d of %d closed fixtures", seen, len(want))
	}
}
