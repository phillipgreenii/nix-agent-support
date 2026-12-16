package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
)

const (
	// entityFocusShape is the version of the document entityFocusDoc builds.
	// Raise it whenever the document changes: the next ordinary open of a
	// store at an older shape recreates the triggers and re-projects every
	// row, and ListEntitiesForFocus serves the full facts until it has.
	entityFocusShape = 2
	// entityFocusShapeKey is the meta key holding the store's projection
	// shape as a decimal string. An absent or unparsable value is shape 1.
	entityFocusShapeKey = "entity_focus_shape"
)

// entityFocusDoc returns the SQL expression of entity.focus_facts for the
// facts column reference facts (NEW.facts in a trigger): the small part of an
// entity's facts its narrow readers use, as a JSON document of the same shape
// as the facts (pr_show, issue_show and thread_show objects holding only the
// keys those readers decode, plus the top-level issue_deps, so the decoders
// run on it unchanged). The readers are focus health, attention.Project, the
// dependency index and the issue-dependents scan.
//
// It is guarded by json_valid, so a row whose facts are empty or not JSON gets
// ” instead of failing the write. The `->` operator returns each member as
// JSON text, so booleans, arrays and objects survive intact inside
// json_object.
//
// Keys carried (each a member a narrow reader decodes; see focus.decodeFacts,
// focus.decodeEntityFacts, classify.SourceTerminal, classify.IssueStatusKind,
// attention.Project and the dependency index). A key absent from the facts
// reads as JSON null.
//
//	pr_show:     state, merged, review_requests, title, draft, branch, base
//	issue_show:  state, status_category, labels, metadata, assignee, parent,
//	             issue_type, deps, due_date, priority, created_at, title,
//	             status_changed_at, operator_updated_at
//	thread_show: last_reply_at
//	issue_deps   (top level, whole)
//
// The issue comments are NOT carried (the explain verb reads them, through the
// full-facts reader). A change to this document MUST raise entityFocusShape, and a new shape
// MUST only add keys (an older binary reads a newer shape's projection unchecked).
func entityFocusDoc(facts string) string {
	m := func(path string) string { return facts + ` -> '` + path + `'` }
	return `CASE WHEN json_valid(` + facts + `) THEN json_object(
  'pr_show', json_object('state', ` + m("$.pr_show.state") + `, 'merged', ` + m("$.pr_show.merged") + `,
    'review_requests', ` + m("$.pr_show.review_requests") + `, 'title', ` + m("$.pr_show.title") + `,
    'draft', ` + m("$.pr_show.draft") + `, 'branch', ` + m("$.pr_show.branch") + `, 'base', ` + m("$.pr_show.base") + `),
  'issue_show', json_object('state', ` + m("$.issue_show.state") + `, 'status_category', ` + m("$.issue_show.status_category") + `,
    'labels', ` + m("$.issue_show.labels") + `, 'metadata', ` + m("$.issue_show.metadata") + `,
    'assignee', ` + m("$.issue_show.assignee") + `, 'parent', ` + m("$.issue_show.parent") + `,
    'issue_type', ` + m("$.issue_show.issue_type") + `, 'deps', ` + m("$.issue_show.deps") + `,
    'due_date', ` + m("$.issue_show.due_date") + `, 'priority', ` + m("$.issue_show.priority") + `,
    'created_at', ` + m("$.issue_show.created_at") + `, 'title', ` + m("$.issue_show.title") + `,
    'status_changed_at', ` + m("$.issue_show.status_changed_at") + `, 'operator_updated_at', ` + m("$.issue_show.operator_updated_at") + `),
  'thread_show', json_object('last_reply_at', ` + m("$.thread_show.last_reply_at") + `),
  'issue_deps', ` + m("$.issue_deps") + `) ELSE '' END`
}

// The projection is a real column kept current by two triggers, not a
// generated column: SQLite never answers a query that selects a generated
// column from a covering index (it recomputes the value from the facts), so a
// generated column would still read every facts overflow page. Triggers (not
// writes from Go) keep it current for every writer of entity.facts, including
// raw SQL and an older binary opening the same file, and need no change to any
// writer.
var entityFocusTriggerDDL = []string{
	`CREATE TRIGGER IF NOT EXISTS entity_focus_facts_ins AFTER INSERT ON entity BEGIN
  UPDATE entity SET focus_facts = ` + entityFocusDoc("NEW.facts") + `
  WHERE repo = NEW.repo AND entity_type = NEW.entity_type AND entity_id = NEW.entity_id;
END`,
	`CREATE TRIGGER IF NOT EXISTS entity_focus_facts_upd AFTER UPDATE OF facts ON entity BEGIN
  UPDATE entity SET focus_facts = ` + entityFocusDoc("NEW.facts") + `
  WHERE repo = NEW.repo AND entity_type = NEW.entity_type AND entity_id = NEW.entity_id;
END`,
}

// entityFocusTriggerDropDDL removes both triggers, so the shape upgrade can
// recreate them with the current document (CREATE TRIGGER IF NOT EXISTS
// would keep an older binary's).
var entityFocusTriggerDropDDL = []string{
	`DROP TRIGGER IF EXISTS entity_focus_facts_ins`,
	`DROP TRIGGER IF EXISTS entity_focus_facts_upd`,
}

// entityFocusReprojectSQL rewrites focus_facts of every row from its facts:
// the shape upgrade.
var entityFocusReprojectSQL = `UPDATE entity SET focus_facts = ` + entityFocusDoc("facts")

// entityFocusBackfillSQL fills focus_facts for rows that have none yet (rows
// that predate the column, at the current shape).
var entityFocusBackfillSQL = entityFocusReprojectSQL + ` WHERE focus_facts IS NULL`

// parseEntityFocusShape reads the stored shape: an absent or unparsable value
// is shape 1, the shape before it was recorded.
func parseEntityFocusShape(value string, found bool) int {
	if !found {
		return 1
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		return 1
	}
	return n
}

// entityFocusIndexDDL is the covering index behind ListEntitiesForFocus: every
// column that query returns, so SQLite answers it from the index alone and
// never reads the facts overflow pages (about 37 KB per row).
const entityFocusIndexDDL = `CREATE INDEX IF NOT EXISTS entity_focus ON entity(
  repo, entity_type, entity_id, focus_facts, as_of, stale, content_hash, head_sha, version,
  hydrated_at, active, list_fp, first_seen_at, backend, watched, read_attempt_at, read_ok_at)`

// ensureEntityFocusStorage adds entity.focus_facts, the entity_focus index,
// the two triggers and the rows' documents. Like ensureIssueFeedStorage,
// which calls it, it is additive and idempotent, never touches user_version,
// tolerates a concurrent opener, and leaves a file with no entity table alone.
//
// The column and the index are ensured on every open. Then the stored shape
// (meta entity_focus_shape) decides the rest:
//
//   - below entityFocusShape (a store written by an older binary, or a fresh
//     store, which has no shape yet): one write transaction drops and
//     recreates both triggers, re-projects every row and records the shape.
//     This reads and rewrites every row once (the live store's about 100 MB of
//     facts, on the first open after the upgrade).
//   - equal: the triggers are created if missing and rows with no document
//     yet are backfilled; a later open only checks the index for a missing
//     value.
//   - above (a newer binary upgraded the store): nothing is touched.
func ensureEntityFocusStorage(ctx context.Context, s *Store) error {
	have, err := s.tableColumns(ctx, "entity")
	if err != nil {
		return err
	}
	if len(have) == 0 {
		return nil
	}
	if !have["focus_facts"] {
		if _, err := s.sql.ExecContext(ctx, `ALTER TABLE entity ADD COLUMN focus_facts TEXT`); err != nil {
			again, cerr := s.tableColumns(ctx, "entity")
			if cerr != nil || !again["focus_facts"] {
				return fmt.Errorf("add entity.focus_facts: %w", err)
			}
		}
	}
	if _, err := s.sql.ExecContext(ctx, entityFocusIndexDDL); err != nil {
		return fmt.Errorf("create entity_focus index: %w", err)
	}
	value, found, err := s.GetMeta(ctx, entityFocusShapeKey)
	if err != nil {
		return err
	}
	switch shape := parseEntityFocusShape(value, found); {
	case shape < entityFocusShape:
		return upgradeEntityFocusShape(ctx, s)
	case shape > entityFocusShape:
		return nil
	}
	// The triggers first, so a row written during the backfill is covered.
	for _, ddl := range entityFocusTriggerDDL {
		if _, err := s.sql.ExecContext(ctx, ddl); err != nil {
			return fmt.Errorf("create entity focus trigger: %w", err)
		}
	}
	var missing int
	if err := s.sql.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM entity INDEXED BY entity_focus WHERE focus_facts IS NULL)`).Scan(&missing); err != nil {
		return fmt.Errorf("check entity.focus_facts: %w", err)
	}
	if missing != 0 {
		if _, err := s.sql.ExecContext(ctx, entityFocusBackfillSQL); err != nil {
			return fmt.Errorf("backfill entity.focus_facts: %w", err)
		}
	}
	return nil
}

// upgradeEntityFocusShape brings the projection to entityFocusShape in one
// transaction on a dedicated connection that takes the write lock first
// (BEGIN IMMEDIATE, through focusImmediate), so a concurrent opener waits
// instead of failing busy. It re-reads the shape under the lock and stops if
// another opener already upgraded. A writer of entity.facts cannot interleave
// between the trigger swap and the re-projection, so no row keeps an old
// document.
func upgradeEntityFocusShape(ctx context.Context, s *Store) error {
	return s.focusImmediate(ctx, "upgrade entity focus shape", func(x focusExec) error {
		var value string
		found := true
		if err := x.row(`SELECT value FROM meta WHERE key = ?`, entityFocusShapeKey).Scan(&value); err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("read meta %q: %w", entityFocusShapeKey, err)
			}
			found = false
		}
		if parseEntityFocusShape(value, found) >= entityFocusShape {
			return nil // another opener upgraded first
		}
		for _, ddl := range append(append([]string{}, entityFocusTriggerDropDDL...), entityFocusTriggerDDL...) {
			if _, err := x.exec(ddl); err != nil {
				return fmt.Errorf("recreate entity focus trigger: %w", err)
			}
		}
		if _, err := x.exec(entityFocusReprojectSQL); err != nil {
			return fmt.Errorf("re-project entity.focus_facts: %w", err)
		}
		if _, err := x.exec(
			`INSERT INTO meta (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`,
			entityFocusShapeKey, strconv.Itoa(entityFocusShape),
		); err != nil {
			return fmt.Errorf("set meta %q: %w", entityFocusShapeKey, err)
		}
		return nil
	})
}

// ListEntitiesForFocus returns every entity row, ordered like ListEntities, but
// with Facts set to the pruned document entity.focus_facts (see
// entityFocusDoc) instead of the full facts. Every other field is the same
// as ListEntities returns. It is served from the covering index entity_focus
// and reads no facts bytes (INDEXED BY, because without statistics the planner
// would pick the primary key index and walk the table rows). It falls back to
// ListEntities, whose full Facts hold every key the pruned document would, on
// a store opened without that column or index (read-only or raw, predating
// it), and on a store whose stored projection shape is older than
// entityFocusShape or cannot be read: the read-only opens never run the ensure
// step, so they can meet a store the shape upgrade has not reached yet.
//
// Like ListEntities, it skips the matter rows (notMatterRow), on both paths.
func (s *Store) ListEntitiesForFocus(ctx context.Context) ([]Entity, error) {
	have, err := s.tableColumns(ctx, "entity")
	if err != nil {
		return nil, err
	}
	var indexed int
	if err := s.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_index_list('entity') WHERE name = 'entity_focus'`).Scan(&indexed); err != nil {
		return nil, fmt.Errorf("store: read entity indexes: %w", err)
	}
	if !have["focus_facts"] || indexed == 0 {
		return s.ListEntities(ctx)
	}
	if value, found, err := s.GetMeta(ctx, entityFocusShapeKey); err != nil || parseEntityFocusShape(value, found) < entityFocusShape {
		return s.ListEntities(ctx)
	}
	feedCols, err := s.issueFeedSelect(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.sql.QueryContext(ctx, entityFocusQuery(feedCols))
	if err != nil {
		return nil, fmt.Errorf("store: list entities for focus: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Entity
	for rows.Next() {
		var e Entity
		var headSHA, hydratedAt, listFP, firstSeenAt, backend, readAttempt, readOK, facts sql.NullString
		var watched sql.NullInt64
		var active int
		if err := rows.Scan(&e.Repo, &e.EntityType, &e.EntityID, &facts, &e.AsOf, &e.Stale, &e.ContentHash, &headSHA, &e.Version, &hydratedAt, &active, &listFP, &firstSeenAt, &backend, &watched, &readAttempt, &readOK); err != nil {
			return nil, fmt.Errorf("store: scan entity focus row: %w", err)
		}
		e.Facts = facts.String
		e.HeadSHA = headSHA.String
		e.HydratedAt = hydratedAt.String
		e.Inactive = active == 0
		e.ListFP = listFP.String
		e.FirstSeenAt = firstSeenAt.String
		applyIssueFeedColumns(&e, backend, watched, readAttempt, readOK)
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list entities for focus: %w", err)
	}
	return out, nil
}

// entityFocusQuery is ListEntitiesForFocus's indexed statement for a feedCols
// from issueFeedSelect.
func entityFocusQuery(feedCols string) string {
	return `SELECT repo, entity_type, entity_id, focus_facts, as_of, stale, content_hash, head_sha, version, hydrated_at, active, list_fp, first_seen_at, ` + feedCols + `
		 FROM entity INDEXED BY entity_focus WHERE ` + notMatterRow + ` ORDER BY repo, entity_type, entity_id`
}
