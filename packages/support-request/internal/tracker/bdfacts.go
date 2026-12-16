package tracker

// Two facts about the real bd, found out by the integration tests of
// internal/realbd (bd 1.3.4) and recorded here so that no reader guesses them.
// Both are observations, not choices: if bd changes, the integration test that
// pins the constant fails first.

// BlockerTypeKey is the key that carries a bead's type in each record of
// `bd dep list <id> --type blocks --json`, in both directions. It is the same
// key `bd show --json` and `bd list --json` use, and it is what Blocker.Type
// decodes.
const BlockerTypeKey = "issue_type"

// The forms in which bd can hand back a metadata value that holds a list.
const (
	// FormJSONArray is a metadata value that is a JSON array of strings.
	FormJSONArray = "array"
	// FormJSONString is a metadata value that is a JSON string whose text is a
	// JSON array of strings.
	FormJSONString = "string"
)

// FoldedRequestsForm is the form in which bd returns the folded_requests
// metadata key that `bd update --set-metadata folded_requests=<json array>`
// wrote: a string that holds the JSON array (`"[\"id-1\"]"`), not a nested
// array. Every reader still accepts both forms.
const FoldedRequestsForm = FormJSONString
