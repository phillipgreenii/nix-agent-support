package cmddesc

import (
	"strings"
)

// SSHAuthSep joins the entries of Effect.SSHUsers and Effect.SSHOptions (NUL,
// the same Effect-stays-comparable convention as Effect.CWDs).
const SSHAuthSep = "\x00"

// sshAuthFacts collects the two facts an ssh/scp connection carries that the
// operator's user and password-option policy (effectpolicy.SSHAuthPolicy)
// judges, from the leaf's own argv.
//
// Which spellings name the login user (ssh(1), OpenSSH 10.5p1):
//   - `-l login_name` (ssh only: scp(1)'s `-l limit` is a bandwidth cap, so scp
//     never reads it as a user);
//   - `-o User=name`, `-oUser=name` and the blank form `-o "User name"`
//     (ssh_config(5): keywords are case-insensitive, and the option may be
//     given as `keyword=argument` or `keyword argument`);
//   - `user@host` in the destination operand (ssh), or in each remote
//     `[user@]host:path` / `scp://user@host/path` operand (scp).
//
// Every -o option is recorded as lower-cased `key=value` so a configured
// password pattern (`passwordauthentication=yes`) is a plain substring test.
// Users are lower-cased (the legacy rule compared them case-insensitively) and
// de-duplicated in first-seen order. isSCP selects scp's operand shape.
func (st *interpState) sshAuthFacts(isSCP bool) (users, options []string) {
	seenUser := map[string]bool{}
	addUser := func(u string) {
		u = strings.ToLower(strings.TrimSpace(u))
		if u == "" || seenUser[u] {
			return
		}
		seenUser[u] = true
		users = append(users, u)
	}
	for _, op := range st.ops {
		if op.positional {
			continue
		}
		switch op.flag {
		case "-l":
			if !isSCP {
				addUser(stripWordQuotes(op.tok))
			}
		case "-o":
			key, val := splitOptionPair(op.tok, "ssh-config")
			key = strings.ToLower(strings.TrimSpace(key))
			val = strings.ToLower(strings.TrimSpace(val))
			if key == "user" {
				addUser(val)
			}
			options = append(options, key+"="+val)
		}
	}
	pos := st.positionals()
	if isSCP {
		for _, p := range pos {
			if scpOperandIsRemote(p.tok) {
				addUser(userOfAuthority(scpRemoteAuthority(p.tok)))
			}
		}
	} else if len(pos) > 0 {
		addUser(userOfAuthority(sshAuthority(pos[0].tok)))
	}
	return users, options
}

// sshAuthority returns the authority part of an ssh destination: the text
// itself, or for an `ssh://[user@]host[:port]/` URI the text between the
// scheme and the first `/`.
func sshAuthority(tok string) string {
	rest := tok
	if i := strings.Index(rest, "://"); i >= 0 {
		rest = rest[i+3:]
	}
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[:i]
	}
	return rest
}

// scpRemoteAuthority returns the `[user@]host` part of a remote scp operand.
func scpRemoteAuthority(tok string) string {
	if rest, ok := strings.CutPrefix(tok, "scp://"); ok {
		if i := strings.IndexByte(rest, '/'); i >= 0 {
			rest = rest[:i]
		}
		return rest
	}
	if i := strings.IndexByte(tok, ':'); i >= 0 {
		return tok[:i]
	}
	return tok
}

// userOfAuthority returns the user of a `[user@]host` authority ("" when none).
func userOfAuthority(auth string) string {
	if i := strings.LastIndexByte(auth, '@'); i > 0 {
		return auth[:i]
	}
	return ""
}
