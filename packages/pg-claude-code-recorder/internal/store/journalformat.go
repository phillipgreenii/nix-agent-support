package store

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
)

// JournalFormatName is the file in the state directory that names the journal's
// format version. Its grammar is fixed for every future version, so every binary
// can read it: the whole file matches ^[1-9][0-9]{0,8}\n?$. A writer MUST
// replace it atomically (temp file, fsync, rename, fsync of the directory).
// This binary only reads it.
const JournalFormatName = "journal.format"

// JournalFormat is the newest journal format this binary reads. A state
// directory with no JournalFormatName file holds format 1.
const JournalFormat = 1

// JournalUnparsableText is the part of a JournalNewerError message that only
// the unparsable-file case carries, so a caller holding just the message can
// tell the two cases apart.
const JournalUnparsableText = JournalFormatName + " holds "

// journalFormatReadLimit bounds the read; a longer file is unparsable.
const journalFormatReadLimit = 33

var journalFormatRE = regexp.MustCompile(`^[1-9][0-9]{0,8}\n?$`)

// JournalNewerError refuses a state directory whose journal this binary cannot
// show it understands: JournalFormatName names a newer format (Found), or does
// not parse (Found 0, Raw holds the bytes read).
type JournalNewerError struct {
	Found int
	Known int
	Raw   string
	// Dir is the state directory.
	Dir string
}

// Unparsable reports whether the file did not parse, as opposed to naming a
// newer format.
func (e *JournalNewerError) Unparsable() bool { return e.Found == 0 }

// File is the path of the refused format file.
func (e *JournalNewerError) File() string { return filepath.Join(e.Dir, JournalFormatName) }

func (e *JournalNewerError) Error() string {
	if e.Unparsable() {
		return fmt.Sprintf("state directory %s: %s%q, which is not a valid format version", e.Dir, JournalUnparsableText, e.Raw)
	}
	return fmt.Sprintf("state directory %s: %s says format %d; this binary reads formats up to %d", e.Dir, JournalFormatName, e.Found, e.Known)
}

// checkJournalFormat refuses a state directory written in a newer journal
// format. It only reads, and MUST run before anything that changes the journal
// or index.db: an older binary would cut or set aside what a newer one wrote.
func checkJournalFormat(dir string) error {
	f, err := os.Open(filepath.Join(dir, JournalFormatName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s: %w", JournalFormatName, err)
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, journalFormatReadLimit))
	if err != nil {
		return fmt.Errorf("%s: %w", JournalFormatName, err)
	}
	refused := &JournalNewerError{Known: JournalFormat, Dir: dir}
	if !journalFormatRE.Match(b) {
		refused.Raw = string(b)
		return refused
	}
	if b[len(b)-1] == '\n' {
		b = b[:len(b)-1]
	}
	n, err := strconv.Atoi(string(b))
	if err != nil {
		return fmt.Errorf("%s: %w", JournalFormatName, err)
	}
	if n > JournalFormat {
		refused.Found = n
		return refused
	}
	return nil
}
