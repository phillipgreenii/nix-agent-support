package supervisor

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-assistants/internal/ladder"
)

var ladderT0 = time.Date(2026, 12, 2, 14, 1, 0, 0, time.UTC)

// fullLadderFile sets every field, so a round trip proves each one is kept.
func fullLadderFile() ladderFile {
	return ladderFile{
		Version: 1, ID: "example-a", SessionID: "6b1c0d9e-0000-4000-8000-000000000001", PID: 4242,
		Kind: "meter", Rung: "interrupt", At: ladderT0, Reason: "context at 80% (178000 of 222222 tokens)",
		Sent: true, Interrupted: true, NudgeIgnored: true, NudgeUndelivered: true, WrittenAt: ladderT0.Add(time.Second),
	}
}

func TestLadderFileRoundTripsWithSent(t *testing.T) {
	dir := t.TempDir()
	want := fullLadderFile()
	if err := writeLadderFile(dir, want); err != nil {
		t.Fatal(err)
	}
	got, err := readLadderFile(dir, "example-a")
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("read back %+v, want %+v", got, want)
	}
	// Sent=false must be written, not dropped: the field has no omitempty.
	want.Sent = false
	if err := writeLadderFile(dir, want); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "ladders", "example-a.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"sent": false`) {
		t.Errorf("file = %s, want an explicit sent: false", data)
	}
}

func TestLadderFileModes(t *testing.T) {
	dir := t.TempDir()
	if err := writeLadderFile(dir, fullLadderFile()); err != nil {
		t.Fatal(err)
	}
	di, err := os.Stat(filepath.Join(dir, "ladders"))
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dir, "ladders", "example-a.json"))
	if err != nil {
		t.Fatal(err)
	}
	if di.Mode().Perm() != 0o700 || fi.Mode().Perm() != 0o600 {
		t.Errorf("modes dir %v file %v, want 0700 and 0600", di.Mode().Perm(), fi.Mode().Perm())
	}
	entries, err := os.ReadDir(filepath.Join(dir, "ladders"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("ladders dir holds %d entries, want only the file (the temporary file is renamed)", len(entries))
	}
}

func TestLadderFileWithoutSentIsOwed(t *testing.T) {
	dir := t.TempDir()
	raw := `{"version":1,"id":"example-a","session_id":"s","pid":7,"kind":"meter","rung":"nudge","at":"2026-12-02T14:01:00Z","reason":"r"}`
	if err := os.MkdirAll(filepath.Join(dir, "ladders"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ladders", "example-a.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := readLadderFile(dir, "example-a")
	if err != nil {
		t.Fatal(err)
	}
	if st := f.state(ladderT0.Add(time.Hour)); !st.Owed || st.Rung != ladder.RungNudge || st.Kind != ladder.KindMeter {
		t.Errorf("state = %+v, want an owed nudge on the meter ladder", st)
	}
}

func TestLadderFileInvalidIsUnreadable(t *testing.T) {
	valid := `{"version":1,"id":"example-a","session_id":"s","pid":7,"kind":"meter","rung":"nudge","at":"2026-12-02T14:01:00Z","reason":"r","sent":true}`
	cases := map[string]string{
		"bad JSON":        `{"version":1,`,
		"wrong version":   strings.Replace(valid, `"version":1`, `"version":2`, 1),
		"wrong id":        strings.Replace(valid, `"id":"example-a"`, `"id":"example-b"`, 1),
		"unknown kind":    strings.Replace(valid, `"kind":"meter"`, `"kind":"other"`, 1),
		"kind none":       strings.Replace(valid, `"kind":"meter"`, `"kind":"none"`, 1),
		"unknown rung":    strings.Replace(valid, `"rung":"nudge"`, `"rung":"flush"`, 1),
		"rung none":       strings.Replace(valid, `"rung":"nudge"`, `"rung":"none"`, 1),
		"zero at":         strings.Replace(valid, `"at":"2026-12-02T14:01:00Z"`, `"at":"0001-01-01T00:00:00Z"`, 1),
		"absent at":       strings.Replace(valid, `"at":"2026-12-02T14:01:00Z",`, ``, 1),
		"not an object":   `[]`,
		"empty file":      ``,
		"version missing": strings.Replace(valid, `"version":1,`, ``, 1),
	}
	if _, err := readLadderFile(t.TempDir(), "example-a"); !errors.Is(err, errNoLadderFile) {
		t.Errorf("no file: err = %v, want errNoLadderFile", err)
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.MkdirAll(filepath.Join(dir, "ladders"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "ladders", "example-a.json"), []byte(raw), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := readLadderFile(dir, "example-a"); err == nil || errors.Is(err, errNoLadderFile) {
				t.Errorf("err = %v, want an unreadable-file error", err)
			}
		})
	}
	// The valid control reads.
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "ladders"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ladders", "example-a.json"), []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readLadderFile(dir, "example-a"); err != nil {
		t.Errorf("the valid control file: %v", err)
	}
}

func TestLadderStateClampsAtToNow(t *testing.T) {
	f := fullLadderFile()
	if st := f.state(ladderT0.Add(-time.Hour)); !st.At.Equal(ladderT0.Add(-time.Hour)) {
		t.Errorf("At = %v, want it clamped to now", st.At)
	}
	if st := f.state(ladderT0.Add(time.Hour)); !st.At.Equal(ladderT0) {
		t.Errorf("At = %v, want it kept", st.At)
	}
}

// Mirrors TestExitRequestRefusesBadID and TestStateHelpersRequireAbsoluteStateDir.
func TestLadderPathRefusesBadIdAndRelativeStateDir(t *testing.T) {
	dir := t.TempDir()
	for _, id := range []string{"", "Example", "a/b", "../x", "a b"} {
		f := fullLadderFile()
		f.ID = id
		if err := writeLadderFile(dir, f); err == nil {
			t.Errorf("write id %q: nil error, want a refusal", id)
		}
		if _, err := readLadderFile(dir, id); err == nil {
			t.Errorf("read id %q: nil error, want a refusal", id)
		}
		if err := removeLadderFile(dir, id); err == nil {
			t.Errorf("remove id %q: nil error, want a refusal", id)
		}
	}
	for _, rel := range []string{"", "state", "./state"} {
		if err := writeLadderFile(rel, fullLadderFile()); err == nil {
			t.Errorf("write state dir %q: nil error, want a refusal", rel)
		}
		if _, err := readLadderFile(rel, "example-a"); err == nil {
			t.Errorf("read state dir %q: nil error, want a refusal", rel)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("state dir holds %d entries after refusals, want none", len(entries))
	}
}

func TestRemoveLadderFile(t *testing.T) {
	dir := t.TempDir()
	if err := removeLadderFile(dir, "example-a"); err != nil {
		t.Errorf("remove with no file: %v, want nil", err)
	}
	if err := writeLadderFile(dir, fullLadderFile()); err != nil {
		t.Fatal(err)
	}
	if err := removeLadderFile(dir, "example-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := readLadderFile(dir, "example-a"); !errors.Is(err, errNoLadderFile) {
		t.Errorf("after remove: err = %v, want errNoLadderFile", err)
	}
}

func TestOwedActionIsTheSameKindOfAction(t *testing.T) {
	cases := []struct {
		st   ladder.State
		want ladder.Action
	}{
		{ladder.State{Kind: ladder.KindMeter, Rung: ladder.RungNudge}, ladder.ActNudge},
		{ladder.State{Kind: ladder.KindDisabled, Rung: ladder.RungInterrupt}, ladder.ActInterrupt},
		{ladder.State{Kind: ladder.KindMeter, Rung: ladder.RungKill}, ladder.ActKill},
		{ladder.State{Kind: ladder.KindExit, Rung: ladder.RungKill}, ladder.ActGracefulStop},
		{ladder.State{Kind: ladder.KindExit, Rung: ladder.RungForceKill}, ladder.ActNone},
		{ladder.State{}, ladder.ActNone},
	}
	for _, c := range cases {
		if got := owedAction(c.st); got != c.want {
			t.Errorf("owedAction(%v %v) = %v, want %v", c.st.Kind, c.st.Rung, got, c.want)
		}
	}
}
