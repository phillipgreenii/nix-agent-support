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
type matterMutation func(f *matter.Facts, t *store.MatterTxn) ([]deskapi.Change, error)

// applyMatterWrite runs one matter write: it takes the matter lock, and
// inside one MatterTx reads matter id (0 creates one), applies mutate,
// refuses a closed matter unless kind is matterKindReopened, validates the
// facts and writes them with kind, or writes nothing when the facts did not
// change (INV-MATTER-8, INV-MATTER-15). After the commit, still under the
// lock (the store has one writer connection, so the read cannot run inside
// the transaction), it builds the matter's view with changes[] and its
// version.
func applyMatterWrite(ctx context.Context, st *store.Store, cfg *config.Config, id matter.ID, kind string, mutate matterMutation) (*deskapi.MatterView, error) {
	repo := cfg.PrimaryRepo()
	unlock, err := lockMatters(st, repo)
	if err != nil {
		return nil, err
	}
	defer unlock()

	var changes []deskapi.Change
	written := int64(id)
	err = st.MatterTx(ctx, repo, func(t *store.MatterTxn) error {
		var (
			f       matter.Facts
			version int64
			before  []byte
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
		}
		wasClosed := id != 0 && f.Status == matter.StatusClosed
		var err error
		if changes, err = mutate(&f, t); err != nil {
			return err
		}
		if wasClosed && kind != matterKindReopened {
			return matterClosed(id)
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
			Active: f.Status == matter.StatusOpen, Links: matter.LinkRows(f), At: matterNow(),
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	e, found, err := st.GetEntity(ctx, repo, store.EntityTypeMatter, strconv.FormatInt(written, 10))
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("matter %d: not found after its write", written)
	}
	v, err := matterview.Build(ctx, st, cfg, repo, e, 1)
	if err != nil {
		return nil, err
	}
	v.Changes = changes
	return v, nil
}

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

// writeOtherMatter writes another matter's changed facts in the same
// transaction (the far side of a related pair), as a matter_updated.
func writeOtherMatter(t *store.MatterTxn, id matter.ID, f matter.Facts, version int64) error {
	if err := f.Validate(); err != nil {
		return matterUsage(id.Ref()+": "+err.Error(), "fix the value it names and re-run")
	}
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	_, _, err = t.Write(store.MatterWrite{
		ID: int64(id), Facts: b, ExpectedVersion: version, Kind: matterKindUpdated,
		Active: f.Status == matter.StatusOpen, Links: matter.LinkRows(f), At: matterNow(),
	})
	return err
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
func matterVerbRun(cmd *cobra.Command, verb string, cfg *config.Config, id matter.ID, kind string, mutate matterMutation) error {
	ctx := cmd.Context()
	st, err := openMatterWriteStore(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	v, err := applyMatterWrite(ctx, st, cfg, id, kind, mutate)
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
				"use --parent or pg-desk matter relate"))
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

// addIncludes adds each target as an includes link of the matter whose
// source members are sources: present in links[] or as a source member is
// already_present.
func addIncludes(f *matter.Facts, targets []matter.Target, sources map[string]bool) []deskapi.Change {
	var out []deskapi.Change
	for _, tg := range targets {
		l := includes(tg)
		if tg.Type == entityTypeIssue && sources[tg.ID] && !hasLink(*f, l) {
			out = append(out, change(tg.Ref(), deskapi.ChangeAlreadyPresent))
			continue
		}
		out = append(out, change(tg.Ref(), addedOr(f.AddLink(l))))
	}
	return out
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
		Args: cobra.NoArgs,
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
			return matterVerbRun(cmd, "create", cfg, 0, matterKindCreated, func(f *matter.Facts, t *store.MatterTxn) ([]deskapi.Change, error) {
				var probs matterProblems
				if parentID != 0 {
					if err := checkParent(t, 0, parentID, &probs); err != nil {
						return nil, err
					}
				}
				if err := probs.err(); err != nil {
					return nil, err
				}
				// A bead may already name the id this create takes as its
				// source; it is then already a member.
				next, err := t.Counter()
				if err != nil {
					return nil, err
				}
				sources, err := sourceMembers(t, cfg, matter.ID(next+1))
				if err != nil {
					return nil, err
				}
				now := matterNow()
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
				out = append(out, addIncludes(f, targets, sources)...)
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
		Use:   "update <n> [--title T] [--description D] [--add-tag T] [--remove-tag T] [--parent <m> | --no-parent] [--add-ref <url>[=<label>]] [--remove-ref <url>]",
		Short: "Change a matter's title, description, tags, parent or external refs",
		Long: matterUsageText(
			`Change matter <n>. The list flags may repeat. With no change flag, or with`,
			`both --parent and --no-parent, it is a usage error. Setting a value it already`,
			`holds, or adding a tag or URL already there, reports already_present and`,
			`writes nothing for it; removing what is not there exits 4. A parent must exist,`,
			`be open and not be the matter or one of its descendants. A closed matter`,
			`refuses every update (reopen it first).`,
			``,
			matterExitHelp(matterWriteExits, exitcode.Usage, exitcode.Unavailable, exitcode.NotFound, exitcode.Config, exitcode.Busy, exitcode.Conflict),
		),
		Example: `  pg-desk matter update 17 --title "Retry flaky client calls" --add-tag client
  pg-desk matter update 21 --no-parent
  pg-desk matter update 17 --add-ref "https://example.com/q?a=b="`,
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
			addR := parseRefs(addRefs, &probs)
			rmR := parseRefs(rm, &probs)
			if err := probs.err(); err != nil {
				return err
			}
			cfg, err := loadMatterConfig(cmd.Context())
			if err != nil {
				return err
			}
			return matterVerbRun(cmd, "update", cfg, id, matterKindUpdated, func(f *matter.Facts, t *store.MatterTxn) ([]deskapi.Change, error) {
				var probs matterProblems
				if parentID != 0 {
					if parentID == id {
						probs.add(&matterError{code: exitcode.Conflict, msg: fmt.Sprintf("%s cannot be its own parent", id.Ref()), remedy: "choose another parent"})
					} else if err := checkParent(t, id, parentID, &probs); err != nil {
						return nil, err
					}
				}
				if f.Status == matter.StatusClosed {
					probs.add(matterClosed(id))
					return nil, probs.err()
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
				return out, nil
			})
		},
	}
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
		Use:   "add <n> <type>:<id> ...",
		Short: "Include pull requests, issues or threads in a matter",
		Long: matterUsageText(
			`Include each item in matter <n>: pr:<n>, pr:#<n>, pr:<owner>/<repo>#<n> or a PR`,
			`URL (primary repository only; record another repository's PR with update`,
			`--add-ref), issue:<id> or thread:<id>. An item need not be stored yet. The call`,
			`is all or nothing: one bad ref refuses it, naming every bad ref. An item already`,
			`included, or an issue that joined through its source metadata, reports`,
			`already_present.`,
			``,
			matterExitHelp(matterItemWriteExits, exitcode.Usage, exitcode.Unavailable, exitcode.NotFound, exitcode.Config, exitcode.Busy, exitcode.Conflict),
		),
		Example: `  pg-desk matter add 17 pr:123 issue:abc-9
  pg-desk matter add 17 thread:C1/1.5`,
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runMatterIncludes(cmd, args, true)
		},
	}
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
			`issue's source_type or source_id instead.`,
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
	if err := probs.err(); err != nil {
		return err
	}
	if cfgErr != nil {
		return cfgErr
	}
	return matterVerbRun(cmd, verb, cfg, id, matterKindUpdated, matterIncludesMutation(cfg, id, targets, adding))
}

// matterIncludesMutation is the mutation of add (adding true) and remove of
// targets on matter id.
func matterIncludesMutation(cfg *config.Config, id matter.ID, targets []matter.Target, adding bool) matterMutation {
	return func(f *matter.Facts, t *store.MatterTxn) ([]deskapi.Change, error) {
		if f.Status == matter.StatusClosed {
			return nil, matterClosed(id)
		}
		sources, err := sourceMembers(t, cfg, id)
		if err != nil {
			return nil, err
		}
		if adding {
			return addIncludes(f, targets, sources), nil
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
		Use:   "relate <n> <m> ...",
		Short: "Mark matters as related work",
		Long: matterUsageText(
			`Relate matter <n> to each matter <m>. The link is stored once, on the lower id,`,
			`whichever order the two are named in, and both matters' reads show it. Both`,
			`matters must exist and be open; a matter cannot be related to itself. A pair`,
			`already related reports already_present.`,
			``,
			matterExitHelp(matterWriteExits, exitcode.Usage, exitcode.Unavailable, exitcode.NotFound, exitcode.Config, exitcode.Busy, exitcode.Conflict),
		),
		Example: `  pg-desk matter relate 9 4`,
		Args:    cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runMatterRelate(cmd, args, true)
		},
	}
	return matterLeaf(c)
}

func newMatterUnrelateCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "unrelate <n> <m> ...",
		Short: "Remove the related mark between matters",
		Long: matterUsageText(
			`Remove the related link between matter <n> and each matter <m>, from whichever`,
			`side holds it. Both matters must be open; a pair that is not related exits 4.`,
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
	if err := probs.err(); err != nil {
		return err
	}
	cfg, err := loadMatterConfig(cmd.Context())
	if err != nil {
		return err
	}
	return matterVerbRun(cmd, verb, cfg, id, matterKindUpdated, func(f *matter.Facts, t *store.MatterTxn) ([]deskapi.Change, error) {
		type side struct {
			facts   matter.Facts
			version int64
			dirty   bool
		}
		sides := map[matter.ID]*side{}
		var probs matterProblems
		for _, m := range others {
			if _, ok := sides[m]; ok {
				continue
			}
			mf, version, found, err := readMatterFacts(t, m)
			if err != nil {
				return nil, err
			}
			if !found {
				probs.add(matterNotFound(m))
				continue
			}
			sides[m] = &side{facts: mf, version: version}
		}
		if f.Status == matter.StatusClosed {
			probs.add(matterClosed(id))
		}
		for _, m := range others {
			if s, ok := sides[m]; ok && s.facts.Status == matter.StatusClosed {
				probs.add(&matterError{code: exitcode.Conflict, msg: fmt.Sprintf("%s is closed; a related link needs both matters open", m.Ref()), remedy: "reopen it first: pg-desk matter reopen " + m.String()})
			}
		}
		if err := probs.err(); err != nil {
			return nil, err
		}
		var out []deskapi.Change
		for _, m := range others {
			s := sides[m]
			onSelf := matter.Link{Relation: matter.RelRelated, Target: matter.Target{Type: matter.EntityType, ID: m.String()}}
			onOther := matter.Link{Relation: matter.RelRelated, Target: matter.Target{Type: matter.EntityType, ID: id.String()}}
			if relating {
				if hasLink(*f, onSelf) || hasLink(s.facts, onOther) {
					out = append(out, change(m.Ref(), deskapi.ChangeAlreadyPresent))
					continue
				}
				if owner, _ := matter.CanonicalRelated(id, m); owner == id {
					f.AddLink(onSelf)
				} else {
					s.facts.AddLink(onOther)
					s.dirty = true
				}
				out = append(out, change(m.Ref(), deskapi.ChangeAdded))
				continue
			}
			removed := f.RemoveLink(onSelf)
			if s.facts.RemoveLink(onOther) {
				removed, s.dirty = true, true
			}
			if !removed {
				probs.add(matterAbsent(id, fmt.Sprintf("%s and %s are not related", id.Ref(), m.Ref()), "its related matters"))
				continue
			}
			out = append(out, change(m.Ref(), deskapi.ChangeRemoved))
		}
		if err := probs.err(); err != nil {
			return nil, err
		}
		for _, m := range others {
			if s := sides[m]; s.dirty {
				if err := writeOtherMatter(t, m, s.facts, s.version); err != nil {
					return nil, err
				}
				s.dirty = false
			}
		}
		return out, nil
	})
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
			return matterVerbRun(cmd, "close", cfg, id, matterKindClosed, func(f *matter.Facts, t *store.MatterTxn) ([]deskapi.Change, error) {
				if f.Status == matter.StatusClosed {
					return nil, matterClosed(id)
				}
				f.Status, f.ClosedAt, f.ClosedBy, f.CloseReason = matter.StatusClosed, matterNow(), who, reason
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
			return matterVerbRun(cmd, "reopen", cfg, id, matterKindReopened, func(f *matter.Facts, t *store.MatterTxn) ([]deskapi.Change, error) {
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
