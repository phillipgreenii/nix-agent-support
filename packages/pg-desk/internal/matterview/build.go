// Package matterview is the read of one matter (docs/behavior/pg-desk/
// matter.md, "Reading a matter"): its direct members, the entities they reach,
// the items related to them and the matters around it, as the
// pg-desk.matter/v1 document.
//
// The matter's own links are read from its facts; the store's link rows are
// used only for reverse lookups (the issues whose source names the matter,
// the children, the other side of a related link, and every link that
// reaches or relates an entity). Those lookups are per entity
// (ListXrefLinksFrom and ListXrefLinksTo): the repository-wide listing leaves
// out every row with a matter end. Everything here is read-only and offline:
// it reads through Reader and never writes, execs or opens a connection, so a
// caller MAY hand it a store opened read-only.
package matterview

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/changes"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/dependency"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/links"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/matter"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/ticketkey"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/pkg/deskapi"
)

// Reader is the read-only slice of the store the matter read needs: the
// dependency resolvers' reads plus a single-row read. *store.Store satisfies
// it.
type Reader interface {
	dependency.Reader
	GetEntity(ctx context.Context, repo, entityType, entityID string) (store.Entity, bool, error)
}

// VerbShow is the verb a read document carries; a writing verb overwrites it.
const VerbShow = "show"

// The relations that reach an entity from a direct member, in the order that
// chooses a reached member's via. A references link reaches only when an
// operator recorded it (external origin).
var reachOrder = []string{"work", "jira", "source", "mentions", "references"}

// The relations that make an entity a related item, in the order that chooses
// its via: a dependency (stored or derived), a bead's blocker, a parent.
const (
	relDependsOn = dependency.RelationDependsOn
	relBlocks    = dependency.EdgeBlocks
	relParent    = "parent"
	relSource    = "source"
	relRelated   = string(matter.RelRelated)
)

var relatedOrder = []string{relDependsOn, relBlocks, relParent}

// typeOrder orders members by type: pr, issue, thread, then any other type.
var typeOrder = map[string]int{"pr": 0, "issue": 1, "thread": 2}

const (
	originExternalPrefix = "external:"
	originLegacy         = "derived:legacy"
	originMatter         = "derived:" + store.EntityTypeMatter
)

type key struct{ typ, id string }

func (k key) ref() string { return k.typ + ":" + k.id }

// node is an entity the read lists, with the repository it is read under.
type node struct {
	key
	repo string
}

// via is one link that reaches (or relates) an entity, with the ranks that
// choose between several.
type via struct {
	from      key
	relation  string
	direction string
	rank      int
}

func (v via) less(o via) bool {
	if v.rank != o.rank {
		return v.rank < o.rank
	}
	if v.from.id != o.from.id {
		return naturalLess(v.from.id, o.from.id)
	}
	if v.from.typ != o.from.typ {
		return typeLess(v.from.typ, o.from.typ)
	}
	return v.direction == deskapi.DirectionOut && o.direction != deskapi.DirectionOut
}

// found is a reached or related entity and the link that lists it.
type found struct {
	node
	via via
}

// Build reads matter e (a row of type matter of repo, the primary
// repository) into its pg-desk.matter/v1 document. depth is 1 (members reach
// one link further) or 0 (direct members only); any other value is an error.
// The document's verb is "show" and it carries no changes; a writing verb
// sets both.
func Build(ctx context.Context, r Reader, cfg *config.Config, repo string, e store.Entity, depth int) (*deskapi.MatterView, error) {
	if depth != 0 && depth != 1 {
		return nil, fmt.Errorf("matter read: depth %d; use 0 or 1", depth)
	}
	id, facts, err := decode(e)
	if err != nil {
		return nil, err
	}
	b := &builder{r: r, cfg: cfg, repo: repo, matterID: id, facts: facts, resolvers: map[string]*dependency.Resolver{}}
	if err := b.members(ctx, depth); err != nil {
		return nil, err
	}
	if err := b.related(ctx); err != nil {
		return nil, err
	}

	v := &deskapi.MatterView{
		Contract: deskapi.MatterContract,
		Verb:     VerbShow,
		Version:  e.Version,
		Matter:   head(id, facts),
	}
	if v.Members, err = b.listMembers(ctx); err != nil {
		return nil, err
	}
	if v.RelatedItems, err = b.listFound(ctx, b.relatedFound); err != nil {
		return nil, err
	}
	for _, m := range v.Members {
		if !m.Known {
			v.NotStored = append(v.NotStored, deskapi.NotStored{Type: m.Type, ID: m.ID, Remedy: "pg-desk " + m.Type + " refresh " + m.ID})
		} else if m.SnapshotAt != "" && (v.AsOf == "" || m.SnapshotAt < v.AsOf) {
			v.AsOf = m.SnapshotAt
		}
	}
	v.Counts = deskapi.Counts{Direct: len(b.direct), Reached: len(b.reached), Related: len(v.RelatedItems), NotStored: len(v.NotStored)}
	if err := b.around(ctx, v); err != nil {
		return nil, err
	}
	v.Members = orEmpty(v.Members)
	v.RelatedItems = orEmpty(v.RelatedItems)
	v.NotStored = orEmpty(v.NotStored)
	return v, nil
}

// MembersOf returns matter e's direct and reached members (depth 1), each
// list in the read's order: the membership "which matters hold this item"
// answers counts both. The two lists share no backing array.
func MembersOf(ctx context.Context, r Reader, cfg *config.Config, repo string, e store.Entity) (direct, reached []deskapi.Member, err error) {
	id, facts, err := decode(e)
	if err != nil {
		return nil, nil, err
	}
	b := &builder{r: r, cfg: cfg, repo: repo, matterID: id, facts: facts}
	if err := b.members(ctx, 1); err != nil {
		return nil, nil, err
	}
	all, err := b.listMembers(ctx)
	if err != nil {
		return nil, nil, err
	}
	n := len(b.direct)
	return all[:n:n], all[n:], nil
}

// DirectCount returns the number of matter e's direct members: its includes
// targets plus the issues whose source link names it. It reads no member row
// and reaches nothing, so a listing of many matters stays cheap.
func DirectCount(ctx context.Context, r Reader, cfg *config.Config, repo string, e store.Entity) (int, error) {
	id, facts, err := decode(e)
	if err != nil {
		return 0, err
	}
	b := &builder{r: r, cfg: cfg, repo: repo, matterID: id, facts: facts}
	if err := b.members(ctx, 0); err != nil {
		return 0, err
	}
	return len(b.direct), nil
}

func decode(e store.Entity) (matter.ID, matter.Facts, error) {
	if e.EntityType != matter.EntityType {
		return 0, matter.Facts{}, fmt.Errorf("matter read: %s %s is not a matter", e.EntityType, e.EntityID)
	}
	id, err := matter.ParseID(e.EntityID)
	if err != nil {
		return 0, matter.Facts{}, fmt.Errorf("matter read: %w", err)
	}
	facts, err := matter.DecodeFacts([]byte(e.Facts))
	if err != nil {
		return 0, matter.Facts{}, fmt.Errorf("matter read %s: %w", id.Ref(), err)
	}
	return id, facts, nil
}

// noteFields is a row's hint: the matter's written note when n has one, else
// the fallback line, else none.
func noteFields(n matter.Note, fallback string) deskapi.NoteFields {
	switch {
	case n.Text != "":
		return deskapi.NoteFields{Note: n.Text, NoteSource: deskapi.NoteSourceMatter, NoteBy: n.By, NoteAt: n.At}
	case fallback != "":
		return deskapi.NoteFields{Note: fallback, NoteSource: deskapi.NoteSourceItem}
	}
	return deskapi.NoteFields{}
}

func head(id matter.ID, f matter.Facts) deskapi.MatterHead {
	refs := make([]deskapi.ExternalRef, 0, len(f.ExternalRefs))
	for _, r := range f.ExternalRefs {
		refs = append(refs, deskapi.ExternalRef{URL: r.URL, Label: r.Label, NoteFields: noteFields(r.Note, "")})
	}
	return deskapi.MatterHead{
		ID: int64(id), Ref: id.Ref(), Title: f.Title, Description: f.Description, Status: f.Status,
		Tags: append([]string{}, f.Tags...), ExternalRefs: refs,
		CreatedAt: f.CreatedAt, CreatedBy: f.CreatedBy,
		ClosedAt: f.ClosedAt, ClosedBy: f.ClosedBy, CloseReason: f.CloseReason,
	}
}

type builder struct {
	r        Reader
	cfg      *config.Config
	repo     string
	matterID matter.ID
	facts    matter.Facts

	direct       []node
	isDirect     map[key]bool
	truncated    map[key]bool
	reached      map[key]found
	relatedFound map[key]found
	// toMatter is every row arriving at the matter, by repository read.
	toMatter  []store.XrefLink
	resolvers map[string]*dependency.Resolver
}

// repos is every configured repository, the primary first; the incoming
// lookups read each, because a link row lives under its source entity's
// repository.
func (b *builder) repos() []string {
	out := []string{b.repo}
	for _, r := range b.cfg.RepoRemotes() {
		if !strings.EqualFold(strings.TrimSpace(r), strings.TrimSpace(b.repo)) {
			out = append(out, r)
		}
	}
	return out
}

// repoOf is the repository an entity is read under: a pull request's own
// configured repository, else the primary one (issues and threads belong to
// the primary repository).
func (b *builder) repoOf(typ, id string) string {
	if typ == dependency.TypePR {
		if i := strings.LastIndexByte(id, '#'); i > 0 {
			if r, ok := b.cfg.ConfiguredRepo(id[:i]); ok {
				return r
			}
		}
	}
	return b.repo
}

// members finds the direct members and, at depth 1, the reached ones.
func (b *builder) members(ctx context.Context, depth int) error {
	b.isDirect = map[key]bool{}
	b.truncated = map[key]bool{}
	b.reached = map[key]found{}
	add := func(n node) {
		if !b.isDirect[n.key] {
			b.isDirect[n.key] = true
			b.direct = append(b.direct, n)
		}
	}
	for _, l := range b.facts.Links {
		if l.Relation == matter.RelIncludes {
			add(node{key{l.Target.Type, l.Target.ID}, b.repoOf(l.Target.Type, l.Target.ID)})
		}
	}
	for _, repo := range b.repos() {
		rows, err := b.r.ListXrefLinksTo(ctx, repo, matter.EntityType, b.matterID.String())
		if err != nil {
			return fmt.Errorf("matter read %s: links to it: %w", b.matterID.Ref(), err)
		}
		b.toMatter = append(b.toMatter, rows...)
		for _, l := range rows {
			if l.Relation == relSource && l.FromType == dependency.TypeIssue {
				add(node{key{l.FromType, l.FromID}, l.Repo})
			}
		}
	}
	sortNodes(b.direct)
	if depth == 0 {
		return nil
	}
	limit := b.cfg.MatterReachCap()
	for _, d := range b.direct {
		byRel, err := b.reach(ctx, d)
		if err != nil {
			return err
		}
		for rank, rel := range reachOrder {
			cands := byRel[rel]
			if len(cands) > limit {
				b.truncated[d.key] = true
				continue
			}
			for _, c := range cands {
				if b.isDirect[c.key] {
					continue
				}
				c.via.rank = rank
				if have, ok := b.reached[c.key]; !ok || c.via.less(have.via) {
					b.reached[c.key] = c
				}
			}
		}
	}
	return nil
}

// reach returns the entities one reaching link away from direct member d, by
// relation, each once (out before in). A matter end and d itself are left
// out.
func (b *builder) reach(ctx context.Context, d node) (map[string][]found, error) {
	out, in, err := b.linksOf(ctx, d)
	if err != nil {
		return nil, err
	}
	seen := map[string]map[key]bool{}
	byRel := map[string][]found{}
	consider := func(l store.XrefLink, other node, dir string) {
		rel, ok := reachRelation(l)
		if !ok || other.typ == matter.EntityType || other.key == d.key {
			return
		}
		if seen[rel] == nil {
			seen[rel] = map[key]bool{}
		}
		if seen[rel][other.key] {
			return
		}
		seen[rel][other.key] = true
		byRel[rel] = append(byRel[rel], found{node: other, via: via{from: d.key, relation: rel, direction: dir}})
	}
	for _, l := range out {
		consider(l, node{key{l.ToType, l.ToID}, b.repoOf(l.ToType, l.ToID)}, deskapi.DirectionOut)
	}
	for _, l := range in {
		consider(l, node{key{l.FromType, l.FromID}, l.Repo}, deskapi.DirectionIn)
	}
	return byRel, nil
}

// linksOf reads d's outgoing rows under its own repository and its incoming
// rows under every configured repository.
func (b *builder) linksOf(ctx context.Context, d node) (out, in []store.XrefLink, err error) {
	out, err = b.r.ListXrefLinksFrom(ctx, d.repo, d.typ, d.id)
	if err != nil {
		return nil, nil, fmt.Errorf("matter read: links from %s: %w", d.ref(), err)
	}
	for _, repo := range b.repos() {
		rows, err := b.r.ListXrefLinksTo(ctx, repo, d.typ, d.id)
		if err != nil {
			return nil, nil, fmt.Errorf("matter read: links to %s: %w", d.ref(), err)
		}
		in = append(in, rows...)
	}
	return out, in, nil
}

// reachRelation is the reaching relation of a row: work, jira, source and
// mentions of any origin, references of an external origin, and a legacy
// pr-to-issue references row, which reads as jira (as the typed show folds
// it). Any other row does not reach.
func reachRelation(l store.XrefLink) (string, bool) {
	switch l.Relation {
	case "work", "jira", relSource, "mentions":
		return l.Relation, true
	case "references":
		if strings.HasPrefix(l.Origin, originExternalPrefix) {
			return l.Relation, true
		}
		if l.Origin == originLegacy && l.FromType == dependency.TypePR && l.ToType == dependency.TypeIssue {
			return "jira", true
		}
	}
	return "", false
}

// related finds the related items: what a direct member depends on (stored
// depends_on rows and the dependencies derived at read time), the beads that
// block a direct member, and a direct member's parent, less every member.
func (b *builder) related(ctx context.Context) error {
	b.relatedFound = map[key]found{}
	add := func(d node, other node, rel, dir string) {
		if other.typ == matter.EntityType || b.isDirect[other.key] {
			return
		}
		if _, isReached := b.reached[other.key]; isReached {
			return
		}
		v := via{from: d.key, relation: rel, direction: dir, rank: indexOf(relatedOrder, rel)}
		if have, ok := b.relatedFound[other.key]; !ok || v.less(have.via) {
			b.relatedFound[other.key] = found{node: other, via: v}
		}
	}
	for _, d := range b.direct {
		out, err := b.r.ListXrefLinksFrom(ctx, d.repo, d.typ, d.id)
		if err != nil {
			return fmt.Errorf("matter read: links from %s: %w", d.ref(), err)
		}
		for _, l := range out {
			if l.Relation == relDependsOn || l.Relation == relParent {
				add(d, node{key{l.ToType, l.ToID}, b.repoOf(l.ToType, l.ToID)}, l.Relation, deskapi.DirectionOut)
			}
		}
		switch d.typ {
		case dependency.TypePR:
			edges, err := b.resolver(d.repo).DependenciesOf(ctx, dependency.TypePR, d.id)
			if err != nil {
				return fmt.Errorf("matter read: dependencies of %s: %w", d.ref(), err)
			}
			for _, e := range edges {
				add(d, node{key{e.Type, e.ID}, b.repoOf(e.Type, e.ID)}, relDependsOn, deskapi.DirectionOut)
			}
		case dependency.TypeIssue:
			blockers, err := b.blockersOf(ctx, d)
			if err != nil {
				return err
			}
			for _, id := range blockers {
				add(d, node{key{dependency.TypeIssue, id}, b.repo}, relBlocks, deskapi.DirectionIn)
			}
		}
	}
	return nil
}

func (b *builder) resolver(repo string) *dependency.Resolver {
	if b.resolvers[repo] == nil {
		b.resolvers[repo] = dependency.NewResolver(b.r, repo)
	}
	return b.resolvers[repo]
}

// blockersOf reads the issues that block issue d: the ids of its own stored
// issue_show.deps edges of type blocks (an issue whose deps name A with type
// blocks is blocked by A, as the dependency package's index reads them).
func (b *builder) blockersOf(ctx context.Context, d node) ([]string, error) {
	e, ok, err := b.r.GetEntity(ctx, d.repo, d.typ, d.id)
	if err != nil {
		return nil, fmt.Errorf("matter read: read %s: %w", d.ref(), err)
	}
	if !ok {
		return nil, nil
	}
	var facts struct {
		IssueShow struct {
			Deps []struct {
				ID   string `json:"id"`
				Type string `json:"type"`
			} `json:"deps"`
		} `json:"issue_show"`
	}
	if json.Unmarshal([]byte(e.Facts), &facts) != nil {
		return nil, nil
	}
	var out []string
	for _, dep := range facts.IssueShow.Deps {
		if dep.ID != "" && dep.ID != d.id && strings.EqualFold(dep.Type, relBlocks) {
			out = append(out, dep.ID)
		}
	}
	return out, nil
}

// listMembers is the direct members, then the reached ones, each in the
// read's order, with their stored details.
func (b *builder) listMembers(ctx context.Context) ([]deskapi.Member, error) {
	out := make([]deskapi.Member, 0, len(b.direct)+len(b.reached))
	for _, d := range b.direct {
		m, err := b.member(ctx, d)
		if err != nil {
			return nil, err
		}
		m.Truncated = b.truncated[d.key]
		// A direct member the matter holds an includes link to shows that
		// link's written note; one joined only through its source metadata
		// keeps the fallback.
		if n, held := b.facts.LinkNote(matter.LinkKey{Relation: matter.RelIncludes, Target: matter.Target{Type: d.typ, ID: d.id}}); held && n.Text != "" {
			m.NoteFields = noteFields(n, "")
		}
		out = append(out, m)
	}
	reached, err := b.listFound(ctx, b.reached)
	if err != nil {
		return nil, err
	}
	return append(out, reached...), nil
}

// listFound lists reached or related entities in the read's order, each with
// its via.
func (b *builder) listFound(ctx context.Context, set map[key]found) ([]deskapi.Member, error) {
	nodes := make([]node, 0, len(set))
	for _, f := range set {
		nodes = append(nodes, f.node)
	}
	sortNodes(nodes)
	out := make([]deskapi.Member, 0, len(nodes))
	for _, n := range nodes {
		m, err := b.member(ctx, n)
		if err != nil {
			return nil, err
		}
		v := set[n.key].via
		m.Via = &deskapi.Via{From: v.from.ref(), Relation: v.relation, Direction: v.direction}
		out = append(out, m)
	}
	return out, nil
}

// member reads n's stored row into a member; a missing row is known false.
func (b *builder) member(ctx context.Context, n node) (deskapi.Member, error) {
	m := deskapi.Member{Type: n.typ, ID: n.id}
	e, ok, err := b.r.GetEntity(ctx, n.repo, n.typ, n.id)
	if err != nil {
		return deskapi.Member{}, fmt.Errorf("matter read: read %s: %w", n.ref(), err)
	}
	if n.typ == dependency.TypeIssue && b.cfg != nil && ticketkey.MatchesShape(n.id, b.cfg.TicketPatterns) {
		m.URL = links.TemplateURL(b.cfg.Links.IssueURLTemplate, n.id)
	}
	if !ok {
		return m, nil
	}
	m.Known, m.Stale, m.SnapshotAt, m.Backend = true, e.Stale, e.AsOf, e.Backend
	m.NoteFields = noteFields(matter.Note{}, FallbackLine(n.typ, e.Facts))
	m.Title = changes.TitleFromFacts(n.typ, e.Facts)
	m.State = stateOf(n.typ, e.Facts)
	if m.URL == "" {
		m.URL = links.SnapshotURL(n.typ, e.Facts)
	}
	return m, nil
}

// stateOf is a stored entity's state: a pull request's (merged when it
// merged), an issue's, and "" for a thread or an unreadable snapshot.
func stateOf(typ, facts string) string {
	var f struct {
		PRShow *struct {
			State  string `json:"state"`
			Merged bool   `json:"merged"`
		} `json:"pr_show"`
		IssueShow *struct {
			State string `json:"state"`
		} `json:"issue_show"`
	}
	if json.Unmarshal([]byte(facts), &f) != nil {
		return ""
	}
	switch {
	case typ == dependency.TypePR && f.PRShow != nil:
		if f.PRShow.Merged {
			return dependency.StateMerged
		}
		return f.PRShow.State
	case typ == dependency.TypeIssue && f.IssueShow != nil:
		return f.IssueShow.State
	}
	return ""
}

// around fills the parent (from the facts), the children (the matters whose
// parent row names this one) and the related matters (from the facts and
// from the other side's rows). None is expanded. A matter the store does not
// hold is left out.
func (b *builder) around(ctx context.Context, v *deskapi.MatterView) error {
	// The notes are those of the matter's own links: the parent's and a
	// related matter's whose link this matter holds. A child and a related
	// matter that holds the only link show the fallback.
	var parent matter.ID
	var parentNote matter.Note
	related := map[matter.ID]matter.Note{}
	for _, l := range b.facts.Links {
		id, err := matter.ParseID(l.Target.ID)
		if l.Target.Type != matter.EntityType || err != nil {
			continue
		}
		switch l.Relation {
		case matter.RelParent:
			parent, parentNote = id, l.Note
		case matter.RelRelated:
			related[id] = l.Note
		}
	}
	children := map[matter.ID]matter.Note{}
	for _, l := range b.toMatter {
		if l.FromType != matter.EntityType || l.Origin != originMatter || !strings.EqualFold(l.Repo, b.repo) {
			continue
		}
		id, err := matter.ParseID(l.FromID)
		if err != nil {
			continue
		}
		switch l.Relation {
		case string(matter.RelParent):
			children[id] = matter.Note{}
		case relRelated:
			if _, held := related[id]; !held {
				related[id] = matter.Note{}
			}
		}
	}
	delete(related, b.matterID)
	delete(children, b.matterID)
	if parent != 0 {
		p, ok, err := b.matterRef(ctx, parent, parentNote)
		if err != nil {
			return err
		}
		if ok {
			v.Parent = &p
		}
	}
	var err error
	if v.Children, err = b.matterRefs(ctx, children); err != nil {
		return err
	}
	v.Related, err = b.matterRefs(ctx, related)
	return err
}

func (b *builder) matterRefs(ctx context.Context, set map[matter.ID]matter.Note) ([]deskapi.MatterAround, error) {
	ids := make([]matter.ID, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	out := []deskapi.MatterAround{}
	for _, id := range ids {
		r, ok, err := b.matterRef(ctx, id, set[id])
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, r)
		}
	}
	return out, nil
}

// matterRef reads matter id as a row around the one read: its ref fields and
// the written note n of the link this matter holds to it, else the first
// meaningful line of its description.
func (b *builder) matterRef(ctx context.Context, id matter.ID, n matter.Note) (deskapi.MatterAround, bool, error) {
	e, ok, err := b.r.GetEntity(ctx, b.repo, matter.EntityType, id.String())
	if err != nil {
		return deskapi.MatterAround{}, false, fmt.Errorf("matter read: read %s: %w", id.Ref(), err)
	}
	if !ok {
		return deskapi.MatterAround{}, false, nil
	}
	f, err := matter.DecodeFacts([]byte(e.Facts))
	if err != nil {
		return deskapi.MatterAround{}, false, fmt.Errorf("matter read %s: %w", id.Ref(), err)
	}
	return deskapi.MatterAround{
		MatterRef:  deskapi.MatterRef{ID: int64(id), Ref: id.Ref(), Title: f.Title, Status: f.Status, Tags: append([]string{}, f.Tags...)},
		NoteFields: noteFields(n, firstMeaningfulLine(f.Description)),
	}, true, nil
}

func sortNodes(ns []node) {
	sort.SliceStable(ns, func(i, j int) bool {
		if ns[i].typ != ns[j].typ {
			return typeLess(ns[i].typ, ns[j].typ)
		}
		return naturalLess(ns[i].id, ns[j].id)
	})
}

// naturalLess orders ids in natural order: runs of digits compare as
// numbers (acme/api#9 before acme/api#10, ABC-9 before ABC-77), anything
// else byte by byte. Of two equal numbers the one with fewer leading zeros
// comes first, so the order stays total.
func naturalLess(a, b string) bool {
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		ca, cb := a[i], b[j]
		if isDigit(ca) && isDigit(cb) {
			si, sj := i, j
			for i < len(a) && isDigit(a[i]) {
				i++
			}
			for j < len(b) && isDigit(b[j]) {
				j++
			}
			na, nb := strings.TrimLeft(a[si:i], "0"), strings.TrimLeft(b[sj:j], "0")
			if len(na) != len(nb) {
				return len(na) < len(nb)
			}
			if na != nb {
				return na < nb
			}
			if i-si != j-sj {
				return i-si < j-sj
			}
			continue
		}
		if ca != cb {
			return ca < cb
		}
		i++
		j++
	}
	return len(a)-i < len(b)-j
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func typeLess(a, b string) bool {
	ra, oka := typeOrder[a]
	rb, okb := typeOrder[b]
	switch {
	case oka && okb:
		return ra < rb
	case oka != okb:
		return oka
	}
	return a < b
}

func indexOf(list []string, s string) int {
	for i, v := range list {
		if v == s {
			return i
		}
	}
	return len(list)
}

func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
