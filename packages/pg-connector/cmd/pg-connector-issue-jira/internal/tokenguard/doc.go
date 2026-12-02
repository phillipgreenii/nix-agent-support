// Package tokenguard owns the Jira token lifecycle and the degraded flag of
// the daemon. The Guard is a Guard/Decorator collaborator of origin.Runner
// (it implements origin.Refresher): it reads the login keychain once at
// Start, hands the token to pjira through the tokenfile Store, re-pulls it
// only when pjira answers 401 (or the token file vanished), and degrades the
// daemon when the keychain holds the token Jira already rejected.
//
// A degraded token_rejected is rechecked, not latched until a restart: 5, 15
// and 60 minutes after the latch, then hourly, the guard re-reads the keychain
// (a rotated token is picked up), writes the file and makes one authenticated
// probe through the origin runner (so the request rate cap applies). A probe
// that succeeds clears the degraded state; one that fails keeps it and the
// next probe is scheduled. Each probe is logged (attempt, result, next probe
// time). A keychain read error degrades with token_unavailable and is retried
// after 1, 2 and 5 minutes, then waits for a restart; token_file has no timer
// of its own (the daemon's keepalive retries it). Neither shares the probe
// mechanism: their cause is local, not a token Jira refused.
//
// The Guard keeps only SHA-256 digests of the token (last written, last
// rejected), never the token itself. Neither the token nor a digest is ever
// logged, returned, recorded or passed in argv.
package tokenguard
