package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"

	"github.com/phillipgreenii/x/exitcode"
	"github.com/spf13/cobra"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/changes"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/matter"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/matterview"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/pkg/deskapi"
)

// The reading matter verbs (docs/behavior/pg-desk/matter.md, "Reading a
// matter", "Finding a matter" and "The record"): show, list and history.
// Each parses its whole input first (a usage problem is exit 2 before the
// configuration loads), then opens the store read-only through
// deskStoreOpenReadOnly: a read creates no store, takes no lock, writes
// nothing and calls no network (INV-MATTER-27).

// The status values of matter list.
const (
	matterStatusAll = "all"
)

// matterReadExitHelp is the exit-code block of the reading verbs.
func matterReadExitHelp() string {
	return matterExitHelp(matterReadExits, exitcode.Usage, exitcode.Unavailable, exitcode.NotFound, exitcode.Config)
}

// openMatterReadStore opens the store of a reading verb read-only. A missing
// store is not created: it is exit 3, as is a store that cannot be opened or
// one on the retired schema (INV-MATTER-59).
func openMatterReadStore(ctx context.Context) (*store.Store, error) {
	st, err := deskStoreOpenReadOnly()
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, &matterError{code: exitcode.Unavailable, msg: "matter: no pg-desk store at " + store.DefaultPath() + " yet", remedy: "a read never creates it; a write does: pg-desk matter create --title T"}
		}
		return nil, &matterError{code: exitcode.Unavailable, msg: "matter: open store read-only: " + err.Error(), remedy: "check the pg-desk store path and permissions, then re-run"}
	}
	if err := st.RequireNewSchema(ctx); err != nil {
		_ = st.Close()
		return nil, &matterError{code: exitcode.Unavailable, msg: "matter: " + err.Error(), remedy: "migrate the store with a release that still has pg-desk migrate --cutover, then re-run"}
	}
	return st, nil
}

// readMatterRow reads matter id of repo; a missing one is exit 4.
func readMatterRow(ctx context.Context, st *store.Store, repo string, id matter.ID) (store.Entity, error) {
	e, found, err := st.GetEntity(ctx, repo, store.EntityTypeMatter, id.String())
	if err != nil {
		return store.Entity{}, err
	}
	if !found {
		return store.Entity{}, matterNotFound(id)
	}
	return e, nil
}

// matterReadErr keeps a refusal as it is and names the verb on any other
// (unexpected) error, exit 1 with its way out.
func matterReadErr(verb string, err error) error { return matterUnexpected(verb, err) }

// --- show -----------------------------------------------------------------

func newMatterShowCmd() *cobra.Command {
	var depth int
	c := &cobra.Command{
		Use:   "show <n> [--depth 0|1]",
		Short: "Read a matter: its members, related items and the matters around it",
		Long: matterUsageText(
			`Read matter <n> from the store, offline: its own record, its direct members`,
			`(the items it includes and the issues whose source metadata names it), the`,
			`entities they reach one link further by work, jira, source, mentions or an`,
			`operator-recorded references link (--depth 1, the default; --depth 0 lists`,
			`none), the items they depend on or are blocked by, and its parent, children`,
			`and related matters. A member the store does not hold is listed as not stored`,
			`with the command that fetches it. Each row carries the note written on the`,
			`matter's own link or ref ("note:" in text, note_source "matter" in JSON), else the`,
			`first line of the item's own text ("item:", note_source "item"); a reached member`,
			`never carries a written note. The text form puts parent, children and related on`,
			`one line each unless one of them has a note. The read writes nothing and has no`,
			`--refresh.`,
			``,
			matterReadExitHelp(),
		),
		Example: `  pg-desk matter show 17
  pg-desk matter show matter:17 --depth 0 --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var probs matterProblems
			id, err := parseMatterID(args[0])
			if err != nil {
				probs.addErr(err)
			}
			if depth != 0 && depth != 1 {
				probs.add(matterUsage(fmt.Sprintf("--depth %d: use 0 or 1", depth), "see pg-desk matter show --help"))
			}
			if err := probs.err(); err != nil {
				return err
			}
			ctx := cmd.Context()
			cfg, err := loadMatterConfig(ctx)
			if err != nil {
				return err
			}
			st, err := openMatterReadStore(ctx)
			if err != nil {
				return err
			}
			defer func() { _ = st.Close() }()
			repo := cfg.PrimaryRepo()
			e, err := readMatterRow(ctx, st, repo, id)
			if err != nil {
				return matterReadErr("show", err)
			}
			v, err := matterview.Build(ctx, st, cfg, repo, e, depth)
			if err != nil {
				return matterReadErr("show", err)
			}
			return printMatter(cmd, matterview.VerbShow, v)
		},
	}
	c.Flags().IntVar(&depth, "depth", 1, "1 lists the members' reached entities, 0 lists direct members only")
	return matterLeaf(c)
}

// --- list -----------------------------------------------------------------

// parseMemberTarget parses the item of list --member, spelled as a link
// target is: pr, issue or thread (a matter is not a member). A pull request
// resolves against the configured repositories: one that names its
// repository against that one, a bare number against the global --repo when
// one is given, else the primary (any configured repository is allowed). With
// a nil cfg only the spelling is checked.
func parseMemberTarget(cfg *config.Config, s string) (matter.Target, error) {
	var patterns []string
	if cfg != nil {
		patterns = cfg.TicketPatterns
	}
	t, err := parseItemTarget(s, "--member: ", patterns)
	if err != nil {
		return matter.Target{}, err
	}
	if t.Type == matter.EntityType {
		return matter.Target{}, matterUsage(fmt.Sprintf("--member %s: a matter is not a member", strings.TrimSpace(s)),
			"use --parent for its children, or pg-desk matter show")
	}
	if t.Type == entityTypePR && cfg != nil {
		_, id, err := resolveMatterPR(cfg, t.ID)
		if err != nil {
			var me *matterError
			if errors.As(err, &me) {
				return matter.Target{}, me
			}
			return matter.Target{}, matterUsage(fmt.Sprintf("--member %s: %v", strings.TrimSpace(s), err),
				"name a pull request of a configured repository ("+strings.Join(cfg.RepoRemotes(), ", ")+"), as pr:<n>, pr:<owner>/<repo>#<n> or a PR URL")
		}
		t.ID = id
	}
	return t, nil
}

func newMatterListCmd() *cobra.Command {
	var (
		status, member, parent string
		tags                   []string
	)
	c := &cobra.Command{
		Use:   "list [--status open|closed|all] [--tag T ...] [--member <type>:<id>] [--parent <n>]",
		Short: "List matters, or find the matters an item is in",
		Long: matterUsageText(
			`List matters by id, each with its status, tags, parent and direct member count.`,
			`The default status is open. --tag given twice needs both tags. --member answers`,
			`"which matters is this item in": it counts direct and reached membership, need`,
			`not name a stored item, and makes the default status all, because a closed`,
			`matter that holds the item is the answer. --parent <n> lists the children of`,
			`matter <n>. An empty answer is exit 0. --json prints pg-desk.matter-list/v1.`,
			``,
			matterExitHelp(matterListExits, exitcode.Usage, exitcode.Unavailable, exitcode.NotFound, exitcode.Config),
		),
		Example: `  pg-desk matter list
  pg-desk matter list --member pr:123
  pg-desk matter list --tag reliability --status all --json`,
		Args: matterNoArgs("to read one matter: pg-desk matter show <n>"),
		RunE: func(cmd *cobra.Command, args []string) error {
			var probs matterProblems
			fl := cmd.Flags()
			if fl.Changed("status") && status != matter.StatusOpen && status != matter.StatusClosed && status != matterStatusAll {
				probs.add(matterUsage(fmt.Sprintf("--status %q is not a status", status), "use open, closed or all"))
			}
			wantTags := parseTags(tags, &probs)
			var parentID matter.ID
			if fl.Changed("parent") {
				p, err := parseMatterID(parent)
				if err != nil {
					probs.add(withMsgPrefix(err, "--parent: "))
				}
				parentID = p
			}
			withMember := fl.Changed("member")
			if withMember {
				if _, err := parseMemberTarget(nil, member); err != nil {
					probs.addErr(err)
				}
			}
			if err := probs.err(); err != nil {
				return err
			}
			ctx := cmd.Context()
			cfg, err := loadMatterConfig(ctx)
			if err != nil {
				return err
			}
			var target matter.Target
			if withMember {
				if target, err = parseMemberTarget(cfg, member); err != nil {
					return err
				}
			}
			if !fl.Changed("status") {
				status = matter.StatusOpen
				if withMember {
					status = matterStatusAll
				}
			}
			st, err := openMatterReadStore(ctx)
			if err != nil {
				return err
			}
			defer func() { _ = st.Close() }()
			l, err := listMatters(ctx, st, cfg, matterListQuery{
				status: status, tags: wantTags, parent: parentID, member: target, withMember: withMember,
			})
			if err != nil {
				return matterReadErr("list", err)
			}
			return printMatterList(cmd, l)
		},
	}
	fl := c.Flags()
	fl.StringVar(&status, "status", "", "open, closed or all (default open; all with --member)")
	fl.StringArrayVar(&tags, "tag", nil, "Only matters with this tag (repeatable: every tag is needed)")
	fl.StringVar(&member, "member", "", "Only matters that hold this item <type>:<id>, directly or reached")
	fl.StringVar(&parent, "parent", "", "Only the children of matter <n>")
	matterLeaf(c)
	fl.Lookup(matterFlagJSON).Usage = "Print the pg-desk.matter-list/v1 document (also selected by PG_DESK_OUTPUT=json)"
	return c
}

// matterListQuery is what matter list selects.
type matterListQuery struct {
	status     string
	tags       []string
	parent     matter.ID // 0: any
	member     matter.Target
	withMember bool
}

// listMatters reads every matter of the primary repository, in id order, and
// keeps those query selects.
func listMatters(ctx context.Context, st *store.Store, cfg *config.Config, q matterListQuery) (deskapi.MatterList, error) {
	repo := cfg.PrimaryRepo()
	out := deskapi.MatterList{Contract: deskapi.MatterListContract, Verb: "list", Matters: []deskapi.MatterListItem{}}
	if q.parent != 0 {
		if _, err := readMatterRow(ctx, st, repo, q.parent); err != nil {
			return out, err
		}
	}
	rows, err := st.ListMatters(ctx, repo)
	if err != nil {
		return out, err
	}
	for _, e := range rows {
		id, err := matter.ParseID(e.EntityID)
		if err != nil {
			return out, fmt.Errorf("matter row %q: %w", e.EntityID, err)
		}
		f, err := matter.DecodeFacts([]byte(e.Facts))
		if err != nil {
			return out, fmt.Errorf("%s: %w", id.Ref(), err)
		}
		if q.status != matterStatusAll && f.Status != q.status {
			continue
		}
		if !hasEveryTag(f.Tags, q.tags) {
			continue
		}
		p, hasParent := parentOf(f)
		if q.parent != 0 && (!hasParent || p != q.parent) {
			continue
		}
		var members int
		if q.withMember {
			direct, reached, err := matterview.MembersOf(ctx, st, cfg, repo, e)
			if err != nil {
				return out, err
			}
			if !holds(direct, q.member) && !holds(reached, q.member) {
				continue
			}
			members = len(direct)
		} else if members, err = matterview.DirectCount(ctx, st, cfg, repo, e); err != nil {
			return out, err
		}
		item := deskapi.MatterListItem{
			MatterRef: deskapi.MatterRef{ID: int64(id), Ref: id.Ref(), Title: f.Title, Status: f.Status, Tags: append([]string{}, f.Tags...)},
			Members:   members,
		}
		if hasParent {
			pid := int64(p)
			item.Parent = &pid
		}
		out.Matters = append(out.Matters, item)
	}
	return out, nil
}

func hasEveryTag(have, want []string) bool {
	for _, w := range want {
		found := false
		for _, h := range have {
			found = found || h == w
		}
		if !found {
			return false
		}
	}
	return true
}

func holds(ms []deskapi.Member, t matter.Target) bool {
	for _, m := range ms {
		if m.Type == t.Type && m.ID == t.ID {
			return true
		}
	}
	return false
}

// printMatterList prints the list as pg-desk.matter-list/v1 under --json,
// else one line per matter.
func printMatterList(cmd *cobra.Command, l deskapi.MatterList) error {
	w := cmd.OutOrStdout()
	if matterJSON(cmd) {
		b, err := deskapi.EncodeMatterList(l)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(w, "%s\n", b)
		return err
	}
	return renderMatterList(w, l)
}

// renderMatterList writes one line per matter:
// matter:<n> "<title>"  <status>  [tags]  parent matter:<p>  <k> members.
func renderMatterList(w io.Writer, l deskapi.MatterList) error {
	var b strings.Builder
	if len(l.Matters) == 0 {
		b.WriteString("no matters\n")
	}
	for _, m := range l.Matters {
		fmt.Fprintf(&b, "%s  %s", matterRefText(m.ID, m.Title), m.Status)
		if len(m.Tags) > 0 {
			fmt.Fprintf(&b, "  [%s]", strings.Join(m.Tags, ", "))
		}
		if m.Parent != nil {
			fmt.Fprintf(&b, "  parent %s", matter.ID(*m.Parent).Ref())
		}
		noun := "members"
		if m.Members == 1 {
			noun = "member"
		}
		fmt.Fprintf(&b, "  %d %s\n", m.Members, noun)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// --- history --------------------------------------------------------------

func newMatterHistoryCmd() *cobra.Command {
	var limit int
	c := &cobra.Command{
		Use:   "history <n> [--limit N]",
		Short: "List a matter's change records, newest first",
		Long: matterUsageText(
			`List matter <n>'s change records newest first, in the JSON of the typed history`,
			`and one line per record: <seq>  v<version>  <time>  <kinds>  origin=<origin>.`,
			`--limit N keeps the N newest (0, the default, keeps all). The records hold no`,
			`actor and no old values. A matter that does not exist exits 4.`,
			``,
			matterReadExitHelp(),
		),
		Example: `  pg-desk matter history 17
  pg-desk matter history 17 --limit 1 --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var probs matterProblems
			id, err := parseMatterID(args[0])
			if err != nil {
				probs.addErr(err)
			}
			if limit < 0 {
				probs.add(matterUsage(fmt.Sprintf("--limit %d is negative", limit), "use 0 (all records) or a positive number"))
			}
			if err := probs.err(); err != nil {
				return err
			}
			ctx := cmd.Context()
			cfg, err := loadMatterConfig(ctx)
			if err != nil {
				return err
			}
			st, err := openMatterReadStore(ctx)
			if err != nil {
				return err
			}
			defer func() { _ = st.Close() }()
			repo := cfg.PrimaryRepo()
			e, err := readMatterRow(ctx, st, repo, id)
			if err != nil {
				return matterReadErr("history", err)
			}
			rows, err := st.ListEntityHistory(ctx, repo, store.EntityTypeMatter, id.String(), limit)
			if err != nil {
				return matterReadErr("history", err)
			}
			title := changes.TitleFromFacts(store.EntityTypeMatter, e.Facts)
			records := make([]changes.Record, 0, len(rows))
			for _, r := range rows {
				kinds := r.Kinds
				if kinds == nil {
					kinds = []string{}
				}
				records = append(records, changes.Record{
					Seq: r.Seq, Type: r.EntityType, ID: r.EntityID, Title: title,
					Version: r.Version, Kinds: kinds, Origin: r.Origin, At: r.At,
				})
			}
			if matterJSON(cmd) {
				return writeHistoryJSON(cmd.OutOrStdout(), records)
			}
			return renderMatterHistory(cmd.OutOrStdout(), records)
		},
	}
	c.Flags().IntVar(&limit, "limit", 0, "Return at most N records (0 = all)")
	matterLeaf(c)
	c.Flags().Lookup(matterFlagJSON).Usage = `Print {"records": [...]} (also selected by PG_DESK_OUTPUT=json)`
	return c
}

// renderMatterHistory prints one line per record, the typed history's line
// with the version after the sequence (INV-MATTER-9):
// <seq>  v<version>  <at>  <kinds joined by ", ">  origin=<origin>.
func renderMatterHistory(w io.Writer, records []changes.Record) error {
	for _, r := range records {
		if _, err := fmt.Fprintf(w, "%d  v%d  %s  %s  origin=%s\n", r.Seq, r.Version, r.At, strings.Join(r.Kinds, ", "), r.Origin); err != nil {
			return err
		}
	}
	return nil
}
