package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/phillipgreenii/x/exitcode"
	"github.com/spf13/cobra"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/matter"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/matterview"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/pkg/deskapi"
)

// The writing matter verbs (docs/behavior/pg-desk/matter.md, "Changing a
// matter"): create, update, add, remove, relate, unrelate, close and reopen.
// Each parses its whole input first (every usage problem is exit 2 before
// the store opens), then runs one applyMatterWrite: under the group lock and
// inside one store transaction it reads the matter, applies the verb's
// mutation and writes the row, its link rows and its change record, or
// nothing when nothing changed.

// matterMutation applies a verb to the facts of the matter (zero facts for a
// create) inside the transaction and reports one change per ref or field the
// call named. Every read of another matter or of a link row goes through t.
// A non-nil error refuses the whole call and nothing is written.
//
// now is the write's single clock reading, the time of every stamp the write
// makes (a note's note_at, a close's closed_at, the row's as_of).
type matterMutation func(f *matter.Facts, t *store.MatterTxn, now string) ([]deskapi.Change, error)

// applyMatterWrite runs one matter write: it takes the matter lock, and
// inside one MatterTx reads matter id (0 creates one), applies mutate,
// refuses a closed matter unless kind is matterKindReopened, validates the
// facts and writes them with kind, or writes nothing when the facts did not
// change (INV-MATTER-8, INV-MATTER-15). After the commit, still under the
// lock (the store has one writer connection, so the read cannot run inside
// the transaction), it builds the matter's view with changes[] and its
// version.
func applyMatterWrite(ctx context.Context, st *store.Store, cfg *config.Config, id matter.ID, kind string, mutate matterMutation) (*deskapi.MatterView, error) {
	return applyMatterWriteMode(ctx, st, cfg, id, kind, false, mutate)
}

// applyMatterWriteMode is applyMatterWrite with the closed-matter exception
// of a note-only call: noteOnly is true for a call that carries --note or
// --clear-note. The mutation always runs first, so a usage or not-found
// problem it raises outranks the closed refusal (INV-MATTER-40). On a matter
// that was closed, kind reopened passes; a noteOnly call passes only when the
// facts with every note removed are byte-equal before and after the mutation;
// every other call is refused with 11, also when it changed nothing
// (INV-MATTER-37, INV-MATTER-69). The clock is read once and handed to the
// mutation and to the row write.
func applyMatterWriteMode(ctx context.Context, st *store.Store, cfg *config.Config, id matter.ID, kind string, noteOnly bool, mutate matterMutation) (*deskapi.MatterView, error) {
	repo := cfg.PrimaryRepo()
	unlock, err := lockMatters(st, repo)
	if err != nil {
		return nil, err
	}
	defer unlock()
	now := matterNow()

	var changes []deskapi.Change
	written := int64(id)
	err = st.MatterTx(ctx, repo, func(t *store.MatterTxn) error {
		var (
			f       matter.Facts
			version int64
			before  []byte
			plain   []byte // the facts before the mutation, every note removed
		)
		if id != 0 {
			var found bool
			var err error
			f, version, found, err = readMatterFacts(t, id)
			if err != nil {
				return err
			}
			if !found {
				return matterNotFound(id)
			}
			if before, err = json.Marshal(f); err != nil {
				return err
			}
			if plain, err = json.Marshal(f.WithoutNotes()); err != nil {
				return err
			}
		}
		wasClosed := id != 0 && f.Status == matter.StatusClosed
		var err error
		if changes, err = mutate(&f, t, now); err != nil {
			return err
		}
		if wasClosed && kind != matterKindReopened {
			if !noteOnly {
				return matterClosed(id)
			}
			afterPlain, err := json.Marshal(f.WithoutNotes())
			if err != nil {
				return err
			}
			if string(afterPlain) != string(plain) {
				return matterClosed(id)
			}
		}
		after, err := json.Marshal(f)
		if err != nil {
			return err
		}
		if id != 0 && string(after) == string(before) {
			return nil // nothing changed: no version, no record, no row rewrite
		}
		if err := f.Validate(); err != nil {
			return matterUsage("matter: "+err.Error(), "fix the value it names and re-run")
		}
		written, _, err = t.Write(store.MatterWrite{
			ID: int64(id), Facts: after, ExpectedVersion: version, Kind: kind,
			Active: f.Status == matter.StatusOpen, Links: matter.LinkRows(f), At: now,
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	// The write is committed from here on: an error names the matter that
	// was written, so a caller does not repeat a create (INV-MATTER-52).
	committed := func(err error) error {
		return &matterError{
			code:   exitcode.Error,
			msg:    fmt.Sprintf("matter:%d was written, but its answer could not be read back: %v", written, err),
			remedy: fmt.Sprintf("do not repeat the write; read it with: pg-desk matter show %d", written),
			cause:  err,
		}
	}
	e, found, err := st.GetEntity(ctx, repo, store.EntityTypeMatter, strconv.FormatInt(written, 10))
	if err != nil {
		return nil, committed(err)
	}
	if !found {
		return nil, committed(errors.New("not found after its write"))
	}
	v, err := matterBuildView(ctx, st, cfg, repo, e, 1)
	if err != nil {
		return nil, committed(err)
	}
	v.Changes = changes
	return v, nil
}

// matterBuildView builds the answer of a write; tests replace it.
var matterBuildView = matterview.Build

// readMatterFacts reads matter id inside the transaction.
func readMatterFacts(t *store.MatterTxn, id matter.ID) (f matter.Facts, version int64, found bool, err error) {
	e, found, err := t.Get(int64(id))
	if err != nil || !found {
		return matter.Facts{}, 0, found, err
	}
	f, err = matter.DecodeFacts([]byte(e.Facts))
	if err != nil {
		return matter.Facts{}, 0, false, fmt.Errorf("%s: %w", id.Ref(), err)
	}
	return f, e.Version, true, nil
}

// sourceMembers is the set of issue ids that are members of matter id
// through their own source link, read under every configured repository.
func sourceMembers(t *store.MatterTxn, cfg *config.Config, id matter.ID) (map[string]bool, error) {
	out := map[string]bool{}
	for _, repo := range cfg.RepoRemotes() {
		rows, err := t.LinksTo(repo, matter.EntityType, id.String())
		if err != nil {
			return nil, err
		}
		for _, l := range rows {
			if l.Relation == "source" && l.FromType == entityTypeIssue {
				out[l.FromID] = true
			}
		}
	}
	return out, nil
}

// parentOf returns the parent of facts f, if any.
func parentOf(f matter.Facts) (matter.ID, bool) {
	for _, l := range f.Links {
		if l.Relation == matter.RelParent {
			if p, err := matter.ParseID(l.Target.ID); err == nil {
				return p, true
			}
		}
	}
	return 0, false
}

// checkParent checks parent p for matter id (0 for a new matter): p MUST
// exist (4), MUST be open (11) and MUST NOT be id or one of its descendants
// (11), which is found by walking p's parents (INV-MATTER-13,
// INV-MATTER-38).
func checkParent(t *store.MatterTxn, id, p matter.ID, probs *matterProblems) error {
	pf, _, found, err := readMatterFacts(t, p)
	if err != nil {
		return err
	}
	if !found {
		probs.add(matterNotFound(p))
		return nil
	}
	if pf.Status == matter.StatusClosed {
		probs.add(&matterError{code: exitcode.Conflict, msg: fmt.Sprintf("parent %s is closed", p.Ref()), remedy: "choose an open parent, or reopen it first"})
	}
	if id == 0 {
		return nil
	}
	seen := map[matter.ID]bool{}
	for cur, cf := p, pf; ; {
		if cur == id {
			probs.add(&matterError{code: exitcode.Conflict, msg: fmt.Sprintf("parent %s would make a cycle: it is %s or one of its descendants", p.Ref(), id.Ref()), remedy: "choose a parent outside this matter's subtree"})
			return nil
		}
		seen[cur] = true
		next, ok := parentOf(cf)
		if !ok || seen[next] {
			return nil
		}
		nf, _, found, err := readMatterFacts(t, next)
		if err != nil {
			return err
		}
		if !found {
			return nil
		}
		cur, cf = next, nf
	}
}

func change(ref, result string) deskapi.Change { return deskapi.Change{Ref: ref, Result: result} }

func addedOr(changed bool) string {
	if changed {
		return deskapi.ChangeAdded
	}
	return deskapi.ChangeAlreadyPresent
}

// setField sets a string field, reporting updated or already_present.
func setField(field *string, value, ref string) deskapi.Change {
	if *field == value {
		return change(ref, deskapi.ChangeAlreadyPresent)
	}
	*field = value
	return change(ref, deskapi.ChangeUpdated)
}

func tagRef(t string) string { return "tag:" + t }
func urlRef(u string) string { return "ref:" + u }

// matterVerbRun is what every writing verb does once its input is parsed:
// open the store, apply the write and print the answer.
func matterVerbRun(cmd *cobra.Command, verb string, cfg *config.Config, id matter.ID, kind string, noteOnly bool, mutate matterMutation) error {
	ctx := cmd.Context()
	st, err := openMatterWriteStore(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	v, err := applyMatterWriteMode(ctx, st, cfg, id, kind, noteOnly, mutate)
	if err != nil {
		return matterUnexpected(verb, err)
	}
	return printMatter(cmd, verb, v)
}

// parseTags normalizes tag flags, adding a usage problem for each bad one.
func parseTags(in []string, probs *matterProblems) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		tag, err := matter.NormalizeTag(s)
		if err != nil {
			probs.add(matterUsage(err.Error(), "write a tag like client-retry: lowercase letters, digits and -"))
			continue
		}
		out = append(out, tag)
	}
	return out
}

func parseRefs(in []string, probs *matterProblems) []matter.ExternalRef {
	out := make([]matter.ExternalRef, 0, len(in))
	for _, s := range in {
		r, err := parseExternalRef(s)
		if err != nil {
			probs.addErr(err)
			continue
		}
		out = append(out, r)
	}
	return out
}

// uniqueRefsByURL drops a repeated ref (same URL), keeping the first and the
// order, so a ref given twice counts once, as it does for add and relate.
func uniqueRefsByURL(in []matter.ExternalRef) []matter.ExternalRef {
	seen := make(map[string]bool, len(in))
	out := make([]matter.ExternalRef, 0, len(in))
	for _, r := range in {
		if seen[r.URL] {
			continue
		}
		seen[r.URL] = true
		out = append(out, r)
	}
	return out
}

// parseIncludes parses the items of an includes link (pr, issue or thread);
// a matter target is a usage problem.
func parseIncludes(cfg *config.Config, in []string, id matter.ID, probs *matterProblems) []matter.Target {
	out := make([]matter.Target, 0, len(in))
	for _, s := range in {
		t, err := parseMatterTarget(cfg, s)
		if err != nil {
			if id != 0 { // a create has no id yet: the remedy keeps <n>
				err = withMatterN(err, id)
			}
			probs.addErr(err)
			continue
		}
		if t.Type == matter.EntityType {
			probs.add(matterUsage(fmt.Sprintf("%s: a matter does not include a matter", strings.TrimSpace(s)),
				"to nest it: pg-desk matter update <child> --parent <parent>; to relate two matters: pg-desk matter relate <n> <m>"))
			continue
		}
		out = append(out, t)
	}
	return out
}

// validateTitle is the title rule, checked before the store opens.
func validateTitle(title string, probs *matterProblems) {
	f := matter.Facts{Title: title, Status: matter.StatusOpen}
	var ve *matter.ValidationError
	if err := f.Validate(); errors.As(err, &ve) && ve.Field == "title" {
		probs.add(matterUsage("--title: "+ve.Msg, "give a one-line title of 1 to 200 characters"))
	}
}

func includes(t matter.Target) matter.Link {
	return matter.Link{Relation: matter.RelIncludes, Target: t}
}

// addIncludes adds each target as an includes link of the matter: one
// present in links[] is already_present. An issue that points at the matter
// through its source metadata gets the matter's own link too, so a note can
// be written on it (INV-MATTER-72).
func addIncludes(f *matter.Facts, targets []matter.Target) []deskapi.Change {
	var out []deskapi.Change
	for _, tg := range targets {
		out = append(out, change(tg.Ref(), addedOr(f.AddLink(includes(tg)))))
	}
	return out
}

// --- notes ----------------------------------------------------------------

// noteFlags are the --note, --clear-note and --actor flags of add, relate
// and update (INV-MATTER-67). text is the trimmed note text.
type noteFlags struct {
	text  string
	clear bool
	set   bool
	actor string
}

// noteCall reports whether the call carries --note or --clear-note.
func (nf noteFlags) noteCall() bool { return nf.set || nf.clear }

// addNoteFlags registers --note, --clear-note and --actor on c.
func addNoteFlags(c *cobra.Command) {
	fl := c.Flags()
	fl.String("note", "", "Set a one-line note (1 to 120 characters, not starting with ~) on the one link or ref this call names")
	fl.Bool("clear-note", false, "Remove the note on the one link or ref this call names")
	fl.String("actor", "", "Record this actor as the note's author (default: the configured actor); no effect without --note")
}

// readNoteFlags reads the note flags of cmd, adding a usage problem for a
// bad text or for --note with --clear-note.
func readNoteFlags(cmd *cobra.Command, probs *matterProblems) noteFlags {
	fl := cmd.Flags()
	var nf noteFlags
	nf.set = fl.Changed("note")
	nf.clear, _ = fl.GetBool("clear-note")
	nf.actor, _ = fl.GetString("actor")
	if nf.set && nf.clear {
		probs.add(matterUsage("--note and --clear-note cannot be used together", "give one of them"))
		return nf
	}
	if nf.set {
		raw, _ := fl.GetString("note")
		text, err := matter.NormalizeNoteText(raw, "links")
		var ve *matter.ValidationError
		if errors.As(err, &ve) {
			probs.add(matterUsage("--note: "+ve.Msg, "give one line of 1 to 120 characters that does not start with ~"))
		} else if err != nil {
			probs.addErr(err)
		}
		nf.text = text
	}
	return nf
}

// noteShapeExamples is the example call of each verb that takes a note, shown
// in the usage problem of a note flag on a call of the wrong shape.
var noteShapeExamples = map[string]string{
	"add":    `pg-desk matter add <n> pr:123 --note "read first" --actor <session-id>`,
	"relate": `pg-desk matter relate <n> <m> --note "read first" --actor <session-id>`,
	"update": `pg-desk matter update <n> --add-ref <url> --note "read first" --actor <session-id>`,
}

// noteShapeProblem is the usage problem of a note flag on a call of verb that
// does not add exactly one target.
func noteShapeProblem(verb string, nf noteFlags, probs *matterProblems) {
	flag := "--note"
	if nf.clear {
		flag = "--clear-note"
	}
	probs.add(matterUsage(flag+" applies to the one target this call adds", "name exactly one target, for example: "+noteShapeExamples[verb]))
}

// noteTarget names the one link or ref a note sits on: a non-empty RefURL
// names a ref, else Link names a link.
type noteTarget struct {
	Link   matter.LinkKey
	RefURL string
}

func (tg noteTarget) ref() string {
	if tg.RefURL != "" {
		return urlRef(tg.RefURL)
	}
	return tg.Link.Target.Ref()
}

// held reports whether the matter holds the link or ref.
func (tg noteTarget) held(f matter.Facts) bool {
	if tg.RefURL != "" {
		_, ok := f.RefNote(tg.RefURL)
		return ok
	}
	_, ok := f.LinkNote(tg.Link)
	return ok
}

// requireHeld is the exit-4 refusal of --clear-note on a link or ref the
// matter does not already hold: nothing is written and nothing is added.
func requireHeld(f matter.Facts, tg noteTarget, id matter.ID) *matterError {
	if tg.held(f) {
		return nil
	}
	return matterAbsent(id, fmt.Sprintf("%s is not linked from %s, so it has no note to clear", tg.ref(), id.Ref()), "its links")
}

// noteStep returns the step a verb's mutation runs after its link change:
// it sets or clears the note on tg and reports it as the change
// note:<target ref>. A call without a note flag gets a step that does
// nothing. Clearing an absent note is 4.
func noteStep(nf noteFlags, by string, tg noteTarget, id matter.ID) func(f *matter.Facts, now string) ([]deskapi.Change, error) {
	return func(f *matter.Facts, now string) ([]deskapi.Change, error) {
		if !nf.noteCall() {
			return nil, nil
		}
		ref := "note:" + tg.ref()
		if nf.set {
			n := matter.Note{Text: nf.text, By: by, At: now}
			var (
				result string
				found  bool
			)
			if tg.RefURL != "" {
				result, found = f.SetRefNote(tg.RefURL, n)
			} else {
				result, found = f.SetLinkNote(tg.Link, n)
			}
			if !found {
				return nil, fmt.Errorf("%s: no entry for %s to note", id.Ref(), tg.ref())
			}
			return []deskapi.Change{change(ref, result)}, nil
		}
		var cleared, found bool
		if tg.RefURL != "" {
			cleared, found = f.ClearRefNote(tg.RefURL)
		} else {
			cleared, found = f.ClearLinkNote(tg.Link)
		}
		if !found || !cleared {
			return nil, matterAbsent(id, fmt.Sprintf("no note on %s in %s", tg.ref(), id.Ref()), "its links")
		}
		return []deskapi.Change{change(ref, deskapi.ChangeRemoved)}, nil
	}
}

func hasLink(f matter.Facts, l matter.Link) bool {
	for _, have := range f.Links {
		if have.Key() == l.Key() {
			return true
		}
	}
	return false
}

func matterUsageText(lines ...string) string { return strings.Join(lines, "\n") }

// --- create ---------------------------------------------------------------

func newMatterCreateCmd() *cobra.Command {
	var (
		title, description, parent, actor  string
		addTags, tags, adds, addRefs, refs []string
	)
	c := &cobra.Command{
		Use:   "create --title T [--description D] [--add-tag T ...] [--parent <n>] [--add <type>:<id> ...] [--add-ref <url>[=<label>] ...] [--actor A]",
		Short: "Create a matter",
		Long: matterUsageText(
			`Create a matter: it gets the next id and is written at version 1 with every`,
			`tag, link and ref it names, in one transaction. --add takes pr:<n>, pr:#<n>,`,
			`pr:<owner>/<repo>#<n> or a PR URL (primary repository only), issue:<id> and`,
			`thread:<id>; an item pg-desk has not stored yet is accepted. --add-ref takes`,
			`<url>[=<label>], split at the last = when the text before it is a URL (end a`,
			`URL that holds = with a trailing = for no label). --tag and --ref are aliases`,
			`of --add-tag and --add-ref. The creator is the configured actor, or --actor.`,
			``,
			matterExitHelp(matterItemWriteExits.with(matterActorExits), exitcode.Usage, exitcode.Unavailable, exitcode.NotFound, exitcode.Config, exitcode.Busy, exitcode.Conflict),
		),
		Example: `  pg-desk matter create --title "Retry flaky client calls" --add-tag reliability --add pr:123 --add issue:abc-9
  pg-desk matter create --title "Retry config flag" --parent 17 --add-ref "https://example.com/design=retry design"`,
		Args: matterNoArgs("pass the title as --title; to read one matter: pg-desk matter show <n>"),
		RunE: func(cmd *cobra.Command, args []string) error {
			var probs matterProblems
			if !cmd.Flags().Changed("title") {
				probs.add(matterUsage("matter create: --title is required", "see pg-desk matter create --help"))
			} else {
				validateTitle(title, &probs)
			}
			normTags := parseTags(append(append([]string{}, addTags...), tags...), &probs)
			var parentID matter.ID
			if cmd.Flags().Changed("parent") {
				p, err := parseMatterID(parent)
				if err != nil {
					probs.add(withMsgPrefix(err, "--parent: "))
				}
				parentID = p
			}
			extRefs := parseRefs(append(append([]string{}, addRefs...), refs...), &probs)
			// A usage problem (2) comes before a configuration that cannot be
			// loaded (7): the items are still checked for spelling without it.
			cfg, cfgErr := loadMatterConfig(cmd.Context())
			targets := parseIncludes(cfg, adds, 0, &probs)
			if err := probs.err(); err != nil {
				return err
			}
			if cfgErr != nil {
				return cfgErr
			}
			who, err := requireMatterActor(cfg, actor)
			if err != nil {
				return err
			}
			withDescription := cmd.Flags().Changed("description")
			return matterVerbRun(cmd, "create", cfg, 0, matterKindCreated, false, func(f *matter.Facts, t *store.MatterTxn, now string) ([]deskapi.Change, error) {
				var probs matterProblems
				if parentID != 0 {
					if err := checkParent(t, 0, parentID, &probs); err != nil {
						return nil, err
					}
				}
				if err := probs.err(); err != nil {
					return nil, err
				}
				*f = matter.Facts{Status: matter.StatusOpen, CreatedAt: now, CreatedBy: who}
				out := []deskapi.Change{setField(&f.Title, title, "title")}
				if withDescription {
					out = append(out, setField(&f.Description, description, "description"))
				}
				for _, tag := range normTags {
					out = append(out, change(tagRef(tag), addedOr(f.AddTag(tag))))
				}
				if parentID != 0 {
					p := parentID
					f.SetParent(&p)
					out = append(out, change("parent", deskapi.ChangeAdded))
				}
				out = append(out, addIncludes(f, targets)...)
				for _, r := range extRefs {
					out = append(out, change(urlRef(r.URL), addedOr(f.AddRef(r))))
				}
				return out, nil
			})
		},
	}
	fl := c.Flags()
	fl.StringVar(&title, "title", "", "Title: 1 to 200 characters, one line (required)")
	fl.StringVar(&description, "description", "", "Free-text description")
	fl.StringArrayVar(&addTags, "add-tag", nil, "Add a tag (repeatable)")
	fl.StringArrayVar(&tags, "tag", nil, "Alias of --add-tag")
	fl.StringVar(&parent, "parent", "", "Make the new matter a sub-matter of matter <n>")
	fl.StringArrayVar(&adds, "add", nil, "Include an item <type>:<id> (repeatable)")
	fl.StringArrayVar(&addRefs, "add-ref", nil, "Add an external ref <url>[=<label>] (repeatable)")
	fl.StringArrayVar(&refs, "ref", nil, "Alias of --add-ref")
	fl.StringVar(&actor, "actor", "", "Record this actor as the creator (default: the configured actor)")
	return matterLeaf(c)
}

// --- update ---------------------------------------------------------------

func newMatterUpdateCmd() *cobra.Command {
	var (
		title, description, parent       string
		noParent                         bool
		addTags, removeTags, addRefs, rm []string
	)
	c := &cobra.Command{
		Use:   "update <n> [--title T] [--description D] [--add-tag T] [--remove-tag T] [--parent <m> | --no-parent] [--add-ref <url>[=<label>]] [--remove-ref <url>] [--note T | --clear-note] [--actor A]",
		Short: "Change a matter's title, description, tags, parent or external refs",
		Long: matterUsageText(
			`Change matter <n>. The list flags may repeat. With no change flag, or with`,
			`both --parent and --no-parent, it is a usage error. Setting a value it already`,
			`holds, or adding a tag or URL already there, reports already_present and`,
			`writes nothing for it; removing what is not there exits 4. A parent must exist,`,
			`be open and not be the matter or one of its descendants. A closed matter`,
			`refuses every update (reopen it first), except a call that changes only the note`,
			`of a parent or ref it already holds. --note sets, and --clear-note removes, the`,
			`one-line note on the one --add-ref or the one --parent the call names (not with`,
			`--no-parent or --remove-ref); the note is by --actor, else the configured actor.`,
			`--actor without --note has no effect.`,
			``,
			matterExitHelp(matterWriteExits.with(matterActorExits), exitcode.Usage, exitcode.Unavailable, exitcode.NotFound, exitcode.Config, exitcode.Busy, exitcode.Conflict),
		),
		Example: `  pg-desk matter update 17 --title "Retry flaky client calls" --add-tag client
  pg-desk matter update 21 --no-parent
  pg-desk matter update 17 --add-ref "https://example.com/q?a=b="
  pg-desk matter update 17 --add-ref "https://example.com/design" --note "read first" --actor <session-id>`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var probs matterProblems
			id, err := parseMatterID(args[0])
			if err != nil {
				probs.addErr(err)
			}
			fl := cmd.Flags()
			changeFlag := false
			for _, name := range []string{"title", "description", "add-tag", "remove-tag", "parent", "no-parent", "add-ref", "remove-ref"} {
				changeFlag = changeFlag || fl.Changed(name)
			}
			if !changeFlag {
				probs.add(matterUsage("matter update: no change flag given", "see pg-desk matter update --help"))
			}
			if fl.Changed("parent") && noParent {
				probs.add(matterUsage("matter update: --parent and --no-parent together", "give one of them"))
			}
			setTitle, setDescription := fl.Changed("title"), fl.Changed("description")
			if setTitle {
				validateTitle(title, &probs)
			}
			addT := parseTags(addTags, &probs)
			rmT := parseTags(removeTags, &probs)
			var parentID matter.ID
			if fl.Changed("parent") {
				p, err := parseMatterID(parent)
				if err != nil {
					probs.add(withMsgPrefix(err, "--parent: "))
				}
				parentID = p
			}
			addR := uniqueRefsByURL(parseRefs(addRefs, &probs))
			rmR := parseRefs(rm, &probs)
			nf := readNoteFlags(cmd, &probs)
			var nt noteTarget
			if nf.noteCall() {
				switch {
				case len(addR)+btoi(parentID != 0) != 1 || noParent || len(rmR) > 0:
					noteShapeProblem("update", nf, &probs)
				case parentID != 0:
					nt = noteTarget{Link: matter.Link{Relation: matter.RelParent, Target: matter.Target{Type: matter.EntityType, ID: parentID.String()}}.Key()}
				default:
					nt = noteTarget{RefURL: addR[0].URL}
				}
			}
			if err := probs.err(); err != nil {
				return err
			}
			cfg, err := loadMatterConfig(cmd.Context())
			if err != nil {
				return err
			}
			var by string
			if nf.set {
				if by, err = requireMatterActor(cfg, nf.actor); err != nil {
					return err
				}
			}
			step := noteStep(nf, by, nt, id)
			return matterVerbRun(cmd, "update", cfg, id, matterKindUpdated, nf.noteCall(), func(f *matter.Facts, t *store.MatterTxn, now string) ([]deskapi.Change, error) {
				var probs matterProblems
				if parentID != 0 {
					if cur, has := parentOf(*f); parentID == id {
						probs.add(&matterError{code: exitcode.Conflict, msg: fmt.Sprintf("%s cannot be its own parent", id.Ref()), remedy: "choose another parent"})
					} else if !has || cur != parentID { // an unchanged parent is not checked again
						if err := checkParent(t, id, parentID, &probs); err != nil {
							return nil, err
						}
					}
				}
				if f.Status == matter.StatusClosed && !nf.noteCall() {
					probs.add(matterClosed(id))
					return nil, probs.err()
				}
				if nf.clear {
					if e := requireHeld(*f, nt, id); e != nil {
						probs.add(e)
						return nil, probs.err()
					}
				}
				var out []deskapi.Change
				if setTitle {
					out = append(out, setField(&f.Title, title, "title"))
				}
				if setDescription {
					out = append(out, setField(&f.Description, description, "description"))
				}
				for _, tag := range addT {
					out = append(out, change(tagRef(tag), addedOr(f.AddTag(tag))))
				}
				for _, tag := range rmT {
					if f.RemoveTag(tag) {
						out = append(out, change(tagRef(tag), deskapi.ChangeRemoved))
					} else {
						probs.add(matterAbsent(id, fmt.Sprintf("tag %s is not on %s", tag, id.Ref()), "its tags"))
					}
				}
				_, hasParent := parentOf(*f)
				switch {
				case parentID != 0:
					result := deskapi.ChangeAdded
					if hasParent {
						result = deskapi.ChangeUpdated
					}
					p := parentID
					if !f.SetParent(&p) {
						result = deskapi.ChangeAlreadyPresent
					}
					out = append(out, change("parent", result))
				case noParent:
					if !hasParent {
						probs.add(matterAbsent(id, fmt.Sprintf("%s has no parent", id.Ref()), "its parent"))
					} else {
						f.SetParent(nil)
						out = append(out, change("parent", deskapi.ChangeRemoved))
					}
				}
				for _, r := range addR {
					out = append(out, change(urlRef(r.URL), addedOr(f.AddRef(r))))
				}
				for _, r := range rmR {
					if f.RemoveRef(r.URL) {
						out = append(out, change(urlRef(r.URL), deskapi.ChangeRemoved))
					} else {
						probs.add(matterAbsent(id, fmt.Sprintf("external ref %s is not on %s", r.URL, id.Ref()), "its external refs"))
					}
				}
				if err := probs.err(); err != nil {
					return nil, err
				}
				noteChanges, err := step(f, now)
				if err != nil {
					return nil, err
				}
				return append(out, noteChanges...), nil
			})
		},
	}
	addNoteFlags(c)
	fl := c.Flags()
	fl.StringVar(&title, "title", "", "New title")
	fl.StringVar(&description, "description", "", "New description")
	fl.StringArrayVar(&addTags, "add-tag", nil, "Add a tag (repeatable)")
	fl.StringArrayVar(&removeTags, "remove-tag", nil, "Remove a tag (repeatable)")
	fl.StringVar(&parent, "parent", "", "Make it a sub-matter of matter <m>")
	fl.BoolVar(&noParent, "no-parent", false, "Remove its parent")
	fl.StringArrayVar(&addRefs, "add-ref", nil, "Add an external ref <url>[=<label>] (repeatable)")
	fl.StringArrayVar(&rm, "remove-ref", nil, "Remove the external ref with this URL (repeatable)")
	return matterLeaf(c)
}

// --- add and remove -------------------------------------------------------

func newMatterAddCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "add <n> <type>:<id> ... [--note T | --clear-note] [--actor A]",
		Short: "Include pull requests, issues or threads in a matter",
		Long: matterUsageText(
			`Include each item in matter <n>: pr:<n>, pr:#<n>, pr:<owner>/<repo>#<n> or a PR`,
			`URL (primary repository only; record another repository's PR with update`,
			`--add-ref), issue:<id> or thread:<id>. An item need not be stored yet. The call`,
			`is all or nothing: one bad ref refuses it, naming every bad ref. An item already`,
			`included reports already_present. An issue that points at the matter through its`,
			`source metadata gets the matter's own link too (added). With --note or`,
			`--clear-note the call names exactly one item: --note sets the one-line note on its`,
			`link (by --actor, else the configured actor), --clear-note removes it (exit 4 when`,
			`the item is not linked or has no note). A closed matter refuses everything but a`,
			`call that changes only the note of a link it holds. --actor without --note has no`,
			`effect.`,
			``,
			matterExitHelp(matterItemWriteExits.with(matterActorExits), exitcode.Usage, exitcode.Unavailable, exitcode.NotFound, exitcode.Config, exitcode.Busy, exitcode.Conflict),
		),
		Example: `  pg-desk matter add 17 pr:123 issue:abc-9
  pg-desk matter add 17 thread:C1/1.5
  pg-desk matter add 17 pr:123 --note "the fix" --actor <session-id>`,
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runMatterIncludes(cmd, args, true)
		},
	}
	addNoteFlags(c)
	return matterLeaf(c)
}

func newMatterRemoveCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "remove <n> <type>:<id> ...",
		Short: "Stop including items in a matter",
		Long: matterUsageText(
			`Remove each item's includes link from matter <n>. The call is all or nothing:`,
			`an item that is not included exits 4 and nothing is removed. An issue that is a`,
			`member only through its own source metadata is refused with 11: change the`,
			`issue's source_type or source_id instead. The link's note, if it has one, is`,
			`removed with the link.`,
			``,
			matterExitHelp(matterItemWriteExits, exitcode.Usage, exitcode.Unavailable, exitcode.NotFound, exitcode.Config, exitcode.Busy, exitcode.Conflict),
		),
		Example: `  pg-desk matter remove 17 pr:123`,
		Args:    cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runMatterIncludes(cmd, args, false)
		},
	}
	return matterLeaf(c)
}

// runMatterIncludes is add (adding true) and remove.
func runMatterIncludes(cmd *cobra.Command, args []string, adding bool) error {
	verb := "remove"
	if adding {
		verb = "add"
	}
	var probs matterProblems
	id, err := parseMatterID(args[0])
	if err != nil {
		probs.addErr(err)
	}
	// A usage problem (2) comes before a configuration that cannot be loaded
	// (7): the items are still checked for spelling without it.
	cfg, cfgErr := loadMatterConfig(cmd.Context())
	targets := parseIncludes(cfg, args[1:], id, &probs)
	var nf noteFlags
	if adding {
		nf = readNoteFlags(cmd, &probs)
		if nf.noteCall() && len(uniqueTargets(targets)) != 1 {
			noteShapeProblem("add", nf, &probs)
		}
	}
	if err := probs.err(); err != nil {
		return err
	}
	if cfgErr != nil {
		return cfgErr
	}
	var by string
	if nf.set {
		if by, err = requireMatterActor(cfg, nf.actor); err != nil {
			return err
		}
	}
	return matterVerbRun(cmd, verb, cfg, id, matterKindUpdated, nf.noteCall(), matterIncludesMutation(cfg, id, targets, adding, nf, by))
}

// uniqueTargets drops repeated targets: a repeated ref is one ref.
func uniqueTargets(in []matter.Target) []matter.Target {
	var out []matter.Target
	for _, tg := range in {
		if !slices.Contains(out, tg) {
			out = append(out, tg)
		}
	}
	return out
}

// matterIncludesMutation is the mutation of add (adding true) and remove of
// targets on matter id; nf and by are the note flags of an add and its
// resolved author.
func matterIncludesMutation(cfg *config.Config, id matter.ID, targets []matter.Target, adding bool, nf noteFlags, by string) matterMutation {
	return func(f *matter.Facts, t *store.MatterTxn, now string) ([]deskapi.Change, error) {
		if f.Status == matter.StatusClosed && !nf.noteCall() {
			return nil, matterClosed(id)
		}
		if adding {
			if !nf.noteCall() {
				return addIncludes(f, targets), nil
			}
			tg := targets[0]
			nt := noteTarget{Link: includes(tg).Key()}
			if nf.clear {
				if e := requireHeld(*f, nt, id); e != nil {
					return nil, e
				}
			}
			out := []deskapi.Change{change(tg.Ref(), addedOr(f.AddLink(includes(tg))))}
			noteChanges, err := noteStep(nf, by, nt, id)(f, now)
			if err != nil {
				return nil, err
			}
			return append(out, noteChanges...), nil
		}
		sources, err := sourceMembers(t, cfg, id)
		if err != nil {
			return nil, err
		}
		var probs matterProblems
		var out []deskapi.Change
		for _, tg := range targets {
			switch {
			case f.RemoveLink(includes(tg)):
				out = append(out, change(tg.Ref(), deskapi.ChangeRemoved))
			case tg.Type == entityTypeIssue && sources[tg.ID]:
				probs.add(&matterError{
					code:   exitcode.Conflict,
					msg:    fmt.Sprintf("%s is a member of %s only through its source metadata", tg.Ref(), id.Ref()),
					remedy: "it joined through its source metadata; change the issue's source_type or source_id",
				})
			default:
				probs.add(matterAbsent(id, fmt.Sprintf("%s is not included in %s", tg.Ref(), id.Ref()), "its members"))
			}
		}
		if err := probs.err(); err != nil {
			return nil, err
		}
		return out, nil
	}
}

// --- relate and unrelate --------------------------------------------------

func newMatterRelateCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "relate <n> <m> ... [--note T | --clear-note] [--actor A]",
		Short: "Mark matters as related work",
		Long: matterUsageText(
			`Relate matter <n> to each matter <m>: <n> holds its own link to <m>, and a pair`,
			`is related when either matter holds one, so both matters' reads show it. Only`,
			`<n> is written, so <m> may be closed; <m> must exist, <n> must be open, and a`,
			`matter cannot be related to itself. <n> already holding the link reports`,
			`already_present. With --note or --clear-note the call names exactly one <m>:`,
			`--note sets the one-line note on <n>'s link (by --actor, else the configured`,
			`actor), --clear-note removes it (exit 4 when <n> holds no link or note). A`,
			`closed <n> accepts only a call that changes just the note. --actor without`,
			`--note has no effect.`,
			``,
			matterExitHelp(matterWriteExits.with(matterActorExits), exitcode.Usage, exitcode.Unavailable, exitcode.NotFound, exitcode.Config, exitcode.Busy, exitcode.Conflict),
		),
		Example: `  pg-desk matter relate 9 4
  pg-desk matter relate 9 4 --note "same root cause" --actor <session-id>`,
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runMatterRelate(cmd, args, true)
		},
	}
	addNoteFlags(c)
	return matterLeaf(c)
}

func newMatterUnrelateCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "unrelate <n> <m> ...",
		Short: "Remove the related mark between matters",
		Long: matterUsageText(
			`Remove matter <n>'s own related link to each matter <m>, with its note. Only <n>`,
			`is written and it must be open; <m> may be closed. The pair stays related while`,
			`<m> holds a link to <n>. An <n> that holds no link to <m> exits 4, naming the`,
			`call that removes <m>'s link when it holds one.`,
			``,
			matterExitHelp(matterWriteExits, exitcode.Usage, exitcode.Unavailable, exitcode.NotFound, exitcode.Config, exitcode.Busy, exitcode.Conflict),
		),
		Example: `  pg-desk matter unrelate 9 4`,
		Args:    cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runMatterRelate(cmd, args, false)
		},
	}
	return matterLeaf(c)
}

// runMatterRelate is relate (relating true) and unrelate.
func runMatterRelate(cmd *cobra.Command, args []string, relating bool) error {
	verb := "unrelate"
	if relating {
		verb = "relate"
	}
	var probs matterProblems
	id, err := parseMatterID(args[0])
	if err != nil {
		probs.addErr(err)
	}
	var others []matter.ID
	for _, a := range args[1:] {
		m, err := parseMatterID(a)
		if err != nil {
			probs.addErr(err)
			continue
		}
		if id != 0 && m == id {
			probs.add(matterUsage(fmt.Sprintf("%s cannot be related to itself", id.Ref()), "name two different matters"))
			continue
		}
		if slices.Contains(others, m) {
			continue // a repeated ref is one ref
		}
		others = append(others, m)
	}
	var nf noteFlags
	if relating {
		nf = readNoteFlags(cmd, &probs)
		if nf.noteCall() && len(others) != 1 {
			noteShapeProblem("relate", nf, &probs)
		}
	}
	if err := probs.err(); err != nil {
		return err
	}
	cfg, err := loadMatterConfig(cmd.Context())
	if err != nil {
		return err
	}
	var by string
	if nf.set {
		if by, err = requireMatterActor(cfg, nf.actor); err != nil {
			return err
		}
	}
	return matterVerbRun(cmd, verb, cfg, id, matterKindUpdated, nf.noteCall(), func(f *matter.Facts, t *store.MatterTxn, now string) ([]deskapi.Change, error) {
		// Only n is written: each other matter is read to check that it
		// exists and, for an unrelate, to name the remedy when it holds the
		// link (INV-MATTER-71).
		readOthers := map[matter.ID]matter.Facts{}
		var probs matterProblems
		for _, m := range others {
			mf, _, found, err := readMatterFacts(t, m)
			if err != nil {
				return nil, err
			}
			if !found {
				probs.add(matterNotFound(m))
				continue
			}
			readOthers[m] = mf
		}
		if f.Status == matter.StatusClosed && !nf.noteCall() {
			probs.add(matterClosed(id))
		}
		if err := probs.err(); err != nil {
			return nil, err
		}
		var out []deskapi.Change
		for _, m := range others {
			onSelf := matter.Link{Relation: matter.RelRelated, Target: matter.Target{Type: matter.EntityType, ID: m.String()}}
			if relating {
				nt := noteTarget{Link: onSelf.Key()}
				if nf.clear {
					if e := requireHeld(*f, nt, id); e != nil {
						probs.add(e)
						continue
					}
				}
				out = append(out, change(m.Ref(), addedOr(f.AddLink(onSelf))))
				noteChanges, err := noteStep(nf, by, nt, id)(f, now)
				if err != nil {
					return nil, err
				}
				out = append(out, noteChanges...)
				continue
			}
			if !f.RemoveLink(onSelf) {
				probs.add(unrelateAbsent(id, m, readOthers[m]))
				continue
			}
			out = append(out, change(m.Ref(), deskapi.ChangeRemoved))
		}
		if err := probs.err(); err != nil {
			return nil, err
		}
		return out, nil
	})
}

// unrelateAbsent is the exit-4 refusal of an unrelate of a matter m that n
// holds no related link to: when m holds the link, the remedy names the call
// that removes it there (and the reopen it needs when m is closed).
func unrelateAbsent(n, m matter.ID, mf matter.Facts) *matterError {
	if hasLink(mf, matter.Link{Relation: matter.RelRelated, Target: matter.Target{Type: matter.EntityType, ID: n.String()}}) {
		remedy := fmt.Sprintf("%s holds the link; remove it there: pg-desk matter unrelate %s %s", m.Ref(), m, n)
		if mf.Status == matter.StatusClosed {
			remedy += fmt.Sprintf(" (it is closed: reopen it first: pg-desk matter reopen %s)", m)
		}
		return &matterError{code: exitcode.NotFound, msg: fmt.Sprintf("%s holds no related link to %s", n.Ref(), m.Ref()), remedy: remedy}
	}
	return matterAbsent(n, fmt.Sprintf("%s and %s are not related", n.Ref(), m.Ref()), "its related matters")
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// --- close and reopen -----------------------------------------------------

func newMatterCloseCmd() *cobra.Command {
	var reason, actor string
	c := &cobra.Command{
		Use:   "close <n> [--reason R] [--actor A]",
		Short: "Close a matter",
		Long: matterUsageText(
			`Close matter <n>: it becomes read-only, keeps its links, and records when, by`,
			`whom (the configured actor, or --actor) and why. Its children are left as they`,
			`are. A closed matter cannot be closed again; there is no delete, so a matter`,
			`created in error is closed with a reason.`,
			``,
			matterExitHelp(matterWriteExits.with(matterActorExits), exitcode.Usage, exitcode.Unavailable, exitcode.NotFound, exitcode.Config, exitcode.Busy, exitcode.Conflict),
		),
		Example: `  pg-desk matter close 17 --reason shipped`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseMatterID(args[0])
			if err != nil {
				return err
			}
			cfg, err := loadMatterConfig(cmd.Context())
			if err != nil {
				return err
			}
			who, err := requireMatterActor(cfg, actor)
			if err != nil {
				return err
			}
			return matterVerbRun(cmd, "close", cfg, id, matterKindClosed, false, func(f *matter.Facts, t *store.MatterTxn, now string) ([]deskapi.Change, error) {
				if f.Status == matter.StatusClosed {
					return nil, matterClosed(id)
				}
				f.Status, f.ClosedAt, f.ClosedBy, f.CloseReason = matter.StatusClosed, now, who, reason
				return []deskapi.Change{change("status", deskapi.ChangeUpdated)}, nil
			})
		},
	}
	c.Flags().StringVar(&reason, "reason", "", "Why the matter is closed")
	c.Flags().StringVar(&actor, "actor", "", "Record this actor as the closer (default: the configured actor)")
	return matterLeaf(c)
}

func newMatterReopenCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "reopen <n>",
		Short: "Reopen a closed matter",
		Long: matterUsageText(
			`Reopen matter <n>: it is open again and loses its closed fields (when, by whom,`,
			`why). Reopening an open matter reports already_present and writes nothing.`,
			``,
			matterExitHelp(matterWriteExits, exitcode.Usage, exitcode.Unavailable, exitcode.NotFound, exitcode.Config, exitcode.Busy),
		),
		Example: `  pg-desk matter reopen 17`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseMatterID(args[0])
			if err != nil {
				return err
			}
			cfg, err := loadMatterConfig(cmd.Context())
			if err != nil {
				return err
			}
			return matterVerbRun(cmd, "reopen", cfg, id, matterKindReopened, false, func(f *matter.Facts, t *store.MatterTxn, _ string) ([]deskapi.Change, error) {
				if f.Status == matter.StatusOpen {
					return []deskapi.Change{change("status", deskapi.ChangeAlreadyPresent)}, nil
				}
				f.Status, f.ClosedAt, f.ClosedBy, f.CloseReason = matter.StatusOpen, "", "", ""
				return []deskapi.Change{change("status", deskapi.ChangeUpdated)}, nil
			})
		},
	}
	return matterLeaf(c)
}
