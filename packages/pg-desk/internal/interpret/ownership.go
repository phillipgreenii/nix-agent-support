package interpret

// Ownership is the "can I act?" axis for a tracked PR — a closed 3-value set,
// ported from the retired PR tool's internal/ownership.Ownership.
type Ownership string

const (
	OwnershipMine    Ownership = "mine"
	OwnershipCoOwned Ownership = "co-owned"
	OwnershipTeam    Ownership = "team"
	// OwnershipOther is a PR the operator neither authored nor co-owns and
	// whose author is not in the configured team (operator ruling 2026-12-02).
	// It decides waiting-on like a team PR but lands in its own panels.
	OwnershipOther Ownership = "other"
)

// ActsAsMine reports whether consumers should treat this PR like the
// operator's own (true for Mine and CoOwned; false for Team). Ported from
// ownership.Ownership.ActsAsMine.
func (o Ownership) ActsAsMine() bool { return o == OwnershipMine || o == OwnershipCoOwned }

// classifyOwnership applies the retired PR tool's exact precedence: authored-by-self wins
// (Mine); else a self-authored commit on the PR's branch (CoOwned); else
// Team. Empty self => Team. Ported from ownership.Classify.
func classifyOwnership(self, prAuthor string, commitAuthors []string) Ownership {
	if self == "" {
		return OwnershipTeam
	}
	if prAuthor == self {
		return OwnershipMine
	}
	for _, a := range commitAuthors {
		if a != "" && a == self {
			return OwnershipCoOwned
		}
	}
	return OwnershipTeam
}

// classifyPROwnership extends classifyOwnership for a pull request: a PR that
// would be Team but whose author is not in teamMembers is Other. Issues keep
// classifyOwnership, which has no team axis.
func classifyPROwnership(self, prAuthor string, commitAuthors, teamMembers []string) Ownership {
	own := classifyOwnership(self, prAuthor, commitAuthors)
	if own == OwnershipTeam && !containsString(teamMembers, prAuthor) {
		return OwnershipOther
	}
	return own
}
