package client

import (
	"errors"
	"testing"
)

func TestHasReason_ReasonFirstThenLegacyPrefix(t *testing.T) {
	cases := []struct {
		name, reason, message string
		want                  bool
	}{
		{"reason present", ReasonCursorExpired, "no prefix at all", true},
		{"reason present and different wins over a matching prefix", ReasonMigrating, "cursor_expired: x", false},
		{"reason absent falls back to the prefix", "", "cursor_expired: the position 3", true},
		{"reason absent and no prefix", "", "something else", false},
	}
	for _, c := range cases {
		if got := HasReason(c.reason, c.message, ReasonCursorExpired); got != c.want {
			t.Errorf("%s: HasReason = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestErrorHasReason(t *testing.T) {
	if !ErrorHasReason(NewExitError(nil, 3, []byte(`{"error":{"code":"unavailable","message":"m","reason":"migrating"}}`)), ReasonMigrating) {
		t.Error("typed reason not read")
	}
	if !ErrorHasReason(NewExitError(nil, 3, []byte(`{"error":{"code":"unavailable","message":"migrating: copying"}}`)), ReasonMigrating) {
		t.Error("legacy prefix fallback not applied")
	}
	if ErrorHasReason(errors.New("x"), ReasonMigrating) {
		t.Error("a foreign error has no reason")
	}
}
