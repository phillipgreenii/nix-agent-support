// Package pggwmconfig reads the part of the pg-gwm configuration the approver
// needs: which repositories pg-gwm manages (keyed by the real path of the main
// checkout) and each one's standing worktree exceptions, plus the filesystem
// lookup of the main checkout that encloses a directory.
//
// It reads the configuration file directly rather than running `pg-gwm config
// check`: the hook runs on every call and a subprocess per judgment is not
// affordable, and the file is the single source either path would read. The
// reader understands exactly the two shapes it needs ([repos."<key>"] headers
// and [[repos."<key>".exceptions]] tables with string keys); everything else is
// ignored, so a new pg-gwm key can never make it misjudge a repository. It is
// hand-rolled rather than a TOML library so the binary gains no new module
// dependency for two header shapes.
//
// The parser and glob matcher mirror internal/rules/pggwmworktree (the legacy
// rule, which stays until the cutover removes the legacy chain).
package pggwmconfig

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// DefaultPath mirrors pg-gwm's config.DefaultPath: $XDG_CONFIG_HOME/pg-gwm/
// config.toml, else $HOME/.config/pg-gwm/config.toml, with the variables read
// through getenv.
func DefaultPath(getenv func(string) string) string {
	if x := getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "pg-gwm", "config.toml")
	}
	home := getenv("HOME")
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	return filepath.Join(home, ".config", "pg-gwm", "config.toml")
}

var (
	// [repos."/path"] or [repos.'/path'], optionally followed by an unrelated
	// sub-key (never "exceptions") which this reader ignores.
	repoHeaderRE = regexp.MustCompile(`^\[\s*repos\s*\.\s*("(?:[^"\\]|\\.)*"|'[^']*')\s*\]\s*(#.*)?$`)
	// [[repos."/path".exceptions]]
	excHeaderRE = regexp.MustCompile(`^\[\[\s*repos\s*\.\s*("(?:[^"\\]|\\.)*"|'[^']*')\s*\.\s*exceptions\s*\]\]\s*(#.*)?$`)
	keyValRE    = regexp.MustCompile(`^([A-Za-z0-9_-]+)\s*=\s*("(?:[^"\\]|\\.)*"|'[^']*')\s*(#.*)?$`)
)

func unquoteTOML(s string) string {
	if strings.HasPrefix(s, "'") {
		return strings.Trim(s, "'")
	}
	if u, err := strconv.Unquote(s); err == nil {
		return u
	}
	return strings.Trim(s, `"`)
}

// Load reads the configuration at path and returns, for each managed
// repository (the real path of its main checkout), its standing-exception path
// globs. A repository with no exceptions maps to an empty list. A missing file
// is an empty configuration (no repository is managed); an unreadable one is an
// error and the caller decides how to fail (the approver fails open).
func Load(path string) (map[string][]string, error) {
	repos := map[string][]string{}
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return repos, nil
		}
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var curKey string
	inException := false
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			inException = false
			if m := excHeaderRE.FindStringSubmatch(line); m != nil {
				curKey = RealPath(unquoteTOML(m[1]))
				if _, ok := repos[curKey]; !ok {
					repos[curKey] = []string{}
				}
				inException = true
				continue
			}
			if m := repoHeaderRE.FindStringSubmatch(line); m != nil {
				curKey = RealPath(unquoteTOML(m[1]))
				if _, ok := repos[curKey]; !ok {
					repos[curKey] = []string{}
				}
				continue
			}
			// Any other table: not ours.
			curKey = ""
			continue
		}
		if !inException {
			continue
		}
		if m := keyValRE.FindStringSubmatch(line); m != nil && m[1] == "path" {
			if v := unquoteTOML(m[2]); v != "" {
				repos[curKey] = append(repos[curKey], v)
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return repos, nil
}

// RealPath resolves symlinks, falling back to the cleaned path.
func RealPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// Match reports whether p is covered by the exception path or glob, using
// pg-gwm's glob semantics: "*" within one element, "**" across elements, "?"
// one character.
func Match(glob, p string) bool {
	if glob == "" {
		return false
	}
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(glob); i++ {
		switch c := glob[i]; c {
		case '*':
			if i+1 < len(glob) && glob[i+1] == '*' {
				b.WriteString(".*")
				i++
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("$")
	re, err := regexp.Compile(b.String())
	return err == nil && re.MatchString(p)
}

// MainCheckout returns the real path of the main checkout that encloses dir,
// reading only the filesystem (no git subprocess): walk up to the first `.git`;
// a directory is the main checkout itself, a `gitdir:` file belongs to a linked
// worktree whose commondir names the main `.git`. dir need not exist (the walk
// starts at its nearest existing ancestor). ok is false outside any repository.
func MainCheckout(dir string) (string, bool) {
	if dir == "" {
		return "", false
	}
	d, err := filepath.Abs(dir)
	if err != nil {
		return "", false
	}
	for {
		gi := filepath.Join(d, ".git")
		if st, err := os.Lstat(gi); err == nil {
			if st.IsDir() {
				return RealPath(d), true
			}
			return mainFromLinked(d, gi)
		}
		parent := filepath.Dir(d)
		if parent == d {
			return "", false
		}
		d = parent
	}
}

func mainFromLinked(worktree, gitFile string) (string, bool) {
	b, err := os.ReadFile(gitFile)
	if err != nil {
		return "", false
	}
	gd, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir:")
	if !ok {
		return "", false
	}
	gd = strings.TrimSpace(gd)
	if !filepath.IsAbs(gd) {
		gd = filepath.Join(worktree, gd)
	}
	common := gd
	if cb, err := os.ReadFile(filepath.Join(gd, "commondir")); err == nil {
		c := strings.TrimSpace(string(cb))
		if !filepath.IsAbs(c) {
			c = filepath.Join(gd, c)
		}
		common = filepath.Clean(c)
	}
	if filepath.Base(common) != ".git" {
		return "", false
	}
	return RealPath(filepath.Dir(common)), true
}
