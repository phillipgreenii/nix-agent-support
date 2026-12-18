package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/phillipgreenii/x/exitcode"
	"github.com/spf13/cobra"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/matter"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/ticketkey"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/pkg/deskapi"
)

// The `pg-desk matter` command group and what its verbs share: the group,
// the exit-code vocabulary and the one-line refusal, ref parsing, the
// configuration and store opens, the group lock and the output
// (docs/behavior/pg-desk/matter.md). The writing verbs live in
// matter_write.go.
//
// Telemetry: the matter verbs emit nothing over OpenTelemetry or Prometheus;
// their record is the change log (INV-MATTER-57).

// matterLockTimeout is the wait for the matter group lock (the store's
// default, 5 seconds); tests shorten it.
var matterLockTimeout = store.LockDefaultTimeout

// matterNow is the clock of every matter write; tests replace it.
var matterNow = func() string { return time.Now().UTC().Format(time.RFC3339) }

// matterConfigLoad loads the configuration of a matter verb. It is
// config.Load WITHOUT the global --repo selection: every matter lives under
// the first repos[] entry, and --repo does not move a matter verb's reads or
// writes (INV-MATTER-7). Tests replace it.
var matterConfigLoad = func(ctx context.Context) (*config.Config, error) { return config.Load(ctx) }

// The change-record kinds of the matter verbs.
const (
	matterKindCreated  = "matter_created"
	matterKindUpdated  = "matter_updated"
	matterKindClosed   = "matter_closed"
	matterKindReopened = "matter_reopened"
)

const matterFlagJSON = "json"

// newMatterCmd builds the `pg-desk matter` group with its verbs. Run bare it
// prints its help.
func newMatterCmd() *cobra.Command {
	g := &cobra.Command{
		Use:   "matter",
		Short: "Record a piece of work and link the items it spreads over",
		Long: `A matter is the record of one thing the operator works on: a title, a little
metadata and typed links to the pull requests, issues and threads of the work.
pg-desk owns it: only these verbs change one.

A matter is named as 17, matter:17 or MATTER:17. Every verb takes --json (or
PG_DESK_OUTPUT=json); show and every writing verb answer with the matter's
pg-desk.matter/v1 document, and a writing verb adds changes[], one {ref,
result} per ref or field it named. Adding what is already there reports
already_present and exits 0; a closed matter refuses every write but reopen.
show, list and history read the store offline and write nothing.

` + matterExitHelp(matterGroupExits, exitcode.Usage, exitcode.Unavailable, exitcode.NotFound, exitcode.Config, exitcode.Busy, exitcode.Conflict),
		Example: `  pg-desk matter create --title "Retry flaky client calls" --add-tag reliability --add pr:123
  pg-desk matter add 17 thread:C1/1.5
  pg-desk matter show 17
  pg-desk matter list --member pr:123
  pg-desk matter relate 17 4
  pg-desk matter close 17 --reason shipped`,
		Args:          matterUsageArgs(cobra.NoArgs),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE:          func(cmd *cobra.Command, args []string) error { return cmd.Help() },
	}
	g.AddCommand(
		newMatterShowCmd(),
		newMatterListCmd(),
		newMatterHistoryCmd(),
		newMatterCreateCmd(),
		newMatterUpdateCmd(),
		newMatterAddCmd(),
		newMatterRemoveCmd(),
		newMatterRelateCmd(),
		newMatterUnrelateCmd(),
		newMatterCloseCmd(),
		newMatterReopenCmd(),
		newMatterExportCmd(),
		newMatterImportCmd(),
	)
	return g
}

// matterExitLines maps an exit code to its help line.
type matterExitLines map[int]string

// matterGroupExits is the group help's line of each exit code: the meaning
// of the code across all the verbs.
var matterGroupExits = matterExitLines{
	exitcode.OK:          "done, including an add of something already present on an open matter",
	exitcode.Error:       "an unexpected error",
	exitcode.Usage:       "usage: a bad or missing flag, a malformed ref, tag, title or URL, a pull request outside the primary repository",
	exitcode.Unavailable: "unavailable: the store cannot be opened (for show, list, history and export also a store that does not exist yet), or an export output cannot be written",
	exitcode.NotFound:    "not found: a matter or a matter target with no row, or a value to remove that is not there",
	exitcode.Config:      "config: the configuration cannot be loaded, or no actor for create, close or a --note (set it or pass --actor)",
	exitcode.Busy:        "busy: the matter lock, or the store's write lock, stayed held past the wait; nothing was written, retry once",
	exitcode.Conflict:    "conflict: a write to a closed matter (a call that changes only a note excepted), a parent cycle or a closed parent, a source-only member",
}

// The lines each verb's help gives, so a verb lists only the causes it can
// have (an exit 7 names --actor only on the verbs that take it, and a read's
// exit 3 names the missing store).
var (
	// matterWriteExits are the writing verbs' lines.
	matterWriteExits = matterExitLines{
		exitcode.OK:          "done, including an add of something already present on an open matter",
		exitcode.Error:       "an unexpected error",
		exitcode.Usage:       "usage: a bad or missing flag, a malformed ref, tag, title or URL",
		exitcode.Unavailable: "unavailable: the store cannot be opened or is on the retired schema",
		exitcode.NotFound:    "not found: a matter or a matter target with no row, or a value to remove that is not there",
		exitcode.Config:      "config: the configuration cannot be loaded",
		exitcode.Busy:        "busy: the matter lock, or the store's write lock, stayed held past the wait; nothing was written, retry once",
		exitcode.Conflict:    "conflict: a write to a closed matter (a call that changes only a note excepted), a parent cycle or a closed parent, a source-only member",
	}
	// matterItemWriteExits are the lines of the verbs that take items
	// (create --add, add, remove): a pull request outside the primary
	// repository is a usage problem.
	matterItemWriteExits = matterWriteExits.with(matterExitLines{
		exitcode.Usage: "usage: a bad or missing flag, a malformed ref, tag, title or URL, a pull request outside the primary repository",
	})
	// matterActorExits are the extra lines of create and close, which take
	// --actor.
	matterActorExits = matterExitLines{
		exitcode.Config: "config: the configuration cannot be loaded, or no actor (set it or pass --actor)",
	}
	// matterReadExits are the lines of show and history.
	matterReadExits = matterExitLines{
		exitcode.OK:          "done",
		exitcode.Error:       "an unexpected error",
		exitcode.Usage:       "usage: a bad or missing flag or a malformed matter ref",
		exitcode.Unavailable: "unavailable: the store does not exist yet (a read never creates it), cannot be opened or is on the retired schema",
		exitcode.NotFound:    "not found: the matter does not exist",
		exitcode.Config:      "config: the configuration cannot be loaded",
	}
	// matterListExits are the lines of list.
	matterListExits = matterReadExits.with(matterExitLines{
		exitcode.OK:       "done, including an empty list",
		exitcode.Usage:    "usage: a bad flag value, a malformed ref or tag, or a pull request of a repository that is not configured",
		exitcode.NotFound: "not found: the --parent matter does not exist",
	})
	// matterExportExits are the lines of export.
	matterExportExits = matterExitLines{
		exitcode.OK:          "done, also when the export time cannot be recorded (one stderr line says so)",
		exitcode.Error:       "an unexpected error",
		exitcode.Usage:       "usage: a bad flag or an argument",
		exitcode.Unavailable: "unavailable: the store does not exist yet, cannot be opened or is on the retired schema, or the output cannot be written",
		exitcode.Config:      "config: the configuration cannot be loaded",
	}
	// matterImportExits are the lines of import.
	matterImportExits = matterExitLines{
		exitcode.OK:          "done: imported, nothing to do, or a dry run that found no problem",
		exitcode.Error:       "an unexpected error",
		exitcode.Usage:       "usage: an unreadable file, a malformed line or header, a pull request outside the primary repository",
		exitcode.Unavailable: "unavailable: the store cannot be opened or is on the retired schema",
		exitcode.NotFound:    "not found: a parent or related target in neither the file nor the store",
		exitcode.Config:      "config: the configuration cannot be loaded",
		exitcode.Busy:        "busy: the matter lock, or the store's write lock, stayed held past the wait; nothing was written, retry once",
		exitcode.Conflict:    "conflict: an id given twice, a stored matter that differs, a parent cycle",
	}
)

// with returns a copy of l with the lines of o replacing its own.
func (l matterExitLines) with(o matterExitLines) matterExitLines {
	out := matterExitLines{}
	for k, v := range l {
		out[k] = v
	}
	for k, v := range o {
		out[k] = v
	}
	return out
}

// matterExitHelp is the "Exit codes:" block of a help text: 0 and 1 and the
// given codes, in numeric order, one line each, from lines.
func matterExitHelp(lines matterExitLines, codes ...int) string {
	all := append([]int{exitcode.OK, exitcode.Error}, codes...)
	for i := 1; i < len(all); i++ {
		for j := i; j > 0 && all[j] < all[j-1]; j-- {
			all[j], all[j-1] = all[j-1], all[j]
		}
	}
	var b strings.Builder
	b.WriteString("Exit codes:\n")
	for _, c := range all {
		fmt.Fprintf(&b, "  %2d  %s\n", c, lines[c])
	}
	return strings.TrimRight(b.String(), "\n")
}

// matterError is a refusal of a matter verb: an exit code and the one line
// main prints on stderr, the problem and the way out.
type matterError struct {
	code   int
	msg    string
	remedy string
	cause  error // the wrapped error of an unexpected one, if any
}

// Unwrap returns the error an unexpected refusal wraps.
func (e *matterError) Unwrap() error { return e.cause }

func (e *matterError) Error() string {
	if e.remedy == "" {
		return matterOneLine(e.msg)
	}
	return matterOneLine(e.msg) + "; " + matterOneLine(e.remedy)
}

// ExitCode lets exitCodeFor map the error to the process exit code.
func (e *matterError) ExitCode() int { return e.code }

func matterOneLine(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s, "\n", " ")), " ")
}

func matterUsage(msg, remedy string) *matterError {
	return &matterError{code: exitcode.Usage, msg: msg, remedy: remedy}
}

func matterNotFound(id matter.ID) *matterError {
	return &matterError{
		code:   exitcode.NotFound,
		msg:    fmt.Sprintf("matter %s does not exist", id),
		remedy: "list them: pg-desk matter list --status all",
	}
}

// matterAbsent is the exit-4 refusal of a remove of something matter id does
// not hold (INV-MATTER-16): nothing is there to remove, and the remedy is the
// read that lists what it does hold (what, for example "its tags").
func matterAbsent(id matter.ID, msg, what string) *matterError {
	return &matterError{
		code:   exitcode.NotFound,
		msg:    msg,
		remedy: fmt.Sprintf("nothing to remove; see %s: pg-desk matter show %s", what, id),
	}
}

// matterUnexpected is an exit-1 error of a matter verb: an unexpected one,
// not a branchable outcome (INV-MATTER-52), still with the way out.
func matterUnexpected(verb string, err error) error {
	var me *matterError
	if err == nil || errors.As(err, &me) {
		return err
	}
	if errors.Is(err, store.ErrBusy) {
		return matterStoreBusy()
	}
	return &matterError{code: exitcode.Error, msg: fmt.Sprintf("matter %s: %v", verb, err), remedy: "this is unexpected: report this line, do not retry", cause: err}
}

// matterStoreBusy is the exit-9 refusal of a write that could not start
// because another writer (serve, a sweep) held the store's write lock past
// the busy timeout (INV-MATTER-41, INV-MATTER-52).
func matterStoreBusy() *matterError {
	return &matterError{code: exitcode.Busy, msg: "matter: another process holds the store's write lock; nothing was written", remedy: "retry once"}
}

func matterClosed(id matter.ID) *matterError {
	return &matterError{
		code:   exitcode.Conflict,
		msg:    fmt.Sprintf("%s is closed and read-only", id.Ref()),
		remedy: "reopen it first: pg-desk matter reopen " + id.String(),
	}
}

// matterProblems collects the problems of one call, so an all-or-nothing
// verb names every bad ref (INV-MATTER-40).
type matterProblems []*matterError

func (p *matterProblems) add(e *matterError) { *p = append(*p, e) }

// addErr adds err, a *matterError or an error of another kind (a usage
// problem by default).
func (p *matterProblems) addErr(err error) {
	var me *matterError
	if errors.As(err, &me) {
		p.add(me)
		return
	}
	p.add(matterUsage(err.Error(), "see pg-desk matter --help"))
}

// matterCodeRank orders the problem classes: the most fundamental one wins
// (2, then 4, then 11).
func matterCodeRank(code int) int {
	switch code {
	case exitcode.Usage:
		return 0
	case exitcode.NotFound:
		return 1
	case exitcode.Conflict:
		return 2
	}
	return 3
}

// err is nil without problems, else one error naming every problem, with
// the most fundamental code present and every distinct remedy.
func (p matterProblems) err() error {
	if len(p) == 0 {
		return nil
	}
	if len(p) == 1 {
		return p[0]
	}
	code := p[0].code
	var msgs, remedies []string
	seen := map[string]bool{}
	for _, e := range p {
		if matterCodeRank(e.code) < matterCodeRank(code) {
			code = e.code
		}
		msgs = append(msgs, e.msg)
		if e.remedy != "" && !seen[e.remedy] {
			seen[e.remedy] = true
			remedies = append(remedies, e.remedy)
		}
	}
	return &matterError{code: code, msg: strings.Join(msgs, "; "), remedy: strings.Join(remedies, "; ")}
}

// matterUsageArgs makes a positional-argument error a usage error (exit 2)
// with a remedy, instead of cobra's bare error.
func matterUsageArgs(validate cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := validate(cmd, args); err != nil {
			return matterUsage(err.Error(), "see "+cmd.CommandPath()+" --help")
		}
		return nil
	}
}

// matterNoArgs is cobra.NoArgs with a usage error (exit 2) whose remedy says
// what to do instead of cobra's "unknown command".
func matterNoArgs(remedy string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return nil
		}
		return matterUsage(fmt.Sprintf("%s takes no argument, got %q", cmd.CommandPath(), args[0]), remedy)
	}
}

// matterLeaf finishes a matter verb: --json, usage errors for bad
// positional arguments and flags (an unknown flag such as --actor on a verb
// that takes none is exit 2), and no cobra usage or error printing (main
// prints the one line).
func matterLeaf(c *cobra.Command) *cobra.Command {
	c.Args = matterUsageArgs(c.Args)
	c.Flags().Bool(matterFlagJSON, false, "Print the pg-desk.matter/v1 document (also selected by PG_DESK_OUTPUT=json)")
	c.SilenceUsage = true
	c.SilenceErrors = true
	c.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return matterUsage(err.Error(), "see "+cmd.CommandPath()+" --help")
	})
	return c
}

// parseMatterID parses a matter ref argument; a malformed one is exit 2, the
// spellings it takes being the way out.
func parseMatterID(s string) (matter.ID, error) {
	id, err := matter.ParseID(s)
	if err != nil {
		// The remedy is the text after the LAST "; ": the quoted input may
		// hold one itself.
		text := err.Error()
		msg, remedy := text, "use 17 or matter:17"
		if i := strings.LastIndex(text, "; "); i >= 0 {
			msg, remedy = text[:i], text[i+2:]
		}
		return 0, matterUsage(msg, remedy)
	}
	return id, nil
}

// withMsgPrefix returns a copy of err, a *matterError, with prefix before its
// problem (a flag name such as "--parent: ").
func withMsgPrefix(err error, prefix string) *matterError {
	var me *matterError
	if !errors.As(err, &me) {
		return matterUsage(prefix+err.Error(), "see pg-desk matter --help")
	}
	cp := *me
	cp.msg = prefix + cp.msg
	return &cp
}

// prURLRE matches a pull request URL given without the pr: prefix.
var prURLRE = regexp.MustCompile(`^https?://[^\s]+/pull/\d+/?$`)

// Untyped item spellings, for the remedy of a target given without its type
// (INV-MATTER-53): a pull-request number (`123`, `#123`), a pull request of a
// repository (`acme/api#123`), and the shape of a ticket key (`ABC-10`),
// which applies when no configured pattern can be consulted.
var (
	untypedPRNumberRE = regexp.MustCompile(`^#?\d+$`)
	untypedRepoPRRE   = regexp.MustCompile(`^[^\s/#:]+/[^\s/#:]+#\d+$`)
	untypedTicketRE   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*-\d+$`)
)

// matterTypedTargetRemedy is the way out of an item ref given without its
// `<type>:` (INV-MATTER-53): the typed spelling of what it looks like, so
// `123` and `acme/api#123` point at pr:, a ticket key at issue: (upper-cased
// as it is stored).
func matterTypedTargetRemedy(in string, patterns []string) string {
	switch {
	case untypedPRNumberRE.MatchString(in), untypedRepoPRRE.MatchString(in):
		return "write the type first: pr:" + in
	case ticketShaped(in, patterns):
		return "write the type first: issue:" + strings.ToUpper(in)
	}
	return "write it as <type>:<id>, with type pr, issue or thread (for example issue:ABC-9 or thread:C1/1.5)"
}

// ticketShaped reports whether in looks like a ticket key: it matches a
// configured pattern without regard to case, or, with no pattern to consult,
// the common KEY-123 shape.
func ticketShaped(in string, patterns []string) bool {
	if len(patterns) > 0 {
		return ticketkey.MatchesShape(strings.ToUpper(in), patterns)
	}
	return untypedTicketRE.MatchString(in)
}

// matterItemSpellingRemedy is the way out of a malformed item ref.
const matterItemSpellingRemedy = "write it as pr:<n>, pr:#<n>, pr:<owner>/<repo>#<n>, a PR URL, issue:<id> or thread:<id>"

// parseItemTarget parses an item ref `<type>:<id>` (the spelling only, a pr
// id unresolved), giving a malformed one a remedy: the typed spelling of a
// ref given without its type (`123` gives pr:123), else the accepted forms.
// flag prefixes the problem (`--member `), or is empty.
func parseItemTarget(s, flag string, patterns []string) (matter.Target, error) {
	in := strings.TrimSpace(s)
	switch {
	case prURLRE.MatchString(in):
		in = "pr:" + in
	case strings.HasPrefix(in, "http://") || strings.HasPrefix(in, "https://"):
		// A URL of a PR page (/files, /commits, a fragment) or any other URL
		// goes to the PR parser, whose message says what a PR URL is.
		in = "pr:" + trimPRURLTail(in)
	}
	if !strings.Contains(in, ":") {
		return matter.Target{}, matterUsage(fmt.Sprintf("%starget %q is not <type>:<id>", flag, s), matterTypedTargetRemedy(in, patterns))
	}
	t, err := matter.ParseTarget(in, patterns)
	if err != nil {
		// ParseTarget's own text carries no remedy: the verb's spelling remedy
		// is the one remedy of the line.
		return matter.Target{}, matterUsage(flag+err.Error(), matterItemSpellingRemedy)
	}
	return t, nil
}

// prURLTailRE is what a PR page URL carries after /pull/<n>: a sub-page, a
// query and a fragment.
var prURLTailRE = regexp.MustCompile(`^(.*/pull/\d+)(/(files|commits|checks)/?)?([?#].*)?$`)

// trimPRURLTail returns the PR URL a pasted PR-page URL stands for
// (.../pull/123/files, ...#discussion_r1), else u unchanged.
func trimPRURLTail(u string) string {
	if m := prURLTailRE.FindStringSubmatch(u); m != nil {
		return m[1]
	}
	return u
}

// matterRepoFlag is the global --repo of the invocation: a bare pull-request
// number resolves against it, as in every pg-desk verb, while the matters
// themselves stay under the primary repository (INV-MATTER-7,
// INV-MATTER-18). Tests read the same global.
func matterRepoFlag() string { return strings.TrimSpace(repoFlag) }

// resolveMatterPR resolves a pr id (`123`, `#123`, `<owner>/<repo>#123` or a
// URL) to its repository and stored id `<repo>#<n>`: a ref that names its
// repository resolves against that one (it must be configured), and a bare
// number against the global --repo when one is given, else the primary.
func resolveMatterPR(cfg *config.Config, id string) (repo, stored string, err error) {
	sel := cfg
	if flag := matterRepoFlag(); flag != "" && namedPRRepo(id) == "" {
		if sel, err = cfg.WithPrimary(flag); err != nil {
			return "", "", &matterError{code: exitcode.Usage, msg: "--repo: " + err.Error(), remedy: "name a configured repository with --repo, or drop it"}
		}
	}
	return resolvePRRef(sel, id)
}

// matterRemedyMatterN is the placeholder for the matter id in the remedy of
// parseMatterTarget, which does not know the matter; withMatterN fills it.
const matterRemedyMatterN = "<n>"

// parseMatterTarget parses a link target `<type>:<id>`. A pull request is
// accepted as pr:123, pr:#123, pr:<owner>/<repo>#123, its URL (with or
// without the pr: prefix), and stored as <primary>#123; one of any other
// repository, configured or not, is refused with 2 and the remedy naming
// --add-ref (INV-MATTER-18). A bare number resolves against the global
// --repo when one is given, so under --repo naming another repository it is
// that repository's pull request and is refused the same way. The remedy says
// <n> for the matter; callers that know it fill it with withMatterN. With a
// nil cfg (a configuration that cannot be loaded) only the spelling is
// checked, so a usage problem is still reported before the configuration
// failure.
func parseMatterTarget(cfg *config.Config, s string) (matter.Target, error) {
	var patterns []string
	if cfg != nil {
		patterns = cfg.TicketPatterns
	}
	t, err := parseItemTarget(s, "", patterns)
	if err != nil {
		return matter.Target{}, err
	}
	if t.Type != "pr" || cfg == nil {
		return t, nil
	}
	primary := cfg.PrimaryRepo()
	outside := func(repo string) error {
		u := "<url>"
		if strings.Contains(t.ID, "://") {
			u = t.ID
		}
		return &matterError{
			code: exitcode.Usage,
			msg:  fmt.Sprintf("%s is a pull request of %s", strings.TrimSpace(s), repo),
			remedy: fmt.Sprintf("matter links take PRs in %s only; record it with: pg-desk matter update %s --add-ref %s",
				primary, matterRemedyMatterN, u),
		}
	}
	if named := namedPRRepo(t.ID); named != "" && !strings.EqualFold(named, primary) {
		return matter.Target{}, outside(named)
	}
	repo, id, err := resolveMatterPR(cfg, t.ID)
	if err != nil {
		var me *matterError
		if errors.As(err, &me) {
			return matter.Target{}, me
		}
		return matter.Target{}, matterUsage(fmt.Sprintf("%s: %v", strings.TrimSpace(s), err), matterItemSpellingRemedy)
	}
	if !strings.EqualFold(repo, primary) {
		return matter.Target{}, outside(repo + " (--repo)")
	}
	t.ID = id
	return t, nil
}

// withMatterN fills the matter id into err's remedy.
func withMatterN(err error, id matter.ID) error {
	var me *matterError
	if !errors.As(err, &me) || !strings.Contains(me.remedy, matterRemedyMatterN) {
		return err
	}
	cp := *me
	cp.remedy = strings.ReplaceAll(cp.remedy, matterRemedyMatterN, id.String())
	return &cp
}

// isAbsoluteURL reports whether s is an absolute URL with a scheme and a
// host.
func isAbsoluteURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.IsAbs() && u.Host != ""
}

// parseExternalRef parses a --add-ref value `<url>[=<label>]`: it is split at
// its last `=` when the text before that `=` is an absolute URL, and taken
// whole as the URL otherwise, so a URL that holds `=` is given with a label
// or a trailing `=` (INV-MATTER-6). The URL must be absolute.
func parseExternalRef(s string) (matter.ExternalRef, error) {
	in := strings.TrimSpace(s)
	if i := strings.LastIndexByte(in, '='); i >= 0 && isAbsoluteURL(in[:i]) {
		return matter.ExternalRef{URL: in[:i], Label: in[i+1:]}, nil
	}
	if !isAbsoluteURL(in) {
		return matter.ExternalRef{}, matterUsage(fmt.Sprintf("external ref %q is not an absolute URL with a scheme and a host", s),
			"give an absolute URL, for example https://example.com/design")
	}
	return matter.ExternalRef{URL: in}, nil
}

// isMatterEnd reports whether a typed ref names a matter (the prefix in any
// case).
func isMatterEnd(s string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(s)), matter.EntityType+":")
}

// matterGenericLinkRefusal is the refusal of a generic link verb given a
// matter end (INV-MATTER-20).
func matterGenericLinkRefusal(verb string) error {
	return matterUsage(
		verb+": a matter end is not a generic link",
		"a matter's links live in the matter; use pg-desk matter add, remove, relate or update --parent",
	)
}

// loadMatterConfig loads the configuration; a failure is exit 7.
func loadMatterConfig(ctx context.Context) (*config.Config, error) {
	cfg, err := matterConfigLoad(ctx)
	if err != nil {
		return nil, &matterError{code: exitcode.Config, msg: "matter: load config: " + err.Error(), remedy: "fix the pg-desk config and re-run"}
	}
	if cfg == nil || cfg.PrimaryRepo() == "" {
		return nil, &matterError{code: exitcode.Config, msg: "matter: no repository is configured", remedy: "add a repos[] entry to the pg-desk config"}
	}
	return cfg, nil
}

// requireMatterActor resolves the actor of create and close: --actor, else
// the configured one; with neither it is exit 7 (INV-MATTER-50).
func requireMatterActor(cfg *config.Config, flagActor string) (string, error) {
	if a := strings.TrimSpace(actorFor(cfg, strings.TrimSpace(flagActor))); a != "" {
		return a, nil
	}
	return "", &matterError{code: exitcode.Config, msg: "matter: no actor", remedy: "set the actor in the pg-desk config or pass --actor"}
}

// openMatterWriteStore opens the store of a writing verb. A missing store is
// created, as every ordinary store open creates one (INV-MATTER-59); a store
// that cannot be opened, or one on the retired schema, is exit 3.
func openMatterWriteStore(ctx context.Context) (*store.Store, error) {
	st, err := openDeskStore()
	if err != nil {
		return nil, &matterError{code: exitcode.Unavailable, msg: "matter: open store: " + err.Error(), remedy: "check the pg-desk store path and permissions, then re-run"}
	}
	if err := st.RequireNewSchema(ctx); err != nil {
		_ = st.Close()
		return nil, &matterError{code: exitcode.Unavailable, msg: "matter: " + err.Error(), remedy: "migrate the store with a release that still has pg-desk migrate --cutover, then re-run"}
	}
	return st, nil
}

// lockMatters takes the one matter group lock of repo, waiting at most
// matterLockTimeout; a wait that times out is exit 9 (INV-MATTER-41). The
// caller MUST call unlock once.
func lockMatters(st *store.Store, repo string) (unlock func(), err error) {
	unlock, err = store.MatterLock(st, repo, matterLockTimeout)
	if errors.Is(err, store.ErrLockTimeout) {
		return nil, &matterError{code: exitcode.Busy, msg: "matter: another matter write holds the matter lock; nothing was written", remedy: "retry once"}
	}
	if err != nil {
		return nil, &matterError{code: exitcode.Unavailable, msg: "matter: take the matter lock: " + err.Error(), remedy: "check the pg-desk store directory, then re-run"}
	}
	return unlock, nil
}

// matterJSON reports whether the verb prints JSON: --json or
// PG_DESK_OUTPUT=json.
func matterJSON(cmd *cobra.Command) bool {
	flag, _ := cmd.Flags().GetBool(matterFlagJSON)
	return resolveJSONOutput(flag)
}

// printMatter prints v as the verb's answer: the pg-desk.matter/v1 document
// under --json, else the human text.
func printMatter(cmd *cobra.Command, verb string, v *deskapi.MatterView) error {
	v.Verb = verb
	if matterJSON(cmd) {
		b, err := deskapi.EncodeMatter(*v)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s\n", b)
		return err
	}
	return renderMatterText(cmd.OutOrStdout(), v)
}

// matterRefText is a matter's human spelling, matter:17 "<title>".
func matterRefText(id int64, title string) string {
	return fmt.Sprintf("%s %q", matter.ID(id).Ref(), title)
}

// matterClock is the clock the human form measures a member's age from;
// tests replace it.
var matterClock = time.Now

// renderMatterText writes the human form of a matter document, as the sketch
// in matter.md, "Reading a matter", lays it out: the matter's line, its
// description, the matters around it, one row per member (type, id, title,
// state, age of its snapshot, how it is a member) and per related item, the
// external refs and the members not stored. A writing verb adds its
// changes.
func renderMatterText(w io.Writer, v *deskapi.MatterView) error {
	var b strings.Builder
	m := v.Matter
	fmt.Fprintf(&b, "%s  %s", matterRefText(m.ID, m.Title), m.Status)
	if len(m.Tags) > 0 {
		fmt.Fprintf(&b, "  [%s]", strings.Join(m.Tags, ", "))
	}
	b.WriteString("\n")
	if m.Description != "" {
		b.WriteString(m.Description)
		if !strings.HasSuffix(m.Description, "\n") {
			b.WriteString("\n")
		}
	}
	if m.Status == matter.StatusClosed {
		fmt.Fprintf(&b, "closed %s by %s", m.ClosedAt, m.ClosedBy)
		if m.CloseReason != "" {
			fmt.Fprintf(&b, ": %s", m.CloseReason)
		}
		b.WriteString("\n")
	}
	b.WriteString(matterAroundLines(v))
	fmt.Fprintf(&b, "members: %d direct, %d reached\n", v.Counts.Direct, v.Counts.Reached)
	now := matterClock()
	var rows, related []matterRow
	for _, mem := range v.Members {
		rows = append(rows, matterRow{mem.Type, mem.ID, orDash(mem.Title), orDash(mem.State), memberAge(mem.SnapshotAt, now), memberHow(mem), mem.NoteFields})
	}
	for _, it := range v.RelatedItems {
		related = append(related, matterRow{it.Type, it.ID, orDash(it.Title), orDash(it.State), "", relatedHow(it.Via), it.NoteFields})
	}
	widths := matterRowWidths(append(append([]matterRow{}, rows...), related...))
	for _, r := range rows {
		b.WriteString(r.format(widths))
	}
	if len(related) > 0 {
		b.WriteString("related (not members):\n")
		for _, r := range related {
			b.WriteString(r.format(widths))
		}
	}
	for _, r := range m.ExternalRefs {
		if r.Label != "" {
			fmt.Fprintf(&b, "refs: %s %q\n", r.URL, r.Label)
		} else {
			fmt.Fprintf(&b, "refs: %s\n", r.URL)
		}
		b.WriteString(noteLine(r.NoteFields))
	}
	for _, ns := range v.NotStored {
		fmt.Fprintf(&b, "not stored: %s %s (run %s)\n", ns.Type, ns.ID, ns.Remedy)
	}
	if len(v.Changes) > 0 {
		parts := make([]string, 0, len(v.Changes))
		for _, c := range v.Changes {
			parts = append(parts, c.Ref+" "+c.Result)
		}
		fmt.Fprintf(&b, "changes: %s\n", strings.Join(parts, ", "))
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// matterRow is one member or related-item row of the human form.
type matterRow struct {
	typ, id, title, state, age, how string
	note                            deskapi.NoteFields
}

// noteLine is the line under a row that carries a note: "    note: <text>" for
// the matter's written note, "    item: <text>" for the fallback taken from the
// item's own text, and "" for a row with neither. note_by and note_at are for
// the JSON form.
func noteLine(n deskapi.NoteFields) string {
	switch {
	case n.Note == "":
		return ""
	case n.NoteSource == deskapi.NoteSourceItem:
		return "    item: " + n.Note + "\n"
	}
	return "    note: " + n.Note + "\n"
}

// matterAroundLines is the parent, children and related matters of the human
// form: one joined line while none of them has a note or fallback line (as
// before notes existed), else each on a line of its own with its note line
// under it, later entries of a label aligned under its first.
func matterAroundLines(v *deskapi.MatterView) string {
	type group struct {
		label string
		items []deskapi.MatterAround
	}
	var groups []group
	if v.Parent != nil {
		groups = append(groups, group{"parent", []deskapi.MatterAround{*v.Parent}})
	}
	if len(v.Children) > 0 {
		groups = append(groups, group{"children", v.Children})
	}
	if len(v.Related) > 0 {
		groups = append(groups, group{"related", v.Related})
	}
	if len(groups) == 0 {
		return ""
	}
	noted := false
	for _, g := range groups {
		for _, it := range g.items {
			noted = noted || it.Note != ""
		}
	}
	var b strings.Builder
	if !noted {
		parts := make([]string, 0, len(groups))
		for _, g := range groups {
			parts = append(parts, g.label+": "+matterRefList(g.items))
		}
		return strings.Join(parts, "   ") + "\n"
	}
	for _, g := range groups {
		lead := g.label + ": "
		for _, it := range g.items {
			b.WriteString(lead + matterAroundText(it.MatterRef) + "\n")
			b.WriteString(noteLine(it.NoteFields))
			lead = strings.Repeat(" ", len(lead))
		}
	}
	return b.String()
}

// matterRowWidths are the widths of the id, title, state and age columns,
// shared by the member and related-item rows so the two tables align.
func matterRowWidths(rows []matterRow) [4]int {
	var w [4]int
	for _, r := range rows {
		for i, s := range []string{r.id, r.title, r.state, r.age} {
			w[i] = max(w[i], utf8.RuneCountInString(s))
		}
	}
	return w
}

// format lays a row out: the type in six columns and one space, then the id,
// title, state and age columns padded to their widths and two spaces apart,
// then how the entity is a member or related.
func (r matterRow) format(w [4]int) string {
	pad := func(s string, n int) string { return s + strings.Repeat(" ", n-utf8.RuneCountInString(s)) }
	return fmt.Sprintf("  %-6s %s  %s  %s  %s  %s\n", r.typ, pad(r.id, w[0]), pad(r.title, w[1]), pad(r.state, w[2]), pad(r.age, w[3]), r.how) + noteLine(r.note)
}

// memberAge is the age of a member's snapshot at now: minutes under an hour,
// hours under a day, else days; "-" when it is not stored.
func memberAge(snapshotAt string, now time.Time) string {
	t, err := time.Parse(time.RFC3339, snapshotAt)
	if err != nil {
		return "-"
	}
	d := max(now.Sub(t), 0)
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	}
	return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
}

// memberHow is "direct" (", truncated" for a hub) or the link that reached
// the member: via <type> <id> (<relation>).
func memberHow(m deskapi.Member) string {
	if m.Via == nil {
		if m.Truncated {
			return "direct, truncated"
		}
		return "direct"
	}
	typ, id, _ := strings.Cut(m.Via.From, ":")
	return fmt.Sprintf("via %s %s (%s)", typ, id, m.Via.Relation)
}

// relatedHow says how an item relates to the direct member its via names.
func relatedHow(v *deskapi.Via) string {
	if v == nil {
		return ""
	}
	_, id, _ := strings.Cut(v.From, ":")
	switch v.Relation {
	case "depends_on":
		return id + " depends on it"
	case "blocks":
		return "it blocks " + id
	case "parent":
		return "parent of " + id
	}
	return fmt.Sprintf("%s (%s)", id, v.Relation)
}

func matterRefList(refs []deskapi.MatterAround) string {
	out := make([]string, 0, len(refs))
	for _, r := range refs {
		out = append(out, matterAroundText(r.MatterRef))
	}
	return strings.Join(out, ", ")
}

// matterAroundText is a matter around the one read (its parent, a child, a
// related matter) with its status: matter:21 "<title>" (closed)
// (INV-MATTER-32, INV-MATTER-38).
func matterAroundText(r deskapi.MatterRef) string {
	return fmt.Sprintf("%s (%s)", matterRefText(r.ID, r.Title), r.Status)
}
