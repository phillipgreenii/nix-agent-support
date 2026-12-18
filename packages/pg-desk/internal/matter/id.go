// Package matter is the pure model of a pg-desk matter: ids, link targets,
// the facts document, its validation and the set operations the matter verbs
// apply to it. It does no I/O; the store transaction and the read builder
// live elsewhere. It imports internal/store for the XrefLink type only.
package matter

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/ticketkey"
)

// EntityType is the entity_type of a matter row.
const EntityType = "matter"

const idPrefix = EntityType + ":"

// ID is a matter id: a positive integer assigned by pg-desk.
type ID int64

// ParseID accepts `17`, `matter:17` (prefix in any case) and either with
// surrounding spaces. It refuses zero, negatives, leading zeros, `#17`, an
// empty id and anything that is not a decimal number.
func ParseID(s string) (ID, error) {
	raw := strings.TrimSpace(s)
	if len(raw) >= len(idPrefix) && strings.EqualFold(raw[:len(idPrefix)], idPrefix) {
		raw = raw[len(idPrefix):]
	}
	if raw == "" {
		return 0, fmt.Errorf("matter ref %q has no id; use 17 or matter:17", s)
	}
	for _, r := range raw {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("matter ref %q is not a positive integer; use 17 or matter:17", s)
		}
	}
	if raw[0] == '0' {
		return 0, fmt.Errorf("matter ref %q is not a positive integer without leading zeros; use 17 or matter:17", s)
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("matter ref %q is out of range", s)
	}
	return ID(n), nil
}

// Ref is the output spelling, "matter:17".
func (id ID) Ref() string { return idPrefix + id.String() }

// String is the bare decimal id, the entity_id of the row.
func (id ID) String() string { return strconv.FormatInt(int64(id), 10) }

// Relation is a link relation: a closed set.
type Relation string

// The relations a link may carry.
const (
	RelIncludes Relation = "includes"
	RelParent   Relation = "parent"
	RelRelated  Relation = "related"
)

// Target is the far end of a link.
type Target struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

// Ref is "<type>:<id>".
func (t Target) Ref() string { return t.Type + ":" + t.ID }

// ParseTarget parses "<type>:<id>" for the target types pr, issue, thread
// and matter. A matter id goes through ParseID and is stored as decimal. An
// issue key that matches a ticket pattern without regard to case is
// upper-cased; any other issue id and every thread id is kept as given. A pr
// id is only trimmed: the caller resolves its spellings.
func ParseTarget(s string, ticketPatterns []string) (Target, error) {
	typ, id, ok := strings.Cut(strings.TrimSpace(s), ":")
	if !ok {
		return Target{}, fmt.Errorf("target %q is not <type>:<id>", s)
	}
	typ = strings.ToLower(strings.TrimSpace(typ))
	id = strings.TrimSpace(id)
	switch typ {
	case EntityType:
		// The whole ref goes through ParseID, so a matter target takes
		// exactly the spellings a matter ref takes (no space next to the
		// colon).
		n, err := ParseID(s)
		if err != nil {
			return Target{}, err
		}
		return Target{Type: typ, ID: n.String()}, nil
	case "issue":
		if id == "" {
			return Target{}, fmt.Errorf("target %q has no id", s)
		}
		if up := strings.ToUpper(id); ticketkey.MatchesShape(up, ticketPatterns) {
			id = up
		}
		return Target{Type: typ, ID: id}, nil
	case "pr", "thread":
		if id == "" {
			return Target{}, fmt.Errorf("target %q has no id", s)
		}
		return Target{Type: typ, ID: id}, nil
	}
	return Target{}, fmt.Errorf("unknown target type %q in %q; use pr, issue, thread or matter", typ, s)
}

// Link is one entry of a matter's links[].
type Link struct {
	Relation Relation `json:"relation"`
	Target   Target   `json:"target"`
	Note
}
