package config

import (
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// DefaultTimeout is the timeout of a hook entry or conflict rule that sets
// none (design section 10.4).
const DefaultTimeout = 10 * time.Minute

// Hook operations and points (design section 12.4).
var (
	operations = []string{"rebase", "land"}
	points     = []string{"post-rebase-fix", "pre-merge-verify"}
)

// oldPoints maps each removed hook key to what replaces it ("" with a
// removal note when nothing does). An old key is a configuration error, never
// mapped (no deprecation window).
var oldPoints = []struct{ key, replacement, note string }{
	{"before", "", "the before hook point was removed"},
	{"after_rebase", "post-rebase-fix", "renamed to post-rebase-fix"},
	{"before_move", "pre-merge-verify", "renamed to pre-merge-verify (it is read-only now; move autofixers to post-rebase-fix)"},
	{"after", "", "the after hook point was removed"},
}

// Hook is one hook entry.
type Hook struct {
	Run           []string          `json:"run"`
	Timeout       time.Duration     `json:"timeout"`
	SkipExitCodes []int             `json:"skip_exit_codes"`
	Cwd           string            `json:"cwd"` // "worktree" or "repo"
	Env           map[string]string `json:"env"`
	// RetryGuard, when set, runs before this entry on a --continue of a stop
	// whose reason was `timeout`; a non-zero exit holds the entry back.
	RetryGuard []string `json:"retry_guard,omitempty"`
	// HostGate, when set, makes the tool wait for the host to be quiet before
	// the entry starts; the entry's own Timeout starts after the gate passes.
	HostGate *HostGate `json:"host_gate,omitempty"`

	// Key and Line locate the entry in its file; they are not part of the
	// configuration in effect (nor of its digest).
	Key  string `json:"-"`
	Line int    `json:"-"`
}

// HostGate is the optional per-entry host-load gate of a hook entry. A zero
// MaxLoad1 or MaxCompressorPct disables that condition; MaxWait is always set.
type HostGate struct {
	// MaxLoad1 is the highest 1-minute load average at which the entry starts.
	MaxLoad1 float64 `json:"max_load1,omitempty"`
	// MaxCompressorPct is the highest share of RAM, in percent, the memory
	// compressor may occupy for the entry to start.
	MaxCompressorPct float64 `json:"max_compressor_pct,omitempty"`
	// MaxWait bounds the wait; past it the run stops host-busy.
	MaxWait time.Duration `json:"max_wait"`
}

// Rule is one conflict rule (or the conflict_default rule, whose Glob is
// empty).
type Rule struct {
	// ID is <layer>:<index>:<glob>, the index being 1-based within the layer.
	ID      string        `json:"id"`
	Layer   string        `json:"layer"`
	Glob    string        `json:"glob"`
	RunPer  string        `json:"run_per"` // "file" or "dir"
	Resolve []string      `json:"resolve"`
	Verify  []string      `json:"verify"`
	Timeout time.Duration `json:"timeout"`

	// Key and Line locate the entry in its file (not part of the digest).
	Key  string `json:"-"`
	Line int    `json:"-"`
}

// Layer names, used in rule ids and in error locations.
const (
	LayerXDGRepo     = "xdg-repo"
	LayerRepoFile    = "repo-file"
	LayerXDGDefaults = "xdg-defaults"
)

// vals holds what one layer sets; nil or empty means "not set here".
type vals struct {
	primary                       *string
	leaseTTL, wait                *time.Duration
	runGitHooks                   *bool
	maxRace, maxConflict, autofix *int
	revalidate                    *string
	hooks                         map[string]map[string][]Hook
	rules                         []Rule
	conflictDefault               *Rule

	// XDG entry only.
	root          string
	rootLine      int
	trust, ignore *bool
}

// namesCommands reports whether the layer names any command (a hook entry,
// a conflict rule or conflict_default).
func (v *vals) namesCommands() bool {
	if v.conflictDefault != nil || len(v.rules) > 0 {
		return true
	}
	for _, pts := range v.hooks {
		for _, hs := range pts {
			if len(hs) > 0 {
				return true
			}
		}
	}
	return false
}

type issue struct {
	key  string
	line int
	msg  string
}

// parser validates one decoded document.
type parser struct {
	layer   string
	lines   map[string]int
	errs    []issue
	unknown []issue
}

func (p *parser) fail(key, format string, a ...any) {
	p.errs = append(p.errs, issue{key: key, line: lineFor(p.lines, key), msg: fmt.Sprintf(format, a...)})
}

func (p *parser) checkKeys(tbl map[string]any, base string, allowed ...string) {
	for k := range tbl {
		ok := false
		for _, a := range allowed {
			if a == k {
				ok = true
				break
			}
		}
		if !ok {
			key := join(base, k)
			p.unknown = append(p.unknown, issue{key: key, line: lineFor(p.lines, key), msg: "unknown key"})
		}
	}
}

func join(base, k string) string {
	if base == "" {
		return k
	}
	return base + "." + k
}

func (p *parser) table(v any, key string) (map[string]any, bool) {
	t, ok := v.(map[string]any)
	if !ok {
		p.fail(key, "must be a table")
	}
	return t, ok
}

func (p *parser) boolean(tbl map[string]any, base, k string) *bool {
	raw, ok := tbl[k]
	if !ok {
		return nil
	}
	b, ok := raw.(bool)
	if !ok {
		p.fail(join(base, k), "must be a boolean")
		return nil
	}
	return &b
}

func (p *parser) integer(tbl map[string]any, base, k string, min int) *int {
	raw, ok := tbl[k]
	if !ok {
		return nil
	}
	n, ok := raw.(int64)
	if !ok || int(n) < min {
		p.fail(join(base, k), "must be an integer >= %d", min)
		return nil
	}
	i := int(n)
	return &i
}

func (p *parser) str(tbl map[string]any, base, k string) (string, bool) {
	raw, ok := tbl[k]
	if !ok {
		return "", false
	}
	s, ok := raw.(string)
	if !ok || s == "" {
		p.fail(join(base, k), "must be a non-empty string")
		return "", false
	}
	return s, true
}

func (p *parser) duration(tbl map[string]any, base, k string) *time.Duration {
	s, ok := p.str(tbl, base, k)
	if !ok {
		return nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		p.fail(join(base, k), "must be a positive duration such as \"30s\" or \"10m\"")
		return nil
	}
	return &d
}

func (p *parser) argv(tbl map[string]any, base, k string) ([]string, bool) {
	raw, ok := tbl[k]
	if !ok {
		return nil, false
	}
	list, ok := raw.([]any)
	if !ok || len(list) == 0 {
		p.fail(join(base, k), "must be a non-empty list of strings")
		return nil, false
	}
	out := make([]string, 0, len(list))
	for _, e := range list {
		s, ok := e.(string)
		if !ok || (len(out) == 0 && s == "") {
			p.fail(join(base, k), "must be a non-empty list of strings")
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

var commonKeys = []string{"run_git_hooks", "max_race_retries", "revalidate", "max_conflict_rounds", "autofix", "hooks", "conflict", "conflict_default"}

// common parses the keys every layer may set. withXDG adds primary and lock.
func (p *parser) common(tbl map[string]any, base string, withXDG bool, extra ...string) *vals {
	v := &vals{}
	allowed := append(append([]string{}, commonKeys...), extra...)
	if withXDG {
		allowed = append(allowed, "primary", "lock")
	}
	p.checkKeys(tbl, base, allowed...)

	v.runGitHooks = p.boolean(tbl, base, "run_git_hooks")
	v.maxRace = p.integer(tbl, base, "max_race_retries", 0)
	v.maxConflict = p.integer(tbl, base, "max_conflict_rounds", 0)
	if s, ok := p.str(tbl, base, "revalidate"); ok {
		switch s {
		case RevalidateNone, RevalidatePaths, RevalidateFull:
			v.revalidate = &s
		default:
			p.fail(join(base, "revalidate"), "must be \"none\", \"paths\" or \"full\"")
		}
	}

	if raw, ok := tbl["autofix"]; ok {
		if t, ok := p.table(raw, join(base, "autofix")); ok {
			p.checkKeys(t, join(base, "autofix"), "attempts")
			v.autofix = p.integer(t, join(base, "autofix"), "attempts", 1)
		}
	}
	if withXDG {
		if s, ok := p.str(tbl, base, "primary"); ok {
			v.primary = &s
		}
		if raw, ok := tbl["lock"]; ok {
			if t, ok := p.table(raw, join(base, "lock")); ok {
				lb := join(base, "lock")
				p.checkKeys(t, lb, "lease_ttl", "wait")
				v.leaseTTL = p.duration(t, lb, "lease_ttl")
				v.wait = p.duration(t, lb, "wait")
			}
		}
	}
	if raw, ok := tbl["hooks"]; ok {
		v.hooks = p.hooks(raw, join(base, "hooks"))
	}
	if raw, ok := tbl["conflict"]; ok {
		list, ok := tableList(raw)
		if !ok {
			p.fail(join(base, "conflict"), "must be an array of tables ([[conflict]])")
		}
		for i, e := range list {
			key := fmt.Sprintf("%s[%d]", join(base, "conflict"), i)
			if r := p.rule(e, key, true); r != nil {
				r.Layer = p.layer
				r.ID = fmt.Sprintf("%s:%d:%s", p.layer, i+1, r.Glob)
				v.rules = append(v.rules, *r)
			}
		}
	}
	if raw, ok := tbl["conflict_default"]; ok {
		key := join(base, "conflict_default")
		if t, ok := p.table(raw, key); ok {
			if r := p.rule(t, key, false); r != nil {
				r.Layer = p.layer
				r.ID = p.layer + ":default"
				v.conflictDefault = r
			}
		}
	}
	return v
}

func (p *parser) hooks(raw any, base string) map[string]map[string][]Hook {
	t, ok := p.table(raw, base)
	if !ok {
		return nil
	}
	p.checkKeys(t, base, operations...)
	out := map[string]map[string][]Hook{}
	for _, op := range operations {
		rawOp, ok := t[op]
		if !ok {
			continue
		}
		ob := join(base, op)
		ot, ok := p.table(rawOp, ob)
		if !ok {
			continue
		}
		p.checkOldPoints(ot, ob)
		allowed := append([]string{}, points...)
		for _, o := range oldPoints {
			allowed = append(allowed, o.key) // reported by checkOldPoints, not as unknown
		}
		p.checkKeys(ot, ob, allowed...)
		for _, pt := range points {
			rawPt, ok := ot[pt]
			if !ok {
				continue
			}
			key := join(ob, pt)
			list, ok := tableList(rawPt)
			if !ok {
				p.fail(key, "must be a list of hook entries")
				continue
			}
			hooks := []Hook{}
			for i, e := range list {
				if h := p.hook(e, fmt.Sprintf("%s[%d]", key, i)); h != nil {
					hooks = append(hooks, *h)
				}
			}
			if out[op] == nil {
				out[op] = map[string][]Hook{}
			}
			out[op][pt] = hooks
		}
	}
	return out
}

// checkOldPoints fails each removed hook key present in ot, naming the
// replacement (or the removal). A table that sets an old key and its
// replacement is named in both.
func (p *parser) checkOldPoints(ot map[string]any, ob string) {
	for _, o := range oldPoints {
		if _, ok := ot[o.key]; !ok {
			continue
		}
		key := join(ob, o.key)
		if o.replacement != "" {
			if _, both := ot[o.replacement]; both {
				p.fail(key, "%s: the table sets both %s and %s; keep only %s", o.note, o.key, o.replacement, o.replacement)
				continue
			}
		}
		p.fail(key, "%s", o.note)
	}
}

// number reads a positive TOML integer or float.
func (p *parser) number(tbl map[string]any, base, k string) (float64, bool) {
	raw, ok := tbl[k]
	if !ok {
		return 0, false
	}
	var f float64
	switch v := raw.(type) {
	case int64:
		f = float64(v)
	case float64:
		f = v
	default:
		p.fail(join(base, k), "must be a positive number")
		return 0, false
	}
	if f <= 0 {
		p.fail(join(base, k), "must be a positive number")
		return 0, false
	}
	return f, true
}

func (p *parser) hostGate(raw any, key string) *HostGate {
	t, ok := p.table(raw, key)
	if !ok {
		return nil
	}
	p.checkKeys(t, key, "max_load1", "max_compressor_pct", "max_wait")
	n := len(p.errs)
	g := &HostGate{}
	g.MaxLoad1, _ = p.number(t, key, "max_load1")
	g.MaxCompressorPct, _ = p.number(t, key, "max_compressor_pct")
	if g.MaxCompressorPct > 100 {
		p.fail(join(key, "max_compressor_pct"), "must be a percentage of RAM, at most 100")
	}
	if _, ok := t["max_wait"]; !ok {
		p.fail(key, "a host_gate needs max_wait")
	} else if d := p.duration(t, key, "max_wait"); d != nil {
		g.MaxWait = *d
	}
	if g.MaxLoad1 == 0 && g.MaxCompressorPct == 0 && len(p.errs) == n {
		p.fail(key, "a host_gate needs max_load1 or max_compressor_pct")
	}
	if len(p.errs) > n {
		return nil
	}
	return g
}

func (p *parser) hook(e map[string]any, key string) *Hook {
	p.checkKeys(e, key, "run", "timeout", "skip_exit_codes", "cwd", "env", "retry_guard", "host_gate")
	h := &Hook{Timeout: DefaultTimeout, Cwd: "worktree", Env: map[string]string{}, Key: key, Line: lineFor(p.lines, key)}
	n := len(p.errs)
	if _, ok := e["run"]; !ok {
		p.fail(key, "a hook entry needs run")
	} else if run, ok := p.argv(e, key, "run"); ok {
		h.Run = run
	}
	if d := p.duration(e, key, "timeout"); d != nil {
		h.Timeout = *d
	}
	if g, ok := p.argv(e, key, "retry_guard"); ok {
		h.RetryGuard = g
	}
	if raw, ok := e["host_gate"]; ok {
		h.HostGate = p.hostGate(raw, join(key, "host_gate"))
	}
	if raw, ok := e["skip_exit_codes"]; ok {
		list, isList := raw.([]any)
		if !isList {
			p.fail(join(key, "skip_exit_codes"), "must be a list of integers")
		}
		for _, c := range list {
			i, ok := c.(int64)
			if !ok {
				p.fail(join(key, "skip_exit_codes"), "must be a list of integers")
				break
			}
			h.SkipExitCodes = append(h.SkipExitCodes, int(i))
		}
	}
	if raw, ok := e["cwd"]; ok {
		s, _ := raw.(string)
		if s != "worktree" && s != "repo" {
			p.fail(join(key, "cwd"), `must be "worktree" or "repo"`)
		} else {
			h.Cwd = s
		}
	}
	if raw, ok := e["env"]; ok {
		t, isTbl := raw.(map[string]any)
		if !isTbl {
			p.fail(join(key, "env"), "must be a table of strings")
		}
		for k, val := range t {
			s, ok := val.(string)
			if !ok {
				p.fail(join(key, "env"), "value of %s must be a string", k)
				continue
			}
			h.Env[k] = s
		}
	}
	if len(p.errs) > n {
		return nil
	}
	return h
}

func (p *parser) rule(e map[string]any, key string, withGlob bool) *Rule {
	allowed := []string{"run_per", "resolve", "verify", "timeout"}
	if withGlob {
		allowed = append(allowed, "glob")
	}
	p.checkKeys(e, key, allowed...)
	r := &Rule{RunPer: "file", Timeout: DefaultTimeout, Key: key, Line: lineFor(p.lines, key)}
	n := len(p.errs)
	if withGlob {
		g, ok := p.str(e, key, "glob")
		switch {
		case !ok && e["glob"] == nil:
			p.fail(key, "a conflict rule needs glob")
		case ok:
			if _, err := path.Match(strings.ReplaceAll(g, "**", "*"), ""); err != nil {
				p.fail(join(key, "glob"), "malformed glob %q", g)
			}
			r.Glob = g
		}
	}
	if _, ok := e["resolve"]; !ok {
		p.fail(key, "a conflict rule needs resolve")
	} else if res, ok := p.argv(e, key, "resolve"); ok {
		r.Resolve = res
	}
	if _, ok := e["verify"]; ok {
		if v, ok := p.argv(e, key, "verify"); ok {
			r.Verify = v
		}
	}
	if raw, ok := e["run_per"]; ok {
		s, _ := raw.(string)
		if s != "file" && s != "dir" {
			p.fail(join(key, "run_per"), `must be "file" or "dir"`)
		} else {
			r.RunPer = s
		}
	}
	if d := p.duration(e, key, "timeout"); d != nil {
		r.Timeout = *d
	}
	if len(p.errs) > n {
		return nil
	}
	return r
}

// xdgDoc is a parsed XDG file.
type xdgDoc struct {
	defaults *vals
	repos    []*vals
}

func decodeTable(src []byte) (map[string]any, *toml.ParseError) {
	var m map[string]any
	if _, err := toml.Decode(string(src), &m); err != nil {
		var pe toml.ParseError
		if e, ok := err.(toml.ParseError); ok {
			pe = e
		} else {
			pe = toml.ParseError{Message: err.Error()}
		}
		return nil, &pe
	}
	return m, nil
}

// parseXDG validates the XDG file. Unknown keys are errors there.
func parseXDG(src []byte) (*xdgDoc, []issue) {
	m, perr := decodeTable(src)
	if perr != nil {
		return nil, []issue{{line: perr.Position.Line, msg: perr.Message}}
	}
	p := &parser{layer: LayerXDGDefaults, lines: scanLines(src)}
	p.checkKeys(m, "", "defaults", "repo")
	doc := &xdgDoc{defaults: &vals{}}
	if raw, ok := m["defaults"]; ok {
		if t, ok := p.table(raw, "defaults"); ok {
			doc.defaults = p.common(t, "defaults", true)
		}
	}
	if raw, ok := m["repo"]; ok {
		list, ok := tableList(raw)
		if !ok {
			p.fail("repo", "must be an array of tables ([[repo]])")
		}
		p.layer = LayerXDGRepo
		for i, t := range list {
			base := fmt.Sprintf("repo[%d]", i)
			v := p.common(t, base, true, "root", "trust_repo_config", "ignore_repo_config")
			v.trust = p.boolean(t, base, "trust_repo_config")
			v.ignore = p.boolean(t, base, "ignore_repo_config")
			v.rootLine = lineFor(p.lines, join(base, "root"))
			if s, ok := p.str(t, base, "root"); ok {
				v.root = s
			} else if t["root"] == nil {
				p.fail(base, "a [[repo]] entry needs root")
			}
			doc.repos = append(doc.repos, v)
		}
	}
	return doc, append(p.errs, p.unknown...)
}

// parseRepoFile validates the repo file. Unknown keys are returned apart:
// they are warnings there.
func parseRepoFile(src []byte) (v *vals, errs, unknown []issue) {
	m, perr := decodeTable(src)
	if perr != nil {
		return nil, []issue{{line: perr.Position.Line, msg: perr.Message}}, nil
	}
	p := &parser{layer: LayerRepoFile, lines: scanLines(src)}
	v = p.common(m, "", false)
	return v, p.errs, p.unknown
}

// tableList accepts both an array of tables and an array of inline tables.
func tableList(raw any) ([]map[string]any, bool) {
	switch l := raw.(type) {
	case []map[string]any:
		return l, true
	case []any:
		out := make([]map[string]any, 0, len(l))
		for _, e := range l {
			m, ok := e.(map[string]any)
			if !ok {
				return nil, false
			}
			out = append(out, m)
		}
		return out, true
	}
	return nil, false
}
