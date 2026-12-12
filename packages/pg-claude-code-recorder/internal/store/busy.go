package store

import "strings"

// IsBusy reports whether err is a SQLite busy or locked error: another
// connection held the lock for longer than the busy timeout, so nothing was
// wrong with the data and the same write can be tried again later.
func IsBusy(err error) bool {
	if err == nil {
		return false
	}
	m := err.Error()
	for _, k := range []string{"database is locked", "SQLITE_BUSY", "SQLITE_LOCKED"} {
		if strings.Contains(m, k) {
			return true
		}
	}
	return false
}
