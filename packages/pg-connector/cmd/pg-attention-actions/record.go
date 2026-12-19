package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	rotateBytes     = 1 << 20   // rotate runs.jsonl once it exceeds 1 MiB
	lastOutputBytes = 256 << 10 // last-output files keep the last 256 KiB
	notifyBodyMax   = 240       // characters of a notification body
	notifyLines     = 5         // output lines of a notification body
	notifyTimeout   = 30 * time.Second
)

// auditLine is one JSON line of runs.jsonl. The log is advisory.
type auditLine struct {
	TS         string `json:"ts"`
	ActionID   string `json:"action_id"`
	Client     string `json:"client"`
	Human      bool   `json:"human"`
	Outcome    string `json:"outcome"`
	Reason     string `json:"reason,omitempty"`
	Exit       *int   `json:"exit"`
	DurationMS int64  `json:"duration_ms"`
}

// stateDir is ${XDG_STATE_HOME:-$HOME/.local/state}/pg-attention-actions,
// read from the caller's environment like the menubar does.
func defaultStateDir() string {
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, "pg-attention-actions")
}

// recordRun appends the audit line and, when lastOutput is non-nil, saves it
// as last-output/<id>.txt. Both happen under one exclusive lock on
// runs.jsonl.lock; the rotation check precedes the append, and the saved file
// goes through a temporary file and a rename.
func recordRun(dir string, line auditLine, lastOutput []byte) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "runs.jsonl.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer func() { _ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN) }()

	log := filepath.Join(dir, "runs.jsonl")
	if fi, err := os.Stat(log); err == nil && fi.Size() > rotateBytes {
		if err := os.Rename(log, log+".1"); err != nil {
			return err
		}
	}
	b, err := json.Marshal(line)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(log, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	_, werr := f.Write(append(b, '\n'))
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return werr
	}
	if lastOutput == nil {
		return nil
	}
	lo := filepath.Join(dir, "last-output")
	if err := os.MkdirAll(lo, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(lo, ".tmp-*")
	if err != nil {
		return err
	}
	_, werr = tmp.Write(lastOutput)
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(tmp.Name())
		return werr
	}
	if err := os.Rename(tmp.Name(), filepath.Join(lo, line.ActionID+".txt")); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}

// tailBuf keeps the last max bytes written to it.
type tailBuf struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func (t *tailBuf) add(p []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = append([]byte(nil), t.buf[len(t.buf)-t.max:]...)
	}
}

func (t *tailBuf) bytes() []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]byte(nil), t.buf...)
}

// teeWriter copies to dst and records into the shared tail.
type teeWriter struct {
	dst  io.Writer
	tail *tailBuf
}

func (w teeWriter) Write(p []byte) (int, error) {
	n, err := w.dst.Write(p)
	w.tail.add(p[:n])
	return n, err
}

// notifyBody is the outcome word followed by the tail of the child's output:
// at most five lines, the whole body at most 240 characters (the end of the
// output is kept).
func notifyBody(outcome string, output []byte) string {
	text := strings.TrimRight(string(output), "\r\n")
	if strings.TrimSpace(text) == "" {
		return outcome
	}
	lines := strings.Split(text, "\n")
	if len(lines) > notifyLines {
		lines = lines[len(lines)-notifyLines:]
	}
	tail := strings.Join(lines, "\n")
	prefix := outcome + ": "
	budget := notifyBodyMax - utf8.RuneCountInString(prefix)
	if r := []rune(tail); len(r) > budget {
		tail = string(r[len(r)-budget:])
	}
	return prefix + tail
}

// notifyFunc posts one notification through the registry's notifier. It
// follows the Hermes module's invocation of pg-osx-notify:
// <notifier> post --title T --body B --id ID --group G --source S.
type notifyFunc func(notifier, id, title, body string) error

func execNotify(notifier, id, title, body string) error {
	ctx, cancel := context.WithTimeout(context.Background(), notifyTimeout)
	defer cancel()
	cmd := osexec.CommandContext(ctx, notifier, "post", "--source", "pg-attention-actions",
		"--group", "attention", "--id", id, "--title", title, "--body", body)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(out.String()))
	}
	return nil
}

func fileIsTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}
