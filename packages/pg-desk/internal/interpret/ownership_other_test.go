package interpret

import "testing"

func TestClassifyPROwnership(t *testing.T) {
	team := []string{"teammate"}
	tests := []struct {
		name          string
		self, author  string
		commitAuthors []string
		team          []string
		want          Ownership
	}{
		{"own PR is mine", "me", "me", nil, team, OwnershipMine},
		{"own commit on a teammate PR is co-owned", "me", "teammate", []string{"me"}, team, OwnershipCoOwned},
		{"own commit on an outsider PR is co-owned", "me", "outsider", []string{"me"}, team, OwnershipCoOwned},
		{"team member author is team", "me", "teammate", nil, team, OwnershipTeam},
		{"non-member author is other", "me", "outsider", nil, team, OwnershipOther},
		{"no team configured makes every non-mine PR other", "me", "teammate", nil, nil, OwnershipOther},
		{"unknown self falls to other for a non-member", "", "outsider", nil, team, OwnershipOther},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classifyPROwnership(tt.self, tt.author, tt.commitAuthors, tt.team); got != tt.want {
				t.Errorf("classifyPROwnership(%q,%q,%v,%v) = %q, want %q", tt.self, tt.author, tt.commitAuthors, tt.team, got, tt.want)
			}
		})
	}
}

func TestOtherOwnershipDoesNotActAsMine(t *testing.T) {
	if OwnershipOther.ActsAsMine() {
		t.Fatal("OwnershipOther.ActsAsMine() = true, want false")
	}
}

func TestPanelForOther(t *testing.T) {
	tests := []struct {
		w    WaitingOn
		want string
	}{
		{WaitingOnMe, PanelOtherAwaitingMe},
		{WaitingOnAuthor, PanelOtherAwaitingOwner},
		{WaitingOnOthers, PanelOtherAwaitingTeam},
		{WaitingOnNone, PanelNone},
	}
	for _, tt := range tests {
		if got := PanelFor(OwnershipOther, tt.w); got != tt.want {
			t.Errorf("PanelFor(other, %q) = %q, want %q", tt.w, got, tt.want)
		}
	}
}

// An other PR decides waiting-on by the team table: the same inputs give the
// same waiting-on and reason, and only the panel differs.
func TestOtherDecidesLikeTeam(t *testing.T) {
	pr := prShow{State: "open", Author: "outsider"}
	reasons := []string{MatchReasonReviewRequested}
	ci := ciRollupResult{State: "failure"}
	wt, rt := decideWaitingOn(OwnershipTeam, pr, ci, Approvals{}, reasons)
	wo, ro := decideWaitingOn(OwnershipOther, pr, ci, Approvals{}, reasons)
	if wt != wo || rt != ro {
		t.Fatalf("other = (%q,%q), team = (%q,%q); want equal", wo, ro, wt, rt)
	}
	if got := classifyPanel(OwnershipOther, pr, ci, Approvals{}, reasons); got != PanelOtherAwaitingOwner {
		t.Fatalf("classifyPanel(other, failing CI) = %q, want %q", got, PanelOtherAwaitingOwner)
	}
}
