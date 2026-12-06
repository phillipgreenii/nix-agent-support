package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const tornTail = `{"seq":999,"t":`

// formatFixture is a closed state directory with records, a torn journal tail
// and a hand-made index.db-wal (Close checkpoints the real one away).
func formatFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	s := open(t, dir)
	seed(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(dir, JournalName), os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(tornTail); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, DBName+"-wal"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func writeFormat(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, JournalFormatName), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func fileSum(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%d:%x", len(b), sha256.Sum256(b))
}

// listing is the directory's entry names without the lock file.
func listing(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		if e.Name() != LockName {
			out = append(out, e.Name())
		}
	}
	return out
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestOpenRefusesNewerJournalFormatBeforeTouchingState(t *testing.T) {
	ctx := context.Background()
	dir := formatFixture(t)
	writeFormat(t, dir, "2\n")
	files := []string{JournalName, DBName, DBName + "-wal"}
	before := map[string]string{}
	for _, n := range files {
		before[n] = fileSum(t, filepath.Join(dir, n))
	}
	names := listing(t, dir)

	// The second pass shows the refusal released the lock.
	for pass := 1; pass <= 2; pass++ {
		s, err := OpenCtx(ctx, dir, Options{FreeBytes: ampleFreeBytes, Rebuild: true})
		if err == nil {
			_ = s.Close()
			t.Fatalf("pass %d: open succeeded", pass)
		}
		var newer *JournalNewerError
		if !errors.As(err, &newer) || newer.Found != 2 || newer.Known != 1 || newer.Raw != "" {
			t.Fatalf("pass %d: err = %#v", pass, err)
		}
		want := "state directory " + dir + ": journal.format says format 2; this binary reads formats up to 1"
		if err.Error() != want {
			t.Fatalf("message %q, want %q", err.Error(), want)
		}
	}
	for _, n := range files {
		if got := fileSum(t, filepath.Join(dir, n)); got != before[n] {
			t.Errorf("%s changed: %s -> %s", n, before[n], got)
		}
	}
	for _, n := range []string{DBName + ".pre-rebuild", DBName + ".corrupt"} {
		if exists(filepath.Join(dir, n)) {
			t.Errorf("%s exists", n)
		}
	}
	if got := listing(t, dir); !slices.Equal(got, names) {
		t.Errorf("listing %v, want %v", got, names)
	}

	// Negative control: without the file the same open does cut the tail and
	// set index.db aside.
	ctl := formatFixture(t)
	jpath := filepath.Join(ctl, JournalName)
	s, err := OpenCtx(ctx, ctl, Options{FreeBytes: ampleFreeBytes, Rebuild: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	b, err := os.ReadFile(jpath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), tornTail) || s.TornBytes != int64(len(tornTail)) {
		t.Fatalf("control: torn tail not cut (torn %d)", s.TornBytes)
	}
	if !exists(filepath.Join(ctl, DBName+".pre-rebuild")) {
		t.Fatal("control: no index.db.pre-rebuild")
	}
}

func TestOpenRefusesNewerJournalFormatBeforeDDL(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, JournalName), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	writeFormat(t, dir, "2")
	var newer *JournalNewerError
	if _, err := Open(dir, Options{}); !errors.As(err, &newer) {
		t.Fatalf("err = %v, want JournalNewerError", err)
	}
	for _, n := range []string{DBName, CopiesDir, ArchivesDir} {
		if exists(filepath.Join(dir, n)) {
			t.Errorf("%s was created", n)
		}
	}
}

func TestJournalFormatTable(t *testing.T) {
	const (
		opens = iota
		newer
		unparsable
	)
	long := strings.Repeat("1", 40)
	for _, c := range []struct {
		name    string
		content *string
		want    int
		found   int
		raw     string
	}{
		{name: "absent", want: opens},
		{name: "1", content: new("1"), want: opens},
		{name: "1 newline", content: new("1\n"), want: opens},
		{name: "2", content: new("2"), want: newer, found: 2},
		{name: "123456789", content: new("123456789"), want: newer, found: 123456789},
		{name: "empty", content: new(""), want: unparsable},
		{name: "0", content: new("0"), want: unparsable, raw: "0"},
		{name: "-1", content: new("-1"), want: unparsable, raw: "-1"},
		{name: "+1", content: new("+1"), want: unparsable, raw: "+1"},
		{name: "01", content: new("01"), want: unparsable, raw: "01"},
		{name: "leading space", content: new(" 1"), want: unparsable, raw: " 1"},
		{name: "two newlines", content: new("1\n\n"), want: unparsable, raw: "1\n\n"},
		{name: "abc", content: new("abc"), want: unparsable, raw: "abc"},
		{name: "10 digits", content: new("1234567890"), want: unparsable, raw: "1234567890"},
		{name: "40 bytes", content: new(long), want: unparsable, raw: long[:33]},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if c.content != nil {
				writeFormat(t, dir, *c.content)
			}
			s, err := Open(dir, Options{})
			if err == nil {
				_ = s.Close()
			}
			if c.want == opens {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var e *JournalNewerError
			if !errors.As(err, &e) {
				t.Fatalf("err = %v, want JournalNewerError", err)
			}
			if e.Found != c.found || e.Known != JournalFormat || e.Raw != c.raw || e.Unparsable() != (c.want == unparsable) {
				t.Fatalf("got %#v", e)
			}
			if got := strings.Contains(err.Error(), JournalUnparsableText); got != (c.want == unparsable) {
				t.Fatalf("message %q", err.Error())
			}
		})
	}
	t.Run("directory", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, JournalFormatName), 0o700); err != nil {
			t.Fatal(err)
		}
		s, err := Open(dir, Options{})
		if err == nil {
			_ = s.Close()
			t.Fatal("open succeeded")
		}
		var e *JournalNewerError
		if errors.As(err, &e) || !strings.HasPrefix(err.Error(), JournalFormatName+": ") {
			t.Fatalf("err = %v, want a plain wrapped error", err)
		}
	})
}
